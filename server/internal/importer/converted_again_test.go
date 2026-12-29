package importer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/storage"
)

// A source's file converted here is not imported again by the next scan: not when it is in the library,
// nor deleted from it, left out in the review, or waiting for that. Canceled, it is found again.
func TestConvertedNotImportedAgain(t *testing.T) {
	wav, err := os.ReadFile("../media/testdata/tone.wav")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	begin := func(t *testing.T) (*Importer, *storage.Set, *storage.Store, func(preview bool) ScanResult) {
		im, _, _ := setup(t)
		withFFmpeg(t, im)
		set := withStores(t, im)
		addFolder(t, set, t.TempDir(), storage.Managed) // where imports go
		if err := set.SetDefault(ctx, "1"); err != nil {
			t.Fatal(err)
		}
		src := t.TempDir()
		for i := range 3 {
			b := append([]byte{}, wav...)
			b[len(b)-1] = byte(i) // each its own
			if err := os.WriteFile(filepath.Join(src, fmt.Sprintf("%02d.wav", i+1)), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		st := addFolder(t, set, src, storage.Source)
		return im, set, st, func(preview bool) ScanResult {
			t.Helper()
			res, err := im.ScanSource(ctx, set, st.ID, preview)
			if err != nil {
				t.Fatal(err)
			}
			return res
		}
	}
	rows := func(im *Importer) (out string) {
		r, _ := im.db.Query(`SELECT path, state FROM source_files ORDER BY path`)
		defer r.Close()
		for r.Next() {
			var p, s string
			r.Scan(&p, &s)
			out += p + "=" + s + " "
		}
		return out
	}

	t.Run("in the library", func(t *testing.T) {
		im, _, _, scan := begin(t)
		runUntilDone(t, im, scan(false).Batch)
		if res := scan(false); res.New != 0 {
			t.Errorf("nothing changed there, and %d files are taken for new: batch %d", res.New, res.Batch)
			t.Log(states(runUntilDone(t, im, res.Batch)))
		}
	})
	t.Run("deleted from the library", func(t *testing.T) {
		im, set, _, scan := begin(t)
		runUntilDone(t, im, scan(false).Batch)
		var track int64
		im.db.QueryRow(`SELECT min(id) FROM tracks`).Scan(&track)
		refs, err := im.lib.DeleteTrack(ctx, track)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range refs {
			if _, err := im.lib.TrashFile(ctx, r, set.Trash); err != nil {
				t.Fatal(err)
			}
		}
		res := scan(false)
		if res.Batch == 0 {
			return
		}
		b := runUntilDone(t, im, res.Batch)
		var n int
		im.db.QueryRow(`SELECT count(*) FROM tracks`).Scan(&n)
		t.Errorf("a song of 3 was deleted by the user; after a scan: %v, %d songs", states(b), n)
	})
	t.Run("left out in the review", func(t *testing.T) {
		im, _, _, scan := begin(t)
		startWorker(t, im)
		res := scan(true)
		waitState(t, im, res.Batch, BatchReview)
		b, err := im.Batch(ctx, res.Batch)
		if err != nil {
			t.Fatal(err)
		}
		if err := im.ApplyOp(ctx, res.Batch, PlanOp{Op: "exclude", Items: []int64{b.Items[0].ID}}); err != nil {
			t.Fatal(err)
		}
		if err := im.Start(ctx, res.Batch); err != nil {
			t.Fatal(err)
		}
		waitState(t, im, res.Batch, BatchDone)
		res = scan(false)
		if res.Batch == 0 {
			return
		}
		waitState(t, im, res.Batch, BatchDone)
		b, _ = im.Batch(ctx, res.Batch)
		t.Errorf("one of 3 was left out; the next scan imports it: %v", states(b))
	})
	t.Run("waiting for review", func(t *testing.T) {
		im, _, _, scan := begin(t)
		startWorker(t, im)
		res := scan(true)
		waitState(t, im, res.Batch, BatchReview)
		if again := scan(false); again.Batch != 0 {
			waitState(t, im, again.Batch, BatchDone)
			b, _ := im.Batch(ctx, again.Batch)
			t.Errorf("batch %d waits for the user's review; a scan meanwhile imports its files in batch %d: %v", res.Batch, again.Batch, states(b))
		}
	})
	t.Run("canceled", func(t *testing.T) {
		im, _, _, scan := begin(t)
		startWorker(t, im)
		res := scan(true)
		waitState(t, im, res.Batch, BatchReview)
		if err := im.Cancel(ctx, res.Batch); err != nil {
			t.Fatal(err)
		}
		if again := scan(true); again.New != 3 {
			t.Errorf("canceled, and the next scan finds %d of the 3 files; known: %s", again.New, rows(im))
		}
	})
}

// A file changed at its source while an older batch waits for review is the newer batch's: canceling
// the older one leaves it known.
func TestCancelOlderBatchOfConverted(t *testing.T) {
	wav, _ := os.ReadFile("../media/testdata/tone.wav")
	ctx := context.Background()
	for _, kind := range []string{"mp3", "wav"} {
		t.Run(kind, func(t *testing.T) {
			im, _, _ := setup(t)
			withFFmpeg(t, im)
			set := withStores(t, im)
			addFolder(t, set, t.TempDir(), storage.Managed)
			set.SetDefault(ctx, "1")
			src := t.TempDir()
			p := filepath.Join(src, "01."+kind)
			write := func(n byte) {
				b := append([]byte{}, wav...)
				if kind == "mp3" {
					b = song(t, fmt.Sprint("Song ", n), "Album", 100)
				}
				b[len(b)-1] = n
				os.WriteFile(p, b, 0o644)
				at := time.Now().Add(time.Duration(n) * time.Hour)
				os.Chtimes(p, at, at)
			}
			write(1)
			st := addFolder(t, set, src, storage.Source)
			startWorker(t, im)
			first, _ := im.ScanSource(ctx, set, st.ID, true)
			waitState(t, im, first.Batch, BatchReview)
			write(2)
			second, _ := im.ScanSource(ctx, set, st.ID, true)
			waitState(t, im, second.Batch, BatchReview)
			if err := im.Cancel(ctx, first.Batch); err != nil {
				t.Fatal(err)
			}
			third, err := im.ScanSource(ctx, set, st.ID, true)
			if third.New+third.Changed > 0 {
				t.Errorf("%+v %v: batch %d still has the file, and batch %d has it too", third, err, second.Batch, third.Batch)
			}
		})
	}
}
