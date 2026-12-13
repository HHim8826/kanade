package vocals

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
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

// tinyModels are stand-ins for the real ones with their inputs and outputs: YAMNet's embedding is
// the patch's mean (repeated), and the probability of a voice the sigmoid of that plus 3.605:
// silence (ln 0.01 in every band) scores sigmoid(-1), 0.269, a louder song more. No patch is
// likely speech, so no talk.
func tinyModels() (yamnet, head []byte) { return talkingModels(-10) }

// talkingModels are tinyModels whose YAMNet classes, Speech among them, are all sigmoid(bias).
func talkingModels(bias float32) (yamnet, head []byte) {
	yw := make([]float32, yamnetSize)
	for i := range yw {
		yw[i] = 1
	}
	yamnet = onnxModel([][]byte{ // as YAMNet begins and ends: Reshape, ... Squeeze
		onnxNode("Reshape", []string{"melspectrogram:0", "shape"}, []string{"r"}, nil),
		onnxNode("GlobalAveragePool", []string{"r"}, []string{"p"}, nil),
		onnxNode("Squeeze", []string{"p", "axes"}, []string{"s"}, nil),
		onnxNode("MatMul", []string{"s", "w"}, []string{"embeddings:0"}, nil),
		onnxNode("MatMul", []string{"s", "none"}, []string{"z"}, nil),
		onnxNode("Add", []string{"z", "talk"}, []string{"l"}, nil),
		onnxNode("Sigmoid", []string{"l"}, []string{"activations:0"}, nil),
	}, []onnxConst{{"shape", []int{4}, []float32{-1, 1, YamPatch, yamBands}}, {"axes", []int{2}, []float32{2, 3}},
		{"w", []int{1, yamnetSize}, yw}, {"none", []int{1, 521}, make([]float32, 521)}, {"talk", []int{1}, []float32{bias}}},
		[]string{"melspectrogram:0"}, []string{"embeddings:0", "activations:0"})
	dense := make([]float32, yamnetSize*2)
	for i := range yamnetSize {
		dense[i*2+1] = 1.0 / yamnetSize
	}
	head = onnxModel([][]byte{
		onnxNode("MatMul", []string{"embeddings", "dense"}, []string{"m"}, nil),
		onnxNode("Add", []string{"m", "bias"}, []string{"l"}, nil),
		onnxNode("Softmax", []string{"l"}, []string{"activations"}, nil),
	}, []onnxConst{{"dense", []int{yamnetSize, 2}, dense}, {"bias", []int{2}, []float32{0, 3.60517}}},
		[]string{"embeddings"}, []string{"activations"})
	return yamnet, head
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// useTinyModels has Files name the tiny models, served by a test server; it counts the downloads.
func useTinyModels(t *testing.T) (*httptest.Server, *int) {
	t.Helper()
	yamnet, head := tinyModels()
	files := map[string][]byte{"/yamnet.onnx": yamnet, "/head.onnx": head}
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
	}{{YamnetFile, "/yamnet.onnx", yamnet}, {YamnetHeadFile, "/head.onnx", head}} {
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
// probability of speech come with the voice score, from the same patches.
func TestAnalyzeTalk(t *testing.T) {
	for _, c := range []struct {
		bias         float32
		talk, speech float64
	}{{-10, 0, 0.0000454}, {10, 1, 0.9999546}, {-0.1, 0, 0.4750}, {0.1, 1, 0.5250}} { // sigmoid(bias)
		yamnet, head := talkingModels(c.bias)
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "y.onnx"), yamnet, 0o600)
		os.WriteFile(filepath.Join(dir, "h.onnx"), head, 0o600)
		a, err := LoadAnalyzer(filepath.Join(dir, "y.onnx"), filepath.Join(dir, "h.onnx"))
		if err != nil {
			t.Fatal(err)
		}
		silence := make([]byte, 4*SampleRate*10) // ten seconds: ten patches
		sc, err := a.Analyze(context.Background(), bytes.NewReader(silence), 10, 2)
		if err != nil {
			t.Fatal(err)
		}
		if sc.Patches != 10 || sc.Talk != c.talk || math.Abs(sc.Speech-c.speech) > 1e-3 || math.Abs(sc.Voice-0.269) > 1e-3 {
			t.Errorf("bias %v: %+v, want talk %v, speech %v", c.bias, sc, c.talk, c.speech)
		}
	}
}

// After an update that adds a model, the detection that was on downloads it at its first scan (the
// model no longer used deleted), then scans again: the scores of the model before go by the
// thresholds set for it until the file is analyzed again.
func TestUpdateToNewModel(t *testing.T) {
	_, downloads := useTinyModels(t)
	s, lib, _, add := setup(t)
	ctx := context.Background()
	sung := add("a.flac", "r1", "music", testdata(t, "tone.flac"))
	for k, v := range map[string]string{keyOn: "on", keyEarlierLo: "0.25", keyEarlierHi: "0.5"} {
		db.SetSetting(ctx, s.DB, k, v)
	}
	if err := lib.SetVocals(ctx, sung, library.VocalScore{Voice: 0.55, Share: 0.5}, EarlierModel); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(s.Dir, 0o700)
	for _, f := range earlierFiles {
		os.WriteFile(s.path(f), []byte("a model before"), 0o600)
	}
	s.Apply(ctx)
	track := func() *library.TrackVocals {
		t.Helper()
		var id int64
		s.DB.QueryRow(`SELECT track_id FROM track_assets WHERE asset_id = ?`, sung).Scan(&id)
		v, err := lib.TrackVocals(ctx, id)
		if err != nil || v == nil {
			t.Fatal(v, err)
		}
		return v
	}
	if v := track(); v.Class != library.VocalsYes || !v.Earlier { // 0.55 is sung by the earlier thresholds, not by 0.92
		t.Errorf("before: %+v", v)
	}
	firstScan = 10 * time.Millisecond
	t.Cleanup(func() { firstScan = time.Minute })
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go s.Run(ctx)
	waitFor(t, "download and scan", func() bool {
		k, _ := lib.VocalsKnown(context.Background(), sung, ModelName)
		return s.Have() && k
	})
	for _, f := range earlierFiles {
		if _, err := os.Stat(s.path(f)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the model before: %v", err)
		}
	}
	if *downloads != 2 {
		t.Errorf("%d downloads", *downloads)
	}
	if v := track(); v.Earlier || v.Voice == nil || *v.Voice == 0.55 {
		t.Errorf("after: %+v", v)
	}
}

// After an update that drops a model, with the ones kept there, the detection that was on deletes
// it at its first scan and analyzes again what it helped score; nothing is downloaded. A score of
// the model between (YAMNet's voice, Discogs-EffNet's talk) goes by the thresholds of now meanwhile.
func TestUpdateDropsModel(t *testing.T) {
	_, downloads := useTinyModels(t)
	s, lib, _, add := setup(t)
	ctx := context.Background()
	yamnet, head := tinyModels()
	os.MkdirAll(s.Dir, 0o700)
	os.WriteFile(s.path(YamnetFile), yamnet, 0o600)
	os.WriteFile(s.path(YamnetHeadFile), head, 0o600)
	for _, f := range earlierFiles {
		os.WriteFile(s.path(f), []byte("a model before"), 0o600)
	}
	const between = "audioset-yamnet-1+voice_instrumental-1:p90;discogs-effnet-1:talk"
	sung := add("a.flac", "r1", "music", testdata(t, "tone.flac"))
	if err := lib.SetVocals(ctx, sung, library.VocalScore{Voice: 0.95, Share: 0.9, Speech: 0.3, Talk: 0.4}, between); err != nil {
		t.Fatal(err)
	}
	db.SetSetting(ctx, s.DB, keyOn, "on")
	s.Apply(ctx)
	var id int64
	s.DB.QueryRow(`SELECT track_id FROM track_assets WHERE asset_id = ?`, sung).Scan(&id)
	if v, _ := lib.TrackVocals(ctx, id); v == nil || v.Class != library.VocalsTalk || v.Earlier {
		t.Errorf("before: %+v", v)
	}
	firstScan = 10 * time.Millisecond
	t.Cleanup(func() { firstScan = time.Minute })
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go s.Run(ctx)
	waitFor(t, "scan", func() bool {
		k, _ := lib.VocalsKnown(context.Background(), sung, ModelName)
		return k
	})
	for _, f := range earlierFiles {
		if _, err := os.Stat(s.path(f)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the model before: %v", err)
		}
	}
	if *downloads != 0 {
		t.Errorf("%d downloads", *downloads)
	}
	if v, _ := lib.TrackVocals(context.Background(), id); v == nil || v.Class == library.VocalsTalk || v.Talk == nil || *v.Talk != 0 {
		t.Errorf("after: %+v", v)
	}
}

// A file the model could not analyze keeps the score the model before gave it, and its thresholds.
func TestFailedKeepsEarlierScore(t *testing.T) {
	s, lib, _, add := setup(t)
	ctx := context.Background()
	a := add("a.flac", "r1", "music", []byte("not audio"))
	lib.SetVocals(ctx, a, library.VocalScore{Voice: 0.1, Share: 0.1}, EarlierModel)
	if err := lib.VocalsFailed(ctx, a, "broken", ModelName); err != nil {
		t.Fatal(err)
	}
	var model string
	var voice sql.NullFloat64
	s.DB.QueryRow(`SELECT model, voice FROM vocals WHERE asset_id = ?`, a).Scan(&model, &voice)
	if model != EarlierModel || voice.Float64 != 0.1 {
		t.Errorf("kept %s %v", model, voice)
	}
	if list, _ := lib.Unanalyzed(ctx, 0, 10, false, ModelName); len(list) != 1 {
		t.Errorf("not tried again: %+v", list)
	}
	b := add("b.flac", "r2", "music", []byte("not audio"))
	lib.VocalsFailed(ctx, b, "broken", ModelName)
	if k, _ := lib.VocalsKnown(ctx, b, ModelName); !k {
		t.Error("a file never scored is not recorded as failed")
	}
}

// A file replaced where it is by other bytes of its size (review #307: as playing refuses it) is not
// analyzed as the song's, nor failed: the bytes read are checked to be the file the library took in,
// streamed or copied first (MP4). Put back, the file is analyzed.
func TestScanFileReplaced(t *testing.T) {
	useTinyModels(t)
	s, lib, src, _ := setup(t)
	ctx := context.Background()
	add := func(name, ref string, data []byte) int64 {
		t.Helper()
		sum := sha256.Sum256(data)
		a, err := lib.CreateAsset(ctx, library.Asset{SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data)), Format: filepath.Ext(name)[1:], Codec: "x", DurationMS: 3000})
		if err != nil {
			t.Fatal(err)
		}
		if err := lib.MarkVerified(ctx, a.ID, ref); err != nil {
			t.Fatal(err)
		}
		if _, err := lib.Publish(ctx, a.ID, library.EntryInput{Title: name, Artist: "A", Album: "Album"}); err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	flac, m4a := testdata(t, "tone.flac"), testdata(t, "tone.m4a")
	streamed, copied := add("s.flac", "r1", flac), add("c.m4a", "r2", m4a)
	other := func(b []byte) []byte {
		o := bytes.Clone(b)
		o[len(o)/2] ^= 0xff
		return o
	}
	src.files["r1"], src.files["r2"] = other(flac), other(m4a)
	c := s.Config(ctx)
	c.On = true
	if err := s.SetConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "download and scan", func() bool {
		return s.Have() && !s.State().Running && s.State().Done+s.State().Failed > 0
	})
	if st := s.State(); st.Done != 0 || st.Failed != 2 || st.Reason != "changed" {
		t.Fatalf("scan of other bytes = %+v", st)
	}
	for _, a := range []int64{streamed, copied} {
		if k, _ := lib.VocalsKnown(ctx, a, ModelName); k {
			t.Errorf("asset %d: other bytes analyzed as its, or failed", a)
		}
	}
	src.files["r1"], src.files["r2"] = flac, m4a
	if err := s.Scan(false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "scan", func() bool { return !s.State().Running })
	if st := s.State(); st.Done != 2 || st.Failed != 0 {
		t.Fatalf("scan of the files put back = %+v", st)
	}
}
