package importer

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/gdrive"
	"github.com/HHim8826/kanade/server/internal/staging"
	"github.com/HHim8826/kanade/server/internal/storage"
	"github.com/HHim8826/kanade/server/internal/storage/storagetest"
)

func sheetOf(file, one, two string) []byte {
	return []byte("PERFORMER \"X\"\r\nTITLE \"Set\"\r\nFILE \"" + file + "\" WAVE\r\n" +
		"  TRACK 01 AUDIO\r\n    TITLE \"" + one + "\"\r\n    INDEX 01 00:00:00\r\n" +
		"  TRACK 02 AUDIO\r\n    TITLE \"" + two + "\"\r\n    INDEX 01 00:01:00\r\n")
}

// A second sheet of one disc image (saved in another encoding, say) cuts nothing more: not the other
// disc left in the folder, by the first one's times and titles, nor a song beside the image.
func TestSecondSheetOfAnImage(t *testing.T) {
	ctx := context.Background()
	for _, other := range []string{"CD2.flac", "bonus.flac"} {
		t.Run(other, func(t *testing.T) {
			im, _, _ := setup(t)
			withFFmpeg(t, im)
			startWorker(t, im)
			src := t.TempDir()
			makeAudio(t, im, filepath.Join(src, "Set/CD1.flac"), "-c:a", "flac")
			makeAudio(t, im, filepath.Join(src, "Set", other), "-c:a", "flac", "-af", "volume=0.5")
			put(t, filepath.Join(src, "Set/CD1.cue"), sheetOf("CD1.flac", "one-a", "one-b"))
			put(t, filepath.Join(src, "Set/CD1_utf8.cue"), sheetOf("CD1.flac", "one-a", "one-b"))
			if other == "CD2.flac" {
				put(t, filepath.Join(src, "Set/CD2.cue"), sheetOf("CD2.flac", "two-a", "two-b"))
			}
			batch, _, err := im.CreateBatch(ctx, "local", "", src, false)
			if err != nil {
				t.Fatal(err)
			}
			waitState(t, im, batch, BatchDone)
			got := states(mustBatch(t, im, batch))
			if got["Set/01 one-a.flac"] != StatePublished || got["Set/02 one-b.flac"] != StatePublished {
				t.Errorf("the first disc: %v", got)
			}
			if other == "bonus.flac" && got["Set/bonus.flac"] != StatePublished {
				t.Errorf("the song beside the image: %v", got)
			}
			if other == "CD2.flac" && (got["Set/01 two-a.flac"] != StatePublished || got["Set/02 two-b.flac"] != StatePublished) {
				t.Errorf("the second disc: %v", got)
			}
		})
	}
}

// noisy writes a WAV of two seconds of noise, which FLAC hardly makes smaller.
func noisy(t *testing.T, im *Importer, dst string, n int, tags ...string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(dst), 0o755)
	args := []string{"-v", "error", "-f", "lavfi", "-i", "anoisesrc=d=2:seed=" + strconv.Itoa(n), "-ac", "2"}
	for _, tag := range tags {
		args = append(args, "-metadata", tag)
	}
	if out, err := exec.Command(im.FFmpeg.Path(), append(args, dst)...).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

// Files to convert (and disc images to cut) whose FLACs do not fit the staging budget together are
// imported in parts, as one album, with nothing waiting for space only their own batch holds.
func TestConversionsLargerThanTheBudget(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{"local", "upload"} {
		t.Run(kind, func(t *testing.T) {
			im, _, _ := setup(t)
			withFFmpeg(t, im)
			im.Budget = &staging.Budget{Dir: im.staging, Limit: 1 << 20}
			im.Budget.Use(staging.OnDisk(im.WorkCommitted))
			im.SpaceWait = time.Hour
			src := filepath.Join(t.TempDir(), "in")
			if kind == "upload" {
				src = filepath.Join(im.staging, "uploads", "g1")
			}
			const files = 6
			for i := range files {
				n := strconv.Itoa(i + 1)
				noisy(t, im, filepath.Join(src, "W", n+".wav"), i, "title=t"+n, "album=W", "artist=Singer "+n, "track="+n)
			}
			noisy(t, im, filepath.Join(src, "Set/CD.wav"), 9)
			put(t, filepath.Join(src, "Set/CD.cue"), sheetOf("CD.wav", "a", "b"))
			put(t, filepath.Join(src, "W/rip.log"), []byte("Exact Audio Copy V1.0"))
			batch, _, err := im.CreateBatch(ctx, kind, "g1", src, false)
			if err != nil {
				t.Fatal(err)
			}
			startWorker(t, im)
			waitState(t, im, batch, BatchDone)
			b := mustBatch(t, im, batch)
			if b.Counts[StateFailed] != 0 || b.Counts[StatePublished] != files+2+2 { // the songs, those cut, the sheet and the log
				t.Errorf("%v", b.Counts)
				for _, it := range b.Items {
					t.Log(it.RelPath, it.State, it.Error)
				}
			}
			albums := albumsNow(t, im)
			if len(albums) != 2 || !strings.Contains(strings.Join(albums, "\n"), "Various Artists") {
				t.Errorf("albums %q", albums)
			}
			for im.finishing.Load() != 0 {
				time.Sleep(10 * time.Millisecond)
			}
			if n := im.WorkCommitted(ctx); n != 0 {
				t.Errorf("%d bytes left in staging", n)
			}
		})
	}
}

// An upload to convert that is reviewed first is made whole, over the budget by itself: it is no
// larger than that. A folder of the server is not, and says at once what to do.
func TestReviewedConversionsLargerThanTheBudget(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{"upload", "local"} {
		im, _, _ := setup(t)
		withFFmpeg(t, im)
		im.Budget = &staging.Budget{Dir: im.staging, Limit: 1 << 20}
		im.Budget.Use(staging.OnDisk(im.WorkCommitted))
		im.SpaceWait = time.Hour
		src := filepath.Join(im.staging, "uploads", "g1")
		for i := range 5 {
			noisy(t, im, filepath.Join(src, "W", strconv.Itoa(i)+".wav"), i, "album=W")
		}
		batch, _, _ := im.CreateBatch(ctx, kind, "g1", src, true)
		startWorker(t, im)
		waitState(t, im, batch, BatchReview)
		b := mustBatch(t, im, batch)
		if failed := b.Counts[StateFailed]; (failed == 0) != (kind == "upload") {
			t.Errorf("%s: %v", kind, b.Counts)
		}
		if err := im.Start(ctx, batch); err != nil {
			t.Fatal(err)
		}
		waitState(t, im, batch, BatchDone)
		if kind == "local" { // as it says: the rest again, in parts now
			if _, err := im.Retry(ctx, batch); err != nil {
				t.Fatal(err)
			}
			waitState(t, im, batch, BatchDone)
		}
		if b := mustBatch(t, im, batch); b.Counts[StatePublished] != 5 || len(albumsNow(t, im)) != 1 {
			t.Errorf("%s: %v %v", kind, b.Counts, albumsNow(t, im))
		}
	}
}

// logDrive refuses rip logs.
type logDrive struct{ *fakeDrive }

func (d logDrive) Upload(ctx context.Context, u gdrive.Upload) (gdrive.File, error) {
	if strings.HasSuffix(u.Path, ".log") {
		return gdrive.File{}, errors.New("drive is unavailable")
	}
	return d.fakeDrive.Upload(ctx, u)
}

// Discarding a batch whose only failure is a rip log clears it up, as one with failed songs; one
// that is running is left alone.
func TestDiscardSidecar(t *testing.T) {
	ctx := context.Background()
	im, _, fd := setup(t)
	im.drive = logDrive{fd}
	var mu sync.Mutex
	var calls []int
	im.OnBatchDone = func(_ context.Context, _, _ string, unsaved int) {
		mu.Lock()
		calls = append(calls, unsaved)
		mu.Unlock()
	}
	worker, stop := context.WithCancel(ctx)
	defer stop()
	stopped := make(chan struct{})
	go func() { im.Run(worker); close(stopped) }()
	src := filepath.Join(im.staging, "uploads", "g1")
	copyFixture(t, "tone.ogg", filepath.Join(src, "A/good.ogg"))
	put(t, filepath.Join(src, "A/rip.log"), []byte("Exact Audio Copy V1.0"))
	batch, _, err := im.CreateBatch(ctx, "upload", "g1", src, false)
	if err != nil {
		t.Fatal(err)
	}
	waitState(t, im, batch, BatchDone)
	for im.finishing.Load() != 0 {
		time.Sleep(10 * time.Millisecond)
	}
	stop() // or it may finish the batch said to be running once more
	<-stopped
	im.db.Exec(`UPDATE import_batches SET state = 'running' WHERE id = ?`, batch)
	if n, err := im.Discard(ctx, batch); n != 0 || err != nil || states(mustBatch(t, im, batch))["A/rip.log"] != StateFailed {
		t.Errorf("a running batch: %d %v %v", n, err, states(mustBatch(t, im, batch)))
	}
	im.db.Exec(`UPDATE import_batches SET state = 'done' WHERE id = ?`, batch)
	if _, err := im.Discard(ctx, batch); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 || calls[0] != 1 || calls[1] != 0 {
		t.Errorf("cleared up with %v unsaved, want 1 and, discarded, 0", calls)
	}
}

// A download saved as a collection keeps its rip logs and scans with it, whichever folder they are in.
func TestCollectionCompanions(t *testing.T) {
	ctx := context.Background()
	im, lib, _ := setup(t)
	root := t.TempDir()
	var paths, all []string
	for i, rel := range []string{"Coll/One/01.mp3", "Coll/Two/01.mp3"} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		taggedMP3(t, p, map[string]string{"TIT2": "Song " + rel, "TPE1": "A", "TALB": []string{"One", "Two"}[i], "TRCK": "1"})
		paths, all = append(paths, p), append(all, rel)
	}
	log, scan := filepath.Join(root, "Coll/One/rip.log"), filepath.Join(root, "Coll/Two/Scans/back.png")
	put(t, log, []byte("Exact Audio Copy V1.0"))
	put(t, scan, pictureIn(t, "png", 20, 20, color.RGBA{9, 9, 9, 255}))
	sections, slots := CollectionLayout(all)
	opts, _ := json.Marshal(map[string]any{"grouping": Grouping{Mode: GroupCollection, Title: "The Collection", Sections: sections, Slots: slots}})
	b, _, err := im.CreateBatchLinked(ctx, "download", "Coll", root, append(paths, log, scan), false, func(tx *sql.Tx, id int64) error {
		_, err := tx.Exec(`UPDATE import_batches SET options = ? WHERE id = ?`, string(opts), id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	v := runUntilDone(t, im, b)
	if v.Counts[StatePublished] != 4 {
		t.Errorf("%v", states(v))
	}
	if g := gallery(t, lib, albumNamed(t, lib, "The Collection")); len(g) != 1 || !strings.Contains(g[0], "Two/Scans/back.png") {
		t.Errorf("gallery %q", g)
	}
}

// Folders and songs whose names begin with dots, hold a colon, or are longer than the disk takes
// are taken out of a ZIP and out of a bucket, and a song of silence is no ZIP bomb.
func TestOddNames(t *testing.T) {
	ctx := context.Background()
	tone, err := os.ReadFile("../media/testdata/tone-cbr.mp3")
	if err != nil {
		t.Fatal(err)
	}
	wav, _ := os.ReadFile("../media/testdata/tone.wav")
	long := "P/" + strings.Repeat("長", 90) + ".mp3"
	im, _, _ := setup(t)
	startWorker(t, im)
	src := t.TempDir()
	for i, e := range []zipEntry{{name: "...Dots/01.mp3", data: tone, utf8: true}, {name: "Re:Start/01.mp3", data: tone, utf8: true},
		{name: long, data: tone, utf8: true}, {name: "P/silence.wav", data: append(append([]byte{}, wav[:44]...), make([]byte, 700_000)...), utf8: true}} {
		writeZip(t, filepath.Join(src, "pack"+strconv.Itoa(i)+".zip"), []zipEntry{e})
	}
	batch, _, _ := im.CreateBatch(ctx, "local", "", src, false)
	waitState(t, im, batch, BatchDone)
	for _, it := range mustBatch(t, im, batch).Items {
		if it.State == StateFailed {
			t.Errorf("%.40s: %s", it.RelPath, it.Error)
		}
	}

	im, _, _ = setup(t)
	set := withStores(t, im)
	fake := storagetest.NewS3(t)
	fake.Put("music/"+long, tone)
	cfg, _ := json.Marshal(storage.S3Config{Endpoint: fake.URL, Bucket: fake.Bucket, Prefix: "music"})
	sec, _ := json.Marshal(storage.S3Secret{AccessKey: fake.AccessKey, SecretKey: fake.SecretKey})
	st, err := set.Add(ctx, storage.NewStore{Kind: storage.KindS3, Name: "R2", Mode: storage.Source, Config: cfg, Secret: sec})
	if err != nil {
		t.Fatal(err)
	}
	res, err := im.ScanSource(ctx, set, st.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if v := runUntilDone(t, im, res.Batch); v.Counts[StatePublished] != 1 {
		t.Errorf("from a bucket: %v %.200s", v.Counts, v.Items[0].Error)
	}
}

// A batch stopped between its last file and its end (or whose end could not be written) ends at the
// next start, and what it left in staging goes.
func TestStoppedBeforeItsEnd(t *testing.T) {
	ctx := context.Background()
	im, _, _ := setup(t)
	src := filepath.Join(im.staging, "uploads", "g1")
	copyFixture(t, "tone.ogg", filepath.Join(src, "a.ogg"))
	batch, _, _ := im.CreateBatch(ctx, "upload", "g1", src, false)
	if err := im.analyzeBatch(ctx, batch); err != nil {
		t.Fatal(err)
	}
	im.db.Exec(`UPDATE import_items SET state = 'published' WHERE batch_id = ?`, batch)
	put(t, filepath.Join(im.workDir(batch), "left"), []byte("x"))
	gone, _, _ := im.CreateBatch(ctx, "local", "", src, true)
	im.db.Exec(`UPDATE import_batches SET state = 'canceled' WHERE id = ?`, gone)
	im.db.Exec(`UPDATE import_items SET state = 'excluded' WHERE batch_id = ?`, gone)
	put(t, filepath.Join(im.workDir(gone), "left"), []byte("x"))
	startWorker(t, im)
	waitState(t, im, batch, BatchDone)
	for deadline := time.Now().Add(5 * time.Second); im.WorkCommitted(ctx) != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d bytes left in staging", im.WorkCommitted(ctx))
		}
	}
}

// A batch canceled, or its source removed, while it is analyzed stops there and leaves nothing.
func TestCanceledWhileAnalyzed(t *testing.T) {
	ctx := context.Background()
	for _, how := range []string{"cancel", "remove the source"} {
		t.Run(how, func(t *testing.T) {
			im, _, _ := setup(t)
			withFFmpeg(t, im)
			set := withStores(t, im)
			root := t.TempDir()
			for _, n := range []string{"1", "2", "3"} {
				makeAudio(t, im, filepath.Join(root, "W", n+".wav"), "-metadata", "title="+n, "-metadata", "album=W")
			}
			st := addFolder(t, set, root, storage.Source)
			var batch int64
			held := 0
			im.Budget = &staging.Budget{Dir: im.staging, Limit: 1 << 30, Free: func(string) int64 {
				if held++; held == 2 { // as the second file is about to be converted
					var err error
					if how == "cancel" {
						err = im.Cancel(ctx, batch)
					} else {
						err = im.RemoveSource(ctx, st.ID, "file:"+strconv.FormatInt(st.ID, 10)+":", func(*sql.Tx) error { return nil })
					}
					if err != nil {
						t.Error(err)
					}
				}
				return 1 << 40
			}}
			im.Budget.Use(staging.OnDisk(im.WorkCommitted))
			res, err := im.ScanSource(ctx, set, st.ID, false)
			if err != nil {
				t.Fatal(err)
			}
			batch = res.Batch
			if err := im.analyzeBatch(ctx, batch); err != nil {
				t.Fatal(err)
			}
			b := mustBatch(t, im, batch)
			if held != 2 || b.State != BatchCanceled || b.Counts[StateExcluded] != 3 || exists(im.workDir(batch)) {
				t.Errorf("%d files begun, %s %v, work folder there: %v", held, b.State, b.Counts, exists(im.workDir(batch)))
			}
		})
	}
}

// An inbox folder whose failed file was discarded is done with, and moves to where those go.
func TestInboxFolderWithDiscarded(t *testing.T) {
	ctx := context.Background()
	im, _, _ := setup(t)
	dd := newInboxDrive()
	im.drive = dd
	startWorker(t, im)
	inbox, _ := im.drive.Folder(ctx, InboxFolder)
	tmp := t.TempDir()
	album := dd.add(inbox, "In", nil)
	dd.failRange = map[string]bool{}
	for _, n := range []string{"1", "2"} {
		p := filepath.Join(tmp, n+".mp3")
		taggedMP3(t, p, map[string]string{"TIT2": "Song " + n, "TPE1": "A", "TALB": "In", "TRCK": n})
		data, _ := os.ReadFile(p)
		if id := dd.add(album, n+".mp3", data); n == "2" {
			dd.failRange[id] = true
		}
	}
	if n, err := im.ScanInbox(ctx); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	var batch int64
	im.db.QueryRow(`SELECT max(id) FROM import_batches`).Scan(&batch)
	waitState(t, im, batch, BatchDone)
	if n, err := im.Discard(ctx, batch); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if p := dd.parentOf(album); p != "folder:inbox/"+inboxProcessed {
		t.Errorf("the folder stays in %q", p)
	}
}

// Kanade stops as an upload's import is canceled, before the uploaded files are cleared: the next start
// clears them, but not files sent since under the same name.
func TestStopWhileUploadCanceled(t *testing.T) {
	ctx := context.Background()
	for _, again := range []bool{false, true} {
		im, _, _ := setup(t)
		dir := filepath.Join(im.staging, "uploads", "group-1")
		os.MkdirAll(dir, 0o700)
		os.WriteFile(filepath.Join(dir, "1.mp3"), song(t, "One", "Album", 100), 0o600)
		batch, _, err := im.CreateBatchDir(ctx, "upload", "group-1", dir, true, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := im.db.Exec(`INSERT INTO uploads (grp, path, size, received, state, created_at, updated_at) VALUES ('group-1', '1.mp3', 1, 1, 'imported', 1, 1)`); err != nil {
			t.Fatal(err)
		}
		if err := im.Cancel(ctx, batch); err != nil { // OnBatchDone is not called: the stop
			t.Fatal(err)
		}
		if again {
			im.db.Exec(`INSERT INTO uploads (grp, path, size, received, state, created_at, updated_at) VALUES ('group-1', '2.mp3', 2, 1, 'receiving', 1, 1)`)
		}
		cleared := false
		im.OnBatchDone = func(_ context.Context, kind, source string, unsaved int) {
			cleared = cleared || kind == "upload" && source == "group-1" && unsaved == 0
		}
		im.tidyUp(ctx)
		if cleared == again {
			t.Errorf("sent again %v: cleared %v", again, cleared)
		}
	}
}
