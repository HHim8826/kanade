package vocals

import (
	"math"
	"math/cmplx"
)

// The models' inputs, as Essentia makes them (what the models were trained on), from audio at
// 16 kHz in one channel: frames of samples, each windowed (Hann) and zero padded to 512, its
// spectrum summed into mel bands and compressed; patches of frames in a row are what a model hears.
//
// Discogs-EffNet's (TensorflowInputMusiCNN): frames of 512 samples every 256 from the first sample,
// whole frames only; 96 bands (Slaney scale up to 8 kHz, unit-area triangles) of the power spectrum,
// compressed as log10(1 + 10000·x); patches of 128 frames (about two seconds).
//
// YAMNet's (TensorflowInputVGGish, cut as TensorflowPredictVGGish does): frames of 400 samples every
// 160, the first centred on the first sample, the last the first centred from the end on (zero
// padded); 64 bands (HTK scale from 125 Hz to 7.5 kHz, triangles of height 1 in mels) of the
// magnitude spectrum, compressed as ln(x + 0.01); patches of 96 frames (0.96 s), 93 frames apart.
const (
	SampleRate = 16000
	fftSize    = 512
	specBins   = fftSize/2 + 1

	frameSize   = 512 // Discogs-EffNet's
	hopSize     = 256
	melBands    = 96
	PatchFrames = 128

	yamFrame    = 400 // YAMNet's
	yamHop      = 160
	yamBands    = 64
	YamPatch    = 96
	YamPatchHop = 93
)

type band struct {
	from int       // first spectrum bin
	w    []float64 // weights from there
}

type melFront struct {
	size     int       // samples in a frame
	window   []float64 // size
	bands    []band
	power    bool // the bands sum the power spectrum (else the magnitude)
	compress func(float64) float32
	twiddle  [fftSize / 2]complex128
	rev      [fftSize]int
	buf      [fftSize]complex128
	spec     [specBins]float64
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

func htkMel(hz float64) float64 { return 2595 * math.Log10(1+hz/700) }
func htkHz(mel float64) float64 { return 700 * (math.Pow(10, mel/2595) - 1) }

// triangles are n bands with edges evenly spaced in mels (toMel, toHz) from lo to hi Hz, as Essentia's
// MelBands spaces them (adding the step in float32) and TriangularBands makes them: weight(a, b, c,
// freq) for the bins from a to c (rounded, c included).
func triangles(n int, lo, hi float64, toMel, toHz func(float64) float64, weight func(a, b, c, freq float64) float64) []band {
	edges := make([]float64, n+2)
	ml, mh := float32(toMel(lo)), float32(toMel(hi))
	step, mel := (mh-ml)/float32(n+1), ml
	for i := range edges {
		edges[i] = float64(float32(toHz(float64(mel))))
		mel += step
	}
	scale := (SampleRate / 2.0) / (specBins - 1)
	bands := make([]band, n)
	for i := range n {
		a, b, c := edges[i], edges[i+1], edges[i+2]
		from, to := int(a/scale+0.5), int(c/scale+0.5)
		bd := band{from: from}
		for j := from; j <= to && j < specBins; j++ {
			freq := float64(j) * scale
			var v float64
			if freq >= a && freq < c {
				v = weight(a, b, c, freq)
			}
			bd.w = append(bd.w, v)
		}
		bands[i] = bd
	}
	return bands
}

// newMelFront is Discogs-EffNet's.
func newMelFront() *melFront {
	f := &melFront{size: frameSize, power: true,
		compress: func(x float64) float32 { return float32(math.Log10(1 + 10000*x)) }}
	// Triangles linear in Hz, each scaled by 2 / its width.
	f.bands = triangles(melBands, 0, SampleRate/2, hzToMel, melToHz, func(a, b, c, freq float64) float64 {
		if freq < b {
			return (freq - a) / (b - a) * 2 / (c - a)
		}
		return (c - freq) / (c - b) * 2 / (c - a)
	})
	return f.init()
}

// newYamFront is YAMNet's.
func newYamFront() *melFront {
	f := &melFront{size: yamFrame,
		compress: func(x float64) float32 { return float32(math.Log(x + 0.01)) }}
	// Triangles linear in mels, of height 1.
	f.bands = triangles(yamBands, 125, 7500, htkMel, htkHz, func(a, b, c, freq float64) float64 {
		if freq < b {
			return (htkMel(freq) - htkMel(a)) / (htkMel(b) - htkMel(a))
		}
		return (htkMel(c) - htkMel(freq)) / (htkMel(c) - htkMel(b))
	})
	return f.init()
}

func (f *melFront) init() *melFront {
	f.window = make([]float64, f.size)
	for i := range f.size { // Hann, not normalized
		f.window[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(f.size-1))
	}
	for i := range f.twiddle {
		f.twiddle[i] = cmplx.Exp(complex(0, -2*math.Pi*float64(i)/fftSize))
	}
	bits := 0
	for 1<<bits < fftSize {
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

// frame puts the mel bands of f.size samples in out.
func (f *melFront) frame(x []float32, out []float32) {
	clear(f.buf[:])
	for i := range f.size {
		f.buf[f.rev[i]] = complex(float64(x[i])*f.window[i], 0)
	}
	for size := 2; size <= fftSize; size <<= 1 { // radix-2 FFT
		half, step := size/2, fftSize/size
		for start := 0; start < fftSize; start += size {
			for k := range half {
				t := f.twiddle[k*step] * f.buf[start+k+half]
				u := f.buf[start+k]
				f.buf[start+k], f.buf[start+k+half] = u+t, u-t
			}
		}
	}
	for i := range f.spec {
		re, im := real(f.buf[i]), imag(f.buf[i])
		f.spec[i] = re*re + im*im
		if !f.power {
			f.spec[i] = math.Sqrt(f.spec[i])
		}
	}
	for i, b := range f.bands {
		var sum float64
		for j, w := range b.w {
			sum += w * f.spec[b.from+j]
		}
		out[i] = f.compress(sum)
	}
}
