// Package sipdemo implements the deliberately small UDP/PCMU profile used
// by the local voicemail lab. No authentication, NAT, proxies or routing.
// Both SIP and RTP are restricted to numeric IPv4 loopback endpoints.
package sipdemo

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/netip"
	"net/textproto"
	"regexp"
	"strconv"
	"strings"
)

func token() string {
	var b [10]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func validBox(box string) bool { return box == "6001" || box == "6002" || box == "6003" }

var local = netip.MustParseAddr("127.0.0.1")
var digits = regexp.MustCompile(`^[0-9]{1,24}$`)
var user = regexp.MustCompile(`(?i)sip:([0-9]{1,24})@`)
var tagParam = regexp.MustCompile(`(?i);tag=([^; \t]+)`)

func localAddr(addr string, allowZero bool) (netip.AddrPort, error) {
	a, err := netip.ParseAddrPort(addr)
	if err != nil || a.Addr() != local || (!allowZero && a.Port() == 0) {
		return netip.AddrPort{}, fmt.Errorf("expected 127.0.0.1:port")
	}
	return a, nil
}

type packet struct {
	method, uri, id, cseq, body string
	h                           textproto.MIMEHeader
	peer                        netip.AddrPort
}

func parse(data string, peer netip.AddrPort) (p packet, ok bool) {
	head, body, ok := strings.Cut(data, "\r\n\r\n")
	if !ok || strings.ContainsAny(head, "\x00") {
		return p, false
	}
	line, rest, _ := strings.Cut(head, "\r\n")
	parts := strings.Fields(line)
	if len(parts) != 3 || parts[2] != "SIP/2.0" {
		return p, false
	}
	h, err := textproto.NewReader(bufio.NewReader(strings.NewReader(rest + "\r\n\r\n"))).ReadMIMEHeader()
	if err != nil {
		return p, false
	}
	for _, field := range []string{"Via", "To", "From", "Call-ID", "CSeq"} {
		if len(h.Values(field)) != 1 || h.Get(field) == "" || strings.ContainsAny(h.Get(field), "\r\n") {
			return p, false
		}
	}
	if len(h.Values("Content-Length")) > 1 || (h.Get("Content-Length") != "" && h.Get("Content-Length") != strconv.Itoa(len(body))) {
		return p, false
	}
	seq := strings.Fields(h.Get("CSeq"))
	if len(seq) != 2 || seq[1] != parts[0] {
		return p, false
	}
	if _, err := strconv.ParseUint(seq[0], 10, 31); err != nil {
		return p, false
	}
	return packet{parts[0], parts[1], h.Get("Call-ID"), seq[0], body, h, peer}, true
}

func (p packet) from() string {
	if m := user.FindStringSubmatch(p.h.Get("From")); len(m) > 1 {
		return m[1]
	}
	return ""
}

func (p packet) box() string {
	if m := user.FindStringSubmatch(p.uri); len(m) > 1 && strings.HasPrefix(p.uri, m[0]) && validBox(m[1]) {
		return m[1]
	}
	return ""
}

func withTag(to, tag string) string {
	if tag != "" && !tagParam.MatchString(to) {
		return to + ";tag=" + tag
	}
	return to
}

func (s *Server) reply(p packet, code, tag, headers, body string) {
	msg := fmt.Sprintf("SIP/2.0 %s\r\nVia: %s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %s\r\n%sContent-Length: %d\r\n\r\n%s",
		code, p.h.Get("Via"), p.h.Get("From"), withTag(p.h.Get("To"), tag), p.id, p.h.Get("CSeq"), headers, len(body), body)
	s.sock.WriteToUDPAddrPort([]byte(msg), p.peer)
}

func sdp(addr netip.AddrPort) string {
	return fmt.Sprintf("v=0\r\no=- 1 1 IN IP4 127.0.0.1\r\ns=VVM\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\nm=audio %d RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\na=sendrecv\r\n", addr.Port())
}

func mediaAddr(body string) (netip.AddrPort, bool) {
	var addr netip.AddrPort
	loopback := false
	for _, line := range strings.Split(body, "\r\n") {
		if strings.HasPrefix(line, "c=") {
			if line != "c=IN IP4 127.0.0.1" {
				return addr, false
			}
			loopback = true
		}
		if f := strings.Fields(line); len(f) > 0 && strings.EqualFold(f[0], "a=rtpmap:0") {
			if len(f) != 2 || (!strings.EqualFold(f[1], "PCMU/8000") && !strings.EqualFold(f[1], "PCMU/8000/1")) {
				return addr, false
			}
		}
		if !strings.HasPrefix(line, "m=") {
			continue
		}
		f := strings.Fields(line)
		if addr.IsValid() || len(f) < 4 || f[0] != "m=audio" || f[2] != "RTP/AVP" {
			return addr, false
		}
		ok := false
		for _, pt := range f[3:] {
			if pt == "0" {
				ok = true
			}
		}
		if !ok {
			return addr, false
		}
		var err error
		addr, err = localAddr("127.0.0.1:"+f[1], false)
		if err != nil {
			return addr, false
		}
	}
	return addr, loopback && addr.IsValid()
}
