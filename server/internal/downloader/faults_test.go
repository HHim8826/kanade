package downloader

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func noisePNG(t *testing.T, n int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	r := rand.New(rand.NewSource(1))
	for x := range n {
		for y := range n {
			img.Set(x, y, color.RGBA{uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256)), 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// An album's scans that land in a round of their own, after the album's, go into its gallery.
func TestScansInARoundOfTheirOwn(t *testing.T) {
	r := newRigWith(t, 105_000, map[string]string{"A/A Scans/back.png": noisePNG(t, 183)}, true)
	id := r.add(t, nil)
	waitFor(t, "every round", 90*time.Second, func() bool {
		v, _ := r.svc.Get(r.ctx, id)
		if v.State == StateFailed {
			t.Fatal(v.Error)
		}
		return r.finished(id)
	})
	row, _ := r.svc.load(r.ctx, id)
	round := map[string]int{}
	for _, f := range row.files {
		round[filepath.Base(f.Path)] = f.Round
	}
	if round["back.png"] <= round["01 tone.flac"] || round["back.png"] <= round["04 tone.ogg"] {
		t.Errorf("rounds %v", round)
	}
	waitFor(t, "the scan in the gallery", 10*time.Second, func() bool {
		var pics int
		r.d.QueryRow(`SELECT count(*) FROM album_images`).Scan(&pics)
		return pics == 2 // the cover and the scan
	})
}

// A round never takes folders without music while music that did not fit is left.
func TestPlanRoundMusicFirst(t *testing.T) {
	files := []FileView{{Index: 1, Path: "A/BK/1.png", Length: 50, Selected: true}, {Index: 2, Path: "A/song.mp3", Length: 100, Selected: true},
		{Index: 3, Path: "B/song.mp3", Length: 30, Selected: true}}
	for _, tc := range []struct {
		avail int64
		want  []int
	}{{1000, []int{2, 3, 1}}, {140, []int{2, 3}}, {90, []int{3}}, {20, []int{2}}} {
		if pick, _, _, _ := planRound(files, tc.avail); fmt.Sprint(pick) != fmt.Sprint(tc.want) {
			t.Errorf("%d bytes: %v, want %v", tc.avail, pick, tc.want)
		}
	}
}

// A file fetched again while the import that lost it is busy with another is imported once it is not.
func TestFetchedAgainWhileBusy(t *testing.T) {
	defer func(d time.Duration) { importRetry = d }(importRetry)
	importRetry = 300 * time.Millisecond
	r := newRigWith(t, 10<<20, nil, false)
	id := r.add(t, nil)
	var first int64
	waitFor(t, "handed over", 30*time.Second, func() bool {
		v, _ := r.svc.Get(r.ctx, id)
		first = v.ImportBatchID
		return first != 0 && v.State != StateDownloading
	})
	os.Remove(filepath.Join(r.tmp, "downloads", fmt.Sprint(id), "Box", "A", "02 tone.mp3"))
	ictx, stop := context.WithCancel(r.ctx)
	done := make(chan struct{})
	go func() { r.imp.Run(ictx); close(done) }()
	waitFor(t, "imported", 60*time.Second, func() bool { return r.finished(id) })
	stop()
	<-done
	// Another song of the batch failed too, and its file is there: it is retried at once.
	if _, err := r.d.Exec(`UPDATE import_items SET state = 'failed', error = 'upload: network down' WHERE batch_id = ? AND rel_path LIKE '%04 tone.ogg'`, first); err != nil {
		t.Fatal(err)
	}
	if res, err := r.imp.Retry(r.ctx, first); err != nil || res.Requeued != 1 || res.Fetching != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	fetched := func() (all, waiting bool) {
		row, _ := r.svc.load(r.ctx, id)
		for _, f := range row.files {
			waiting = waiting || f.Again != 0
			all = all || f.Again != 0 && f.Fetched
		}
		return all, waiting
	}
	waitFor(t, "fetched again", 60*time.Second, func() bool { all, _ := fetched(); return all })
	time.Sleep(2 * importRetry)
	if _, waiting := fetched(); !waiting {
		t.Error("handed back to an import that was busy")
	}
	go r.imp.Run(r.ctx)
	waitFor(t, "both imported", 30*time.Second, func() bool {
		b, _ := r.imp.Batch(r.ctx, first)
		_, waiting := fetched()
		return !waiting && b.State == "done" && b.Counts["failed"] == 0
	})
}
