package vocals

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sync"
)

// The model: Essentia's Discogs-EffNet feature extractor and its voice/instrumental classifier (MTG,
// Universitat Pompeu Fabra), run here as they are published in ONNX.
const (
	ModelFile = "discogs-effnet-bsdynamic-1.onnx"
	HeadFile  = "voice_instrumental-discogs-effnet-1.onnx"
	// ModelName is recorded with each result: another model's results are made again.
	ModelName = "discogs-effnet-1+voice_instrumental-1"
	embedSize = 1280
)

// Analyzer scores songs for a singing voice. Its models are read only.
type Analyzer struct {
	effnet, head *Model
}

// LoadAnalyzer reads the two model files.
func LoadAnalyzer(effnet, head string) (*Analyzer, error) {
	a := &Analyzer{}
	for _, m := range []struct {
		path string
		to   **Model
	}{{effnet, &a.effnet}, {head, &a.head}} {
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
	eff, head *Session
	in        Tensor
}

func (a *Analyzer) worker() (*worker, error) {
	eff, err := a.effnet.NewSession("embeddings", "activations")
	if err != nil {
		return nil, err
	}
	head, err := a.head.NewSession("activations")
	if err != nil {
		return nil, err
	}
	if len(a.effnet.inputs) != 1 || a.effnet.inputs[0] != "melspectrogram" || len(a.head.inputs) != 1 || a.head.inputs[0] != "embeddings" {
		return nil, errors.New("not the voice model: unexpected inputs")
	}
	return &worker{eff: eff, head: head}, nil
}

// SpeechStyles are the Discogs styles of talk among the feature extractor's 400 (the labels of
// its "activations"): Non-Music: Audiobook, Comedy, Dialogue, Education, Interview, Monolog, Poetry,
// Political, Promotional, Radioplay, Religious, Spoken Word (Field Recording, 269, is left out).
var SpeechStyles = []int{265, 266, 267, 268, 270, 271, 272, 273, 274, 275, 276, 277}

// embed is the feature extractor's embedding of a patch (128 frames of 96 bands), and how likely
// it is talk: the most likely of SpeechStyles.
func (w *worker) embed(patch []float32) (emb []float32, speech float32, err error) {
	out, err := w.eff.Run(map[string]*Tensor{"melspectrogram": {Shape: []int{1, PatchFrames, melBands}, Data: patch}})
	if err != nil {
		return nil, 0, err
	}
	e, act := out["embeddings"], out["activations"]
	if len(e.Data) != embedSize {
		return nil, 0, fmt.Errorf("embedding of %v", e.Shape)
	}
	for _, i := range SpeechStyles {
		if i >= len(act.Data) {
			return nil, 0, fmt.Errorf("styles of %v", act.Shape)
		}
		speech = max(speech, act.Data[i])
	}
	return e.Data, speech, nil
}

// patch is the probability that a patch has a singing voice (the classifier does not tell singing
// from talking), and that it is talk.
func (w *worker) patch(patch []float32) (voice, speech float32, err error) {
	e, speech, err := w.embed(patch)
	if err != nil {
		return 0, 0, err
	}
	out, err := w.head.Run(map[string]*Tensor{"embeddings": {Shape: []int{1, embedSize}, Data: e}})
	if err != nil {
		return 0, 0, err
	}
	p := out["activations"].Data
	if len(p) != 2 {
		return 0, 0, fmt.Errorf("%d classes", len(p))
	}
	return p[1], speech, nil // instrumental, voice
}

// Score is how much of a song has a voice, and how much sounds like talk.
type Score struct {
	Voice   float64 // the mean probability of a voice over the patches heard
	Share   float64 // the share of patches more likely with a voice than not
	Speech  float64 // the mean probability of talk (SpeechStyles)
	Talk    float64 // the share of patches more likely talk than not: TalkPatch or more
	Patches int
}

// TalkPatch is a patch's probability of talk from which it counts as talk. Songs seldom reach it
// in a patch; talk over music often does in some.
const TalkPatch = 0.2

// ErrTooShort is a song shorter than one patch (about two seconds).
var ErrTooShort = errors.New("too short to tell")

// MaxPatches is the most patches heard of a song: about five minutes, spread over a longer one.
const MaxPatches = 150

// Analyze scores the audio r gives: 16 kHz, one channel, float32 little-endian samples, of about
// seconds (0: not known). Patches of 128 frames are heard every hop frames (at least 128: none
// overlap), at most MaxPatches spread over the whole, each by one of threads goroutines.
func (a *Analyzer) Analyze(ctx context.Context, r io.Reader, seconds float64, hop, threads int) (Score, error) {
	hop = max(hop, PatchFrames)
	frames := int(seconds * SampleRate / hopSize)
	if frames > 0 {
		hop = max(hop, (frames+MaxPatches-1)/MaxPatches)
	}
	threads = max(threads, 1)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	patches := make(chan []float32, threads)
	type result struct {
		v, sp float32
		err   error
	}
	results := make(chan result, threads)
	var wg sync.WaitGroup
	for range threads {
		w, err := a.worker()
		if err != nil {
			return Score{}, err
		}
		wg.Go(func() {
			for p := range patches {
				v, sp, err := w.patch(p)
				select {
				case results <- result{v, sp, err}:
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
	var sum, speech float64
	var n, voiced, talk int
	var firstErr error
	collect := func(r result) {
		switch {
		case r.err != nil:
			if firstErr == nil {
				firstErr = r.err
				cancel()
			}
		case !math.IsNaN(float64(r.v)) && !math.IsNaN(float64(r.sp)):
			sum += float64(r.v)
			speech += float64(r.sp)
			n++
			if r.v > 0.5 {
				voiced++
			}
			if r.sp >= TalkPatch {
				talk++
			}
		}
	}
	readErr := a.frames(ctx, r, hop, func(p []float32) bool {
		for {
			select {
			case patches <- p:
				return true
			case res, ok := <-results:
				if ok {
					collect(res)
				}
			case <-ctx.Done():
				return false
			}
		}
	})
	close(patches)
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
	case n == 0:
		return Score{}, ErrTooShort
	}
	return Score{Voice: sum / float64(n), Share: float64(voiced) / float64(n), Speech: speech / float64(n), Talk: float64(talk) / float64(n), Patches: n}, nil
}

// frames reads the samples, makes the patches starting every hop frames and hands each to put
// (false: stop).
func (a *Analyzer) frames(ctx context.Context, r io.Reader, hop int, put func([]float32) bool) error {
	f := newMelFront()
	var (
		buf   []float32 // samples from base on
		base  int       // the first sample in buf
		raw   = make([]byte, 64<<10)
		carry []byte // the bytes of a sample split between reads
		start int    // the first frame of the patch being made
		patch []float32
		k     int // the next frame of it to make
		ended bool
		x     [frameSize]float32
	)
	for !ended {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		nr, err := r.Read(raw)
		b := append(carry, raw[:nr]...)
		whole := len(b) / 4 * 4
		for i := 0; i < whole; i += 4 {
			buf = append(buf, math.Float32frombits(binary.LittleEndian.Uint32(b[i:])))
		}
		carry = append(carry[:0], b[whole:]...)
		if err == io.EOF {
			ended = true
		} else if err != nil {
			return err
		}
		for {
			frame := start + k
			at := frame * hopSize
			if at+frameSize > base+len(buf) {
				break
			}
			if at >= base {
				copy(x[:], buf[at-base:at-base+frameSize])
			}
			if patch == nil {
				patch = make([]float32, PatchFrames*melBands)
			}
			f.frame(x[:], patch[k*melBands:(k+1)*melBands])
			if k++; k == PatchFrames {
				if !put(patch) {
					return ctx.Err()
				}
				patch, k, start = nil, 0, start+hop
			}
			// Samples before the next frame are not needed again.
			if next := (start + k) * hopSize; next-base > 1<<16 {
				drop := min(next-base, len(buf))
				buf = append(buf[:0], buf[drop:]...)
				base += drop
			}
		}
	}
	return nil
}
