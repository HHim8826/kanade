package importer

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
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
	fake := storagetest.NewS3(t)
	for k, b := range files {
		fake.Put("music/"+k, b)
	}
	cfg, _ := json.Marshal(storage.S3Config{Endpoint: fake.URL, Bucket: fake.Bucket, Prefix: "music"})
	sec, _ := json.Marshal(storage.S3Secret{AccessKey: fake.AccessKey, SecretKey: fake.SecretKey})
	st, err := set.Add(context.Background(), storage.NewStore{Kind: storage.KindS3, Name: "R2", Mode: storage.Source, Config: cfg, Secret: sec})
	if err != nil {
		t.Fatal(err)
	}
	im.Budget = &staging.Budget{Limit: limit}
	im.Budget.Use(staging.OnDisk(im.WorkCommitted))
	res, err := im.ScanSource(context.Background(), set, st.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	return im, res.Batch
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
