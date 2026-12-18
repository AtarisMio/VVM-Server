package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

func TestDelivery(t *testing.T) {
	s := newStore()
	if err := s.deposit("6002", "1234", make([]int16, 8000), "来电测试"); err != nil {
		t.Fatal(err)
	}
	if len(s.List("6001")) != 0 || len(s.List("6002")) != 1 {
		t.Fatal("mailbox isolation")
	}
	m := s.List("6002")[0]
	r, err := mail.ReadMessage(bytes.NewReader(m.Raw))
	if err != nil {
		t.Fatal(err)
	}
	med, p, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || med != "multipart/mixed" || r.Header.Get("Content-Duration") != "1" {
		t.Fatal("MIME envelope")
	}
	parts := multipart.NewReader(r.Body, p["boundary"])
	for i, typ := range []string{"audio/wav", "text/plain"} {
		pt, e := parts.NextPart()
		if e != nil || !strings.HasPrefix(pt.Header.Get("Content-Type"), typ) {
			t.Fatal("attachment", e)
		}
		b, e := io.ReadAll(base64.NewDecoder(base64.StdEncoding, pt))
		if e != nil {
			t.Fatal(e)
		}
		if i == 0 && (!bytes.HasPrefix(b, []byte("RIFF")) || len(b) != 8058 || b[20] != 7) {
			t.Fatal("bad mu-law WAV")
		}
		if i == 1 && (string(b) != "来电测试" || pt.Header.Get("X-Transcription") == "") {
			t.Fatal("transcript")
		}
	}
	if err := s.Flags("6002", m.UID, true, false); err != nil || !s.List("6002")[0].Seen {
		t.Fatal("flags")
	}
	if s.Flags("6001", m.UID, true, true) == nil {
		t.Fatal("cross-box access")
	}
	if s.Flags("6002", m.UID, true, true) != nil || s.Expunge("6002") != nil || len(s.List("6002")) != 0 {
		t.Fatal("expunge")
	}
	if s.deposit("6002", "1234", make([]int16, 4000), "") != nil || s.List("6002")[0].UID <= m.UID {
		t.Fatal("UID reused")
	}
	if s.deposit("6002", "a\r\nb", nil, "") == nil || s.deposit("6009", "123", make([]int16, 8000), "") == nil {
		t.Fatal("bad identity")
	}
}
func TestScope(t *testing.T) {
	p := newIdentity()
	s := newStore()
	s.permits = p.permits
	if s.Allow("6002", tls.ConnectionState{}) {
		t.Fatal("no mTLS")
	}
	a := p.devices["phone"]
	c := tls.ConnectionState{PeerCertificates: []*x509.Certificate{a.Leaf}}
	if s.Allow("6002", c) {
		t.Fatal("unverified cert")
	}
	c.VerifiedChains = [][]*x509.Certificate{{a.Leaf}}
	if !s.Allow("6002", c) || s.Allow("6001", c) {
		t.Fatal("scope")
	}
}

func TestPartialFixtureAndEventPrivacy(t *testing.T) {
	s := newStore()
	s.samples["6002/88001001"] = fixture{"fixture", 8000}
	if err := s.ingest("6002", "88001001", make([]int16, 3200)); err != nil {
		t.Fatal(err)
	}
	it, err := s.access("6002", 1, nil, true)
	if err != nil || it.Transcript != "" || it.Demo {
		t.Fatal("partial clip labelled as full script")
	}
	for _, e := range s.events {
		if strings.Contains(e.Step, "88001001") {
			t.Fatal("caller retained in events")
		}
	}
	if err := s.ingest("6002", "88001001", make([]int16, 8000)); err != nil {
		t.Fatal(err)
	}
	it, err = s.access("6002", 2, nil, false)
	if err != nil || it.Transcript != "fixture" || !it.Demo {
		t.Fatal("missing full fixture")
	}
}
