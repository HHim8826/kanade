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
// song/, what Essentia and ONNX Runtime made of a song (window.f32, mel.f32, audio.f32,
// frames.f32, emb.f32 for its first four patches 128 frames apart, voice.f32 and speech.f32 for
// each patch), and in talk/ (if there) the same of a talk, without window, mel and audio. The
// models are not in the repository (their licence), so this runs only where they are.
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
	dir := filepath.Join(refDir(t), "song")
	f := newMelFront()
	win := readF32(t, filepath.Join(dir, "window.f32"))
	for i, w := range win {
		if math.Abs(f.window[i]-float64(w)) > 1e-6 {
			t.Fatalf("window[%d] = %v, Essentia %v", i, f.window[i], w)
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
	n := (len(audio)-frameSize)/hopSize + 1
	if n*melBands != len(want) {
		t.Fatalf("%d frames, Essentia %d", n, len(want)/melBands)
	}
	got := make([]float32, len(want))
	for k := range n {
		f.frame(audio[k*hopSize:k*hopSize+frameSize], got[k*melBands:(k+1)*melBands])
	}
	d, at := maxDiff(got, want)
	t.Logf("frames: worst difference %.2g at frame %d band %d (%v)", d, at/melBands, at%melBands, want[at])
	if d > 1e-3 {
		t.Errorf("frames differ by %v", d)
	}
}

func TestModelMatchesOnnxRuntime(t *testing.T) {
	root := refDir(t)
	a, err := LoadAnalyzer(filepath.Join(root, ModelFile), filepath.Join(root, HeadFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, clip := range []string{"song", "talk"} {
		dir := filepath.Join(root, clip)
		if _, err := os.Stat(dir); clip != "song" && err != nil {
			continue
		}
		t.Run(clip, func(t *testing.T) { matchOnnxRuntime(t, a, dir) })
	}
}

func matchOnnxRuntime(t *testing.T, a *Analyzer, dir string) {
	frames := readF32(t, filepath.Join(dir, "frames.f32"))
	emb := readF32(t, filepath.Join(dir, "emb.f32"))
	voice := readF32(t, filepath.Join(dir, "voice.f32"))
	speech := readF32(t, filepath.Join(dir, "speech.f32"))
	w, err := a.worker()
	if err != nil {
		t.Fatal(err)
	}
	patch := func(i int) []float32 {
		return frames[i*PatchFrames*melBands : (i+1)*PatchFrames*melBands]
	}
	for i := range 4 {
		e, _, err := w.embed(patch(i))
		if err != nil {
			t.Fatal(err)
		}
		d, at := maxDiff(e, emb[i*1280:(i+1)*1280])
		t.Logf("patch %d embeddings: worst difference %.2g at %d (%v)", i, d, at, emb[i*1280+at])
		if d > 1e-3 {
			t.Errorf("patch %d embeddings differ by %v", i, d)
		}
	}
	began := time.Now()
	var worst, worstSpeech, mean float64
	for i := range voice {
		v, sp, err := w.patch(patch(i))
		if err != nil {
			t.Fatal(err)
		}
		worst = max(worst, math.Abs(float64(v-voice[i])))
		worstSpeech = max(worstSpeech, math.Abs(float64(sp-speech[i])))
		mean += float64(sp) / float64(len(voice))
	}
	took := time.Since(began)
	t.Logf("%d patches in %v (%v each); voice: worst difference %.2g; talk (mean %.3f): worst difference %.2g",
		len(voice), took, took/time.Duration(len(voice)), worst, mean, worstSpeech)
	if worst > 1e-3 || worstSpeech > 1e-3 {
		t.Errorf("voice differs by %v, talk by %v", worst, worstSpeech)
	}
}
