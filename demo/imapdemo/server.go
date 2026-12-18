// Package imapdemo implements a deliberately small IMAP4rev1 wire subset
// for the loopback VVM lab. It is not a general-purpose IMAP server.
package imapdemo

import (
	"bufio"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Message struct {
	UID           uint32
	Raw           []byte
	Seen, Deleted bool
	Date          time.Time
}

// Store supplies immutable snapshots including messages marked for deletion.
// A UID must identify the same MIME bytes until that message is expunged.
type Store interface {
	Login(box, password string) bool
	List(box string) []Message
	Flags(box string, uid uint32, seen, deleted bool) error
	Expunge(box string) error
	Validity(box string) uint32
}

// MailboxACL optionally binds TLS identities to the permitted mailbox names.
// Password verification is still required for every authorized identity.
type MailboxACL interface {
	Allow(box string, state tls.ConnectionState) bool
}

type Server struct {
	ln     net.Listener
	store  Store
	mu     sync.Mutex
	conns  map[net.Conn]bool
	closed bool
	wg     sync.WaitGroup
	// Serialize IMAP flag read/modify/write operations across handsets.
	changes sync.Mutex
}

func Start(addr string, cfg *tls.Config, store Store) (*Server, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" || cfg == nil || store == nil || (len(cfg.Certificates) == 0 && cfg.GetCertificate == nil) {
		return nil, errors.New("imapdemo needs 127.0.0.1:port, TLS identity and a store")
	}
	conf := cfg.Clone()
	conf.MinVersion = max(conf.MinVersion, tls.VersionTLS12)
	ln, err := tls.Listen("tcp4", addr, conf)
	if err != nil {
		return nil, err
	}
	s := &Server{ln: ln, store: store, conns: map[net.Conn]bool{}}
	s.wg.Add(1)
	go s.accept()
	return s, nil
}

func (s *Server) Addr() string { return s.ln.Addr().String() }

func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		s.wg.Wait()
		return nil
	}
	s.closed = true
	err := s.ln.Close()
	for c := range s.conns {
		c.(*tls.Conn).NetConn().Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
	return err
}

func (s *Server) accept() {
	defer s.wg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed || len(s.conns) >= 16 {
			s.mu.Unlock()
			c.Close()
			continue
		}
		s.conns[c] = true
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			defer func() {
				c.Close()
				s.mu.Lock()
				delete(s.conns, c)
				s.mu.Unlock()
			}()
			(&session{s: s, out: bufio.NewWriter(c)}).run(c.(*tls.Conn))
		}()
	}
}

type session struct {
	s            *Server
	out          *bufio.Writer
	box          string
	selected, ro bool
	attempts     int
	peer         tls.ConnectionState
}

func (x *session) line(f string, data ...any) {
	fmt.Fprintf(x.out, f+"\r\n", data...)
}

func (x *session) run(c *tls.Conn) {
	if c.SetDeadline(time.Now().Add(5*time.Second)) != nil {
		return
	}
	if err := c.Handshake(); err != nil {
		return
	}
	x.peer = c.ConnectionState()
	x.line("* OK local VVM lab ready")
	if x.out.Flush() != nil {
		return
	}
	in := bufio.NewReaderSize(c, 8192)
	for {
		if c.SetReadDeadline(time.Now().Add(90*time.Second)) != nil {
			return
		}
		b, err := in.ReadSlice('\n')
		if err != nil || len(b) < 2 || b[len(b)-2] != '\r' {
			return
		}
		cmd := string(b[:len(b)-2])
		if strings.ContainsAny(cmd, "\r\x00") {
			return
		}
		if c.SetWriteDeadline(time.Now().Add(20*time.Second)) != nil {
			return
		}
		tag, tail, ok := strings.Cut(cmd, " ")
		if !ok || len(tag) == 0 || len(tag) > 64 || strings.IndexFunc(tag, func(r rune) bool { return r < 33 || r > 126 || strings.ContainsRune("(){%*\"\\]+", r) }) != -1 {
			x.line("* BAD invalid tag")
		} else {
			verb, args, _ := strings.Cut(strings.TrimSpace(tail), " ")
			verb = strings.ToUpper(verb)
			result := x.command(verb, strings.TrimSpace(args))
			x.line("%s %s", tag, result)
			if verb == "LOGOUT" || x.attempts >= 3 {
				_ = x.out.Flush()
				return
			}
		}
		if x.out.Flush() != nil {
			return
		}
	}
}

// token accepts one atom or quoted IMAP string, never a literal continuation.
func token(s string) (string, string, bool) {
	if s == "" {
		return "", "", false
	}
	if s[0] != '"' {
		a, b, _ := strings.Cut(s, " ")
		return a, strings.TrimSpace(b), !strings.HasPrefix(a, "{")
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '"':
			if i+1 < len(s) && s[i+1] != ' ' {
				return "", "", false
			}
			return b.String(), strings.TrimSpace(s[i+1:]), true
		case '\\':
			i++
			if i >= len(s) || (s[i] != '\\' && s[i] != '"') {
				return "", "", false
			}
		}
		b.WriteByte(s[i])
	}
	return "", "", false
}

const bad = "BAD unsupported command or arguments"

func (x *session) command(verb, args string) string {
	st := x.s.store
	// A long-lived session must not bypass device unbinding.
	if acl, ok := st.(MailboxACL); ok && x.box != "" && verb != "LOGOUT" && !acl.Allow(x.box, x.peer) {
		return "NO device no longer authorized"
	}
	switch verb {
	case "CAPABILITY":
		x.line("* CAPABILITY IMAP4rev1")
		return "OK CAPABILITY"
	case "NOOP":
		return "OK NOOP"
	case "LOGOUT":
		x.line("* BYE closing")
		return "OK LOGOUT"
	case "LOGIN":
		if x.box != "" {
			return bad
		}
		user, rest, ok := token(args)
		pass, tail, ok2 := token(rest)
		if !ok || !ok2 || tail != "" || user == "" || pass == "" {
			return bad
		}
		acl, hasACL := st.(MailboxACL)
		if (hasACL && !acl.Allow(user, x.peer)) || !st.Login(user, pass) {
			x.attempts++
			return "NO authentication failed"
		}
		x.box = user
		return "OK LOGIN"
	}
	if x.box == "" {
		return bad
	}
	switch verb {
	case "SELECT", "EXAMINE":
		x.selected = false
		folder, rest, ok := token(args)
		if !ok || rest != "" || !strings.EqualFold(folder, "INBOX") {
			return "NO unknown mailbox"
		}
		x.selected = true
		x.ro = verb == "EXAMINE"
		x.line("* FLAGS (\\Seen \\Deleted)")
		msgs := x.messages()
		x.line("* %d EXISTS", len(msgs))
		x.line("* 0 RECENT")
		x.line("* OK [UIDVALIDITY %d] mailbox identity", st.Validity(x.box))
		if x.ro {
			return "OK [READ-ONLY] EXAMINE"
		}
		return "OK [READ-WRITE] SELECT"
	case "LIST":
		x.line("* LIST (\\Noinferiors) \"/\" \"INBOX\"")
		return "OK LIST"
	}
	if !x.selected {
		return bad
	}
	if verb == "EXPUNGE" || verb == "CLOSE" {
		if args != "" {
			return bad
		}
		if x.ro && verb == "EXPUNGE" {
			return "NO read-only"
		}
		if !x.ro {
			x.s.changes.Lock()
			msgs := x.messages()
			err := st.Expunge(x.box)
			x.s.changes.Unlock()
			if err != nil {
				return "NO expunge failed"
			}
			if verb == "EXPUNGE" {
				for i := len(msgs) - 1; i >= 0; i-- {
					if msgs[i].Deleted {
						x.line("* %d EXPUNGE", i+1)
					}
				}
			}
		}
		if verb == "CLOSE" {
			x.selected = false
		}
		return "OK " + verb
	}
	uid := verb == "UID"
	args = strings.ToUpper(args)
	if uid {
		verb, args, _ = strings.Cut(args, " ")
		args = strings.TrimSpace(args)
	}
	switch verb {
	case "SEARCH":
		if args != "ALL" && args != "UNSEEN" && args != "SEEN" && args != "UNDELETED" && args != "DELETED" {
			return bad
		}
		fmt.Fprint(x.out, "* SEARCH")
		for i, m := range x.messages() {
			if args == "UNSEEN" && m.Seen || args == "SEEN" && !m.Seen || args == "UNDELETED" && m.Deleted || args == "DELETED" && !m.Deleted {
				continue
			}
			id := m.UID
			if !uid {
				id = uint32(i + 1)
			}
			fmt.Fprintf(x.out, " %d", id)
		}
		x.line("")
		return "OK SEARCH"
	case "STORE", "FETCH":
		ids, fields, _ := strings.Cut(args, " ")
		return x.transfer(verb, ids, strings.TrimSpace(fields), uid)
	}
	return bad
}

func (x *session) messages() []Message {
	m := slices.Clone(x.s.store.List(x.box))
	slices.SortFunc(m, func(a, b Message) int {
		if a.UID < b.UID {
			return -1
		}
		if a.UID > b.UID {
			return 1
		}
		return 0
	})
	return m
}

func seqMatch(expr string, last uint32) (func(uint32) bool, error) {
	type span struct{ lo, hi uint32 }
	var spans []span
	for _, entry := range strings.Split(expr, ",") {
		parts := strings.Split(entry, ":")
		if len(parts) > 2 || len(spans) >= 128 {
			return nil, errors.New(bad)
		}
		var vals []uint32
		for _, number := range parts {
			if number == "*" {
				vals = append(vals, last)
				continue
			}
			n, err := strconv.ParseUint(number, 10, 32)
			if err != nil || n == 0 {
				return nil, errors.New(bad)
			}
			vals = append(vals, uint32(n))
		}
		a, b := vals[0], vals[len(vals)-1]
		spans = append(spans, span{min(a, b), max(a, b)})
	}
	return func(id uint32) bool {
		for _, r := range spans {
			if r.lo <= id && id <= r.hi {
				return true
			}
		}
		return false
	}, nil
}

func flagString(m Message) string {
	var f []string
	if m.Seen {
		f = append(f, "\\Seen")
	}
	if m.Deleted {
		f = append(f, "\\Deleted")
	}
	return "(" + strings.Join(f, " ") + ")"
}

func (x *session) transfer(verb, ids, fields string, uid bool) string {
	var op string
	var silent, markSeen bool
	if verb == "STORE" {
		if x.ro {
			return "NO read-only"
		}
		op, fields, _ = strings.Cut(fields, " ")
		silent = strings.HasSuffix(op, ".SILENT")
		op = strings.TrimSuffix(op, ".SILENT")
		if op != "FLAGS" && op != "+FLAGS" && op != "-FLAGS" {
			return bad
		}
	}
	fields = strings.TrimSpace(fields)
	if fields == "" || strings.HasPrefix(fields, "(") != strings.HasSuffix(fields, ")") {
		return bad
	}
	items := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(fields, "("), ")"))
	if len(items) > 8 || (verb == "FETCH" && len(items) == 0) {
		return bad
	}
	fullBody := false
	for _, f := range items {
		if verb == "STORE" {
			if f != "\\SEEN" && f != "\\DELETED" {
				return bad
			}
		} else {
			switch f {
			case "BODY[]", "RFC822", "BODY.PEEK[]":
				if fullBody {
					return bad
				}
				fullBody = true
				markSeen = !x.ro && f != "BODY.PEEK[]"
			case "RFC822.SIZE", "FLAGS", "UID", "INTERNALDATE":
			default:
				return bad
			}
		}
	}
	msgs, match, status := x.prepare(verb, ids, uid, op, items, markSeen)
	if status != "" {
		return status
	}
	if silent {
		return "OK " + verb
	}
	for i, m := range msgs {
		id := uint32(i + 1)
		if uid {
			id = m.UID
		}
		if !match(id) {
			continue
		}
		fmt.Fprintf(x.out, "* %d FETCH (UID %d", i+1, m.UID)
		if verb == "STORE" || markSeen || slices.Contains(items, "FLAGS") {
			fmt.Fprintf(x.out, " FLAGS %s", flagString(m))
		}
		for _, f := range items {
			switch f {
			case "INTERNALDATE":
				fmt.Fprintf(x.out, " INTERNALDATE \"%s\"", m.Date.UTC().Format("_2-Jan-2006 15:04:05 -0700"))
			case "RFC822.SIZE":
				fmt.Fprintf(x.out, " RFC822.SIZE %d", len(m.Raw))
			case "RFC822", "BODY[]", "BODY.PEEK[]":
				if f == "BODY.PEEK[]" {
					f = "BODY[]"
				}
				x.line(" %s {%d}", f, len(m.Raw))
				if _, err := x.out.Write(m.Raw); err != nil {
					return "NO transfer failed"
				}
			}
		}
		x.line(")")
	}
	return "OK " + verb
}

// Update flags before sending any literals. Never hold the shared lock on socket I/O.
func (x *session) prepare(verb, ids string, uid bool, op string, items []string, markSeen bool) ([]Message, func(uint32) bool, string) {
	if verb == "STORE" || markSeen {
		x.s.changes.Lock()
		defer x.s.changes.Unlock()
	}
	msgs := x.messages()
	last := uint32(len(msgs))
	if uid && last > 0 {
		last = msgs[last-1].UID
	}
	match, err := seqMatch(ids, last)
	if err != nil {
		return nil, nil, bad
	}
	for i, m := range msgs {
		id := uint32(i + 1)
		if uid {
			id = m.UID
		}
		if !match(id) {
			continue
		}
		if verb == "STORE" || markSeen && !m.Seen {
			if verb == "STORE" {
				if op == "FLAGS" {
					m.Seen, m.Deleted = false, false
				}
				for _, flag := range items {
					if flag == "\\SEEN" {
						m.Seen = op != "-FLAGS"
					} else {
						m.Deleted = op != "-FLAGS"
					}
				}
			} else {
				m.Seen = true
			}
			if err := x.s.store.Flags(x.box, m.UID, m.Seen, m.Deleted); err != nil {
				return nil, nil, "NO update failed"
			}
		}
		msgs[i] = m
	}
	return msgs, match, ""
}
