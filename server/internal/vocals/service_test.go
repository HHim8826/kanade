package vocals

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/ffmpeg"
	"github.com/HHim8826/kanade/server/internal/library"
	"github.com/HHim8826/kanade/server/internal/storage"
)

// tinyModels are stand-ins for the real ones with their inputs and outputs: the embedding is the
// patch's mean (repeated), and the probability of a voice the sigmoid of that less one: silence
// scores 0.269, a louder song more.
func tinyModels() (effnet, head []byte) { return talkingModels(-10) }

// talkingModels are tinyModels whose styles, talk among them, are all sigmoid(mean + bias).
func talkingModels(bias float32) (effnet, head []byte) {
	w := make([]float32, embedSize)
	for i := range w {
		w[i] = 1
	}
	effnet = onnxModel([][]byte{
		onnxNode("Unsqueeze", []string{"melspectrogram"}, []string{"u"}, map[string]any{"axes": []int64{1}}),
		onnxNode("GlobalAveragePool", []string{"u"}, []string{"p"}, nil),
		onnxNode("Flatten", []string{"p"}, []string{"f"}, map[string]any{"axis": int64(1)}),
		onnxNode("Gemm", []string{"f", "w", "b"}, []string{"g"}, map[string]any{"transB": int64(1)}),
		onnxNode("Identity", []string{"g"}, []string{"embeddings"}, nil),
		onnxNode("Add", []string{"g", "quiet"}, []string{"q"}, nil),
		onnxNode("Sigmoid", []string{"q"}, []string{"activations"}, nil), // tinyModels: no style likely, no talk
	}, []onnxConst{{"w", []int{embedSize, 1}, w}, {"b", []int{embedSize}, make([]float32, embedSize)}, {"quiet", []int{1}, []float32{bias}}},
		[]string{"melspectrogram"}, []string{"activations", "embeddings"})
	dense := make([]float32, embedSize*2)
	for i := range embedSize {
		dense[i*2+1] = 1.0 / embedSize
	}
	head = onnxModel([][]byte{
		onnxNode("MatMul", []string{"embeddings", "dense"}, []string{"m"}, nil),
		onnxNode("Add", []string{"m", "bias"}, []string{"l"}, nil),
		onnxNode("Softmax", []string{"l"}, []string{"activations"}, nil),
	}, []onnxConst{{"dense", []int{embedSize, 2}, dense}, {"bias", []int{2}, []float32{1, 0}}},
		[]string{"embeddings"}, []string{"activations"})
	return effnet, head
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// useTinyModels has Files name the tiny models, served by a test server; it counts the downloads.
func useTinyModels(t *testing.T) (*httptest.Server, *int) {
	t.Helper()
	effnet, head := tinyModels()
	files := map[string][]byte{"/effnet.onnx": effnet, "/head.onnx": head}
	n := new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		*n++
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	saved := Files
	t.Cleanup(func() { Files = saved })
	Files = Files[:0:0]
	for _, f := range []struct {
		name, path string
		b          []byte
	}{{ModelFile, "/effnet.onnx", effnet}, {HeadFile, "/head.onnx", head}} {
		Files = append(Files, struct {
			Name, URL, SHA256 string
			Size              int64
		}{f.name, srv.URL + f.path, sum(f.b), int64(len(f.b))})
	}
	return srv, n
}

type source struct {
	files  map[string][]byte
	broken map[string]bool
	errs   map[string]error // what opening the file fails with
}

type halfway struct{ r io.Reader }

func (h halfway) Read(p []byte) (int, error) {
	n, err := h.r.Read(p)
	if err == io.EOF {
		return n, errors.New("connection reset")
	}
	return n, err
}

func (s *source) OpenRange(_ context.Context, id string, _, _ int64) (*http.Response, error) {
	if err := s.errs[id]; err != nil {
		return nil, err
	}
	b, ok := s.files[id]
	if !ok {
		return nil, errors.New("no such file")
	}
	var body io.Reader = bytes.NewReader(b)
	if s.broken[id] {
		body = halfway{bytes.NewReader(b[:len(b)/2])}
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
}

func testdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "media", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func setup(t *testing.T) (*Service, *library.Store, *source, func(name, ref, kind string, data []byte) int64) {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	ff := ffmpeg.Find(filepath.Join(filepath.Dir(file), "..", "..", "..", "var"))
	if ff == nil {
		t.Skip("no ffmpeg")
	}
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	t.Cleanup(func() { library.SetVocalThresholds(library.DefaultVocalThresholds) })
	lib := library.New(d)
	src := &source{files: map[string][]byte{}, broken: map[string]bool{}, errs: map[string]error{}}
	add := func(name, ref, kind string, data []byte) int64 {
		t.Helper()
		ctx := context.Background()
		a, err := lib.CreateAsset(ctx, library.Asset{SHA256: name, Size: int64(len(data)), Format: filepath.Ext(name)[1:], Codec: "x", DurationMS: 3000})
		if err != nil {
			t.Fatal(err)
		}
		if err := lib.MarkVerified(ctx, a.ID, ref); err != nil {
			t.Fatal(err)
		}
		if _, err := lib.Publish(ctx, a.ID, library.EntryInput{Title: name, Artist: "A", Album: "Album", Kind: kind}); err != nil {
			t.Fatal(err)
		}
		src.files[ref] = data
		return a.ID
	}
	s := &Service{Lib: lib, DB: d, FF: ff, Source: src, Temp: t.TempDir(), Dir: filepath.Join(t.TempDir(), "models"),
		Client: http.DefaultClient, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return s, lib, src, add
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatalf("%s: timed out", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Turned on, the detection downloads its models (checked against their SHA-256) and scans the
// library: songs of music from the source or the cache; a file FFmpeg cannot read, or a song too
// short, is recorded as failed; one the source stopped sending is not, so a later scan tries it
// again. Talks are left out.
func TestScanAfterDownload(t *testing.T) {
	_, downloads := useTinyModels(t)
	s, lib, src, add := setup(t)
	ctx := context.Background()
	flac := add("a.flac", "r1", "", testdata(t, "tone.flac"))
	mp3 := add("b.mp3", "r2", "", testdata(t, "tone-cbr.mp3"))
	bad := add("c.flac", "r3", "", []byte("this is no audio file at all"))
	cut := add("d.flac", "r4", "", testdata(t, "tone.flac"))
	src.broken["r4"] = true
	cached := add("e.ogg", "r5", "", testdata(t, "tone.ogg"))
	delete(src.files, "r5") // only in the cache
	talk := add("f.flac", "r6", "spoken", testdata(t, "tone.flac"))
	oggPath, _ := filepath.Abs(filepath.Join("..", "media", "testdata", "tone.ogg"))
	s.Hold = func(ref, sha string) (string, func(), bool) {
		if ref == "r5" && sha == "e.ogg" {
			return oggPath, func() {}, true
		}
		return "", nil, false
	}
	if err := s.Scan(false); err == nil {
		t.Fatal("a scan started without the models")
	}
	c := s.Config(ctx)
	c.On = true
	if err := s.SetConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "download and scan", func() bool {
		d := s.DownloadState()
		return d != nil && !d.Running && s.Have() && !s.State().Running && s.State().Done+s.State().Failed > 0
	})
	if d := s.DownloadState(); d.Error != "" || d.Got != d.Size || *downloads != 2 {
		t.Fatalf("download: %+v, %d files", d, *downloads)
	}
	st := s.State()
	if st.Done != 3 || st.Failed != 2 || st.Reason != "drive" {
		t.Errorf("scan: %+v, want 3 analyzed, 2 failed (one cut short)", st)
	}
	scored := func(asset int64) (known bool, voice float64) {
		t.Helper()
		var v *float64
		s.DB.QueryRow(`SELECT voice FROM vocals WHERE asset_id = ?`, asset).Scan(&v)
		k, _ := lib.VocalsKnown(ctx, asset, ModelName)
		if v != nil {
			voice = *v
		}
		return k, voice
	}
	for _, a := range []int64{flac, mp3, cached} {
		if k, v := scored(a); !k || v <= 0.27 || v >= 1 { // silence scores sigmoid(-1), 0.269
			t.Errorf("asset %d: known %v, voice %v", a, k, v)
		}
	}
	if k, v := scored(bad); !k || v != 0 {
		t.Errorf("the file that is no audio: known %v, voice %v", k, v)
	}
	if k, _ := scored(cut); k {
		t.Error("a file cut short was recorded")
	}
	if k, _ := scored(talk); k {
		t.Error("a talk was analyzed")
	}
	// Another scan tries only the one cut short; asked, also the failed.
	delete(src.broken, "r4")
	if err := s.Scan(false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second scan", func() bool { return !s.State().Running })
	if st := s.State(); st.Done != 1 || st.Failed != 0 {
		t.Errorf("second scan: %+v", st)
	}
	if err := s.Scan(true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "third scan", func() bool { return !s.State().Running })
	if st := s.State(); st.Done != 0 || st.Failed != 1 {
		t.Errorf("failed again: %+v", st)
	}
	// Downloaded once; turned off and the files removed, what was found stays.
	if err := s.SetConfig(ctx, c); err != nil || *downloads != 2 {
		t.Errorf("turned on again: %v, %d downloads", err, *downloads)
	}
	waitFor(t, "scan when turned on again", func() bool { return !s.State().Running })
	if err := s.Remove(); err != nil || s.Have() {
		t.Fatalf("remove: %v, have %v", err, s.Have())
	}
	if k, _ := scored(flac); !k {
		t.Error("results went with the model files")
	}
}

// A file not there fails alone: the scan goes on with the others, and tries it again the next time.
// A location that cannot be read is given up for the scan, and only it (review #285).
func TestScanGoesOnPastMissingFiles(t *testing.T) {
	useTinyModels(t)
	s, lib, src, add := setup(t)
	ctx := context.Background()
	s.Fetch()
	waitFor(t, "download", func() bool { return s.Have() })
	tone := testdata(t, "tone.flac")
	folder := storage.Ref(storage.KindLocal, 1, "a.flac")
	missing := add("a.flac", folder, "", tone)
	var s3 []int64
	for _, n := range []string{"b", "c"} {
		s3 = append(s3, add(n+".flac", storage.Ref(storage.KindS3, 2, n+".flac"), "", tone))
	}
	locked := []string{storage.Ref(storage.KindS3, 3, "d.flac"), storage.Ref(storage.KindS3, 3, "e.flac")}
	for i, ref := range locked {
		add(string(rune('d'+i))+".flac", ref, "", tone)
	}
	s3 = append(s3, add("f.flac", storage.Ref(storage.KindS3, 2, "f.flac"), "", tone))
	src.errs[folder] = &storage.Error{Store: "folder", Err: storage.ErrNotFound}
	for _, ref := range locked {
		src.errs[ref] = &storage.Error{Store: "s3", Err: storage.ErrAuth}
	}
	scan := func(what string, done, failed int, reason string) {
		t.Helper()
		if err := s.Scan(false); err != nil {
			t.Fatal(err)
		}
		waitFor(t, what, func() bool { return !s.State().Running })
		if st := s.State(); st.Done != done || st.Failed != failed || st.Reason != reason {
			t.Fatalf("%s: %+v, want %d analyzed, %d failed, %q", what, st, done, failed, reason)
		}
	}
	// The second of the location that refused is not tried; what it says wins over a file not there.
	scan("first scan", 3, 2, "store_auth")
	for _, a := range s3 {
		if k, _ := lib.VocalsKnown(ctx, a, ModelName); !k {
			t.Errorf("asset %d not analyzed", a)
		}
	}
	scan("the file still not there", 0, 2, "store_auth")
	delete(src.errs, locked[0])
	delete(src.errs, locked[1])
	scan("the location back", 2, 1, "gone")
	delete(src.errs, folder)
	scan("the file back", 1, 0, "")
	if k, _ := lib.VocalsKnown(ctx, missing, ModelName); !k {
		t.Error("the file back is not analyzed")
	}
}

// A file playing cached whole is analyzed from there, once, while the detection is on.
func TestCachedIsAnalyzed(t *testing.T) {
	useTinyModels(t)
	s, lib, src, add := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	flac := add("a.flac", "r1", "", testdata(t, "tone.flac"))
	delete(src.files, "r1")
	path, _ := filepath.Abs(filepath.Join("..", "media", "testdata", "tone.flac"))
	holds := 0
	s.Hold = func(ref, sha string) (string, func(), bool) {
		holds++
		return path, func() {}, ref == "r1"
	}
	firstScan = time.Hour
	t.Cleanup(func() { firstScan = time.Minute })
	go s.Run(ctx)
	s.Cached("r1") // off: nothing
	time.Sleep(100 * time.Millisecond)
	if holds != 0 {
		t.Fatal("analyzed while off")
	}
	c := s.Config(ctx)
	c.On, c.Threads, c.Lo, c.Hi = true, 1, 0.2, 0.9
	if err := s.SetConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	// the download done, then its scan: in between, nothing runs (as TestScan waits)
	waitFor(t, "download and scan", func() bool {
		st := s.State()
		return s.Have() && !st.Running && st.Done+st.Failed > 0
	})
	if got := s.Config(ctx); got != c {
		t.Errorf("settings %+v, want %+v", got, c)
	}
	if k, _ := lib.VocalsKnown(ctx, flac, ModelName); !k {
		t.Fatal("the scan did not analyze the cached file")
	}
	holds = 0
	s.Cached("r1") // analyzed already: left alone
	time.Sleep(100 * time.Millisecond)
	if holds != 0 {
		t.Error("analyzed twice")
	}
	for _, bad := range []Config{{Threads: 0, Lo: 0.3, Hi: 0.6}, {Threads: 1, Lo: 0.7, Hi: 0.6}, {Threads: 1, Lo: -1, Hi: 0.6}} {
		if err := s.SetConfig(ctx, bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

// A model file that is not the one expected is not kept.
func TestDownloadChecked(t *testing.T) {
	srv, _ := useTinyModels(t)
	s, _, _, _ := setup(t)
	Files[1].SHA256 = strings.Repeat("0", 64)
	s.Fetch()
	waitFor(t, "download", func() bool { d := s.DownloadState(); return d != nil && !d.Running })
	if d := s.DownloadState(); !strings.Contains(d.Error, "not the one expected") || s.Have() {
		t.Errorf("download of a wrong file: %+v", d)
	}
	Files[1].URL = srv.URL + "/gone"
	s.Fetch()
	waitFor(t, "download", func() bool { d := s.DownloadState(); return d != nil && !d.Running })
	if d := s.DownloadState(); !strings.Contains(d.Error, "404") {
		t.Errorf("download of a file not there: %+v", d)
	}
}

// A song is heard patch by patch: the share of patches sounding like talk (TalkPatch) and the mean
// probability of talk come with the voice score.
func TestAnalyzeTalk(t *testing.T) {
	for _, c := range []struct {
		bias         float32
		talk, speech float64
	}{{-10, 0, 0.0000454}, {10, 1, 0.9999546}, {-1.5, 0, 0.1824}, {-1.3, 1, 0.2142}} { // silence: sigmoid(bias)
		effnet, head := talkingModels(c.bias)
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "e.onnx"), effnet, 0o600)
		os.WriteFile(filepath.Join(dir, "h.onnx"), head, 0o600)
		a, err := LoadAnalyzer(filepath.Join(dir, "e.onnx"), filepath.Join(dir, "h.onnx"))
		if err != nil {
			t.Fatal(err)
		}
		silence := make([]byte, 4*SampleRate*10) // ten seconds: four patches
		sc, err := a.Analyze(context.Background(), bytes.NewReader(silence), 10, PatchFrames, 2)
		if err != nil {
			t.Fatal(err)
		}
		if sc.Patches != 4 || sc.Talk != c.talk || math.Abs(sc.Speech-c.speech) > 1e-3 {
			t.Errorf("bias %v: %+v, want talk %v, speech %v", c.bias, sc, c.talk, c.speech)
		}
	}
}
