package vocals

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"sync"
)

// The models (MTG, Universitat Pompeu Fabra, for Essentia), run here as they are published in ONNX:
// YAMNet's embeddings and their voice/instrumental classifier tell a voice; Discogs-EffNet's styles
// tell talk. Compared on 842 songs of the library whose answer their titles, lyrics or instrumentals
// gave (2026-12-12), YAMNet's tenth of a song most like a voice (90th percentile) told them apart
// better than Discogs-EffNet's mean (AUC 0.968 against 0.880).
const (
	ModelFile      = "discogs-effnet-bsdynamic-1.onnx"
	YamnetFile     = "audioset-yamnet-1.onnx"
	YamnetHeadFile = "voice_instrumental-audioset-yamnet-1.onnx"
	// ModelName is recorded with each result: another model's results are made again.
	ModelName = "audioset-yamnet-1+voice_instrumental-1:p90;discogs-effnet-1:talk"
	// EarlierModel is the one before (the discogs-effnet voice/instrumental classifier, by its mean):
	// its results go by their own thresholds until made again.
	EarlierModel = "discogs-effnet-1+voice_instrumental-1"
	yamnetSize   = 1024
)

// Analyzer scores songs for a singing voice and for talk. Its models are read only.
type Analyzer struct {
	effnet, yamnet, head *Model
}

// LoadAnalyzer reads the three model files.
func LoadAnalyzer(effnet, yamnet, head string) (*Analyzer, error) {
	a := &Analyzer{}
	for _, m := range []struct {
		path string
		to   **Model
	}{{effnet, &a.effnet}, {yamnet, &a.yamnet}, {head, &a.head}} {
		b, err := os.ReadFile(m.path)
		if err != nil {
			return nil, err
		}
		if *m.to, err = ParseModel(b); err != nil {
			return nil, fmt.Errorf("%s: %w", m.path, err)
		}
	}
	if _, err := a.worker(); err != nil { // the graphs are what this runs
		return nil, err
	}
	return a, nil
}

type worker struct {
	eff, yam, head *Session
}

func (a *Analyzer) worker() (*worker, error) {
	only := func(m *Model, name string) bool { return len(m.inputs) == 1 && m.inputs[0] == name }
	if !only(a.effnet, "melspectrogram") || !only(a.yamnet, "melspectrogram:0") || !only(a.head, "embeddings") {
		return nil, errors.New("not the vocal models: unexpected inputs")
	}
	eff, err := a.effnet.NewSession("activations")
	if err != nil {
		return nil, err
	}
	yam, err := a.yamnet.NewSession("embeddings:0")
	if err != nil {
		return nil, err
	}
	head, err := a.head.NewSession("activations")
	if err != nil {
		return nil, err
	}
	return &worker{eff: eff, yam: yam, head: head}, nil
}

// SpeechStyles are the Discogs styles of talk among the feature extractor's 400 (the labels of
// its "activations"): Non-Music: Audiobook, Comedy, Dialogue, Education, Interview, Monolog, Poetry,
// Political, Promotional, Radioplay, Religious, Spoken Word (Field Recording, 269, is left out).
var SpeechStyles = []int{265, 266, 267, 268, 270, 271, 272, 273, 274, 275, 276, 277}

// speech is how likely a Discogs-EffNet patch (128 frames of 96 bands) is talk: the most likely of
// SpeechStyles.
func (w *worker) speech(patch []float32) (float32, error) {
	out, err := w.eff.Run(map[string]*Tensor{"melspectrogram": {Shape: []int{1, PatchFrames, melBands}, Data: patch}})
	if err != nil {
		return 0, err
	}
	var speech float32
	act := out["activations"]
	for _, i := range SpeechStyles {
		if i >= len(act.Data) {
			return 0, fmt.Errorf("styles of %v", act.Shape)
		}
		speech = max(speech, act.Data[i])
	}
	return speech, nil
}

// embed is YAMNet's embedding of a patch (96 frames of 64 bands).
func (w *worker) embed(patch []float32) ([]float32, error) {
	out, err := w.yam.Run(map[string]*Tensor{"melspectrogram:0": {Shape: []int{1, YamPatch, yamBands}, Data: patch}})
	if err != nil {
		return nil, err
	}
	e := out["embeddings:0"]
	if len(e.Data) != yamnetSize {
		return nil, fmt.Errorf("embedding of %v", e.Shape)
	}
	return e.Data, nil
}

// voice is the probability that a YAMNet patch has a voice (the classifier does not tell singing
// from talking).
func (w *worker) voice(patch []float32) (float32, error) {
	e, err := w.embed(patch)
	if err != nil {
		return 0, err
	}
	out, err := w.head.Run(map[string]*Tensor{"embeddings": {Shape: []int{1, yamnetSize}, Data: e}})
	if err != nil {
		return 0, err
	}
	p := out["activations"].Data
	if len(p) != 2 {
		return 0, fmt.Errorf("%d classes", len(p))
	}
	return p[1], nil // instrumental, voice
}

// Score is how much of a song has a voice, and how much sounds like talk.
type Score struct {
	Voice   float64 // the 90th percentile of the probability of a voice over YAMNet's patches
	Share   float64 // the share of those patches more likely with a voice than not
	Speech  float64 // the mean probability of talk (SpeechStyles) over Discogs-EffNet's patches
	Talk    float64 // the share of those sounding like talk: TalkPatch or more
	Patches int     // YAMNet's patches heard
}

// TalkPatch is a patch's probability of talk from which it counts as talk. Songs seldom reach it
// in a patch; talk over music often does in some.
const TalkPatch = 0.2

// VoiceQuantile is the share of a song's YAMNet patches below its voice score: a song with a voice
// in a tenth of it scores as one.
const VoiceQuantile = 0.9

// ErrTooShort is a song shorter than one patch (about two seconds).
var ErrTooShort = errors.New("too short to tell")

// MaxPatches is the most Discogs-EffNet patches heard of a song (about five minutes, spread over a
// longer one); MaxYamPatches YAMNet's (all of a song up to about 4.6 minutes).
const (
	MaxPatches    = 150
	MaxYamPatches = 300
)

// quantile is the q quantile of v (sorted here), interpolated between the nearest two as numpy's
// percentile is.
func quantile(v []float32, q float64) float64 {
	slices.Sort(v)
	pos := q * float64(len(v)-1)
	i := int(pos)
	if i+1 >= len(v) {
		return float64(v[len(v)-1])
	}
	return float64(v[i]) + (float64(v[i+1])-float64(v[i]))*(pos-float64(i))
}

// Analyze scores the audio r gives: 16 kHz, one channel, float32 little-endian samples, of about
// seconds (0: not known). Discogs-EffNet hears patches of 128 frames every hop frames (at least
// 128: none overlap), at most MaxPatches spread over the whole; YAMNet patches 93 frames apart, at
// most MaxYamPatches spread so; each patch by one of threads goroutines.
func (a *Analyzer) Analyze(ctx context.Context, r io.Reader, seconds float64, hop, threads int) (Score, error) {
	hop = max(hop, PatchFrames)
	yamHops := YamPatchHop
	if seconds > 0 {
		hop = max(hop, ceilDiv(int(seconds*SampleRate/hopSize), MaxPatches))
		yamHops = max(yamHops, ceilDiv(int(seconds*SampleRate/yamHop), MaxYamPatches))
	}
	threads = max(threads, 1)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type job struct {
		yam   bool
		patch []float32
	}
	type result struct {
		yam bool
		p   float32
		err error
	}
	jobs := make(chan job, threads)
	results := make(chan result, threads)
	var wg sync.WaitGroup
	for range threads {
		w, err := a.worker()
		if err != nil {
			return Score{}, err
		}
		wg.Go(func() {
			for j := range jobs {
				var r result
				if r.yam = j.yam; j.yam {
					r.p, r.err = w.voice(j.patch)
				} else {
					r.p, r.err = w.speech(j.patch)
				}
				select {
				case results <- r:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	go func() {
		wg.Wait()
		close(results)
	}()
	var voices []float32
	var speech float64
	var heard, talk int
	var firstErr error
	collect := func(r result) {
		switch {
		case r.err != nil:
			if firstErr == nil {
				firstErr = r.err
				cancel()
			}
		case math.IsNaN(float64(r.p)):
		case r.yam:
			voices = append(voices, r.p)
		default:
			speech += float64(r.p)
			heard++
			if r.p >= TalkPatch {
				talk++
			}
		}
	}
	put := func(yam bool) func([]float32) bool {
		return func(p []float32) bool {
			for {
				select {
				case jobs <- job{yam, p}:
					return true
				case res, ok := <-results:
					if ok {
						collect(res)
					}
				case <-ctx.Done():
					return false
				}
			}
		}
	}
	readErr := read(ctx, r,
		&cutter{f: newMelFront(), hop: hopSize, patch: PatchFrames, every: hop, put: put(false)},
		&cutter{f: newYamFront(), hop: yamHop, patch: YamPatch, every: yamHops, centred: true, put: put(true)})
	close(jobs)
	for res := range results {
		collect(res)
	}
	switch {
	case firstErr != nil:
		return Score{}, firstErr
	case readErr != nil:
		return Score{}, readErr
	case ctx.Err() != nil:
		return Score{}, ctx.Err()
	case len(voices) == 0 || heard == 0:
		return Score{}, ErrTooShort
	}
	var voiced int
	for _, v := range voices {
		if v > 0.5 {
			voiced++
		}
	}
	n := len(voices)
	return Score{Voice: quantile(voices, VoiceQuantile), Share: float64(voiced) / float64(n),
		Speech: speech / float64(heard), Talk: float64(talk) / float64(heard), Patches: n}, nil
}

// read hands the samples r gives to each cutter as they come, then tells them it ended.
func read(ctx context.Context, r io.Reader, cut ...*cutter) error {
	raw := make([]byte, 64<<10)
	var carry []byte // the bytes of a sample split between reads
	var samples []float32
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		nr, err := r.Read(raw)
		b := append(carry, raw[:nr]...)
		whole := len(b) / 4 * 4
		samples = samples[:0]
		for i := 0; i < whole; i += 4 {
			samples = append(samples, math.Float32frombits(binary.LittleEndian.Uint32(b[i:])))
		}
		carry = append(carry[:0], b[whole:]...)
		for _, c := range cut {
			if !c.add(samples) {
				return ctx.Err()
			}
		}
		if err == io.EOF {
			for _, c := range cut {
				if !c.end() {
					return ctx.Err()
				}
			}
			return nil
		} else if err != nil {
			return err
		}
	}
}

// cutter makes one model's patches of the samples as they come: patch frames of f, hop samples
// apart; a patch starting every every frames, handed to put (false: stop).
type cutter struct {
	f            *melFront
	hop          int
	patch, every int
	// centred: the first frame centred on the first sample, the last the first centred from the end
	// on (zero padded), as Essentia's FrameCutter does by default; else from the first sample, whole
	// frames only.
	centred bool
	put     func([]float32) bool

	buf      []float32 // samples from base on (with the zeros before the first when centred)
	base     int
	got      int // samples given
	start, k int // the first frame of the patch being made, and the next of it to make
	cur      []float32
	x        []float32
}

func (c *cutter) add(samples []float32) bool {
	if c.x == nil {
		c.x = make([]float32, c.f.size)
		if c.centred {
			c.buf = make([]float32, c.f.size/2)
		}
	}
	c.buf = append(c.buf, samples...)
	c.got += len(samples)
	return c.cut()
}

// end makes the frames past the last sample a centred cutter makes.
func (c *cutter) end() bool {
	if !c.centred || c.x == nil {
		return true
	}
	last := ceilDiv(c.got, c.hop) // the first frame centred from the end on
	if need := last*c.hop + c.f.size - c.base; need > len(c.buf) {
		c.buf = append(c.buf, make([]float32, need-len(c.buf))...)
	}
	return c.cut()
}

func (c *cutter) cut() bool {
	bands := len(c.f.bands)
	for {
		at := (c.start + c.k) * c.hop
		if at+c.f.size > c.base+len(c.buf) {
			return true
		}
		copy(c.x, c.buf[at-c.base:at-c.base+c.f.size])
		if c.cur == nil {
			c.cur = make([]float32, c.patch*bands)
		}
		c.f.frame(c.x, c.cur[c.k*bands:(c.k+1)*bands])
		if c.k++; c.k == c.patch {
			if !c.put(c.cur) {
				return false
			}
			c.cur, c.k, c.start = nil, 0, c.start+c.every
		}
		// Samples before the next frame needed (patches may overlap) are not needed again.
		if next := min(c.start+c.k, c.start+c.every) * c.hop; next-c.base > 1<<16 {
			drop := min(next-c.base, len(c.buf))
			c.buf = append(c.buf[:0], c.buf[drop:]...)
			c.base += drop
		}
	}
}
