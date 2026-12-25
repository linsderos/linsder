package dsp

import (
	"context"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	SlotRate    = 12000
	SlotSeconds = 15
	SlotSamples = SlotRate * SlotSeconds
)

// SpectrumFn receives a dB spectrum (128 bins) at most ~4 times per second.
type SpectrumFn func(bins []float64)

// SlotFn is called with the path of a finished 15 s WAV slot. The callee owns
// the file and must delete it. It is invoked in its own goroutine.
type SlotFn func(wavPath string, slotStart time.Time)

// ReadSlots reads s16le mono audio at 12 kHz from r, emits spectrum frames and
// cuts the stream into UTC-aligned 15 s slots (FT8 and JS8 Normal timing).
// The first partial slot is discarded. It returns when r ends or ctx is done.
func ReadSlots(ctx context.Context, r io.Reader, tmpDir string, spec SpectrumFn, slot SlotFn) error {
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return err
	}
	br := io.Reader(r)
	chunk := make([]byte, 2400*2) // 200 ms
	var (
		buf       []int16
		slotStart time.Time
		started   bool
		lastSpec  time.Time
	)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, err := io.ReadFull(br, chunk)
		if n >= 2 {
			samples := n / 2
			now := time.Now().UTC()
			frame := make([]int16, samples)
			for i := 0; i < samples; i++ {
				frame[i] = int16(binary.LittleEndian.Uint16(chunk[i*2:]))
			}
			if spec != nil && now.Sub(lastSpec) >= 250*time.Millisecond {
				lastSpec = now
				window := frame
				if len(buf) >= 512-len(frame) && len(buf) > 0 {
					tail := buf
					if len(tail) > 512 {
						tail = tail[len(tail)-512:]
					}
					window = append(append([]int16(nil), tail...), frame...)
				}
				spec(Spectrum(window, 128))
			}

			if !started {
				// wait for the next 15 s UTC boundary
				if now.Unix()%SlotSeconds == 0 && now.Nanosecond() < int(300*time.Millisecond) {
					started = true
					slotStart = now.Truncate(time.Second)
					buf = buf[:0]
				}
			}
			if started {
				buf = append(buf, frame...)
				for len(buf) >= SlotSamples {
					cut := make([]int16, SlotSamples)
					copy(cut, buf[:SlotSamples])
					buf = append(buf[:0], buf[SlotSamples:]...)
					path := filepath.Join(tmpDir, "slot-"+slotStart.Format("150405")+".wav")
					if werr := WriteWAV(path, SlotRate, cut); werr == nil {
						go slot(path, slotStart)
					}
					slotStart = slotStart.Add(SlotSeconds * time.Second)
				}
			} else {
				// keep a short tail so spectrum windows stay full
				buf = append(buf, frame...)
				if len(buf) > 1024 {
					buf = buf[len(buf)-1024:]
				}
			}
		}
		if err != nil {
			return err
		}
	}
}

// Tap copies s16le audio from r to w (if w != nil) while emitting spectrum
// frames at 4 Hz. Used for FM audio on its way into direwolf.
func Tap(ctx context.Context, r io.Reader, w io.Writer, spec SpectrumFn) error {
	chunk := make([]byte, 4800*2) // 100 ms at 48k, 200 ms at 24k
	var last time.Time
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, err := r.Read(chunk)
		if n > 0 {
			if w != nil {
				if _, werr := w.Write(chunk[:n]); werr != nil {
					return werr
				}
			}
			if spec != nil && time.Since(last) >= 250*time.Millisecond && n >= 1024 {
				last = time.Now()
				samples := n / 2
				if samples > 512 {
					samples = 512
				}
				frame := make([]int16, samples)
				for i := 0; i < samples; i++ {
					frame[i] = int16(binary.LittleEndian.Uint16(chunk[i*2:]))
				}
				spec(Spectrum(frame, 128))
			}
		}
		if err != nil {
			return err
		}
	}
}
