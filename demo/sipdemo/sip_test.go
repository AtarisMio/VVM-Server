package sipdemo

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestCallAndMWI(t *testing.T) {
	var s *Server
	seen := make(chan string, 1)
	srv, err := Start("127.0.0.1:0", func(box, caller string, pcm []int16) error {
		if box != "6002" || caller != "123456" || len(pcm) != 800 || pcm[0] < 4900 || pcm[1] > -4900 {
			t.Error("wrong line, caller or audio")
		}
		seen <- box
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s = srv
	defer s.Close()
	sub := connect(t, s)
	req := "SUBSCRIBE sip:6002@" + s.Addr() + " SIP/2.0\r\nVia: SIP/2.0/UDP " + sub.LocalAddr().String() + ";branch=z9hG4bKtest\r\nFrom: <sip:6002@localhost>;tag=sub\r\nTo: <sip:6002@localhost>\r\nContact: <sip:6002@" + sub.LocalAddr().String() + ">\r\nCall-ID: local-sub\r\nCSeq: 1 SUBSCRIBE\r\nEvent: message-summary\r\nExpires: 120\r\nContent-Length: 0\r\n\r\n"
	sub.Write([]byte(req))
	expect(t, sub, "SIP/2.0 200")
	expect(t, sub, "Messages-Waiting: no")
	s.Notify("6001", 1, 0)
	pcm := make([]int16, 800)
	for i := range pcm {
		if i%2 == 0 {
			pcm[i] = 5000
		} else {
			pcm[i] = -5000
		}
	}
	if err := Call(context.Background(), s.Addr(), "6002", "123456", pcm); err != nil {
		t.Fatal(err)
	}
	select {
	case <-seen:
	default:
		t.Fatal("Call returned before deposit")
	}
	s.Notify("6002", 1, 0)
	expect(t, sub, "Voice-Message: 1/0")
	s.Notify("6002", 0, 1)
	expect(t, sub, "Messages-Waiting: no")
}

func connect(t *testing.T, s *Server) *net.UDPConn {
	t.Helper()
	adr, _ := net.ResolveUDPAddr("udp4", s.Addr())
	c, err := net.DialUDP("udp4", nil, adr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func expect(t *testing.T, c *net.UDPConn, part string) {
	t.Helper()
	buf := make([]byte, 4096)
	c.SetReadDeadline(time.Now().Add(time.Second))
	n, err := c.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n]), part) {
		t.Fatalf("want %s, got %s %v", part, buf[:n], err)
	}
}

func TestDeadlineAndLocalOnly(t *testing.T) {
	deposit := func(string, string, []int16) error { t.Error("cancelled or invalid deposit"); return nil }
	if s, err := Start("0.0.0.0:0", deposit, nil); err == nil {
		s.Close()
		t.Fatal("wildcard listen")
	}
	s, err := Start("127.0.0.1:0", deposit, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	pcm := []int16{1, 2}
	for _, a := range [][3]string{{"192.0.2.1:5060", "6002", "1"}, {s.Addr(), "6004", "1"}, {s.Addr(), "6001", "1\r\n"}} {
		if Call(context.Background(), a[0], a[1], a[2], pcm) == nil {
			t.Error("invalid destination or address accepted")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if Call(ctx, s.Addr(), "6003", "1", pcm) == nil || ctx.Err() == nil {
		t.Error("expected deadline")
	}
}

func TestTwoSimultaneousLinesAndDepositFailure(t *testing.T) {
	t.Parallel()
	ringing := make(chan string, 2)
	published := make(chan string, 2)
	s, err := Start("127.0.0.1:0", func(box, caller string, pcm []int16) error {
		if len(pcm) != 1 || (box == "6001" && caller != "11") || (box == "6003" && caller != "33") {
			t.Error("misrouted deposit")
		}
		if box == "6003" {
			return errors.New("synthetic failure")
		}
		published <- box
		return nil
	}, func(box, step string) {
		if step == "SIP 180 Ringing" {
			ringing <- box
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	call := func(box, caller string) error {
		return Call(context.Background(), s.Addr(), box, caller, []int16{1000})
	}
	a, b := make(chan error, 1), make(chan error, 1)
	go func() { a <- call("6001", "11") }()
	go func() { b <- call("6003", "33") }()
	for i := 0; i < 2; i++ {
		select {
		case <-ringing:
		case <-time.After(2 * time.Second):
			t.Fatal("no ring")
		}
	}
	if err := call("6001", "22"); err == nil || !strings.Contains(err.Error(), "486") {
		t.Fatal("missing busy indication")
	}
	if err := <-a; err != nil {
		t.Fatal(err)
	}
	if err := <-b; err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatal("lost deposit error")
	}
	if len(published) != 1 || <-published != "6001" {
		t.Fatal("expected unique deposit")
	}
}

func TestWireBounds(t *testing.T) {
	if p, ok := mediaAddr("c=IN IP4 192.0.2.4\r\nm=audio 10000 RTP/AVP 0\r\n"); ok {
		t.Fatal("accepted external SDP", p)
	}
	for _, body := range []string{
		"m=audio 0 RTP/AVP 0",
		"m=audio 1234 RTP/AVP 8",
		"m=audio 1234 RTP/AVP 0\r\na=rtpmap:0 PCMA/8000",
		"m=audio 1234 RTP/AVP 0\r\nm=audio 5678 RTP/AVP 0",
	} {
		if _, ok := mediaAddr("c=IN IP4 127.0.0.1\r\n" + body + "\r\n"); ok {
			t.Errorf("invalid SDP accepted: %q", body)
		}
	}
	if _, ok := mediaAddr("c=IN IP4 127.0.0.1\r\nm=audio 1234 RTP/AVP 0 8\r\na=rtpmap:0 PCMU/8000\r\n"); !ok {
		t.Error("valid SDP rejected")
	}
	for sample, want := range map[int16]byte{0: 255, 32124: 128, -32124: 0, 32767: 128, -32768: 0, 1000: 206, -1000: 78} {
		if got := Encode(sample); got != want {
			t.Errorf("sample %d encoded %d, want %d", sample, got, want)
		}
	}
	var rx rtpReader
	wire := make([]byte, 13)
	wire[0] = 128
	wire[2] = 255
	wire[3] = 255
	if !rx.accept(wire) || rx.accept(wire) {
		t.Fatal("RTP duplicate handling")
	}
	wire[2], wire[3] = 0, 0
	if !rx.accept(wire) {
		t.Fatal("RTP sequence wrap")
	}
	wire[3], wire[8] = 1, 1
	if rx.accept(wire) {
		t.Fatal("new SSRC admitted")
	}
}
