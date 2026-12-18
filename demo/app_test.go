package main

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPBoundary(t *testing.T) {
	id := newIdentity()
	s := newStore()
	s.permits = id.permits
	if err := s.deposit("6002", "1111", make([]int16, 8000), "sample"); err != nil {
		t.Fatal(err)
	}
	a := &app{store: s}
	server := httptest.NewUnstartedServer(a.api())
	server.TLS = id.server.Clone()
	server.StartTLS()
	defer server.Close()
	for _, bad := range []*tls.Config{{RootCAs: id.roots}, newIdentity().client("other")} {
		bad.RootCAs = id.roots
		c := &http.Client{Transport: &http.Transport{TLSClientConfig: bad}}
		if r, e := c.Get(server.URL + "/api/state"); e == nil {
			r.Body.Close()
			t.Fatal("TLS without valid client")
		}
	}
	for _, tc := range []struct {
		device, path string
		status       int
		want         string
	}{
		{"phone", "/api/boxes/6002/messages/1/audio", 200, "RIFF"},
		{"phone", "/api/boxes/6002/messages/1/mime", 200, "X-Transcription"},
		{"other", "/api/boxes/6002/messages/1/mime", 403, ""},
		{"phone", "/api/state", 200, "sample"},
		{"other", "/api/state", 200, "6003"},
	} {
		c := &http.Client{Transport: &http.Transport{TLSClientConfig: id.client(tc.device)}}
		r, e := c.Get(server.URL + tc.path)
		if e != nil {
			t.Fatal(e)
		}
		b, err := io.ReadAll(r.Body)
		r.Body.Close()
		c.CloseIdleConnections()
		if err != nil || r.StatusCode != tc.status || !strings.Contains(string(b), tc.want) || tc.device == "other" && strings.Contains(string(b), "sample") {
			t.Fatal(tc.path, r.StatusCode)
		}
	}
}
