package importer

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/staging"
	"github.com/HHim8826/kanade/server/internal/storage"
	"github.com/HHim8826/kanade/server/internal/storage/storagetest"
)

// selfSource scans a bucket with files, with limit bytes of staging: what a batch waits for there is
// held by the batch itself.
func selfSource(t *testing.T, limit int64, files map[string][]byte) (*Importer, int64) {
	t.Helper()
	im, _, _ := setup(t)
	set := withStores(t, im)
	addFolder(t, set, t.TempDir(), storage.Managed) // where imports go
	if err := set.SetDefault(context.Background(), "1"); err != nil {
		t.Fatal(err)
	}
	st := addS3(t, set, files)
	im.Budget = &staging.Budget{Limit: limit}
	im.Budget.Use(staging.OnDisk(im.WorkCommitted))
	res, err := im.ScanSource(context.Background(), set, st.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	return im, res.Batch
}

// addS3 adds a source: a bucket with files.
func addS3(t *testing.T, set *storage.Set, files map[string][]byte) *storage.Store {
	t.Helper()
	fake := storagetest.NewS3(t)
	for k, b := range files {
		fake.Put("music/"+k, b)
	}
	cfg, _ := json.Marshal(storage.S3Config{Endpoint: fake.URL, Bucket: fake.Bucket, Prefix: "music"})
	sec, _ := json.Marshal(storage.S3Secret{AccessKey: fake.AccessKey, SecretKey: fake.SecretKey})
	st, err := set.Add(context.Background(), storage.NewStore{Kind: storage.KindS3, Name: "Bucket " + fake.Bucket + fake.URL[len(fake.URL)-5:], Mode: storage.Source, Config: cfg, Secret: sec})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// ends lets the worker run, as after a restart each time (no batch passed over), until the batch is
// done, or a few such starts changed nothing: it waits for ever.
func ends(t *testing.T, im *Importer, batch int64) {
	t.Helper()
	ctx := context.Background()
	was := ""
	for same := 0; same < 3; {
		clear(im.passed)
		run, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { im.Run(run); close(done) }()
		var b *BatchView
		for range 30 {
			time.Sleep(50 * time.Millisecond)
			var err error
			if b, err = im.Batch(ctx, batch); err != nil {
				t.Fatal(err)
			}
			if b.State == BatchDone {
				break
			}
		}
		cancel()
		<-done
		if b.State == BatchDone {
			for _, it := range b.Items {
				if it.State == StateFailed {
					t.Errorf("%s: %s", it.RelPath, it.Error)
				}
			}
			return
		}
		now := fmt.Sprint(b.State, b.Counts)
		if same++; now != was {
			same = 0
		}
		was = now
	}
	t.Fatalf("it waits for ever: %s; staging holds %d of %d KB, %d of it the batch's own", was,
		im.Budget.Used(ctx)>>10, im.Budget.Limit>>10, im.ownStaging(ctx, batch, "", 0)>>10)
}

func song(t *testing.T, title, album string, pad int) []byte {
	p := filepath.Join(t.TempDir(), "s.mp3")
	taggedMP3(t, p, map[string]string{"TIT2": title, "TPE1": "Band", "TALB": album, "TRCK": "1"})
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return append(b, make([]byte, pad)...)
}

func fakePicture(size int, a, n byte) []byte {
	return append(append(append([]byte{}, jpeg...), make([]byte, size)...), a, n)
}

// Albums with a rip log and scans: the analysis fetches each log, with the pictures beside it, before
// the first song is imported.
func TestCloudWaitsForPicturesOfLogs(t *testing.T) {
	files := map[string][]byte{}
	for a := range 25 {
		dir := fmt.Sprintf("Album %02d/", a)
		files[dir+"01.mp3"] = song(t, fmt.Sprintf("Song %d", a), fmt.Sprintf("Album %02d", a), a%5*20<<10)
		files[dir+"rip.log"] = []byte("Exact Audio Copy\n")
		for n, name := range []string{"cover", "back", "disc", "inside"} {
			files[dir+name+".jpg"] = fakePicture(20<<10, byte(a), byte(n))
		}
	}
	im, batch := selfSource(t, 1<<20, files)
	ends(t, im, batch)
}

// Songs to be converted: what the analysis made of them fills staging, and comes after a song that
// is fetched.
func TestCloudWaitsForItsConversions(t *testing.T) {
	wav, err := os.ReadFile("../media/testdata/tone.wav")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"Album A/01.mp3": song(t, "First", "Album A", 500<<10)}
	for i := range 12 {
		b := append([]byte{}, wav...)
		b[len(b)-1] = byte(i) // each its own
		files[fmt.Sprintf("Album B/%02d.wav", i+1)] = b
	}
	im, batch := selfSource(t, 1<<20, files)
	withFFmpeg(t, im)
	ends(t, im, batch)
}

// An archive in the source is fetched and unpacked first.
func TestCloudWaitsForItsArchive(t *testing.T) {
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	for i := range 5 {
		f, _ := w.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("%02d.mp3", i+1), Method: zip.Store})
		f.Write(song(t, fmt.Sprintf("Zipped %d", i), "Album Z", 40<<10))
	}
	w.Close()
	im, batch := selfSource(t, 1<<20, map[string][]byte{
		"Album A/01.mp3": song(t, "First", "Album A", 200<<10),
		"Album Z.zip":    z.Bytes(),
	})
	ends(t, im, batch)
}

// The pictures fetched beside songs that are converted, or cut from an image, go with their folder too
// (as TestCloudPicturesLeaveStaging): every album has its cover.
func TestCloudPicturesOfConvertedLeaveStaging(t *testing.T) {
	wav, err := os.ReadFile("../media/testdata/tone.wav")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for a := range 25 {
		b := append([]byte{}, wav...)
		b[len(b)-1] = byte(a) // each its own
		files[fmt.Sprintf("Album %02d/01.wav", a)] = b
		for n, name := range []string{"cover", "back", "disc", "inside"} {
			files[fmt.Sprintf("Album %02d/%s.jpg", a, name)] = fakePicture(20<<10, byte(a), byte(n))
		}
	}
	im, batch := selfSource(t, 1<<20, files)
	withFFmpeg(t, im)
	ends(t, im, batch)
	var bare, albums int
	im.db.QueryRow(`SELECT count(*), count(*) FILTER (WHERE cover_id IS NULL) FROM albums`).Scan(&albums, &bare)
	if albums != 25 || bare > 0 {
		t.Errorf("%d of %d albums have no cover, though each has a cover.jpg", bare, albums)
	}
}

// The same with a disc image and its CUE sheet in each folder.
func TestCloudPicturesOfCutLeaveStaging(t *testing.T) {
	wav, err := os.ReadFile("../media/testdata/tone.wav")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for a := range 25 {
		b := append([]byte{}, wav...)
		b[len(b)-1] = byte(a)
		files[fmt.Sprintf("Album %02d/disc.wav", a)] = b
		files[fmt.Sprintf("Album %02d/disc.cue", a)] = []byte(fmt.Sprintf("PERFORMER \"Band\"\nTITLE \"Album %02d\"\nFILE \"disc.wav\" WAVE\n"+
			"  TRACK 01 AUDIO\n    TITLE \"One\"\n    INDEX 01 00:00:00\n  TRACK 02 AUDIO\n    TITLE \"Two\"\n    INDEX 01 00:00:30\n", a))
		for n, name := range []string{"cover", "back", "disc", "inside"} {
			files[fmt.Sprintf("Album %02d/%s.jpg", a, name)] = fakePicture(20<<10, byte(a), byte(n))
		}
	}
	im, batch := selfSource(t, 1<<20, files)
	withFFmpeg(t, im)
	ends(t, im, batch)
	var bare, albums int
	im.db.QueryRow(`SELECT count(*), count(*) FILTER (WHERE cover_id IS NULL) FROM albums`).Scan(&albums, &bare)
	if albums != 25 || bare > 0 {
		t.Errorf("%d of %d albums have no cover, though each has a cover.jpg", bare, albums)
	}
}

func zipOfSongs(t *testing.T, n, pad int, album string) []byte {
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	for i := range n {
		f, _ := w.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("%02d.mp3", i+1), Method: zip.Store})
		f.Write(song(t, fmt.Sprintf("%s %d", album, i), album, pad))
	}
	w.Close()
	return z.Bytes()
}

// Beside what the batch keeps to its end (an archive's file) a song fits, the song with its pictures
// does not, and never will.
func TestCloudWaitsForRoomForPictures(t *testing.T) {
	files := map[string][]byte{
		"Album A/01.mp3": song(t, "First", "Album A", 250<<10),
		"Album Z.zip":    zipOfSongs(t, 5, 40<<10, "Album Z"),
	}
	for n := range 4 {
		files[fmt.Sprintf("Album A/scan%d.jpg", n)] = fakePicture(100<<10, 1, byte(n))
	}
	im, batch := selfSource(t, 1<<20, files)
	ends(t, im, batch)
}

// Two batches, each keeping an archive to its end, each with a song that would fit once the other's
// archive goes: one of the songs fails, to be tried again, rather than both waiting for ever.
func TestCloudBatchesWaitForEachOther(t *testing.T) {
	ctx := context.Background()
	im, _, _ := setup(t)
	set := withStores(t, im)
	addFolder(t, set, t.TempDir(), storage.Managed)
	if err := set.SetDefault(ctx, "1"); err != nil {
		t.Fatal(err)
	}
	im.Budget = &staging.Budget{Limit: 1 << 20}
	im.Budget.Use(staging.OnDisk(im.WorkCommitted))
	var batches []int64
	for _, name := range []string{"One", "Two"} {
		st := addS3(t, set, map[string][]byte{
			"A " + name + "/01.mp3": song(t, "First "+name, "A "+name, 550<<10),
			"Z " + name + ".zip":    zipOfSongs(t, 2, 60<<10, "Z "+name),
		})
		res, err := im.ScanSource(ctx, set, st.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		batches = append(batches, res.Batch)
	}
	open := func() (n int) {
		im.db.QueryRow(`SELECT count(*) FROM import_batches WHERE state != ?`, BatchDone).Scan(&n)
		return n
	}
	for range 8 { // as after a restart each time
		if open() == 0 {
			break
		}
		clear(im.passed)
		run, cancel := context.WithTimeout(ctx, time.Second)
		im.Run(run)
		cancel()
	}
	for _, id := range batches {
		if b, _ := im.Batch(ctx, id); b.State != BatchDone {
			t.Errorf("batch %d is still %s: %v", id, b.State, b.Counts)
		}
	}
}

// Files of an import that ended, not saved (made here, or a download's), stay until the user tries them
// again or discards them: a song there is no room for beside them fails, rather than waiting for ever.
func TestCloudDoesNotWaitForEndedImports(t *testing.T) {
	for _, kind := range []string{"download", "store"} {
		t.Run(kind, func(t *testing.T) {
			im, batch := selfSource(t, 1<<20, map[string][]byte{"Album/01.mp3": song(t, "One", "Album", 600<<10)})
			r, err := im.db.Exec(`INSERT INTO import_batches (kind, source, state, created_at) VALUES (?, 'A', 'done', 0)`, kind)
			if err != nil {
				t.Fatal(err)
			}
			ended, _ := r.LastInsertId()
			im.Budget.Dir = t.TempDir()
			im.Budget.Use(staging.OnDisk(func(context.Context) int64 { return dirSize(im.Budget.Dir) }))
			dir := im.Budget.Dir
			if kind == "store" {
				dir = im.workDir(ended)
			}
			kept := filepath.Join(dir, "kept.flac")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(kept, make([]byte, 700<<10), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := im.db.Exec(`INSERT INTO import_items (batch_id, local_path, rel_path, state, role, error, updated_at)
				VALUES (?, ?, 'A/01.flac', 'failed', 'audio', 'no space left on device', 0)`, ended, kept); err != nil {
				t.Fatal(err)
			}
			for range 8 { // as after a restart each time
				clear(im.passed)
				run, cancel := context.WithTimeout(context.Background(), time.Second)
				im.Run(run)
				cancel()
				b, err := im.Batch(context.Background(), batch)
				if err != nil {
					t.Fatal(err)
				}
				if b.State == BatchDone {
					if b.Counts[StateFailed] != 1 {
						t.Errorf("done: %v", b.Counts)
					}
					return
				}
			}
			t.Error("it waits for ever")
		})
	}
}

// noiseAlbum is a disc image of noise (a FLAC as large as its PCM) of seconds, and its sheet.
func noiseAlbum(t *testing.T, seconds int) (flac, cue []byte) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	raw := make([]byte, seconds*44100*4)
	r := rand.New(rand.NewSource(int64(seconds)))
	for i := range raw {
		raw[i] = byte(r.Intn(256))
	}
	os.WriteFile(filepath.Join(dir, "a.raw"), raw, 0o600)
	if out, err := exec.Command(ff, "-v", "error", "-f", "s16le", "-ar", "44100", "-ac", "2", "-i", filepath.Join(dir, "a.raw"), filepath.Join(dir, "disc.flac")).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	flac, _ = os.ReadFile(filepath.Join(dir, "disc.flac"))
	return flac, []byte("PERFORMER \"Band\"\nTITLE \"Album\"\nFILE \"disc.flac\" WAVE\n" +
		"  TRACK 01 AUDIO\n    TITLE \"One\"\n    INDEX 01 00:00:00\n  TRACK 02 AUDIO\n    TITLE \"Two\"\n    INDEX 01 00:00:40\n")
}

// A disc image in staging with no room for its cuts beside it is not itself a song whose import would
// leave them room: analyzed again and again for that, it held up every other import too.
func TestImageDoesNotWaitForItself(t *testing.T) {
	for name, make := range map[string]func(t *testing.T) (*Importer, int64){
		"in a source": func(t *testing.T) (*Importer, int64) {
			flac, cue := noiseAlbum(t, 4)
			return selfSource(t, 1<<20, map[string][]byte{"Album/disc.flac": flac, "Album/disc.cue": cue})
		},
		"while a download holds the rest": func(t *testing.T) (*Importer, int64) {
			flac, cue := noiseAlbum(t, 1)
			im, batch := selfSource(t, 1<<20, map[string][]byte{"Album/disc.flac": flac, "Album/disc.cue": cue})
			release, err := im.Budget.Hold(context.Background(), 700<<10)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(release)
			return im, batch
		},
		"uploaded": func(t *testing.T) (*Importer, int64) {
			flac, cue := noiseAlbum(t, 4)
			im, _, _ := setup(t)
			dir := filepath.Join(im.staging, "uploads", "group-1")
			os.MkdirAll(dir, 0o700)
			os.WriteFile(filepath.Join(dir, "disc.flac"), flac, 0o600)
			os.WriteFile(filepath.Join(dir, "disc.cue"), cue, 0o600)
			im.Budget = &staging.Budget{Limit: 1 << 20, Dir: im.staging}
			im.Budget.Use(staging.OnDisk(im.WorkCommitted))
			im.Budget.Use(staging.OnDisk(func(context.Context) int64 { return dirSize(filepath.Join(im.staging, "uploads")) }))
			batch, _, err := im.CreateBatchDir(context.Background(), "upload", "group-1", dir, false, nil)
			if err != nil {
				t.Fatal(err)
			}
			return im, batch
		},
	} {
		t.Run(name, func(t *testing.T) {
			im, batch := make(t)
			withFFmpeg(t, im)
			im.SpaceWait = 100 * time.Millisecond
			src := t.TempDir()
			copyFixture(t, "tone-cbr.mp3", filepath.Join(src, "one.mp3"))
			other, _, err := im.CreateBatch(context.Background(), "local", "", src, false)
			if err != nil {
				t.Fatal(err)
			}
			im.db.Exec(`CREATE TABLE seen (n INTEGER)`)
			if _, err := im.db.Exec(`CREATE TRIGGER again AFTER UPDATE OF state ON import_batches WHEN new.state = 'analyzing' BEGIN INSERT INTO seen VALUES (1); END`); err != nil {
				t.Fatal(err)
			}
			startWorker(t, im)
			waitState(t, im, batch, BatchDone)
			waitState(t, im, other, BatchDone)
			var again int
			im.db.QueryRow(`SELECT count(*) FROM seen`).Scan(&again)
			if again > 3 {
				t.Errorf("analyzed again %d times", again)
			}
		})
	}
}

// A song converted or cut here that could not be kept is tried again from its copy, with the cover and
// lyrics fetched beside it.
func TestRetriedConvertedKeepsCover(t *testing.T) {
	ctx := context.Background()
	wav, err := os.ReadFile("../media/testdata/tone.wav")
	if err != nil {
		t.Fatal(err)
	}
	flac, cue := noiseAlbum(t, 2)
	for name, files := range map[string]map[string][]byte{
		"converted": {"Album/01.wav": wav, "Album/01.lrc": []byte("[00:00.10]la la\n")},
		"cut":       {"Album/disc.flac": flac, "Album/disc.cue": cue},
		"as it is":  {"Album/01.mp3": song(t, "One", "Album", 100)},
	} {
		t.Run(name, func(t *testing.T) {
			im, _, _ := setup(t)
			withFFmpeg(t, im)
			set := withStores(t, im)
			managed := t.TempDir()
			addFolder(t, set, managed, storage.Managed)
			if err := set.SetDefault(ctx, "1"); err != nil {
				t.Fatal(err)
			}
			files["Album/cover.jpg"] = fakePicture(1000, 1, 1)
			st := addS3(t, set, files)
			os.Chmod(managed, 0o500) // nothing can be kept there for a while
			res, err := im.ScanSource(ctx, set, st.ID, false)
			if err != nil {
				t.Fatal(err)
			}
			runUntilDone(t, im, res.Batch)
			os.Chmod(managed, 0o700)
			if _, err := im.Retry(ctx, res.Batch); err != nil && name != "as it is" {
				t.Fatal(err)
			}
			b := runUntilDone(t, im, res.Batch)
			var tracks, lyrics, covers int
			im.db.QueryRow(`SELECT (SELECT count(*) FROM tracks), (SELECT count(*) FROM lyrics), (SELECT count(cover_id) FROM albums)`).Scan(&tracks, &lyrics, &covers)
			if tracks == 0 || covers != 1 || lyrics != 0 != (name == "converted") {
				t.Errorf("after the retry: %v; %d songs, %d lyrics, %d covers", b.Counts, tracks, lyrics, covers)
			}
		})
	}
}
