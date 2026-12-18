package sipdemo

import (
	"crypto/rand"
	"encoding/binary"
	"math"
	"math/bits"
	"net"
	"net/netip"
	"time"
)

const frame = 160
const tick = 20 * time.Millisecond
const maxSamples = 60 * 8000
const greetingFrames = 24

// Encode converts one signed 16-bit PCM sample to a G.711 mu-law octet.
func Encode(x int16) byte {
	v := int(x)
	mask := byte(0xff)
	if v < 0 {
		v = -v
		mask = 0x7f
	}
	v = min(32635, v) + 132
	e := bits.Len(uint(v)) - 8
	return mask ^ byte((e<<4)|((v>>(e+3))&15))
}

func decode(v byte) int16 {
	v = ^v
	x := int16(((int(v&15)*8 + 132) << ((v >> 4) & 7)) - 132)
	if v&128 != 0 {
		return -x
	}
	return x
}

type rtpSender struct {
	seq uint16
	ts  uint32
	id  uint32
}

func sender() *rtpSender {
	var b [10]byte
	rand.Read(b[:])
	return &rtpSender{binary.BigEndian.Uint16(b[:]), binary.BigEndian.Uint32(b[2:]), binary.BigEndian.Uint32(b[6:])}
}

func (r *rtpSender) send(c *net.UDPConn, peer netip.AddrPort, pcm []int16, first bool) error {
	var b [12 + frame]byte
	b[0] = 0x80
	if first {
		b[1] = 0x80
	}
	binary.BigEndian.PutUint16(b[2:], r.seq)
	binary.BigEndian.PutUint32(b[4:], r.ts)
	binary.BigEndian.PutUint32(b[8:], r.id)
	for i, x := range pcm {
		b[12+i] = Encode(x)
	}
	r.seq++
	r.ts += uint32(len(pcm))
	_, err := c.WriteToUDPAddrPort(b[:12+len(pcm)], peer)
	return err
}

// Only accept plain PCMU packets from the negotiated port, with a
// consistent SSRC and ascending sequence numbers (including wrap).
type rtpReader struct {
	started bool
	id      uint32
	seq     uint16
}

func (r *rtpReader) accept(data []byte) bool {
	if len(data) <= 12 || len(data) > 12+8*frame || data[0] != 0x80 || data[1]&0x7f != 0 {
		return false
	}
	id, seq := binary.BigEndian.Uint32(data[8:]), binary.BigEndian.Uint16(data[2:])
	if r.started && (id != r.id || int16(seq-r.seq) <= 0) {
		return false
	}
	r.started = true
	r.id = id
	r.seq = seq
	return true
}

// A two-note greeting, a pause and the 1 kHz recording cue.
func greeting(i int) []int16 {
	var pcm [frame]int16
	hz := 0
	switch {
	case i < 6:
		hz = 400
	case i < 12:
		hz = 600
	case i >= 18:
		hz = 1000
	}
	for j := range pcm {
		pcm[j] = int16(6400 * math.Sin(2*math.Pi*float64(hz*j)/8000))
	}
	return pcm[:]
}
