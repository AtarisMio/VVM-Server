package sipdemo

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"
)

// Server accepts a single simultaneous call per test mailbox. It never
// forwards to any phone number and never resolves a SIP Contact as a host.
type Server struct {
	sock    *net.UDPConn
	ctx     context.Context
	stop    context.CancelFunc
	wg      sync.WaitGroup
	mu      sync.Mutex
	active  map[string]*dialog
	subs    map[string]*subscription
	counts  map[string][2]int
	deposit func(string, string, []int16) error
	event   func(string, string)
}

type dialog struct {
	req      packet
	box, tag string
	media    *net.UDPConn
	target   netip.AddrPort
	ctl      chan packet
}

// Start opens a local SIP endpoint. Use 127.0.0.1:0 to request an ephemeral
// port. Different mailboxes can invoke the callbacks concurrently. A deposit
// is acknowledged only after its callback returns successfully.
func Start(addr string, deposit func(box, caller string, pcm []int16) error, event func(box, step string)) (*Server, error) {
	if deposit == nil {
		return nil, errors.New("missing voicemail sink")
	}
	if event == nil {
		event = func(string, string) {}
	}
	a, err := localAddr(addr, true)
	if err != nil {
		return nil, err
	}
	sock, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(a))
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithCancel(context.Background())
	s := &Server{
		sock: sock, ctx: ctx, stop: stop,
		active:  map[string]*dialog{},
		subs:    map[string]*subscription{},
		counts:  map[string][2]int{},
		deposit: deposit, event: event,
	}
	s.wg.Add(1)
	go s.run()
	return s, nil
}

func (s *Server) Addr() string { return s.sock.LocalAddr().String() }
func (s *Server) Close() error {
	s.stop()
	err := s.sock.Close()
	s.wg.Wait()
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

func (s *Server) run() {
	defer s.wg.Done()
	var buf [8192]byte
	for {
		n, src, err := s.sock.ReadFromUDPAddrPort(buf[:])
		if err != nil {
			return
		}
		if src.Addr() != local || n == len(buf) {
			continue
		}
		p, ok := parse(string(buf[:n]), src)
		if !ok {
			continue
		}
		switch p.method {
		case "INVITE":
			s.invite(p)
		case "SUBSCRIBE":
			s.subscribe(p)
		case "ACK", "CANCEL", "BYE":
			s.dispatch(p)
		case "OPTIONS":
			s.reply(p, "200 OK", token(), allow, "")
		default:
			s.reply(p, "405 Method Not Allowed", token(), allow, "")
		}
	}
}

const allow = "Allow: INVITE, ACK, CANCEL, BYE, OPTIONS, SUBSCRIBE\r\nAllow-Events: message-summary\r\n"

func (s *Server) dispatch(p packet) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.active {
		if d.req.id != p.id || d.req.peer != p.peer || d.req.h.Get("From") != p.h.Get("From") {
			continue
		}
		if p.method == "CANCEL" {
			if p.cseq != d.req.cseq || p.uri != d.req.uri {
				continue
			}
		} else {
			tag := tagParam.FindStringSubmatch(p.h.Get("To"))
			if len(tag) < 2 || tag[1] != d.tag {
				continue
			}
			if p.method == "ACK" && p.cseq != d.req.cseq {
				continue
			}
		}
		select {
		case d.ctl <- p:
		default:
		}
		return
	}
	if p.method != "ACK" {
		s.reply(p, "481 Call/Transaction Does Not Exist", token(), "", "")
	}
}

func (s *Server) invite(p packet) {
	box := p.box()
	if box == "" || p.from() == "" || tagParam.MatchString(p.h.Get("To")) {
		s.reply(p, "404 Not Found", token(), "", "")
		return
	}
	target, ok := mediaAddr(p.body)
	if !ok {
		s.reply(p, "488 Not Acceptable Here", token(), "", "")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.active {
		if d.req.id == p.id && d.req.peer == p.peer {
			if d.box == box && d.req.cseq == p.cseq && d.req.h.Get("From") == p.h.Get("From") {
				select {
				case d.ctl <- p:
				default:
				}
				return
			}
			s.reply(p, "482 Loop Detected", token(), "", "")
			return
		}
	}
	if s.active[box] != nil {
		s.reply(p, "486 Busy Here", token(), "", "")
		return
	}
	media, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		s.reply(p, "500 Media Error", token(), "", "")
		return
	}
	d := &dialog{req: p, box: box, tag: token(), media: media, target: target, ctl: make(chan packet, 8)}
	s.active[box] = d
	s.wg.Add(1)
	go s.handle(d)
}

func (s *Server) handle(d *dialog) {
	defer s.wg.Done()
	release := func() {
		s.mu.Lock()
		if s.active[d.box] == d {
			delete(s.active, d.box)
		}
		s.mu.Unlock()
	}
	defer release()
	defer d.media.Close()
	p := d.req
	emit := func(step string) { s.event(d.box, step) }
	emit("SIP INVITE")
	contactHeader := "Contact: <sip:" + d.box + "@" + s.Addr() + ">\r\n"
	ringing := func() { s.reply(p, "180 Ringing", d.tag, contactHeader, "") }
	accept := func() {
		s.reply(p, "200 OK", d.tag, contactHeader+"Content-Type: application/sdp\r\n", sdp(d.media.LocalAddr().(*net.UDPAddr).AddrPort()))
	}
	ringing()
	emit("SIP 180 Ringing")
	ring := time.NewTimer(time.Second)
	defer ring.Stop()
Ringing:
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ring.C:
			break Ringing
		case ctl := <-d.ctl:
			switch ctl.method {
			case "INVITE":
				ringing()
			case "CANCEL":
				s.reply(ctl, "200 OK", d.tag, "", "")
				s.reply(p, "487 Request Terminated", d.tag, "", "")
				emit("SIP CANCEL")
				return
			case "BYE":
				s.reply(ctl, "481 Call/Transaction Does Not Exist", d.tag, "", "")
			}
		}
	}
	accept()
	emit("SIP 200 OK")
	ackTimer := time.NewTimer(3 * time.Second)
	defer ackTimer.Stop()
Ack:
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ackTimer.C:
			emit("SIP ACK timeout")
			return
		case ctl := <-d.ctl:
			switch ctl.method {
			case "INVITE":
				accept()
			case "ACK":
				break Ack
			case "BYE":
				s.reply(ctl, "200 OK", d.tag, "", "")
				return
			case "CANCEL":
				s.reply(ctl, "481 Call/Transaction Does Not Exist", d.tag, "", "")
			}
		}
	}
	emit("SIP ACK")
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	frames := make(chan []byte, 32)
	// Close the media port and join the reader on every path.
	done := make(chan struct{})
	go func() { defer close(done); d.readRTP(ctx, frames) }()
	defer func() { cancel(); d.media.Close(); <-done }()
	cue := sender()
	i := 0
	emit("RTP greeting + beep")
	timer := time.NewTicker(tick)
	defer timer.Stop()
	limit := time.NewTimer(65 * time.Second)
	defer limit.Stop()
	var pcm []int16
	recording := false
	add := func(data []byte) {
		if recording {
			if len(pcm) == 0 {
				emit("RTP recording PCMU/8000")
			}
			for _, v := range data {
				if len(pcm) >= maxSamples {
					return
				}
				pcm = append(pcm, decode(v))
			}
		}
	}
	finish := func(bye *packet) {
		// Drain accepted packets already queued when the BYE arrived.
		for j := len(frames); j > 0; j-- {
			add(<-frames)
		}
		code := "200 OK"
		if len(pcm) > 0 {
			emit("VVM deposit")
			if err := s.deposit(d.box, p.from(), pcm); err != nil {
				code = "500 Deposit Failed"
				emit("VVM deposit failed")
			} else {
				emit("VVM stored")
			}
		} else {
			emit("VVM empty recording skipped")
		}
		if bye != nil {
			// A successful BYE response also marks this mailbox ready for a new call.
			release()
			s.reply(*bye, code, d.tag, "", "")
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-limit.C:
			emit("SIP session timeout")
			finish(nil)
			return
		case ctl := <-d.ctl:
			switch ctl.method {
			case "BYE":
				emit("SIP BYE")
				finish(&ctl)
				return
			case "INVITE":
				accept()
			case "CANCEL":
				s.reply(ctl, "481 Call/Transaction Does Not Exist", d.tag, "", "")
			}
		case data := <-frames:
			add(data)
		case <-timer.C:
			if i < greetingFrames {
				err := cue.send(d.media, d.target, greeting(i), i == 0)
				if err != nil {
					return
				}
				i++
				if i == greetingFrames {
					timer.Stop()
					recording = true
				}
			}
		}
	}
}

func (d *dialog) readRTP(ctx context.Context, frames chan<- []byte) {
	var buf [1500]byte
	var r rtpReader
	for {
		n, addr, err := d.media.ReadFromUDPAddrPort(buf[:])
		if err != nil {
			return
		}
		if addr != d.target || !r.accept(buf[:n]) {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case frames <- append([]byte(nil), buf[12:n]...):
		}
	}
}
