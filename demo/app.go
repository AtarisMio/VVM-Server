package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/AtarisMio/VVM-Server/demo/sipdemo"
)

//go:embed web/index.html web/app.js web/style.css
var files embed.FS

type app struct {
	*store
	sip, imap  string
	pcm        []int16
	transcript string
}

func respond(w http.ResponseWriter, code int, x any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(x)
}
func fail(w http.ResponseWriter, n int, info string) { respond(w, n, map[string]string{"error": info}) }

func (a *app) api() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		b, e := a.snapshot(*r.TLS)
		respond(w, 200, map[string]any{"boxes": b, "events": e, "sip": a.sip, "imap": a.imap})
	})
	mux.HandleFunc("POST /api/boxes/{box}/demo", a.call)
	mux.HandleFunc("GET /api/boxes/{box}/messages", func(w http.ResponseWriter, r *http.Request) {
		boxes, _ := a.snapshot(*r.TLS)
		for _, b := range boxes {
			if b.ID == r.PathValue("box") {
				respond(w, 200, b)
				return
			}
		}
		fail(w, 404, "找不到信箱")
	})
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		mux.HandleFunc(m+" /api/boxes/{box}/messages/{uid}", a.message)
	}
	mux.HandleFunc("GET /api/boxes/{box}/messages/{uid}/{format}", a.message)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.TLS == nil || a.role(*r.TLS) == "" {
			fail(w, 403, "需要客户端证书")
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			if r.Header.Get("X-VVM-Demo") != "1" {
				fail(w, 403, "缺少演示请求头")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 1024)
		}
		if r.Method == "DELETE" && r.URL.Path == "/api/device" {
			if !a.unbind(*r.TLS) {
				fail(w, 403, "仅可解绑当前测试设备")
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/api/state" {
			mux.ServeHTTP(w, r)
			return
		}
		box, _, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/boxes/"), "/")
		if !ok || r.URL.RawPath != "" || !strings.HasPrefix(r.URL.Path, "/api/boxes/") || !a.Allow(box, *r.TLS) {
			fail(w, 403, "无权访问信箱")
			return
		}
		mux.ServeHTTP(w, r)
	})
}
func (a *app) message(w http.ResponseWriter, r *http.Request) {
	box := r.PathValue("box")
	uid, err := strconv.ParseUint(r.PathValue("uid"), 10, 32)
	if err != nil || uid == 0 {
		fail(w, 400, "无效的 UID")
		return
	}
	var update struct {
		Seen *bool `json:"seen"`
	}
	if r.Method == "PUT" {
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if d.Decode(&update) != nil || update.Seen == nil || d.Decode(&struct{}{}) != io.EOF {
			fail(w, 400, "请设置 seen 布尔值")
			return
		}
	}
	it, err := a.access(box, uint32(uid), update.Seen, r.Method == "DELETE")
	if err != nil {
		fail(w, 404, "留言已删除或不存在")
		return
	}
	if r.Method == "DELETE" {
		w.WriteHeader(204)
		return
	}
	switch r.PathValue("format") {
	case "":
		respond(w, 200, it)
	case "audio":
		w.Header().Set("Content-Type", "audio/wav")
		http.ServeContent(w, r, "message.wav", it.Received, bytes.NewReader(it.wav))
	case "mime":
		w.Header().Set("Content-Type", "message/rfc822")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"vvm-%s-%d.eml\"", box, it.UID))
		http.ServeContent(w, r, "message.eml", it.Received, bytes.NewReader(it.raw))
	default:
		fail(w, 404, "不支持的附件")
	}
}
func (a *app) call(w http.ResponseWriter, r *http.Request) {
	box := r.PathValue("box")
	caller := fmt.Sprintf("88%06d", must(rand.Int(rand.Reader, big.NewInt(1000000))))
	a.mu.Lock()
	if len(a.boxes[box].Messages) >= 24 {
		a.mu.Unlock()
		fail(w, 409, "演示信箱已满，请先删除留言")
		return
	}
	if len(a.samples) > 0 {
		a.mu.Unlock()
		fail(w, 409, "正在模拟来电，请稍等")
		return
	}
	a.samples[box+"/"+caller] = fixture{a.transcript, len(a.pcm)}
	a.mu.Unlock()
	defer func() { a.mu.Lock(); delete(a.samples, box+"/"+caller); a.mu.Unlock() }()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 20*time.Second)
	defer cancel()
	if err := sipdemo.Call(ctx, a.sip, box, caller, a.pcm); err != nil {
		a.event(box, "SIP · 模拟通话未完成")
		fail(w, 502, "模拟来电未完成，请检查分机或稍后再试")
		return
	}
	respond(w, 201, map[string]string{"box": box, "state": "deposited"})
}

// console is an in-process, loopback-only client. It holds a distinct
// all-demo-mailboxes identity. No browser gets a client key or a raw secret.
func console(host, api string, cfg *tls.Config) http.Handler {
	u := must(url.Parse("https://" + api))
	proxy := httputil.NewSingleHostReverseProxy(u)
	proxy.Transport = &http.Transport{TLSClientConfig: cfg, MaxConnsPerHost: 12, ResponseHeaderTimeout: 25 * time.Second}
	secret := token(24)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'none'")
		origin, site := r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site")
		if r.Host != host || (origin != "" && origin != "http://"+host) || (site != "" && site != "same-origin" && site != "none") {
			fail(w, 403, "仅允许本机同源请求")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			c, e := r.Cookie("vvm_lab")
			if e != nil || c.Value != secret {
				fail(w, 403, "请重新打开演示首页")
				return
			}
			r.Header.Del("Cookie")
			r.Header.Del("Authorization")
			proxy.ServeHTTP(w, r)
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			http.Error(w, "method", 405)
			return
		}
		path := r.URL.Path
		switch path {
		case "/":
			path = "/index.html"
			http.SetCookie(w, &http.Cookie{Name: "vvm_lab", Path: "/", Value: secret, SameSite: http.SameSiteStrictMode, HttpOnly: true})
		case "/app.js", "/style.css":
		default:
			http.NotFound(w, r)
			return
		}
		data := must(files.ReadFile("web" + path))
		http.ServeContent(w, r, path, time.Time{}, bytes.NewReader(data))
	})
}
