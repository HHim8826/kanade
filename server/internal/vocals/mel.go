package vocals

import (
	"math"
	"math/cmplx"
)

// The model's input, as Essentia's TensorflowInputMusiCNN makes it (what it was trained on): audio
// at 16 kHz in one channel, cut into frames of 512 samples every 256 (from the first sample, whole
// frames only), each windowed (Hann), its magnitude spectrum taken, summed into 96 mel bands (Slaney
// scale up to 8 kHz, unit-area triangles, on the power spectrum) and compressed as
// log10(1 + 10000·x). 128 frames in a row (about two seconds) make a patch.
const (
	SampleRate  = 16000
	frameSize   = 512
	hopSize     = 256
	melBands    = 96
	PatchFrames = 128
	specBins    = frameSize/2 + 1
)

type band struct {
	from int       // first spectrum bin
	w    []float64 // weights from there
}

type melFront struct {
	window  [frameSize]float64
	bands   [melBands]band
	twiddle [frameSize / 2]complex128
	rev     [frameSize]int
	buf     [frameSize]complex128
}

func hzToMel(hz float64) float64 { // Slaney
	const minLogHz, linSlope = 1000.0, 3.0 / 200
	if hz < minLogHz {
		return hz * linSlope
	}
	return minLogHz*linSlope + math.Log(hz/minLogHz)*27/math.Log(6.4)
}

func melToHz(mel float64) float64 {
	const minLogHz, linSlope = 1000.0, 3.0 / 200
	if mel < minLogHz*linSlope {
		return mel / linSlope
	}
	return minLogHz * math.Exp((mel-minLogHz*linSlope)*math.Log(6.4)/27)
}

func newMelFront() *melFront {
	f := &melFront{}
	for i := range frameSize { // Hann, not normalized
		f.window[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/(frameSize-1))
	}
	// Band edges evenly spaced in mels from 0 to 8 kHz; triangles linear in Hz, each scaled by
	// 2 / its width.
	var edges [melBands + 2]float64
	lo, hi := hzToMel(0), hzToMel(SampleRate/2)
	for i := range edges {
		edges[i] = melToHz(lo + (hi-lo)*float64(i)/(melBands+1))
	}
	scale := (SampleRate / 2.0) / (specBins - 1)
	for i := range melBands {
		a, b, c := edges[i], edges[i+1], edges[i+2]
		from, to := int(a/scale+0.5), int(c/scale+0.5)
		bd := band{from: from}
		for j := from; j <= to && j < specBins; j++ { // to included, as Essentia does
			freq := float64(j) * scale
			var v float64
			switch {
			case freq >= a && freq < b:
				v = (freq - a) / (b - a)
			case freq >= b && freq < c:
				v = (c - freq) / (c - b)
			}
			bd.w = append(bd.w, v*2/(c-a))
		}
		f.bands[i] = bd
	}
	for i := range f.twiddle {
		f.twiddle[i] = cmplx.Exp(complex(0, -2*math.Pi*float64(i)/frameSize))
	}
	bits := 0
	for 1<<bits < frameSize {
		bits++
	}
	for i := range f.rev {
		r := 0
		for b := range bits {
			if i&(1<<b) != 0 {
				r |= 1 << (bits - 1 - b)
			}
		}
		f.rev[i] = r
	}
	return f
}

// frame puts the mel bands of 512 samples in out (96 values).
func (f *melFront) frame(x []float32, out []float32) {
	for i := range frameSize {
		f.buf[f.rev[i]] = complex(float64(x[i])*f.window[i], 0)
	}
	for size := 2; size <= frameSize; size <<= 1 { // radix-2 FFT
		half, step := size/2, frameSize/size
		for start := 0; start < frameSize; start += size {
			for k := range half {
				t := f.twiddle[k*step] * f.buf[start+k+half]
				u := f.buf[start+k]
				f.buf[start+k], f.buf[start+k+half] = u+t, u-t
			}
		}
	}
	var power [specBins]float64
	for i := range power {
		re, im := real(f.buf[i]), imag(f.buf[i])
		power[i] = re*re + im*im
	}
	for i, b := range f.bands {
		var sum float64
		for j, w := range b.w {
			sum += w * power[b.from+j]
		}
		out[i] = float32(math.Log10(1 + 10000*sum))
	}
}
