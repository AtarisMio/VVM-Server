package sipdemo

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// A loopback subscription binds only to its originating UDP five-tuple.
// We neither resolve nor send packets to addresses supplied by a Contact.
type subscription struct {
	req              packet
	tag, target, box string
	seq              int
	end              time.Time
}

func (s *Server) subscribe(p packet) {
	box := p.box()
	if box == "" || p.from() != box {
		s.reply(p, "403 Forbidden", token(), "", "")
		return
	}
	if strings.TrimSpace(strings.Split(p.h.Get("Event"), ";")[0]) != "message-summary" {
		s.reply(p, "489 Bad Event", token(), allow, "")
		return
	}
	expires := 300
	if exp := p.h.Get("Expires"); exp != "" {
		n, err := strconv.Atoi(exp)
		if err != nil || n < 0 {
			s.reply(p, "400 Bad Expires", token(), "", "")
			return
		}
		expires = min(n, 300)
	}
	target := "sip:" + box + "@" + p.peer.String()
	value := p.h.Get("Contact")
	if len(p.h.Values("Contact")) != 1 || (value != target && value != "<"+target+">") || !tagParam.MatchString(p.h.Get("From")) {
		s.reply(p, "400 Use local Contact", token(), "", "")
		return
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sub := range s.subs {
		if !now.Before(sub.end) {
			delete(s.subs, id)
		}
	}
	id := p.peer.String() + ":" + p.id
	sub := s.subs[id]
	tag := tagParam.FindStringSubmatch(p.h.Get("To"))
	if sub == nil {
		if len(tag) > 0 {
			s.reply(p, "481 Subscription Does Not Exist", token(), "", "")
			return
		}
		if len(s.subs) >= 32 {
			s.reply(p, "503 Subscription Limit", token(), "", "")
			return
		}
		sub = &subscription{req: p, tag: token(), target: target, box: box}
		s.subs[id] = sub
	} else if sub.box != box || p.h.Get("From") != sub.req.h.Get("From") || (len(tag) > 1 && tag[1] != sub.tag) {
		s.reply(p, "481 Subscription Does Not Exist", token(), "", "")
		return
	}
	sub.end = now.Add(time.Duration(expires) * time.Second)
	s.reply(p, "200 OK", sub.tag, fmt.Sprintf("Contact: <sip:%s@%s>\r\nExpires: %d\r\n", box, s.Addr(), expires), "")
	s.notifyLocked(sub, expires)
	if expires == 0 {
		delete(s.subs, id)
	}
}

// Notify publishes an RFC 3842 message-summary for the given mailbox.
// It never sends recordings, caller identities or transcripts.
func (s *Server) Notify(box string, unread, read int) {
	if !validBox(box) || unread < 0 || read < 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	counts := [2]int{unread, read}
	if s.counts[box] == counts {
		return
	}
	s.counts[box] = counts
	for id, sub := range s.subs {
		left := int((time.Until(sub.end) + time.Second - 1) / time.Second)
		if left <= 0 {
			delete(s.subs, id)
			continue
		}
		if sub.box == box {
			s.notifyLocked(sub, left)
		}
	}
}

func (s *Server) notifyLocked(sub *subscription, expires int) {
	p := sub.req
	status := fmt.Sprintf("active;expires=%d", expires)
	if expires == 0 {
		status = "terminated;reason=timeout"
	}
	waiting := "no"
	counts := s.counts[sub.box]
	if counts[0] > 0 {
		waiting = "yes"
	}
	sub.seq++
	acct := "sip:" + sub.box + "@" + s.Addr()
	body := fmt.Sprintf("Messages-Waiting: %s\r\nMessage-Account: %s\r\nVoice-Message: %d/%d (0/0)\r\n", waiting, acct, counts[0], counts[1])
	msg := fmt.Sprintf("NOTIFY %s SIP/2.0\r\nVia: SIP/2.0/UDP %s;branch=z9hG4bK%s\r\nMax-Forwards: 70\r\n"+
		"From: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %d NOTIFY\r\nContact: <%s>\r\n"+
		"Event: message-summary\r\nSubscription-State: %s\r\nContent-Type: application/simple-message-summary\r\nContent-Length: %d\r\n\r\n%s",
		sub.target, s.Addr(), token(), withTag(p.h.Get("To"), sub.tag), p.h.Get("From"), p.id, sub.seq, acct, status, len(body), body)
	s.sock.WriteToUDPAddrPort([]byte(msg), p.peer)
}
