package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/AtarisMio/VVM-Server/demo/imapdemo"
	"github.com/AtarisMio/VVM-Server/demo/sipdemo"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "VVM Lab:", err)
		os.Exit(1)
	}
}

func local(port int) string { return fmt.Sprintf("127.0.0.1:%d", port) }
func server(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384, ErrorLog: log.New(io.Discard, "", 0)}
}

func run() error {
	sipPort := flag.Int("sip-port", 0, "本机 SIP/UDP 端口（0 自动选择）")
	imapPort := flag.Int("imap-port", 0, "本机 IMAPS 端口")
	apiPort := flag.Int("https-port", 0, "本机 HTTPS 端口")
	webPort := flag.Int("web-port", 0, "本机演示页面 HTTP 端口")
	noWeb := flag.Bool("no-web", false, "禁用有权管理三个演示信箱的本机页面")
	open := flag.Bool("open", false, "在 macOS 打开演示页面")
	harness := flag.Bool("test-pipe", false, "仅供 verify.py 通过管道获取临时测试身份")
	flag.Parse()
	if *harness {
		for _, f := range []*os.File{os.Stdin, os.Stdout} {
			info, err := f.Stat()
			if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
				return errors.New("test-pipe requires piped stdin and stdout")
			}
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	voices, phrase := sample()
	p := newIdentity()
	s := newStore()
	s.permits = p.permits
	sp, err := sipdemo.Start(local(*sipPort), s.ingest, s.event)
	if err != nil {
		return err
	}
	defer sp.Close()
	s.mu.Lock()
	s.notify = sp.Notify
	s.mu.Unlock()
	im, err := imapdemo.Start(local(*imapPort), p.server.Clone(), s)
	if err != nil {
		return err
	}
	defer im.Close()
	a := &app{store: s, sip: sp.Addr(), imap: im.Addr(), pcm: voices, transcript: phrase}
	ln, err := net.Listen("tcp4", local(*apiPort))
	if err != nil {
		return err
	}
	api := ln.Addr().String()
	hs := server(a.api())
	defer hs.Close()
	errs := make(chan error, 2)
	go func() { errs <- hs.Serve(tls.NewListener(ln, p.server.Clone())) }()
	web := ""
	if !*noWeb {
		wln, err := net.Listen("tcp4", local(*webPort))
		if err != nil {
			return err
		}
		web = wln.Addr().String()
		ws := server(console(web, api, p.client("console")))
		defer ws.Close()
		go func() { errs <- ws.Serve(wln) }()
	}
	if *harness {
		if err := writeHarness(p, a, api, web); err != nil {
			return err
		}
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); stop() }()
	} else {
		fmt.Printf("VVM Lab · 仅限本机测试，退出后清空。按 Ctrl+C 结束。\nSIP/UDP %s   IMAPS %s   HTTPS %s\n", a.sip, a.imap, api)
		if web != "" {
			url := "http://" + web + "/"
			fmt.Println("打开演示页面", url)
			if *open && runtime.GOOS == "darwin" {
				_ = exec.Command("/usr/bin/open", url).Run()
			}
		}
	}
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(23 * time.Hour):
		return nil
	case err := <-errs:
		return err
	}
}

// The integration test starts its own short-lived server. Only the fixture
// devices are exported, never the CA signer, server or console identity.
func writeHarness(p *identity, a *app, api, web string) error {
	d := map[string]map[string]string{}
	for name, c := range p.devices {
		if name == "console" {
			continue
		}
		box := p.permits[sha256.Sum256(c.Leaf.Raw)]
		cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Certificate[0]})
		key := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: must(x509.MarshalPKCS8PrivateKey(c.PrivateKey))})
		d[name] = map[string]string{"box": box, "cert": string(cert), "key": string(key), "password": a.boxes[box].password}
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"api": api, "web": web, "sip": a.sip, "imap": a.imap, "ca": string(p.ca), "devices": d})
}
