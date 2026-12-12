package vocals

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Against Essentia and ONNX Runtime: KANADE_VOCALS_REF names a folder with the two models and, in
// yamnet/, what Essentia and ONNX Runtime made of a clip of a song (window.f32, mel.f32, audio.f32,
// frames.f32; emb.f32 for its first four patches 93 frames apart, voice.f32 and speech.f32 for each),
// and in yamtalk/ (if there) the same of a clip of talk. The models are not in the repository
// (their licence), so this runs only where they are.
func refDir(t *testing.T) string {
	dir := os.Getenv("KANADE_VOCALS_REF")
	if dir == "" {
		t.Skip("KANADE_VOCALS_REF not set")
	}
	return dir
}

func readF32(t *testing.T, path string) []float32 {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return out
}

func maxDiff(a, b []float32) (d float64, at int) {
	for i := range a {
		if x := math.Abs(float64(a[i] - b[i])); x > d {
			d, at = x, i
		}
	}
	return d, at
}

func TestFrontMatchesEssentia(t *testing.T) {
	for _, clip := range clips(t) {
		t.Run(clip, func(t *testing.T) {
			frontMatches(t, filepath.Join(refDir(t), clip), newYamFront(), yamHop, yamBands, true)
		})
	}
}

// clips are the clips there: the song's, and the talk's if made.
func clips(t *testing.T) []string {
	out := []string{"yamnet"}
	if _, err := os.Stat(filepath.Join(refDir(t), "yamtalk")); err == nil {
		out = append(out, "yamtalk")
	}
	return out
}

func frontMatches(t *testing.T, dir string, f *melFront, hop, bands int, centred bool) {
	win := readF32(t, filepath.Join(dir, "window.f32"))
	for i, w := range win {
		var v float64
		if i < f.size {
			v = f.window[i]
		}
		if math.Abs(v-float64(w)) > 1e-6 {
			t.Fatalf("window[%d] = %v, Essentia %v", i, v, w)
		}
	}
	mel := readF32(t, filepath.Join(dir, "mel.f32"))
	var worst float64
	for i, b := range f.bands {
		for j := range specBins {
			var v float64
			if k := j - b.from; k >= 0 && k < len(b.w) {
				v = b.w[k]
			}
			want := float64(mel[i*specBins+j])
			if d := math.Abs(v - want); d > worst {
				worst = d
			}
			if math.Abs(v-want) > 1e-5*max(1, math.Abs(want)*100) {
				t.Fatalf("band %d bin %d: %v, Essentia %v", i, j, v, want)
			}
		}
	}
	t.Logf("mel weights: worst difference %.2g", worst)
	audio := readF32(t, filepath.Join(dir, "audio.f32"))
	want := readF32(t, filepath.Join(dir, "frames.f32"))
	// The frames as the analysis cuts them: one patch of them all.
	frames := len(want) / bands
	var got []float32
	c := &cutter{f: f, hop: hop, patch: frames, every: frames, centred: centred, put: func(p []float32) bool { got = p; return true }}
	if !c.add(audio) || !c.end() || got == nil || c.k != 0 {
		t.Fatalf("not %d frames (%d more)", frames, c.k)
	}
	if more := (&cutter{f: f, hop: hop, patch: frames + 1, every: frames, centred: centred, put: func([]float32) bool { return true }}); !more.add(audio) || !more.end() || more.k != frames {
		t.Fatalf("%d frames, Essentia %d", more.k, frames)
	}
	d, at := maxDiff(got, want)
	t.Logf("frames: worst difference %.2g at frame %d band %d (%v)", d, at/bands, at%bands, want[at])
	if d > 1e-3 {
		t.Errorf("frames differ by %v", d)
	}
}

func TestModelMatchesOnnxRuntime(t *testing.T) {
	root := refDir(t)
	a, err := LoadAnalyzer(filepath.Join(root, YamnetFile), filepath.Join(root, YamnetHeadFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, clip := range clips(t) {
		t.Run(clip, func(t *testing.T) { hearsAsOnnxRuntime(t, a, filepath.Join(root, clip)) })
	}
}

// hearsAsOnnxRuntime compares YAMNet's embeddings of the first patches, and the probabilities of a
// voice and of speech of each patch 93 frames apart, and the clip's scores.
func hearsAsOnnxRuntime(t *testing.T, a *Analyzer, dir string) {
	frames := readF32(t, filepath.Join(dir, "frames.f32"))
	emb := readF32(t, filepath.Join(dir, "emb.f32"))
	voice := readF32(t, filepath.Join(dir, "voice.f32"))
	speech := readF32(t, filepath.Join(dir, "speech.f32"))
	w, err := a.worker()
	if err != nil {
		t.Fatal(err)
	}
	patch := func(i int) []float32 {
		return frames[i*YamPatchHop*yamBands : (i*YamPatchHop+YamPatch)*yamBands]
	}
	for i := range 4 {
		out, err := w.yam.Run(map[string]*Tensor{"melspectrogram:0": {Shape: []int{1, YamPatch, yamBands}, Data: patch(i)}})
		if err != nil {
			t.Fatal(err)
		}
		d, at := maxDiff(out["embeddings:0"].Data, emb[i*yamnetSize:(i+1)*yamnetSize])
		t.Logf("patch %d embeddings: worst difference %.2g at %d (%v)", i, d, at, emb[i*yamnetSize+at])
		if d > 1e-3 {
			t.Errorf("patch %d embeddings differ by %v", i, d)
		}
	}
	began := time.Now()
	var worstVoice, worstSpeech float64
	gotVoice, gotSpeech := make([]float32, len(voice)), make([]float32, len(voice))
	var talk, wantTalk int
	for i := range voice {
		if gotVoice[i], gotSpeech[i], err = w.hear(patch(i)); err != nil {
			t.Fatal(err)
		}
		worstVoice = max(worstVoice, math.Abs(float64(gotVoice[i]-voice[i])))
		worstSpeech = max(worstSpeech, math.Abs(float64(gotSpeech[i]-speech[i])))
		if gotSpeech[i] >= TalkPatch {
			talk++
		}
		if speech[i] >= TalkPatch {
			wantTalk++
		}
	}
	took := time.Since(began)
	t.Logf("%d patches in %v (%v each); worst difference: voice %.2g, speech %.2g; talk in %d", len(voice), took,
		took/time.Duration(len(voice)), worstVoice, worstSpeech, talk)
	if worstVoice > 1e-3 || worstSpeech > 1e-3 {
		t.Errorf("voice differs by %v, speech by %v", worstVoice, worstSpeech)
	}
	if talk != wantTalk {
		t.Errorf("talk in %d patches, ONNX Runtime %d", talk, wantTalk)
	}
	if q, want := quantile(gotVoice, VoiceQuantile), quantile(append([]float32(nil), voice...), VoiceQuantile); math.Abs(q-want) > 1e-3 {
		t.Errorf("score %v, ONNX Runtime %v", q, want)
	}
}
