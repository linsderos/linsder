package dsp

import (
	"math"
	"math/cmplx"
)

const fftN = 512

var hann [fftN]float64

func init() {
	for i := range hann {
		hann[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(fftN-1))
	}
}

// fft is an in-place radix-2 decimation-in-time FFT. len(x) must be a power of two.
func fft(x []complex128) {
	n := len(x)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		w := cmplx.Exp(complex(0, -2*math.Pi/float64(size)))
		for start := 0; start < n; start += size {
			wn := complex(1, 0)
			for k := 0; k < size/2; k++ {
				a := x[start+k]
				b := x[start+k+size/2] * wn
				x[start+k] = a + b
				x[start+k+size/2] = a - b
				wn *= w
			}
		}
	}
}

// Spectrum returns `bins` power values in dB (relative, roughly -100..0) for the
// positive-frequency half of a 512-point windowed FFT of the newest samples.
// If fewer than 512 samples are given, the rest is zero padded.
func Spectrum(samples []int16, bins int) []float64 {
	if bins <= 0 {
		bins = 128
	}
	buf := make([]complex128, fftN)
	start := 0
	if len(samples) > fftN {
		start = len(samples) - fftN
	}
	for i := 0; i < fftN && start+i < len(samples); i++ {
		buf[i] = complex(float64(samples[start+i])/32768.0*hann[i], 0)
	}
	fft(buf)

	half := fftN / 2
	out := make([]float64, bins)
	per := float64(half) / float64(bins)
	for b := 0; b < bins; b++ {
		lo := int(float64(b) * per)
		hi := int(float64(b+1) * per)
		if hi <= lo {
			hi = lo + 1
		}
		var peak float64
		for k := lo; k < hi && k < half; k++ {
			p := real(buf[k])*real(buf[k]) + imag(buf[k])*imag(buf[k])
			if p > peak {
				peak = p
			}
		}
		db := 10 * math.Log10(peak/float64(fftN)+1e-12)
		out[b] = db
	}
	return out
}

// Levels returns noise floor (median) and peak of a dB spectrum.
func Levels(db []float64) (noise, peak float64) {
	if len(db) == 0 {
		return 0, 0
	}
	cp := append([]float64(nil), db...)
	// small insertion sort is fine for 128 values
	for i := 1; i < len(cp); i++ {
		for j := i; j > 0 && cp[j-1] > cp[j]; j-- {
			cp[j-1], cp[j] = cp[j], cp[j-1]
		}
	}
	return cp[len(cp)/2], cp[len(cp)-1]
}

// FFT transforms x in place. len(x) must be a power of two.
func FFT(x []complex128) { fft(x) }
