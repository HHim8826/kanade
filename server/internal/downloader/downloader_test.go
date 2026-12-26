package downloader

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/gdrive"
	"github.com/HHim8826/kanade/server/internal/importer"
	"github.com/HHim8826/kanade/server/internal/library"
)

// bencode encodes the subset of types a .torrent needs.
func bencode(w *bytes.Buffer, v any) {
	switch x := v.(type) {
	case int:
		fmt.Fprintf(w, "i%de", x)
	case string:
		fmt.Fprintf(w, "%d:%s", len(x), x)
	case []byte:
		fmt.Fprintf(w, "%d:", len(x))
		w.Write(x)
	case []any:
		w.WriteByte('l')
		for _, e := range x {
			bencode(w, e)
		}
		w.WriteByte('e')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		w.WriteByte('d')
		for _, k := range keys {
			bencode(w, k)
			bencode(w, x[k])
		}
		w.WriteByte('e')
	}
}

// makeTorrent builds a multi-file torrent of dir/name whose only source is a web seed (BEP 19).
func makeTorrent(t *testing.T, dir, name, webseed string, files []string) []byte {
	t.Helper()
	data := make([][]byte, len(files))
	for i, f := range files {
		var err error
		if data[i], err = os.ReadFile(filepath.Join(dir, name, f)); err != nil {
			t.Fatal(err)
		}
	}
	return torrentOf(name, webseed, files, data)
}

// torrentOf is makeTorrent for files given by what is in them: their names may be longer than a
// file's can be here.
func torrentOf(name, webseed string, files []string, data [][]byte) []byte {
	const pieceLen = 32 << 10
	var all bytes.Buffer
	var list []any
	for i, f := range files {
		all.Write(data[i])
		var parts []any
		for _, p := range strings.Split(f, "/") {
			parts = append(parts, p)
		}
		list = append(list, map[string]any{"length": len(data[i]), "path": parts})
	}
	var pieces bytes.Buffer
	for b := all.Bytes(); len(b) > 0; {
		n := min(pieceLen, len(b))
		sum := sha1.Sum(b[:n])
		pieces.Write(sum[:])
		b = b[n:]
	}
	var out bytes.Buffer
	bencode(&out, map[string]any{
		"url-list": webseed,
		"info":     map[string]any{"name": name, "piece length": pieceLen, "pieces": pieces.Bytes(), "files": list},
	})
	return out.Bytes()
}

type localDrive struct{ uploads int }

func (l *localDrive) Folder(_ context.Context, p string) (string, error) { return p, nil }
func (l *localDrive) Upload(_ context.Context, u gdrive.Upload) (gdrive.File, error) {
	data, err := os.ReadFile(u.Path)
	if err != nil {
		return gdrive.File{}, err
	}
	l.uploads++
	sum := sha256.Sum256(data)
	return gdrive.File{ID: fmt.Sprintf("f%d", l.uploads), SHA256Checksum: hex.EncodeToString(sum[:])}, nil
}

func aria2Path(t *testing.T) string {
	p := os.Getenv("KANADE_ARIA2")
	if p == "" {
		p = os.Getenv("SER1KA_ARIA2")
	}
	if p == "" {
		p = "/data/music-platform/tools/aria2/aria2c"
	}
	if _, err := os.Stat(p); err != nil {
		t.Skip("aria2c not available")
	}
	return p
}

func waitFor(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestTorrentToLibrary(t *testing.T) {
	t.Parallel()
	bin := aria2Path(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tmp := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	// Content served over HTTP as the web seed.
	content := filepath.Join(tmp, "web")
	album := filepath.Join(content, "Album")
	os.MkdirAll(album, 0o755)
	for src, dst := range map[string]string{"tone.flac": "01 tone.flac", "tone-cbr.mp3": "02 tone.mp3", "cover.png": "cover.png"} {
		data, err := os.ReadFile(filepath.Join("../media/testdata", src))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(album, dst), data, 0o644)
	}
	os.WriteFile(filepath.Join(album, "bonus.mkv"), bytes.Repeat([]byte{7}, 100<<10), 0o644)
	web := httptest.NewServer(http.FileServer(http.Dir(content)))
	defer web.Close()
	torrent := makeTorrent(t, content, "Album", web.URL+"/", []string{"01 tone.flac", "02 tone.mp3", "bonus.mkv", "cover.png"})

	d, err := db.Open(ctx, filepath.Join(tmp, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	lib := library.New(d)
	drive := &localDrive{}
	imp := importer.New(d, lib, drive, filepath.Join(tmp, "staging"), log)
	for _, sub := range []string{"aria2", "downloads", "staging"} {
		os.MkdirAll(filepath.Join(tmp, sub), 0o700)
	}
	aria, err := NewAria2(bin, filepath.Join(tmp, "aria2"), filepath.Join(tmp, "downloads"), log)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(d, aria, imp, filepath.Join(tmp, "downloads"), 2<<30, 0, log)
	go imp.Run(ctx)
	ariaDone := make(chan struct{})
	go func() { aria.Run(ctx); close(ariaDone) }()
	defer func() { cancel(); <-ariaDone }() // reap aria2 before the test ends
	go svc.Run(ctx)
	waitFor(t, "aria2", 10*time.Second, aria.Ready)

	id, err := svc.Add(ctx, "", torrent, false)
	if err != nil {
		t.Fatal(err)
	}
	var v *View
	waitFor(t, "file list", 20*time.Second, func() bool {
		v, _ = svc.Get(ctx, id)
		return v != nil && v.State == StateSelecting
	})
	if v.Name != "Album" || len(v.Files) != 4 {
		t.Fatalf("download = %+v", v)
	}
	var pick []int
	for _, f := range v.Files {
		if (f.Path == "Album/bonus.mkv") == f.Suggested {
			t.Fatalf("suggestion for %s = %v", f.Path, f.Suggested)
		}
		if f.Suggested {
			pick = append(pick, f.Index)
		}
	}

	if err := svc.Select(ctx, id, pick); err != nil {
		t.Fatal(err)
	}

	waitFor(t, "download and import", 60*time.Second, func() bool {
		v, _ = svc.Get(ctx, id)
		if v.State == StateFailed {
			t.Fatalf("download failed: %s", v.Error)
		}
		if v.ImportBatchID == 0 {
			return false
		}
		b, _ := imp.Batch(ctx, v.ImportBatchID)
		return b != nil && b.State == "done"
	})
	if v.State != StateSeeding && v.State != StateCompleted {
		t.Fatalf("state after download = %s", v.State)
	}
	// An unselected file can still receive the pieces it shares with selected neighbours
	// (P0 §4). It must stay a sparse fragment, never a full download.
	if st, err := os.Stat(filepath.Join(tmp, "downloads", fmt.Sprint(id), "Album", "bonus.mkv")); err == nil {
		onDisk := st.Sys().(*syscall.Stat_t).Blocks * 512
		t.Logf("unselected bonus.mkv: %d of %d bytes on disk", onDisk, st.Size())
		if onDisk > 2*(32<<10) {
			t.Fatalf("unselected video occupies %d bytes, more than its two boundary pieces", onDisk)
		}
	}
	if tracks, _ := lib.Tracks(ctx, 10, 0, ""); len(tracks) != 2 {
		t.Fatalf("library tracks = %d, want 2", len(tracks))
	}

	if err := svc.Cancel(ctx, id); err != nil && v.State == StateSeeding {
		t.Fatal(err)
	}
	waitFor(t, "files removed after seeding stopped", 10*time.Second, func() bool {
		v, _ = svc.Get(ctx, id)
		return v.FilesRemoved
	})
	if _, err := os.Stat(filepath.Join(tmp, "downloads", fmt.Sprint(id))); !os.IsNotExist(err) {
		t.Fatal("download folder still exists")
	}
}

func TestSuggestRules(t *testing.T) {
	files := []FileView{
		{Path: "A/01.flac", Length: 30 << 20},
		{Path: "A/a.cue", Length: 1 << 10},
		{Path: "A/BD/menu.m2ts", Length: 2 << 30},
		{Path: "A/info.nfo", Length: 4 << 10},
		{Path: "A/huge-readme.pdf", Length: 5 << 20},
		{Path: "A/BK/VTCL-1_01.png", Length: 200 << 20},
		{Path: "A/BK/VTCL-1_02.png", Length: 200 << 20},
	}
	suggest(files)
	want := []bool{true, true, false, true, false, true, false} // scans over 300 MB: only the _01 cover
	for i, f := range files {
		if f.Suggested != want[i] {
			t.Errorf("%s: suggested %v, want %v", f.Path, f.Suggested, want[i])
		}
	}
}

// Found in the real end-to-end run: a task waiting for file selection must survive an aria2
// restart with its GID, so that selecting files afterwards still works.
func TestSelectionSurvivesAria2Restart(t *testing.T) {
	t.Parallel()
	bin := aria2Path(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tmp := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	content := filepath.Join(tmp, "web")
	os.MkdirAll(filepath.Join(content, "One"), 0o755)
	data, _ := os.ReadFile("../media/testdata/tone.flac")
	os.WriteFile(filepath.Join(content, "One", "a.flac"), data, 0o644)
	web := httptest.NewServer(http.FileServer(http.Dir(content)))
	defer web.Close()
	torrent := makeTorrent(t, content, "One", web.URL+"/", []string{"a.flac"})

	d, _ := db.Open(ctx, filepath.Join(tmp, "db.sqlite"))
	defer d.Close()
	for _, sub := range []string{"aria2", "downloads", "staging"} {
		os.MkdirAll(filepath.Join(tmp, sub), 0o700)
	}
	imp := importer.New(d, library.New(d), &localDrive{}, filepath.Join(tmp, "staging"), log)
	aria, _ := NewAria2(bin, filepath.Join(tmp, "aria2"), filepath.Join(tmp, "downloads"), log)
	svc := NewService(d, aria, imp, filepath.Join(tmp, "downloads"), 2<<30, 0, log)
	go imp.Run(ctx)
	go svc.Run(ctx)

	ariaCtx, stopAria := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { aria.Run(ariaCtx); close(done) }()
	waitFor(t, "aria2", 10*time.Second, aria.Ready)
	id, err := svc.Add(ctx, "", torrent, false)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "file list", 20*time.Second, func() bool { v, _ := svc.Get(ctx, id); return v.State == StateSelecting })

	stopAria() // aria2 saves its session and exits
	<-done
	done2 := make(chan struct{})
	go func() { aria.Run(ctx); close(done2) }()
	defer func() { cancel(); <-done2 }()
	waitFor(t, "aria2 again", 10*time.Second, aria.Ready)

	if err := svc.Select(ctx, id, []int{1}); err != nil {
		t.Fatalf("select after restart: %v", err)
	}
	waitFor(t, "download after restart", 30*time.Second, func() bool {
		v, _ := svc.Get(ctx, id)
		if v.State == StateFailed {
			t.Fatalf("failed: %s", v.Error)
		}
		return v.State == StateSeeding || v.State == StateCompleted
	})
}

func TestAutoSelectTakesSuggestedFiles(t *testing.T) {
	t.Parallel()
	bin := aria2Path(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tmp := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	content := filepath.Join(tmp, "web")
	os.MkdirAll(filepath.Join(content, "Auto"), 0o755)
	data, _ := os.ReadFile("../media/testdata/tone.flac")
	os.WriteFile(filepath.Join(content, "Auto", "a.flac"), data, 0o644)
	os.WriteFile(filepath.Join(content, "Auto", "extra.mkv"), []byte("not music"), 0o644)
	web := httptest.NewServer(http.FileServer(http.Dir(content)))
	defer web.Close()
	torrent := makeTorrent(t, content, "Auto", web.URL+"/", []string{"a.flac", "extra.mkv"})

	d, _ := db.Open(ctx, filepath.Join(tmp, "db.sqlite"))
	defer d.Close()
	for _, sub := range []string{"aria2", "downloads", "staging"} {
		os.MkdirAll(filepath.Join(tmp, sub), 0o700)
	}
	imp := importer.New(d, library.New(d), &localDrive{}, filepath.Join(tmp, "staging"), log)
	aria, _ := NewAria2(bin, filepath.Join(tmp, "aria2"), filepath.Join(tmp, "downloads"), log)
	svc := NewService(d, aria, imp, filepath.Join(tmp, "downloads"), 2<<30, 0, log)
	go imp.Run(ctx)
	done := make(chan struct{})
	go func() { aria.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	go svc.Run(ctx)
	waitFor(t, "aria2", 10*time.Second, aria.Ready)

	id, err := svc.Add(ctx, "https://example.org/auto.torrent", torrent, true)
	if err != nil {
		t.Fatal(err)
	}
	var v *View
	waitFor(t, "download without a choice", 30*time.Second, func() bool {
		v, _ = svc.Get(ctx, id)
		if v.State == StateFailed {
			t.Fatalf("failed: %s", v.Error)
		}
		return v.State == StateSeeding || v.State == StateCompleted
	})
	if !v.AutoSelect || v.Source != "https://example.org/auto.torrent" {
		t.Fatalf("download %+v", v)
	}
	for _, f := range v.Files {
		if f.Selected != f.Suggested || (f.Path == "Auto/extra.mkv" && f.Selected) {
			t.Fatalf("file %+v", f)
		}
	}
}

// A pause for low disk that cannot be written is reported, not claimed, and while space is low the
// scheduler starts nothing, even a download whose pause was never recorded.
func TestDiskPauseWriteFailure(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d, _ := db.Open(ctx, filepath.Join(tmp, "db.sqlite"))
	defer d.Close()
	aria := &Aria2{RPC: &RPC{url: "http://127.0.0.1:1/jsonrpc", http: http.DefaultClient}} // unreachable: any call fails
	svc := NewService(d, aria, nil, filepath.Join(tmp, "downloads"), 2<<30, 0, log)
	if _, err := d.Exec(`INSERT INTO downloads (source, name, state, gid, dir, files, created_at, updated_at)
		VALUES ('test', 'q', 'queued', 'g1', ?, '[]', 0, 0)`, tmp); err != nil {
		t.Fatal(err)
	}
	d.Exec(`CREATE TRIGGER no_pause BEFORE UPDATE OF state ON downloads WHEN NEW.state = 'paused'
		BEGIN SELECT RAISE(FAIL, 'simulated write failure'); END`)
	svc.SetLowDisk(true)
	if n, err := svc.PauseForDisk(ctx); err == nil || n != 0 {
		t.Fatalf("pause reported %d, %v", n, err)
	}
	svc.tick(ctx)
	var state string
	d.QueryRow(`SELECT state FROM downloads`).Scan(&state)
	if state != StateQueued {
		t.Fatalf("started while the disk is low: %s", state)
	}
	// Once writes work again the pause is recorded, and resuming finds it.
	d.Exec(`DROP TRIGGER no_pause`)
	if n, err := svc.PauseForDisk(ctx); err != nil || n != 1 {
		t.Fatalf("pause: %d %v", n, err)
	}
	if n, _ := svc.DiskPaused(ctx); n != 1 {
		t.Fatalf("disk paused = %d", n)
	}
	svc.SetLowDisk(false)
	if n, err := svc.ResumeAfterDisk(ctx); err != nil || n != 1 {
		t.Fatalf("resume: %d %v", n, err)
	}
}

// A selection larger than the staging budget downloads in rounds: each is fetched, imported and
// cleared before the next; a file larger than the whole budget gets a round of its own (review #28).
func TestLargeSelectionDownloadsInRounds(t *testing.T) {
	t.Parallel()
	bin := aria2Path(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tmp := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	content := filepath.Join(tmp, "web")
	files := map[string]string{"A/01 tone.flac": "tone.flac", "A/02 tone.mp3": "tone-cbr.mp3", "A/cover.png": "cover.png",
		"B/03 hires.flac": "tone-hires.flac", "C/04 tone.ogg": "tone.ogg"}
	var names []string
	for dst, src := range files {
		data, _ := os.ReadFile(filepath.Join("../media/testdata", src))
		os.MkdirAll(filepath.Dir(filepath.Join(content, "Box", dst)), 0o755)
		os.WriteFile(filepath.Join(content, "Box", dst), data, 0o644)
		names = append(names, dst)
	}
	sort.Strings(names)
	web := httptest.NewServer(http.FileServer(http.Dir(content)))
	defer web.Close()
	torrent := makeTorrent(t, content, "Box", web.URL+"/", names)

	d, _ := db.Open(ctx, filepath.Join(tmp, "db.sqlite"))
	defer d.Close()
	lib := library.New(d)
	for _, sub := range []string{"aria2", "downloads", "staging"} {
		os.MkdirAll(filepath.Join(tmp, sub), 0o700)
	}
	imp := importer.New(d, lib, &localDrive{}, filepath.Join(tmp, "staging"), log)
	aria, _ := NewAria2(bin, filepath.Join(tmp, "aria2"), filepath.Join(tmp, "downloads"), log)
	svc := NewService(d, aria, imp, filepath.Join(tmp, "downloads"), 105_000, 0, log) // A fits (beside the saved torrents); A and C do not; B is bigger than the budget
	go imp.Run(ctx)
	ariaDone := make(chan struct{})
	go func() { aria.Run(ctx); close(ariaDone) }()
	defer func() { cancel(); <-ariaDone }()
	go svc.Run(ctx)
	waitFor(t, "aria2", 10*time.Second, aria.Ready)

	id, err := svc.Add(ctx, "", torrent, false)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "file list", 20*time.Second, func() bool { v, _ := svc.Get(ctx, id); return v.State == StateSelecting })
	v, _ := svc.Get(ctx, id)
	var all []int
	for _, f := range v.Files {
		all = append(all, f.Index)
	}
	if err := svc.Select(ctx, id, all); err != nil {
		t.Fatalf("a selection over the budget was refused: %v", err)
	}
	dir := filepath.Join(tmp, "downloads", fmt.Sprint(id), "Box")
	var sawRound1Cleared bool
	waitFor(t, "every round", 90*time.Second, func() bool {
		v, _ = svc.Get(ctx, id)
		if v.State == StateFailed {
			t.Fatalf("failed: %s", v.Error)
		}
		if v.Round >= 2 {
			if _, err := os.Stat(filepath.Join(dir, "A/01 tone.flac")); os.IsNotExist(err) {
				sawRound1Cleared = true
			}
		}
		return (v.State == StateSeeding || v.State == StateCompleted) && v.ImportBatchID != 0 && func() bool {
			b, _ := imp.Batch(ctx, v.ImportBatchID)
			return b != nil && b.State == "done"
		}()
	})
	if v.Round != 3 {
		t.Fatalf("rounds = %d, files %+v", v.Round, v.Files)
	}
	if !sawRound1Cleared {
		t.Fatal("the first round's files were not cleared before the last round")
	}
	if tracks, _ := lib.Tracks(ctx, 10, 0, ""); len(tracks) != 4 {
		t.Fatalf("library tracks = %d, want 4", len(tracks))
	}
	albums, _ := lib.Albums(ctx, 10, 0, false)
	for _, a := range albums {
		if a.Title == "" {
			continue
		}
	}
	svc.Cancel(ctx, id)
	waitFor(t, "files removed", 10*time.Second, func() bool { v, _ = svc.Get(ctx, id); return v.FilesRemoved })
}

// Names longer than a file's may be here, the torrent's folder's too: they are cut, told apart when
// only their ends differ, a song and its lyrics still alike; shown as they were to choose from. The
// download goes on where it was after aria2 restarted, and imports (review #330).
func TestLongNames(t *testing.T) {
	t.Parallel()
	bin := aria2Path(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tmp := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join("../media/testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	long := strings.Repeat("歌", 86)
	files := []string{"01 short.flac", long + " 1.flac", long + " 1.lrc", long + " 2.mp3", "video.mkv"}
	data := [][]byte{read("tone.flac"), nil, []byte("[00:00.00]Light through paper\n"), read("tone-cbr.mp3"), bytes.Repeat([]byte{7}, 100<<10)}
	data[1] = append(slices.Clone(data[0]), make([]byte, 200<<10)...) // larger, as aria2 restarts once part is there
	var held atomic.Bool                                              // the last song is not sent yet
	held.Store(true)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := slices.Index(files, strings.TrimPrefix(r.URL.Path, "/"+long+"/"))
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		for i == 3 && held.Load() && r.Context().Err() == nil {
			time.Sleep(20 * time.Millisecond)
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data[i]))
	}))
	defer web.Close()

	d, err := db.Open(ctx, filepath.Join(tmp, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	lib := library.New(d)
	imp := importer.New(d, lib, &localDrive{}, filepath.Join(tmp, "staging"), log)
	for _, sub := range []string{"aria2", "downloads", "staging"} {
		os.MkdirAll(filepath.Join(tmp, sub), 0o700)
	}
	aria, err := NewAria2(bin, filepath.Join(tmp, "aria2"), filepath.Join(tmp, "downloads"), log)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(d, aria, imp, filepath.Join(tmp, "downloads"), 2<<30, 0, log)
	go imp.Run(ctx)
	run := func(ctx context.Context) func() {
		ctx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { aria.Run(ctx); close(done) }()
		return func() { stop(); <-done }
	}
	stop := run(ctx)
	defer func() { stop() }()
	go svc.Run(ctx)
	waitFor(t, "aria2", 10*time.Second, aria.Ready)

	id, err := svc.Add(ctx, "", torrentOf(long, web.URL+"/", files, data), false)
	if err != nil {
		t.Fatal(err)
	}
	var v *View
	waitFor(t, "file list", 20*time.Second, func() bool {
		v, _ = svc.Get(ctx, id)
		return v != nil && v.State == StateSelecting
	})
	seen := map[string]bool{}
	var pick []int
	for i, f := range v.Files {
		if f.Name != long+"/"+files[i] || seen[f.Path] {
			t.Fatalf("file %d: %+v", i, f)
		}
		seen[f.Path] = true
		for _, part := range strings.Split(f.Path, "/") {
			if len(part) > nameMaxAria2 {
				t.Fatalf("%d bytes: %s", len(part), part)
			}
		}
		if f.Suggested != (files[i] != "video.mkv") {
			t.Fatalf("suggested %v: %s", f.Suggested, files[i])
		}
		if f.Suggested {
			pick = append(pick, f.Index)
		}
	}
	if strings.TrimSuffix(v.Files[1].Path, ".flac") != strings.TrimSuffix(v.Files[2].Path, ".lrc") {
		t.Fatalf("the song and its lyrics: %s, %s", v.Files[1].Path, v.Files[2].Path)
	}
	if err := svc.Select(ctx, id, pick); err != nil {
		t.Fatal(err)
	}
	// Restarted halfway: what is there is found again.
	waitFor(t, "part of it", 30*time.Second, func() bool {
		v, _ = svc.Get(ctx, id)
		if v.State == StateFailed {
			t.Fatalf("download failed: %s", v.Error)
		}
		return v.DoneBytes > 100<<10
	})
	stop()
	held.Store(false)
	stop = run(ctx)
	waitFor(t, "download and import", 60*time.Second, func() bool {
		v, _ = svc.Get(ctx, id)
		if v.State == StateFailed {
			t.Fatalf("download failed: %s", v.Error)
		}
		if v.ImportBatchID == 0 {
			return false
		}
		b, _ := imp.Batch(ctx, v.ImportBatchID)
		return b != nil && b.State == "done"
	})
	if v.Round != 1 || strings.Contains(v.Note, "lost") {
		t.Fatalf("started again: %+v", v)
	}
	var paths []string
	for _, i := range []int{0, 1, 2, 3} {
		b, err := os.ReadFile(filepath.Join(tmp, "downloads", fmt.Sprint(id), v.Files[i].Path))
		if err != nil || !bytes.Equal(b, data[i]) {
			t.Fatalf("%s: %d bytes, %v", v.Files[i].Path, len(b), err)
		}
		paths = append(paths, v.Files[i].Path)
	}
	var failed int
	d.QueryRow(`SELECT count(*) FROM import_items WHERE state = 'failed'`).Scan(&failed)
	if tracks, _ := lib.Tracks(ctx, 10, 0, ""); len(tracks) == 0 || failed > 0 {
		t.Fatalf("%d songs, %d failed: %v", len(tracks), failed, paths)
	}
}

// A download from before names were cut, or that failed for one: cut when a round starts, except
// what is there or came by its own name.
func TestCutNames(t *testing.T) {
	dir := t.TempDir()
	long, close := strings.Repeat("歌", 86)+".flac", strings.Repeat("a", 240)+".flac"
	r := &row{dir: dir, files: []FileView{{Index: 1, Path: "A/" + long}, {Index: 2, Path: "A/" + close}, {Index: 3, Path: "A/b.flac"}}}
	r.cutNames()
	if r.files[0].Name != "A/"+long || r.files[1].Name != "A/"+close || r.files[2].Name != "" {
		t.Fatalf("%+v", r.files)
	}
	opts := r.taskOptions([]string{"1", "3"})
	if out, _ := opts["index-out"].([]string); len(out) != 2 || out[0] != "1="+r.files[0].Path || opts["select-file"] != "1,3" {
		t.Fatalf("%v", opts)
	}
	r = &row{dir: dir, files: []FileView{{Index: 1, Path: "A/" + close, Batch: 4, Round: 1}, {Index: 2, Path: "A/" + close[1:]}}}
	r.cutNames()
	if r.files[0].Name != "" || r.files[1].Name != "" || len(r.taskOptions(nil)) != 1 {
		t.Fatalf("%+v", r.files)
	}
}
