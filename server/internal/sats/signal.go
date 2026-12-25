package sats

import (
	"fmt"
	"io"
	"math"
	"os"
	"regexp"

	"github.com/nanobiolog/linsder-os/server/internal/dsp"
)

// Signal describes what a recording of a Meteor pass contains, so that a pass without a
// picture can say whether the satellite was there at all.
type Signal struct {
	BestDB  float64 // strongest satellite channel against the empty spectrum beside it
	Clipped float64 // share of samples at the limits of the receiver
	Level   float64 // average amplitude, 0 to 1
}

const (
	signalFFT    = 4096
	signalAvg    = 48   // spectra averaged for one look
	signalLooks  = 60   // looks spread over the recording
	channelHalf  = 55e3 // Hz; the 72 ksym/s signal is about 120 kHz wide
	besideFrom   = 130e3
	besideTo     = 300e3
	weakSignalDB = 1.0 // noise alone stays below this
)

// MeasureSignal looks at an unsigned 8-bit I/Q recording.
func MeasureSignal(path string, rate float64) (Signal, error) {
	var s Signal
	f, err := os.Open(path)
	if err != nil {
		return s, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return s, err
	}
	const block = signalFFT * signalAvg * 2
	if fi.Size() < block {
		return s, fmt.Errorf("recording is too short to measure")
	}
	win := make([]float64, signalFFT)
	for i := range win {
		win[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/signalFFT)
	}
	buf, x := make([]byte, block), make([]complex128, signalFFT)
	var clipped, total, level float64
	s.BestDB = math.Inf(-1)
	for look := 0; look < signalLooks; look++ {
		at := int64(float64(fi.Size()-block)*float64(look)/(signalLooks-1)) &^ 1
		if _, err := f.ReadAt(buf, at); err != nil && err != io.EOF {
			return s, err
		}
		var in, out float64
		var nIn, nOut int
		for a := 0; a < signalAvg; a++ {
			part := buf[a*signalFFT*2:]
			for i := range x {
				re, im := part[2*i], part[2*i+1]
				if re == 0 || re == 255 || im == 0 || im == 255 {
					clipped++
				}
				r, q := (float64(re)-127.4)/128, (float64(im)-127.4)/128
				level += math.Hypot(r, q)
				total++
				x[i] = complex(r*win[i], q*win[i])
			}
			dsp.FFT(x)
			for k, v := range x {
				hz := float64(k) * rate / signalFFT
				if k >= signalFFT/2 {
					hz -= rate
				}
				p := real(v)*real(v) + imag(v)*imag(v)
				switch hz = math.Abs(hz); {
				case hz < 2e3: // the receiver's own carrier in the middle
				case hz < channelHalf:
					in, nIn = in+p, nIn+1
				case hz > besideFrom && hz < besideTo:
					out, nOut = out+p, nOut+1
				}
			}
		}
		if out > 0 && in > 0 {
			s.BestDB = math.Max(s.BestDB, 10*math.Log10(in/float64(nIn)/(out/float64(nOut))))
		}
	}
	s.Clipped, s.Level = clipped/total, level/total
	if math.IsInf(s.BestDB, 0) {
		s.BestDB = 0
	}
	return s, nil
}

// Advice says in plain words why there is no picture.
func (s Signal) Advice() string {
	switch {
	case s.Level < 0.007: // less than one step of the 8-bit converter
		return "The recording is almost silent. Check the antenna cable and the gain"
	case s.Clipped > 0.05:
		return "The receiver was overloaded. Choose a lower gain or add a filter for 137 MHz"
	case s.BestDB < weakSignalDB:
		return "No trace of the satellite in the recording. Check that the antenna suits 137 MHz and sees the sky"
	default:
		return fmt.Sprintf("The satellite was heard, but only %.1f dB above the noise, too weak for a picture. A better antenna place or an amplifier helps", s.BestDB)
	}
}

var (
	ansi     = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	satNoise = regexp.MustCompile(`\] \((D|T)\) `)
	satStamp = regexp.MustCompile(`^\[[^\]]*\] `)
)

// satdumpLine removes colours, SatDump's own time stamp and its debug lines, which would
// otherwise push everything else out of the log.
func satdumpLine(l string) string {
	l = ansi.ReplaceAllString(l, "")
	if satNoise.MatchString(l) {
		return ""
	}
	return satStamp.ReplaceAllString(l, "")
}
