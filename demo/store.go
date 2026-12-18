package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/AtarisMio/VVM-Server/demo/imapdemo"
	"regexp"
	"slices"
	"sync"
	"time"
)

var ids = []string{"6001", "6002", "6003"}
var digits = regexp.MustCompile("^[0-9]{1,24}$")
var missing = errors.New("message unavailable")

type item struct {
	UID        uint32    `json:"uid"`
	Caller     string    `json:"caller"`
	Received   time.Time `json:"received_at"`
	Duration   int       `json:"duration_ms"`
	Seen       bool      `json:"seen"`
	Transcript string    `json:"transcript,omitempty"`
	Demo       bool      `json:"demo"`
	deleted    bool
	raw, wav   []byte
}
type evt struct {
	At   time.Time `json:"at"`
	Box  string    `json:"box"`
	Step string    `json:"step"`
}
type mailbox struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Unread      int    `json:"unread"`
	Messages    []item `json:"messages"`
	next, valid uint32
	password    string
}
type fixture struct {
	script string
	frames int
}

type store struct {
	mu      sync.Mutex
	boxes   map[string]*mailbox
	events  []evt
	permits map[[32]byte]string
	revoked sync.Map // denied device fingerprints for the lifetime of this test server
	notify  func(string, int, int)
	samples map[string]fixture
}

func token(n int) string {
	b := make([]byte, n)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func newStore() *store {
	s := &store{boxes: map[string]*mailbox{}, events: []evt{}, samples: map[string]fixture{}}
	for i, id := range ids {
		var u [4]byte
		rand.Read(u[:])
		s.boxes[id] = &mailbox{ID: id, Name: []string{"信箱 A", "信箱 B", "信箱 C"}[i], valid: binary.BigEndian.Uint32(u[:]) | 1, next: 1, password: token(18)}
	}
	return s
}
func (s *store) Login(box, pw string) bool {
	b := s.boxes[box]
	return b != nil && subtle.ConstantTimeCompare([]byte(b.password), []byte(pw)) == 1
}
func (s *store) Validity(box string) uint32 {
	if b := s.boxes[box]; b != nil {
		return b.valid
	}
	return 0
}
func (s *store) role(state tls.ConnectionState) string {
	if len(state.VerifiedChains) == 0 || len(state.VerifiedChains[0]) == 0 {
		return ""
	}
	fp := sha256.Sum256(state.VerifiedChains[0][0].Raw)
	if _, denied := s.revoked.Load(fp); denied {
		return ""
	}
	return s.permits[fp]
}
func (s *store) unbind(state tls.ConnectionState) bool {
	if scope := s.role(state); scope == "" || scope == "*" {
		return false
	}
	s.revoked.Store(sha256.Sum256(state.VerifiedChains[0][0].Raw), true)
	return true
}
func (s *store) Allow(box string, state tls.ConnectionState) bool {
	scope := s.role(state)
	return s.boxes[box] != nil && (scope == box || scope == "*")
}
func (s *store) List(box string) []imapdemo.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []imapdemo.Message
	if b := s.boxes[box]; b != nil {
		for _, v := range b.Messages {
			out = append(out, imapdemo.Message{UID: v.UID, Date: v.Received, Raw: v.raw, Seen: v.Seen, Deleted: v.deleted})
		}
	}
	return out
}
func (s *store) event(box, step string) { s.mu.Lock(); defer s.mu.Unlock(); s.add(box, step) }
func (s *store) add(box, step string) {
	if len(s.events) >= 64 {
		s.events = slices.Delete(s.events, 0, 1)
	}
	s.events = append(s.events, evt{time.Now().UTC(), box, step})
}
func (s *store) changed(b *mailbox) {
	u, r := 0, 0
	for _, v := range b.Messages {
		if !v.deleted {
			if v.Seen {
				r++
			} else {
				u++
			}
		}
	}
	b.Unread = u
	if s.notify != nil {
		s.notify(b.ID, u, r)
	}
	s.add(b.ID, fmt.Sprintf("MWI · Voice-Message: %d/%d", u, r))
}
func (s *store) ingest(box, caller string, pcm []int16) error {
	s.mu.Lock()
	clip := s.samples[box+"/"+caller]
	text := ""
	if clip.frames == len(pcm) {
		text = clip.script
	}
	s.mu.Unlock()
	return s.deposit(box, caller, pcm, text)
}
func (s *store) deposit(box, caller string, pcm []int16, text string) error {
	b := s.boxes[box]
	if b == nil || !digits.MatchString(caller) || len(pcm) < 800 || len(pcm) > 8000*65 {
		return errors.New("invalid deposit")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(b.Messages) >= 24 {
		return errors.New("mailbox full")
	}
	it := item{UID: b.next, Caller: caller, Received: time.Now().UTC().Truncate(time.Second), Duration: len(pcm) / 8, Transcript: text, Demo: text != ""}
	it.wav = wave(pcm, false)
	it.raw = envelope(box, it, pcm)
	b.next++
	b.Messages = append(b.Messages, it)
	s.add(box, fmt.Sprintf("IMAP · INBOX UID %d · MIME", it.UID))
	s.changed(b)
	s.add(box, fmt.Sprintf("NEW_MESSAGE · 本地模拟 //VVM:SYNC:ev=NM;id=%d;c=%d;t=v;s=***;dt=%s;l=%d", it.UID, b.Unread, it.Received.Format("02/01/2006 15:04 -0700"), (len(pcm)+7999)/8000))
	return nil
}
func (s *store) Flags(box string, uid uint32, seen, deleted bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b := s.boxes[box]; b != nil {
		for i := range b.Messages {
			it := &b.Messages[i]
			if it.UID == uid {
				it.Seen, it.deleted = seen, deleted
				s.add(box, fmt.Sprintf("IMAP · UID STORE %d", uid))
				s.changed(b)
				return nil
			}
		}
	}
	return missing
}
func (s *store) Expunge(box string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b := s.boxes[box]; b != nil {
		b.Messages = slices.DeleteFunc(b.Messages, func(v item) bool { return v.deleted })
		s.changed(b)
		return nil
	}
	return missing
}
func (s *store) access(box string, uid uint32, seen *bool, remove bool) (item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b := s.boxes[box]; b != nil {
		for i, v := range b.Messages {
			if v.UID != uid || v.deleted {
				continue
			}
			if remove {
				b.Messages = slices.Delete(b.Messages, i, i+1)
				s.add(box, fmt.Sprintf("HTTPS · DELETE %d", uid))
				s.changed(b)
			} else if seen != nil {
				v.Seen = *seen
				b.Messages[i] = v
				s.add(box, fmt.Sprintf("HTTPS · Seen=%t · UID %d", v.Seen, uid))
				s.changed(b)
			}
			return v, nil
		}
	}
	return item{}, missing
}
func (s *store) snapshot(state tls.ConnectionState) ([]mailbox, []evt) {
	s.mu.Lock()
	defer s.mu.Unlock()
	boxes := []mailbox{}
	events := []evt{}
	for _, id := range ids {
		if !s.Allow(id, state) {
			continue
		}
		b := s.boxes[id]
		out := mailbox{ID: id, Name: b.Name, Unread: b.Unread, Messages: []item{}}
		for i := len(b.Messages) - 1; i >= 0; i-- {
			if v := b.Messages[i]; !v.deleted {
				out.Messages = append(out.Messages, v)
			}
		}
		boxes = append(boxes, out)
	}
	for _, e := range s.events {
		if s.Allow(e.Box, state) {
			events = append(events, e)
		}
	}
	return boxes, events
}
