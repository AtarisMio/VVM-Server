package imapdemo

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type testStore struct {
	mu    sync.Mutex
	boxes map[string][]Message
	pass  string
}

func (s *testStore) Login(box, pass string) bool {
	return (box == "6001" || box == "6002") && pass == s.pass
}
func (s *testStore) List(box string) []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.boxes[box])
}
func (s *testStore) Flags(box string, uid uint32, seen, deleted bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, m := range s.boxes[box] {
		if m.UID == uid {
			s.boxes[box][i].Seen, s.boxes[box][i].Deleted = seen, deleted
			return nil
		}
	}
	return errors.New("missing")
}
func (s *testStore) Expunge(box string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.boxes[box] = slices.DeleteFunc(s.boxes[box], func(m Message) bool { return m.Deleted })
	return nil
}
func (s *testStore) Validity(box string) uint32 { return 42 }

func testTLS(t *testing.T) (*tls.Config, *tls.Config, string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	raw, err := x509.CreateCertificate(rand.Reader, cert, cert, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	trust := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(trust) {
		t.Fatal("invalid test certificate")
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: k}}}, &tls.Config{RootCAs: pool}, string(trust)
}

func setup(t *testing.T) (*Server, *testStore, *tls.Config, string) {
	t.Helper()
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	s := &testStore{pass: hex.EncodeToString(buf), boxes: map[string][]Message{
		"6001": {{UID: 8, Raw: []byte("Subject: first\r\n\r\none\r\n"), Date: time.Now()}},
		"6002": {{UID: 8, Raw: []byte("Subject: second\r\n\r\ntwo\r\n"), Date: time.Now()}},
	}}
	cfg, client, trust := testTLS(t)
	srv, err := Start("127.0.0.1:0", cfg, s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := srv.Close(); err != nil {
			t.Error(err)
		}
	})
	return srv, s, client, trust
}

func TestConfinement(t *testing.T) {
	cfg, _, _ := testTLS(t)
	for _, addr := range []string{"0.0.0.0:0", ":0", "[::]:0", "127.0.0.2:0"} {
		if s, err := Start(addr, cfg, &testStore{}); err == nil {
			s.Close()
			t.Fatalf("accepted %s", addr)
		}
	}
}
func TestWireAuthIsolation(t *testing.T) {
	s, store, cfg, _ := setup(t)
	c, err := tls.Dial("tcp", s.Addr(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(4 * time.Second))
	r := bufio.NewReader(c)
	check := func(prefix string) {
		t.Helper()
		line, err := r.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, prefix) {
			t.Fatalf("expected prefix %q, err %v", prefix, err)
		}
	}
	check("* OK")
	_, _ = c.Write([]byte("a LOGIN 6001 bad\r\nb SELECT INBOX\r\nc UID SEARCH ALL\r\n"))
	check("a NO")
	check("b BAD")
	check("c BAD")
	_, _ = c.Write([]byte("d LOGIN 6001 " + store.pass + "\r\ne SELECT 6002\r\nf LOGIN 6002 " + store.pass + "\r\n"))
	check("d OK")
	check("e NO")
	check("f BAD")
	_, _ = c.Write([]byte(strings.Repeat("z", 10000) + "\r\n"))
	if _, err = r.ReadString('\n'); err == nil {
		checkClosed, err := r.ReadString('\n')
		if err == nil || checkClosed != "" {
			t.Fatal("oversized input left session open")
		}
	}
}

func TestPythonIMAPLib(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}
	s, store, _, trust := setup(t)
	_, p, err := net.SplitHostPort(s.Addr())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(p)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", "-c", `
import imaplib, ssl, sys, json
port, trust, password = json.load(sys.stdin)
def connect(box,ro=False):
    c=imaplib.IMAP4_SSL("127.0.0.1",port,ssl_context=ssl.create_default_context(cadata=trust),timeout=5)
    assert c.login(box,password)[0]=='OK'
    assert c.select('INBOX',readonly=ro)==('OK',[b'1'])
    assert c.response('UIDVALIDITY')[1]==[b'42']
    assert c.uid('SEARCH',None,'ALL')==('OK',[b'8'])
    return c
a=connect("6001")
b=connect("6001",True)
other=connect("6002")
fetch=lambda c,fields: c.uid("FETCH","8",fields)[1]
raw=fetch(a,"(UID FLAGS BODY.PEEK[])")[0]
assert b"UID 8" in raw[0] and raw[1]==b"Subject: first\r\n\r\none\r\n"
assert b"\\Seen" not in fetch(a,"(FLAGS)")[0]
assert a.uid("STORE","8","+FLAGS.SILENT","(\\Seen)")[0]=="OK"
assert b"\\Seen" in fetch(b,"(FLAGS)")[0]
assert b.uid("STORE","8","-FLAGS","(\\Seen)")[0]=="NO"
assert b"\\Seen" not in fetch(other,"(UID FLAGS)")[0]
assert fetch(other,"(RFC822)")[0][1]==b"Subject: second\r\n\r\ntwo\r\n"
assert b"\\Seen" in fetch(other,"(UID FLAGS)")[0]
assert other.noop()[0]=="OK"
assert a.uid("STORE","8","+FLAGS","(\\Deleted)")[0]=="OK"
assert a.expunge()==('OK',[b'1'])
assert a.uid("SEARCH",None,"ALL")==("OK",[b""])
assert other.uid("SEARCH",None,"ALL")==("OK",[b"8"])
for c in a,b,other:
    assert c.logout()[0]=='BYE'
`)
	in, _ := json.Marshal([]any{port, trust, store.pass})
	cmd.Stdin = strings.NewReader(string(in))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("imaplib: %v: %s", err, out)
	}
}

type aclStore struct{ *testStore }

func (s *aclStore) Allow(box string, state tls.ConnectionState) bool {
	return len(state.VerifiedChains) > 0 && len(state.PeerCertificates) == 1 && box == "6001"
}
func TestClientCertificateBindsMailbox(t *testing.T) {
	cfg, client, _ := testTLS(t)
	cfg.ClientAuth = tls.RequireAndVerifyClientCert
	cfg.ClientCAs = client.RootCAs
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	store := &aclStore{&testStore{pass: hex.EncodeToString(buf)}}
	s, err := Start("127.0.0.1:0", cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	dial := func(cc *tls.Config) (*tls.Conn, *bufio.Reader, error) {
		d := &net.Dialer{Timeout: 3 * time.Second}
		c, err := tls.DialWithDialer(d, "tcp", s.Addr(), cc)
		if err != nil {
			return nil, nil, err
		}
		t.Cleanup(func() { c.Close() })
		c.SetDeadline(time.Now().Add(3 * time.Second))
		read := bufio.NewReader(c)
		_, err = read.ReadString('\n')
		return c, read, err
	}
	if _, _, err := dial(client); err == nil {
		t.Fatal("greeting sent without mTLS identity")
	}
	cc := client.Clone()
	cc.Certificates = cfg.Certificates
	c, r, err := dial(cc)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Write([]byte("a LOGIN 6002 " + store.pass + "\r\nb LOGIN 6001 bad\r\nc LOGIN 6001 " + store.pass + "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"a NO authentication failed", "b NO authentication failed", "c OK LOGIN"} {
		line, err := r.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, want) {
			t.Fatalf("expected %q, err %v", want, err)
		}
	}
}

func TestInvalidInputHasNoSideEffects(t *testing.T) {
	srv, store, _, _ := setup(t)
	x := session{s: srv, box: "6001", selected: true}
	for _, cmd := range []string{"STORE 8 +FLAGS (\\Deleted", "FETCH 8 (RFC822 BODY[])", "FETCH 8 (BODY[]", "STORE 8 -FLAGS.SILENT (\\Unknown)", "STORE 1:*:3 +FLAGS (\\Seen)", "STORE 8 +FLAGS.SILENT (\\Seen) extra", "FETCH 8 ((BODY[]))"} {
		var returned strings.Builder
		x.out = bufio.NewWriter(&returned)
		if !strings.HasPrefix(x.command("UID", cmd), "BAD") {
			t.Fatalf("accepted %s", cmd)
		}
		x.out.Flush()
		if returned.Len() != 0 {
			t.Fatal("unexpected response body")
		}
		m := store.List("6001")[0]
		if m.Deleted || m.Seen {
			t.Fatal("invalid command modified store")
		}
	}
}
