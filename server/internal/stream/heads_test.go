package stream

import (
	"bytes"
	"io"
	"log/slog"
	"testing"
	"time"
)

func withHeads(t *testing.T, c *Cache, src Source, budget int64) *Heads {
	t.Helper()
	h, err := NewHeads(t.TempDir(), budget, src, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	c.Heads = h
	return h
}

func waitHead(t *testing.T, h *Heads, version string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !h.Has(version); {
		if time.Now().After(deadline) {
			t.Fatalf("start of %s not kept", version)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestHeadBytes(t *testing.T) {
	for _, tc := range []struct {
		bitrate int
		size    int64
		want    int64
	}{
		{1_057_000, 40 << 20, 4 * blockSize}, // CD FLAC: six seconds, up to whole blocks
		{4_600_000, 80 << 20, MaxHead},       // hi-res: at most MaxHead
		{128_000, 5 << 20, blockSize},        // a small MP3: one block at least
		{0, 40 << 20, 4 * blockSize},         // not known: a megabyte
		{1_057_000, 100_000, 100_000},        // never more than the file
	} {
		if got := HeadBytes(tc.bitrate, tc.size); got != tc.want {
			t.Errorf("HeadBytes(%d, %d) = %d, want %d", tc.bitrate, tc.size, got, tc.want)
		}
	}
}

// A song whose start was read ahead begins from it at once, and the rest comes as before.
func TestWarmedSongStartsAtOnce(t *testing.T) {
	size := 3*blockSize + 1000
	c, src := newCache(t, size, 64<<20, 300*time.Millisecond)
	h := withHeads(t, c, src, 16<<20)
	c.Warm([]HeadJob{{ID: "f", Version: "abc", Bytes: 2 * blockSize}})
	waitHead(t, h, "abc")
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("%d reads to keep the start, want 1", n)
	}
	began := time.Now()
	rec := get(c, "f", int64(size), "bytes=0-1023")
	if took := time.Since(began); took > 150*time.Millisecond {
		t.Errorf("start took %v though it was kept", took)
	}
	if rec.Code != 206 || !bytes.Equal(rec.Body.Bytes(), src.data[:1024]) {
		t.Fatalf("start: %d, %d bytes", rec.Code, rec.Body.Len())
	}
	// What follows the start was fetched at once, without waiting for a request to need it.
	rec = get(c, "f", int64(size), "")
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), src.data) {
		t.Fatalf("whole: %d, %d bytes", rec.Code, rec.Body.Len())
	}
	if n := src.calls.Load(); n != 2 {
		t.Errorf("%d reads in all, want 2 (the start, then the rest from where it ends)", n)
	}
}

// A song whose start is cached already, or kept, is not read again.
func TestWarmSkipsWhatIsThere(t *testing.T) {
	size := 2 * blockSize
	c, src := newCache(t, size, 64<<20, 0)
	h := withHeads(t, c, src, 16<<20)
	get(c, "f", int64(size), "")
	calls := src.calls.Load()
	c.Warm([]HeadJob{{ID: "f", Version: "abc", Bytes: blockSize}})
	c.Warm([]HeadJob{{ID: "g", Version: "def", Bytes: blockSize}})
	waitHead(t, h, "def")
	c.Warm([]HeadJob{{ID: "g", Version: "def", Bytes: blockSize}})
	time.Sleep(50 * time.Millisecond)
	if n := src.calls.Load() - calls; n != 1 {
		t.Errorf("%d reads, want 1 (g's start once)", n)
	}
	if h.Has("abc") {
		t.Error("the start of a song cached was kept apart too")
	}
	// Nothing while the disk is low.
	c.SetLean(true)
	c.Warm([]HeadJob{{ID: "h", Version: "ghi", Bytes: blockSize}})
	time.Sleep(50 * time.Millisecond)
	if h.Has("ghi") {
		t.Error("a start was read ahead while the disk is low")
	}
}

// The starts are held to their budget, the ones used longest ago going first, and Trim empties them.
func TestHeadsBudget(t *testing.T) {
	size := 4 * blockSize
	c, src := newCache(t, size, 64<<20, 0)
	h := withHeads(t, c, src, 3*blockSize)
	for _, v := range []string{"a1", "a2", "a3"} {
		c.Warm([]HeadJob{{ID: v, Version: v, Bytes: blockSize}})
		waitHead(t, h, v)
		time.Sleep(20 * time.Millisecond) // their times differ
	}
	h.Head("a1") // used: kept over a2
	time.Sleep(20 * time.Millisecond)
	c.Warm([]HeadJob{{ID: "a4", Version: "a4", Bytes: blockSize}})
	waitHead(t, h, "a4")
	for deadline := time.Now().Add(2 * time.Second); h.Has("a2") && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if h.Has("a2") || !h.Has("a1") || !h.Has("a4") {
		t.Errorf("kept a1 %v a2 %v a3 %v a4 %v; want the one used longest ago (a2) gone", h.Has("a1"), h.Has("a2"), h.Has("a3"), h.Has("a4"))
	}
	if u := h.Used(); u > 3*blockSize {
		t.Errorf("%d bytes kept, over the budget", u)
	}
	if freed := c.Trim(); freed < 2*blockSize || h.Used() != 0 {
		t.Errorf("Trim freed %d, %d left", freed, h.Used())
	}
}

// A start kept of other content (a longer file, or bytes changed) is not put in place.
func TestHeadOfOtherContentIgnored(t *testing.T) {
	size := blockSize / 2
	c, src := newCache(t, size, 64<<20, 0)
	h := withHeads(t, c, src, 16<<20)
	c.Warm([]HeadJob{{ID: "f", Version: "abc", Bytes: int64(size)}})
	waitHead(t, h, "abc")
	rec := get(c, "f", int64(size), "")
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), src.data) {
		t.Fatalf("small file from its start: %d, %d bytes", rec.Code, rec.Body.Len())
	}
	c.Forget("f")
	src.put(make([]byte, size/2)) // the file got shorter at the same version (it cannot, but it must not break)
	rec = get(c, "f", int64(size/2), "")
	if rec.Code != 200 || rec.Body.Len() != size/2 {
		t.Fatalf("shorter file: %d, %d bytes", rec.Code, rec.Body.Len())
	}
}
