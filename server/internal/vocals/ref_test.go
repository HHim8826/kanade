package vocals

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Against Essentia and ONNX Runtime: KANADE_VOCALS_REF names a folder with the three models and, in
// song/, what Essentia and ONNX Runtime made of a clip for Discogs-EffNet (window.f32, mel.f32,
// audio.f32, frames.f32, speech.f32 for each patch 128 frames apart), in talk/ (if there) the same
// of a talk without window, mel and audio, and in yamnet/ the same for YAMNet (emb.f32 for its first
// four patches 93 frames apart, voice.f32 for each). The models are not in the repository (their
// licence), so this runs only where they are.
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
	for _, c := range []struct {
		dir        string
		f          *melFront
		hop, bands int
		centred    bool
	}{{"song", newMelFront(), hopSize, melBands, false}, {"yamnet", newYamFront(), yamHop, yamBands, true}} {
		t.Run(c.dir, func(t *testing.T) { frontMatches(t, filepath.Join(refDir(t), c.dir), c.f, c.hop, c.bands, c.centred) })
	}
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
	a, err := LoadAnalyzer(filepath.Join(root, ModelFile), filepath.Join(root, YamnetFile), filepath.Join(root, YamnetHeadFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, clip := range []string{"song", "talk"} {
		dir := filepath.Join(root, clip)
		if _, err := os.Stat(dir); clip != "song" && err != nil {
			continue
		}
		t.Run(clip, func(t *testing.T) { speechMatches(t, a, dir) })
	}
	t.Run("yamnet", func(t *testing.T) { voiceMatches(t, a, filepath.Join(root, "yamnet")) })
}

// speechMatches compares the probability of talk of each patch 128 frames apart.
func speechMatches(t *testing.T, a *Analyzer, dir string) {
	frames := readF32(t, filepath.Join(dir, "frames.f32"))
	speech := readF32(t, filepath.Join(dir, "speech.f32"))
	w, err := a.worker()
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	var worst, mean float64
	for i := range speech {
		sp, err := w.speech(frames[i*PatchFrames*melBands : (i+1)*PatchFrames*melBands])
		if err != nil {
			t.Fatal(err)
		}
		worst = max(worst, math.Abs(float64(sp-speech[i])))
		mean += float64(sp) / float64(len(speech))
	}
	took := time.Since(began)
	t.Logf("%d patches in %v (%v each); talk (mean %.3f): worst difference %.2g", len(speech), took, took/time.Duration(len(speech)), mean, worst)
	if worst > 1e-3 {
		t.Errorf("talk differs by %v", worst)
	}
}

// voiceMatches compares YAMNet's embeddings of the first patches and the probability of a voice of
// each patch 93 frames apart, and the song's score.
func voiceMatches(t *testing.T, a *Analyzer, dir string) {
	frames := readF32(t, filepath.Join(dir, "frames.f32"))
	emb := readF32(t, filepath.Join(dir, "emb.f32"))
	voice := readF32(t, filepath.Join(dir, "voice.f32"))
	w, err := a.worker()
	if err != nil {
		t.Fatal(err)
	}
	patch := func(i int) []float32 {
		return frames[i*YamPatchHop*yamBands : (i*YamPatchHop+YamPatch)*yamBands]
	}
	for i := range 4 {
		e, err := w.embed(patch(i))
		if err != nil {
			t.Fatal(err)
		}
		d, at := maxDiff(e, emb[i*yamnetSize:(i+1)*yamnetSize])
		t.Logf("patch %d embeddings: worst difference %.2g at %d (%v)", i, d, at, emb[i*yamnetSize+at])
		if d > 1e-3 {
			t.Errorf("patch %d embeddings differ by %v", i, d)
		}
	}
	began := time.Now()
	var worst float64
	got := make([]float32, len(voice))
	for i := range voice {
		if got[i], err = w.voice(patch(i)); err != nil {
			t.Fatal(err)
		}
		worst = max(worst, math.Abs(float64(got[i]-voice[i])))
	}
	took := time.Since(began)
	t.Logf("%d patches in %v (%v each); voice: worst difference %.2g", len(voice), took, took/time.Duration(len(voice)), worst)
	if worst > 1e-3 {
		t.Errorf("voice differs by %v", worst)
	}
	if q, want := quantile(got, VoiceQuantile), quantile(append([]float32(nil), voice...), VoiceQuantile); math.Abs(q-want) > 1e-3 {
		t.Errorf("score %v, ONNX Runtime %v", q, want)
	}
}
