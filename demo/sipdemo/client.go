package sipdemo

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"strings"
	"time"
)

// Call drives an actual local SIP/RTP call. pcm must be mono 8 kHz signed
// 16-bit PCM. The lab UAS replies to BYE only after the deposit completes.
func Call(ctx context.Context, addr, box, caller string, pcm []int16) error {
	dst, err := localAddr(addr, false)
	if err != nil {
		return err
	}
	if !validBox(box) || !digits.MatchString(caller) || len(pcm) == 0 || len(pcm) > maxSamples {
		return errors.New("expected a lab mailbox, 1-24 digit caller, and 1-480000 samples")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	conn, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(dst))
	if err != nil {
		return err
	}
	defer conn.Close()
	media, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer media.Close()
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { conn.SetReadDeadline(time.Now()); media.SetReadDeadline(time.Now()) })
	defer stop()
	id, branch, fromTag := token(), token(), token()
	uri := "sip:" + box + "@" + addr
	to := "<" + uri + ">"
	send := func(method string, seq int, body string) error {
		via := branch
		if method != "INVITE" && method != "CANCEL" {
			via = token()
		}
		content := ""
		if body != "" {
			content = "Content-Type: application/sdp\r\n"
		}
		req := fmt.Sprintf("%s %s SIP/2.0\r\nVia: SIP/2.0/UDP %s;branch=z9hG4bK%s;rport\r\nMax-Forwards: 70\r\n"+
			"From: <sip:%s@127.0.0.1>;tag=%s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %d %s\r\nContact: <sip:%s@%s>\r\n%sContent-Length: %d\r\n\r\n%s",
			method, uri, conn.LocalAddr(), via, caller, fromTag, to, id, seq, method, caller, conn.LocalAddr(), content, len(body), body)
		_, err := conn.Write([]byte(req))
		return err
	}
	recv := func(cseq string) (string, string, error) {
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var buf [8192]byte
		for {
			if ctx.Err() != nil {
				return "", "", ctx.Err()
			}
			n, err := conn.Read(buf[:])
			if err != nil {
				if ctx.Err() != nil {
					return "", "", ctx.Err()
				}
				return "", "", err
			}
			headers, body, ok := strings.Cut(string(buf[:n]), "\r\n\r\n")
			status, raw, _ := strings.Cut(headers, "\r\n")
			fields := strings.Fields(status)
			if !ok || len(fields) < 2 || fields[0] != "SIP/2.0" {
				continue
			}
			h, err := textproto.NewReader(bufio.NewReader(strings.NewReader(raw + "\r\n\r\n"))).ReadMIMEHeader()
			if err != nil || h.Get("Call-ID") != id || h.Get("CSeq") != cseq {
				continue
			}
			if strings.HasPrefix(fields[1], "1") {
				continue
			}
			if fields[1] != "200" {
				return "", "", fmt.Errorf("lab SIP response %s", fields[1])
			}
			return h.Get("To"), body, nil
		}
	}
	if err := send("INVITE", 1, sdp(media.LocalAddr().(*net.UDPAddr).AddrPort())); err != nil {
		return err
	}
	answer, offer, err := recv("1 INVITE")
	if err != nil {
		send("CANCEL", 1, "")
		return err
	}
	to = answer
	if err := send("ACK", 1, ""); err != nil {
		return err
	}
	bye := false
	defer func() {
		if !bye {
			send("BYE", 2, "")
		}
	}()
	target, ok := mediaAddr(offer)
	if !ok {
		return errors.New("expected a local PCMU answer")
	}
	// Require the full recording cue on the return media path before speaking.
	var buf [1500]byte
	media.SetReadDeadline(time.Now().Add(3 * time.Second))
	var rx rtpReader
	for n := 0; n < greetingFrames; {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		size, src, err := media.ReadFromUDPAddrPort(buf[:])
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("receive greeting: %w", err)
		}
		if src == target && rx.accept(buf[:size]) {
			n++
		}
	}
	tx := sender()
	pace := time.NewTicker(tick)
	defer pace.Stop()
	for i := 0; i < len(pcm); i += frame {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-pace.C:
		}
		if err := tx.send(media, target, pcm[i:min(i+frame, len(pcm))], i == 0); err != nil {
			return err
		}
	}
	// Give the last 20ms packet a chance to reach the media goroutine.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(2 * tick):
	}
	bye = true
	if err := send("BYE", 2, ""); err != nil {
		return err
	}
	_, _, err = recv("2 BYE")
	return err
}
