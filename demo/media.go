package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/AtarisMio/VVM-Server/demo/sipdemo"
	"math"
	"mime/multipart"
	"net/textproto"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// Web clients get PCM16. The VVM audio attachment is G.711 μ-law (WAVE format 7).
func wave(pcm []int16, ulaw bool) []byte {
	var w bytes.Buffer
	put := func(v any) { _ = binary.Write(&w, binary.LittleEndian, v) }
	n := uint32(len(pcm))
	data, size, format, bits := 2*n, uint32(16), uint16(1), uint16(16)
	if ulaw {
		data, size, format, bits = n, 18, 7, 8
	}
	w.WriteString("RIFF")
	put(uint32(0))
	w.WriteString("WAVEfmt ")
	put(size)
	put(format)
	put(uint16(1))
	put(uint32(8000))
	put(uint32(1000) * uint32(bits))
	put(bits / 8)
	put(bits)
	if ulaw {
		put(uint16(0))
		w.WriteString("fact")
		put(uint32(4))
		put(n)
	}
	w.WriteString("data")
	put(data)
	if ulaw {
		for _, x := range pcm {
			w.WriteByte(sipdemo.Encode(x))
		}
	} else {
		put(pcm)
	}
	if data%2 != 0 {
		w.WriteByte(0)
	}
	binary.LittleEndian.PutUint32(w.Bytes()[4:8], uint32(w.Len()-8))
	return w.Bytes()
}

func envelope(box string, it item, pcm []int16) []byte {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	id := fmt.Sprintf("%s.%d.%d@vvm.invalid", box, it.UID, it.Received.UnixNano())
	fmt.Fprintf(&buf, "From: %s@vvm.invalid\r\nTo: %s@vvm.invalid\r\nDate: %s\r\nSubject: Voice message\r\nMessage-ID: <%s>\r\nMessage-Context: voice-message\r\nContent-Duration: %d\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=\"%s\"\r\n\r\n", it.Caller, box, it.Received.Format(time.RFC1123Z), id, (len(pcm)+7999)/8000, w.Boundary())
	add := func(kind, name, typ string, data []byte) {
		h := textproto.MIMEHeader{}
		cid := "<" + kind + "." + id + ">"
		h.Set("Content-Type", typ)
		h.Set("Content-ID", cid)
		h.Set("Content-Disposition", "attachment; filename=\""+name+"\"")
		h.Set("Content-Transfer-Encoding", "base64")
		if kind == "transcript" {
			h.Set("X-Transcription", "Source-ID="+cid)
			h.Set("X-Demo-Source", "fixture")
		}
		p, _ := w.CreatePart(h)
		str := base64.StdEncoding.EncodeToString(data)
		for len(str) > 76 {
			fmt.Fprintf(p, "%s\r\n", str[:76])
			str = str[76:]
		}
		fmt.Fprint(p, str)
	}
	add("audio", "message.wav", "audio/wav; codec=g711u", wave(pcm, true))
	if it.Transcript != "" {
		add("transcript", "transcript.txt", "text/plain; charset=utf-8", []byte(it.Transcript))
	}
	_ = w.Close()
	return buf.Bytes()
}

func parseSample(b []byte) ([]int16, error) {
	bad := errors.New("sample must be a 0.5–30s, mono, 8000 Hz, PCM16 WAV")
	if len(b) < 44 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, bad
	}
	ok := false
	for b = b[12:]; len(b) >= 8; {
		n := int(binary.LittleEndian.Uint32(b[4:8]))
		if n < 0 || n > len(b)-8 {
			return nil, bad
		}
		part := b[8 : 8+n]
		switch string(b[:4]) {
		case "fmt ":
			ok = n >= 16 && binary.LittleEndian.Uint16(part) == 1 && binary.LittleEndian.Uint16(part[2:]) == 1 && binary.LittleEndian.Uint32(part[4:]) == 8000 && binary.LittleEndian.Uint16(part[14:]) == 16
		case "data":
			if !ok || n%2 != 0 || n < 8000 || n > 480000 {
				return nil, bad
			}
			pcm := make([]int16, n/2)
			return pcm, binary.Read(bytes.NewReader(part), binary.LittleEndian, pcm)
		}
		if 8+n+n%2 > len(b) {
			return nil, bad
		}
		b = b[8+n+n%2:]
	}
	return nil, bad
}

// No microphone or cloud TTS. Keep the generated voice local to this run.
func sample() ([]int16, string) {
	if runtime.GOOS == "darwin" {
		const phrase = "你好，会议改到下午三点，请收到后回电。"
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if dir, err := os.MkdirTemp("", "vvm-sample-"); err == nil {
			defer os.RemoveAll(dir)
			file := dir + "/sample.wav"
			if exec.CommandContext(ctx, "/usr/bin/say", "-v", "Tingting", "--file-format=WAVE", "--data-format=LEI16@8000", "-o", file, phrase).Run() == nil {
				b, _ := os.ReadFile(file)
				if p, err := parseSample(b); err == nil {
					return p, phrase
				}
			}
		}
	}
	pcm := make([]int16, 24000)
	for i := range pcm {
		t := float64(i%4000) / 4000
		pcm[i] = int16(8200 * math.Sin(math.Pi*t) * math.Sin(2*math.Pi*float64(220+(i/4000)*36)*t))
	}
	return pcm, "六段依次升高的测试音（示例描述，无真实语音）。"
}
