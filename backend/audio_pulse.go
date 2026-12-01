package main

/*
#cgo LDFLAGS: -lpulse-simple -lpulse
#include <stdlib.h>
#include <pulse/simple.h>
#include <pulse/error.h>
*/
import "C"

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"sync"
	"time"
	"unsafe"
)

const (
	voiceSampleRate    = 8000
	voiceChannels      = 1
	voiceFrameSamples  = 160 // 20 ms at 8000 Hz
	voiceFramePCMBytes = voiceFrameSamples * 2
)

// PulseStream wraps a single libpulse-simple capture or playback handle.
type PulseStream struct {
	mu     sync.Mutex
	handle *C.pa_simple
	closed bool
}

func ensurePhoneMediaRole() {
	if os.Getenv("PULSE_PROP") == "" {
		_ = os.Setenv("PULSE_PROP", "media.role=phone")
	}
}

func openPulseStream(isRecord bool, streamName string) (*PulseStream, error) {
	ensurePhoneMediaRole()

	cApp := C.CString("WhatsUT")
	defer C.free(unsafe.Pointer(cApp))
	cStream := C.CString(streamName)
	defer C.free(unsafe.Pointer(cStream))

	var ss C.pa_sample_spec
	ss.format = C.PA_SAMPLE_S16LE
	ss.rate = C.uint32_t(voiceSampleRate)
	ss.channels = C.uint8_t(voiceChannels)

	var attr C.pa_buffer_attr
	attr.maxlength = C.uint32_t(0xFFFFFFFF)
	attr.tlength = C.uint32_t(0xFFFFFFFF)
	attr.prebuf = C.uint32_t(0xFFFFFFFF)
	attr.minreq = C.uint32_t(0xFFFFFFFF)
	attr.fragsize = C.uint32_t(0xFFFFFFFF)

	var dir C.pa_stream_direction_t
	if isRecord {
		dir = C.PA_STREAM_RECORD
		attr.fragsize = C.uint32_t(voiceFramePCMBytes)
	} else {
		dir = C.PA_STREAM_PLAYBACK
		attr.tlength = C.uint32_t(voiceFramePCMBytes * 4) // 80ms jitter absorption buffer
		attr.minreq = C.uint32_t(voiceFramePCMBytes)
		attr.prebuf = C.uint32_t(voiceFramePCMBytes * 2)
	}

	var paErr C.int
	handle := C.pa_simple_new(nil, cApp, dir, nil, cStream, &ss, nil, &attr, &paErr)
	if handle == nil {
		return nil, fmt.Errorf("pulseaudio open (%s) failed: %s", streamName, C.GoString(C.pa_strerror(paErr)))
	}
	return &PulseStream{handle: handle}, nil
}

func OpenPulseCapture() (*PulseStream, error) {
	return openPulseStream(true, "WhatsUT Voice Mic")
}

func OpenPulsePlayback() (*PulseStream, error) {
	return openPulseStream(false, "WhatsUT Voice Speaker")
}

func (ps *PulseStream) ReadBytes(buf []byte) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.closed || ps.handle == nil {
		return fmt.Errorf("pulse stream closed")
	}
	if len(buf) == 0 {
		return nil
	}
	var paErr C.int
	if C.pa_simple_read(ps.handle, unsafe.Pointer(&buf[0]), C.size_t(len(buf)), &paErr) < 0 {
		return fmt.Errorf("pulse read error: %s", C.GoString(C.pa_strerror(paErr)))
	}
	return nil
}

func (ps *PulseStream) WriteBytes(buf []byte) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.closed || ps.handle == nil {
		return fmt.Errorf("pulse stream closed")
	}
	if len(buf) == 0 {
		return nil
	}
	var paErr C.int
	if C.pa_simple_write(ps.handle, unsafe.Pointer(&buf[0]), C.size_t(len(buf)), &paErr) < 0 {
		return fmt.Errorf("pulse write error: %s", C.GoString(C.pa_strerror(paErr)))
	}
	return nil
}

func (ps *PulseStream) Close() {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.closed || ps.handle == nil {
		return
	}
	ps.closed = true
	C.pa_simple_free(ps.handle)
	ps.handle = nil
}

// PlayCallToneLoop plays a soft synthetic ringtone (incoming) or ringback tone (outgoing) until ctx is cancelled.
func PlayCallToneLoop(ctx context.Context, incoming bool) {
	play, err := OpenPulsePlayback()
	if err != nil {
		return
	}
	defer play.Close()

	frameBuf := make([]byte, voiceFramePCMBytes)
	silenceBuf := make([]byte, voiceFramePCMBytes)

	var phase1, phase2 float64
	f1 := 425.0
	f2 := 0.0
	if incoming {
		f1 = 440.0
		f2 = 480.0
	}

	step := 0 // 20ms ticks
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		// Pattern timing in 20ms frames:
		// Incoming: 0.4s on (20), 0.2s off (10), 0.4s on (20), 2.0s off (100) => cycle 150 frames (3.0s)
		// Outgoing: 1.0s on (50), 3.0s off (150) => cycle 200 frames (4.0s)
		toneOn := false
		if incoming {
			pos := step % 150
			toneOn = pos < 20 || (pos >= 30 && pos < 50)
		} else {
			pos := step % 200
			toneOn = pos < 50
		}

		if toneOn {
			for i := 0; i < voiceFrameSamples; i++ {
				val := math.Sin(phase1)
				if f2 > 0 {
					val = 0.5 * (val + math.Sin(phase2))
				}
				sample := int16(val * 4800.0) // comfortable soft volume
				binary.LittleEndian.PutUint16(frameBuf[i*2:], uint16(sample))
				phase1 += 2.0 * math.Pi * f1 / float64(voiceSampleRate)
				if f2 > 0 {
					phase2 += 2.0 * math.Pi * f2 / float64(voiceSampleRate)
				}
			}
			if err := play.WriteBytes(frameBuf); err != nil {
				return
			}
		} else {
			if err := play.WriteBytes(silenceBuf); err != nil {
				return
			}
		}

		step++
		// Pace slightly in case PulseAudio buffer drains fast
		select {
		case <-ctx.Done():
			return
		case <-time.After(1 * time.Millisecond):
		}
	}
}

// --- Pure Go ITU-T G.711 mu-law (PCMU) codec ---

const (
	muLawBias = 0x84
	muLawClip = 32635
)

var muLawExpTable = [256]uint8{
	0, 0, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 3, 3, 3, 3,
	4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
	5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5,
	5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5,
	6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6,
	6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6,
	6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6,
	6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6,
	7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
	7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
	7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
	7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
	7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
	7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
	7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
	7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
}

func linear16ToMuLaw(sample int16) byte {
	s := int(sample)
	sign := (s >> 8) & 0x80
	if sign != 0 {
		s = -s
	}
	if s > muLawClip {
		s = muLawClip
	}
	s += muLawBias
	exp := int(muLawExpTable[(s>>7)&0xFF])
	mantissa := (s >> (exp + 3)) & 0x0F
	return ^byte(sign | (exp << 4) | mantissa)
}

func muLawToLinear16(u byte) int16 {
	u = ^u
	t := int(((u & 0x0F) << 3) + muLawBias)
	t <<= uint((u & 0x70) >> 4)
	if u&0x80 != 0 {
		return int16(muLawBias - t)
	}
	return int16(t - muLawBias)
}

// EncodePCM16LEToPCMU converts 16-bit little-endian linear PCM bytes into G.711 PCMU bytes.
func EncodePCM16LEToPCMU(pcm []byte, dst []byte) int {
	n := len(pcm) / 2
	if n > len(dst) {
		n = len(dst)
	}
	for i := 0; i < n; i++ {
		s := int16(binary.LittleEndian.Uint16(pcm[i*2:]))
		dst[i] = linear16ToMuLaw(s)
	}
	return n
}

// DecodePCMUToPCM16LE converts G.711 PCMU bytes into 16-bit little-endian linear PCM bytes.
func DecodePCMUToPCM16LE(ulaw []byte, dst []byte) int {
	n := len(ulaw)
	if n*2 > len(dst) {
		n = len(dst) / 2
	}
	for i := 0; i < n; i++ {
		s := muLawToLinear16(ulaw[i])
		binary.LittleEndian.PutUint16(dst[i*2:], uint16(s))
	}
	return n * 2
}
