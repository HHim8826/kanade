package stream

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeSource serves a byte slice with an artificial first-byte delay, like Drive.
type fakeSource struct {
	data  []byte
	delay time.Duration
	calls atomic.Int64
	mu    sync.Mutex // for data replaced (put)
}

func (s *fakeSource) OpenRange(ctx context.Context, _ string, start, end int64) (*http.Response, error) {
	s.calls.Add(1)
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	s.mu.Lock()
	data := s.data
	s.mu.Unlock()
	if end < 0 {
		end = int64(len(data)) - 1
	}
	return &http.Response{StatusCode: 206, Body: io.NopCloser(bytes.NewReader(data[start : end+1]))}, nil
}

// put has other bytes at the same place.
func (s *fakeSource) put(data []byte) {
	s.mu.Lock()
	s.data = data
	s.mu.Unlock()
}

func newCache(t *testing.T, size int, budget int64, delay time.Duration) (*Cache, *fakeSource) {
	t.Helper()
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(rand.IntN(256))
	}
	src := &fakeSource{data: data, delay: delay}
	c, err := NewCache(src, t.TempDir(), budget, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return c, src
}

func get(c *Cache, id string, size int64, rangeHeader string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/x", nil)
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	rec := httptest.NewRecorder()
	c.Serve(rec, req, id, size, "audio/flac", "abc")
	return rec
}

func TestRangesReturnExactBytes(t *testing.T) {
	const size = 5*blockSize + 1234
	c, src := newCache(t, size, 64<<20, 0)
	cases := []struct {
		hdr        string
		start, end int
		code       int
	}{
		{"", 0, size - 1, 200},
		{"bytes=0-0", 0, 0, 206},
		{"bytes=100-", 100, size - 1, 206},
		{"bytes=-500", size - 500, size - 1, 206},
		{fmt.Sprintf("bytes=%d-%d", blockSize-10, 3*blockSize+10), blockSize - 10, 3*blockSize + 10, 206},
		{"bytes=0-99999999", 0, size - 1, 206},
	}
	for _, tc := range cases {
		rec := get(c, "f", size, tc.hdr)
		if rec.Code != tc.code {
			t.Fatalf("%q: status %d", tc.hdr, rec.Code)
		}
		if !bytes.Equal(rec.Body.Bytes(), src.data[tc.start:tc.end+1]) {
			t.Fatalf("%q: wrong bytes", tc.hdr)
		}
	}
	if rec := get(c, "f", size, fmt.Sprintf("bytes=%d-", size)); rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("past end: %d", rec.Code)
	}
}

// A source's file imported again with other bytes stays at the same place: what is cached of the
// old bytes is never served for the new ones (same size), nor taken for a size gone wrong (another
// size); a request still reading the old copy finishes with it (review #214).
func TestOtherContentAtTheSamePlace(t *testing.T) {
	const size = 3*blockSize + 10
	const id = "s3:1:Album/01.flac"
	c, src := newCache(t, size, 64<<20, 0)
	serve := func(version string, size int64) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c.Serve(rec, httptest.NewRequest("GET", "/x", nil), id, size, "audio/flac", version)
		return rec
	}
	old := bytes.Clone(src.data)
	if rec := serve("sha-1", size); !bytes.Equal(rec.Body.Bytes(), old) {
		t.Fatal("first play")
	}
	held, err := c.acquire(id, "sha-1", size) // a request still reading the old copy
	if err != nil {
		t.Fatal(err)
	}

	same := bytes.Clone(old)
	same[0], same[size-1] = same[0]^0xff, same[size-1]^0xff
	src.put(same)
	if rec := serve("sha-2", size); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), same) {
		t.Fatalf("same size: %d, the old bytes %v", rec.Code, bytes.Equal(rec.Body.Bytes(), old))
	}
	if _, _, ok := c.Hold(id, "sha-1"); ok {
		t.Fatal("the old copy held out for the old bytes still")
	}
	if path, release, ok := c.Hold(id, "sha-2"); !ok {
		t.Fatal("the new copy not held out")
	} else if b, _ := os.ReadFile(path); !bytes.Equal(b, same) {
		t.Fatal("the new copy has other bytes")
	} else {
		release()
	}
	var b bytes.Buffer
	if err := held.copyRange(context.Background(), &b, 0, size-1); err != nil || !bytes.Equal(b.Bytes(), old) {
		t.Fatalf("the reader of the old copy: %v", err)
	}
	c.release(held)

	longer := append(bytes.Clone(same), 1, 2, 3)
	src.put(longer)
	if rec := serve("sha-3", size+3); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), longer) {
		t.Fatalf("another size: %d %s", rec.Code, rec.Body.String())
	}
	if used := c.Used(); used != size+3 {
		t.Fatalf("cached %d bytes: the old copies kept", used)
	}
}

func TestConcurrentRequestsShareOneDownload(t *testing.T) {
	const size = 8 * blockSize
	c, src := newCache(t, size, 64<<20, 50*time.Millisecond)
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := get(c, "f", size, "bytes=0-1000"); rec.Code != 206 {
				t.Errorf("status %d", rec.Code)
			}
		}()
	}
	wg.Wait()
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("source requests = %d, want 1", n)
	}
}

func TestFarSeekStartsSecondFillerWithoutRefetching(t *testing.T) {
	const size = 64 * blockSize // 16 MiB
	c, src := newCache(t, size, 64<<20, 20*time.Millisecond)
	get(c, "f", size, "bytes=0-100")
	far := size - blockSize
	if rec := get(c, "f", size, fmt.Sprintf("bytes=%d-%d", far, far+100)); !bytes.Equal(rec.Body.Bytes(), src.data[far:far+101]) {
		t.Fatal("wrong bytes after seek")
	}
	// Let both fillers finish; together they must not fetch more than the file.
	deadline := time.Now().Add(5 * time.Second)
	for c.Stats.SourceBytes.Load() < size && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if got := c.Stats.SourceBytes.Load(); got != size {
		t.Fatalf("fetched %d bytes for a %d-byte file", got, size)
	}
	if n := src.calls.Load(); n != 2 {
		t.Fatalf("source requests = %d, want 2", n)
	}
	if !bytes.Equal(get(c, "f", size, "").Body.Bytes(), src.data) {
		t.Fatal("full read after fill differs")
	}
}

func TestBudgetEvictsIdleFiles(t *testing.T) {
	const size = 4 * blockSize
	c, src := newCache(t, 3*size, 2*size, 0)
	for _, id := range []string{"a", "b"} {
		get(c, id, size, "")
	}
	c.mu.Lock()
	for _, cf := range c.files {
		cf.lastUse = time.Now().Add(-time.Hour) // both idle
	}
	c.mu.Unlock()
	get(c, "c", size, "")
	c.mu.Lock()
	n := len(c.files)
	c.mu.Unlock()
	if n != 2 {
		t.Fatalf("files in cache = %d, want 2 within budget", n)
	}
	// A file larger than the whole cache is passed straight through.
	rec := get(c, "big", 3*size, "")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), src.data) || c.Used() > 2*size {
		t.Fatalf("file over budget: %d, %d bytes, used %d", rec.Code, rec.Body.Len(), c.Used())
	}
}

// The budget holds even when the cached files were used moments ago, and with files in use a new
// one is passed through rather than cached.
func TestBudgetIsHard(t *testing.T) {
	const size = 2 * blockSize
	c, src := newCache(t, size, size, 0)
	get(c, "a", size, "")
	rec := get(c, "b", size, "") // a was just played: still dropped, since b does not fit beside it
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), src.data) || c.Used() > size {
		t.Fatalf("recently used: %d, used %d", rec.Code, c.Used())
	}
	held, err := c.acquire("b", "abc", size) // b is being played
	if err != nil {
		t.Fatal(err)
	}
	rec = get(c, "c", size, "bytes=10-99")
	if rec.Code != http.StatusPartialContent || !bytes.Equal(rec.Body.Bytes(), src.data[10:100]) || c.Used() > size {
		t.Fatalf("pass-through: %d, used %d", rec.Code, c.Used())
	}
	c.mu.Lock()
	_, cached := c.files["c"]
	c.mu.Unlock()
	if cached {
		t.Fatal("c was cached over the budget")
	}
	c.release(held)
	if err := c.Prefetch("d", "abc", size); err != nil || c.Used() > size {
		t.Fatalf("prefetch: %v, used %d", err, c.Used())
	}
	// Low disk: the same limits, and nothing idle is kept.
	c.SetLean(true)
	get(c, "e", size, "")
	if c.Used() > size {
		t.Fatalf("lean: used %d", c.Used())
	}
}

// A file whose Drive content changed is dropped, at once or after its last reader.
func TestForget(t *testing.T) {
	const size = 2 * blockSize
	c, src := newCache(t, size, 2*size, 0)
	get(c, "a", size, "")
	c.Forget("a")
	if c.Used() != 0 {
		t.Fatalf("used %d after forget", c.Used())
	}
	held, _ := c.acquire("a", "abc", size)
	c.Forget("a")
	if rec := get(c, "a", size, ""); !bytes.Equal(rec.Body.Bytes(), src.data) || c.Used() != 2*size {
		t.Fatalf("fresh copy beside the old one: used %d", c.Used()) // both counted
	}
	old := held.f.Name()
	c.release(held)
	if c.Used() != size {
		t.Fatalf("old copy kept: used %d", c.Used())
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old file still on disk: %v", err)
	}
}

func TestClientDisconnectStopsWaiting(t *testing.T) {
	const size = 4 * blockSize
	c, _ := newCache(t, size, 64<<20, 2*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "/x", nil).WithContext(ctx)
	done := make(chan struct{})
	go func() {
		c.Serve(httptest.NewRecorder(), req, "f", size, "audio/flac", "")
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("request kept waiting after the client left")
	}
}

// Playing, prefetching, trimming and forgetting at once stays within the budget (run with -race).
func TestConcurrentUseKeepsBudget(t *testing.T) {
	const size = blockSize
	c, src := newCache(t, size, 2*size, time.Millisecond)
	var wg sync.WaitGroup
	var over atomic.Bool
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				id := fmt.Sprint((g + i) % 5)
				switch i % 6 {
				case 0:
					c.Prefetch(id, "abc", size)
				case 1:
					c.Trim()
				case 2:
					c.Forget(id)
				default:
					if rec := get(c, id, size, "bytes=0-1023"); !bytes.Equal(rec.Body.Bytes(), src.data[:1024]) {
						t.Errorf("wrong bytes for %s: %d", id, rec.Code)
					}
				}
				if c.Used() > 2*size {
					over.Store(true)
				}
			}
		}(g)
	}
	wg.Wait()
	if over.Load() {
		t.Fatal("went over the budget")
	}
}

// A file wholly cached is told of once, and can be held to read its copy: a held copy is not
// evicted, and a partial one cannot be held (review #136).
func TestWholeFilesCanBeHeld(t *testing.T) {
	const size = 3*blockSize + 100
	c, src := newCache(t, 2*size, size+blockSize, 0)
	whole := make(chan string, 4)
	c.OnWhole = func(id string) { whole <- id }
	get(c, "a", size, "bytes=0-99")
	if _, _, ok := c.Hold("b", "abc"); ok {
		t.Fatal("held a file never cached")
	}
	select {
	case id := <-whole:
		if id != "a" {
			t.Fatalf("whole: %q", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not told the file is whole")
	}
	path, release, ok := c.Hold("a", "abc")
	if !ok {
		t.Fatal("cannot hold a whole file")
	}
	if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, src.data[:size]) {
		t.Fatalf("held copy: %d bytes, %v", len(b), err)
	}
	// Held, it stays while another file wants the room; once released it can go.
	c.mu.Lock()
	c.files["a"].lastUse = time.Now().Add(-time.Hour)
	c.mu.Unlock()
	if rec := get(c, "b", size, "bytes=0-9"); rec.Code != http.StatusPartialContent {
		t.Fatalf("b: %d", rec.Code)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("held copy gone: %v", err)
	}
	release()
	select {
	case id := <-whole:
		if id != "a" {
			t.Fatalf("told twice, or of %q", id)
		}
		t.Fatal("told of a again")
	case <-time.After(200 * time.Millisecond):
	}
}

// slowBody gives its bytes a little at a time, like a long download.
type slowBody struct {
	ctx  context.Context
	data []byte
}

func (b *slowBody) Read(p []byte) (int, error) {
	if len(b.data) == 0 {
		return 0, io.EOF
	}
	select {
	case <-time.After(5 * time.Millisecond):
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	}
	n := copy(p[:min(len(p), 16<<10)], b.data)
	b.data = b.data[n:]
	return n, nil
}

func (b *slowBody) Close() error { return nil }

type slowSource struct{ data []byte }

func (s *slowSource) OpenRange(ctx context.Context, _ string, start, end int64) (*http.Response, error) {
	if end < 0 {
		end = int64(len(s.data)) - 1
	}
	return &http.Response{StatusCode: 206, Body: &slowBody{ctx, s.data[start : end+1]}}, nil
}

// Songs skipped after a few seconds stop downloading (review #153): only the one played last and
// the one prefetched last go on; what the others have stays.
func TestSkippedSongsStopDownloading(t *testing.T) {
	const size = 64 * blockSize
	src := &slowSource{data: make([]byte, size)}
	c, err := NewCache(src, t.TempDir(), 1<<30, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 10 {
		id := fmt.Sprint("song", i)
		if rec := get(c, id, size, "bytes=0-1000"); rec.Code != 206 {
			t.Fatalf("%s: %d", id, rec.Code)
		}
		c.Prefetch(fmt.Sprint("song", i+1), "abc", size)
	}
	c.mu.Lock()
	running := map[string]int{}
	for id, cf := range c.files {
		cf.mu.Lock()
		for _, fl := range cf.fillers {
			if !fl.done {
				running[id]++
			}
		}
		if id != "song9" && id != "song10" && cf.missing == 0 {
			t.Errorf("%s was downloaded whole", id)
		}
		cf.mu.Unlock()
	}
	c.mu.Unlock()
	if len(running) > 2 || (len(running) == 2 && (running["song9"] == 0 || running["song10"] == 0)) {
		t.Fatalf("downloading %v", running)
	}
	// The one playing goes on to the end without a request holding it.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, release, ok := c.Hold("song9", "abc"); ok {
			release()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the song playing stopped downloading")
}

// A preloaded song that is no longer next stops downloading (review #193): another one preloaded
// instead, or none.
func TestPreloadNoLongerNextStops(t *testing.T) {
	const size = 64 * blockSize
	src := &slowSource{data: make([]byte, size)}
	c, err := NewCache(src, t.TempDir(), 1<<30, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	running := func(id string) bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		cf := c.files[id]
		if cf == nil {
			return false
		}
		cf.mu.Lock()
		defer cf.mu.Unlock()
		for _, fl := range cf.fillers {
			if !fl.done {
				return true
			}
		}
		return false
	}
	get(c, "a", size, "bytes=0-1000")
	c.Prefetch("b", "abc", size)
	if !running("b") {
		t.Fatal("b is not preloaded")
	}
	c.Prefetch("c", "abc", size) // c moved before b
	if running("b") || !running("c") {
		t.Fatalf("another next: b %v, c %v", running("b"), running("c"))
	}
	c.Unprefetch() // c removed, and nothing after a
	if _, next := c.Playing(); next != "" || running("c") {
		t.Fatalf("none next: %q, c %v", next, running("c"))
	}
	if !running("a") {
		t.Fatal("the song playing stopped downloading")
	}
}

// A song played without a request here (lite mode re-encodes it) is the one played all the same:
// the download of the one played before stops; the preload goes on (review #208).
func TestPlayStopsTheOneBefore(t *testing.T) {
	const size = 64 * blockSize
	src := &slowSource{data: make([]byte, size)}
	c, err := NewCache(src, t.TempDir(), 1<<30, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	running := func(id string) bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		cf := c.files[id]
		if cf == nil {
			return false
		}
		cf.mu.Lock()
		defer cf.mu.Unlock()
		for _, fl := range cf.fillers {
			if !fl.done {
				return true
			}
		}
		return false
	}
	get(c, "a", size, "bytes=0-1000")
	c.Prefetch("n", "abc", size)
	if !running("a") || !running("n") {
		t.Fatalf("a %v, n %v", running("a"), running("n"))
	}
	c.Play("b")
	if cur, next := c.Playing(); cur != "b" || next != "n" || running("a") || !running("n") {
		t.Fatalf("playing %q, next %q; a %v, n %v", cur, next, running("a"), running("n"))
	}
}

// A song a player loads ahead (gapless playback) is the one preloaded, not the one played: the song
// playing goes on downloading, and the one ahead after its request, until Play says it plays.
func TestLoadedAheadIsNotPlayed(t *testing.T) {
	const size = 64 * blockSize
	src := &slowSource{data: make([]byte, size)}
	c, err := NewCache(src, t.TempDir(), 1<<30, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	running := func(id string) bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		cf := c.files[id]
		if cf == nil {
			return false
		}
		cf.mu.Lock()
		defer cf.mu.Unlock()
		for _, fl := range cf.fillers {
			if !fl.done {
				return true
			}
		}
		return false
	}
	get(c, "a", size, "bytes=0-1000")
	req := httptest.NewRequest("GET", "/x", nil)
	req.Header.Set("Range", "bytes=0-1000")
	rec := httptest.NewRecorder()
	c.ServeAhead(rec, req, "b", size, "audio/flac", "abc")
	if rec.Code != 206 || rec.Body.Len() != 1001 {
		t.Fatalf("ahead: %d, %d bytes", rec.Code, rec.Body.Len())
	}
	if cur, next := c.Playing(); cur != "a" || next != "b" || !running("a") || !running("b") {
		t.Fatalf("loaded ahead: playing %q, next %q; a %v, b %v", cur, next, running("a"), running("b"))
	}
	c.Play("b")
	if cur, _ := c.Playing(); cur != "b" || running("a") || !running("b") {
		t.Fatalf("played: playing %q; a %v, b %v", cur, running("a"), running("b"))
	}
}

// A prefetch waits while downloads are running; a request never does.
func TestPrefetchWaitsItsTurn(t *testing.T) {
	const size = 64 * blockSize
	src := &slowSource{data: make([]byte, size)}
	c, _ := NewCache(src, t.TempDir(), 1<<30, slog.New(slog.NewTextHandler(io.Discard, nil)))
	get(c, "a", size, "bytes=0-10")
	get(c, "a", size, fmt.Sprintf("bytes=%d-%d", 20*blockSize, 20*blockSize+10))
	get(c, "a", size, fmt.Sprintf("bytes=%d-%d", 40*blockSize, 40*blockSize+10))
	c.Prefetch("b", "abc", size)
	c.mu.Lock()
	_, started := c.files["b"]
	c.mu.Unlock()
	if started {
		t.Fatal("prefetched beside 3 downloads")
	}
	if rec := get(c, "b", size, "bytes=0-10"); rec.Code != 206 {
		t.Fatalf("a request waited: %d", rec.Code)
	}
}

type failingSource struct {
	fail  int // first calls that fail
	err   error
	calls atomic.Int64
	data  []byte
}

func (s *failingSource) OpenRange(ctx context.Context, _ string, start, end int64) (*http.Response, error) {
	if s.calls.Add(1) <= int64(s.fail) {
		return nil, s.err
	}
	if end < 0 {
		end = int64(len(s.data)) - 1
	}
	return &http.Response{StatusCode: 206, Body: io.NopCloser(bytes.NewReader(s.data[start : end+1]))}, nil
}

// Drive failing is answered before any header goes out (review #167): a 503 that says why, after
// tries spaced out; a failure that passes is not seen at all.
func TestDriveFailureIsAnswered(t *testing.T) {
	const size = 4 * blockSize
	notConnected := fmt.Errorf("google drive is not connected")
	src := &failingSource{fail: 100, err: notConnected, data: make([]byte, size)}
	c, _ := NewCache(src, t.TempDir(), 1<<30, slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.Explain = func(err error) (string, bool) {
		if errors.Is(err, notConnected) {
			return "not_connected", true
		}
		return "drive", false
	}
	t0 := time.Now()
	rec := get(c, "f", size, "bytes=0-")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Content-Length") != "" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d, headers %v", rec.Code, rec.Header())
	}
	if body := rec.Body.String(); !strings.Contains(body, `"reason":"not_connected"`) || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("body %s, Retry-After %q", body, rec.Header().Get("Retry-After"))
	}
	if n := src.calls.Load(); n != 3 {
		t.Fatalf("%d tries", n)
	}
	if d := time.Since(t0); d < 1400*time.Millisecond {
		t.Fatalf("3 tries in %v: not spaced out", d)
	}

	src = &failingSource{fail: 2, err: fmt.Errorf("drive 503"), data: make([]byte, size)}
	for i := range src.data {
		src.data[i] = byte(i)
	}
	c, _ = NewCache(src, t.TempDir(), 1<<30, slog.New(slog.NewTextHandler(io.Discard, nil)))
	rec = get(c, "f", size, "")
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), src.data) {
		t.Fatalf("after two failures: %d", rec.Code)
	}
}

// A file moved to another place is played from what is cached under its new reference; one not
// cached whole stays under the old one.
func TestMovedKeepsTheCopy(t *testing.T) {
	const size = 2*blockSize + 7
	c, src := newCache(t, size, 4*size, 0)
	if rec := get(c, "a", size, ""); !bytes.Equal(rec.Body.Bytes(), src.data) {
		t.Fatal("first read")
	}
	c.Play("a")
	calls := src.calls.Load()
	c.Moved("a", "b")
	if rec := get(c, "b", size, "bytes=5-"); !bytes.Equal(rec.Body.Bytes(), src.data[5:]) || src.calls.Load() != calls {
		t.Fatalf("moved: %d bytes, %d more requests", rec.Body.Len(), src.calls.Load()-calls)
	}
	if _, _, ok := c.Hold("a", "abc"); ok {
		t.Fatal("still under the old reference")
	}
	if cur, _ := c.Playing(); cur != "b" {
		t.Fatalf("playing %q", cur)
	}
	part, _ := c.acquire("c", "abc", size)
	defer c.release(part)
	c.Moved("c", "d")
	c.mu.Lock()
	_, old := c.files["c"]
	_, moved := c.files["d"]
	c.mu.Unlock()
	if !old || moved {
		t.Fatalf("a file not cached whole: under the old reference %v, the new %v", old, moved)
	}
}

// Other bytes of the same size at a source's place, replaced there since the library read it
// (review #293), are not kept as the content asked for: not held out whole, nor copied for a
// re-encoding, which ends in ErrChanged; the next request fetches it anew, the right bytes then.
func TestOtherBytesNotKeptAsAsked(t *testing.T) {
	const size = 3*blockSize + 10
	const id = "s3:1:Album/01.flac"
	c, src := newCache(t, size, 64<<20, 0)
	right := bytes.Clone(src.data)
	sum := sha256.Sum256(right)
	version := hex.EncodeToString(sum[:])
	wrong := bytes.Clone(right)
	wrong[size/2] ^= 0xff
	src.put(wrong)

	var b bytes.Buffer
	if err := c.Copy(context.Background(), &b, id, version, size); !errors.Is(err, ErrChanged) {
		t.Fatalf("copy of other bytes: %v", err)
	}
	if _, _, ok := c.Hold(id, version); ok {
		t.Fatal("other bytes held out as the content asked for")
	}
	rec := httptest.NewRecorder()
	c.Serve(rec, httptest.NewRequest("GET", "/x", nil), id, size, "audio/flac", version)
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		c.mu.Lock()
		cf := c.files[id]
		c.mu.Unlock()
		if cf == nil {
			break // dropped once checked
		}
		if time.Now().After(deadline) {
			t.Fatal("other bytes kept")
		}
	}

	src.put(right)
	b.Reset()
	if err := c.Copy(context.Background(), &b, id, version, size); err != nil || !bytes.Equal(b.Bytes(), right) {
		t.Fatalf("copy of the right bytes: %v", err)
	}
	if path, release, ok := c.Hold(id, version); !ok {
		t.Fatal("the right bytes not held out")
	} else if got, _ := os.ReadFile(path); !bytes.Equal(got, right) {
		t.Fatal("held out other bytes")
	} else {
		release()
	}

	// Straight from the source when the cache has no room, checked all the same.
	small, src2 := newCache(t, size, size-1, 0)
	src2.put(wrong)
	if err := small.Copy(context.Background(), io.Discard, id, version, size); !errors.Is(err, ErrChanged) {
		t.Fatalf("copy past the cache: %v", err)
	}
}

// A file moved to another place as its check ends is known there: OnWhole is told one of its names
// (run with -race).
func TestMovedAsItIsChecked(t *testing.T) {
	const size = blockSize + 7
	for range 50 {
		c, _ := newCache(t, size, 4*size, 0)
		var wg sync.WaitGroup
		wg.Add(1)
		c.OnWhole = func(string) { wg.Done() }
		get(c, "a", size, "")
		for moved := false; !moved; {
			c.Moved("a", "b")
			c.mu.Lock()
			_, moved = c.files["b"]
			c.mu.Unlock()
		}
		wg.Wait()
	}
}

// A range asked for of other content (If-Range) is answered with the whole of this (RFC 9110 13.1.5).
func TestIfRange(t *testing.T) {
	const size = blockSize + 7
	c, _ := newCache(t, size, 4*size, 0)
	for etag, want := range map[string]int{`"abc"`: 206, `"abc-opus128"`: 200} {
		req := httptest.NewRequest("GET", "/x", nil)
		req.Header.Set("Range", "bytes=100-")
		req.Header.Set("If-Range", etag)
		rec := httptest.NewRecorder()
		c.Serve(rec, req, "a", size, "audio/flac", "abc")
		if rec.Code != want {
			t.Errorf("If-Range %s: %d %s", etag, rec.Code, rec.Header().Get("Content-Range"))
		}
	}
}

// A file in a bucket is named by its whole path, longer than a name on this disk may be: it plays,
// whole and in parts, is preloaded, copied and held as any other (review #327).
func TestLongReferences(t *testing.T) {
	const size = 2*blockSize + 77
	for _, n := range []int{200, 250, 300, 900} {
		c, src := newCache(t, size, 64<<20, 0)
		id := "s3:4:" + strings.Repeat("歌/", n)[:n-5]
		sum := sha256.Sum256(src.data)
		version := hex.EncodeToString(sum[:])
		if err := c.Prefetch(id, version, size); err != nil {
			t.Fatalf("%d bytes: preload: %v", n, err)
		}
		var out bytes.Buffer
		if err := c.Copy(context.Background(), &out, id, version, size); err != nil || !bytes.Equal(out.Bytes(), src.data) {
			t.Fatalf("%d bytes: copy: %v", n, err)
		}
		if _, release, ok := c.Hold(id, version); !ok {
			t.Fatalf("%d bytes: not held", n)
		} else {
			release()
		}
		c.Forget(id)
		if rec := get(c, id, size, ""); rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), src.data) {
			t.Fatalf("%d bytes: whole: %d", n, rec.Code)
		}
		if rec := get(c, id, size, "bytes=100-199"); rec.Code != 206 || !bytes.Equal(rec.Body.Bytes(), src.data[100:200]) {
			t.Fatalf("%d bytes: a part: %d", n, rec.Code)
		}
	}
}

// With the cache's folder gone (or full, or read-only) songs play straight from their source; that
// the disk failed is not said to be the source's failing (review #327).
func TestCacheNotWritable(t *testing.T) {
	const size = blockSize + 5
	c, src := newCache(t, size, 64<<20, 0)
	c.Explain = func(error) (string, bool) { return "drive", false }
	if err := os.RemoveAll(c.dir); err != nil {
		t.Fatal(err)
	}
	if rec := get(c, "f", size, "bytes=10-"); rec.Code != 206 || !bytes.Equal(rec.Body.Bytes(), src.data[10:]) {
		t.Fatalf("status %d", rec.Code)
	}
	var out bytes.Buffer
	if err := c.Copy(context.Background(), &out, "f", "abc", size); err != nil || !bytes.Equal(out.Bytes(), src.data) {
		t.Fatalf("copy: %v", err)
	}
	if err := c.Prefetch("f", "abc", size); err != nil {
		t.Fatalf("preload: %v", err)
	}
	rec := httptest.NewRecorder()
	c.Unavailable(rec, &sourceError{&diskError{errors.New("no space left on device")}})
	if !strings.Contains(rec.Body.String(), `"reason":"cache"`) {
		t.Fatalf("said %s", rec.Body)
	}
}

// The disk fills up while a song is cached: its file is made (they are sparse), and a block cannot be
// written. The rest is read from the source, by a request playing on, by one from the middle, and by
// lite mode, which still checks the content.
func TestCacheDiskFull(t *testing.T) {
	const size = 8 * blockSize
	c, src := newCache(t, size, 64<<20, 0)
	sum := sha256.Sum256(src.data)
	version := hex.EncodeToString(sum[:])
	full := func(id, version string) { // two blocks there, and no more to be written
		t.Helper()
		cf, err := c.acquire(id, version, size)
		if err != nil {
			t.Fatal(err)
		}
		defer c.release(cf)
		cf.mu.Lock()
		defer cf.mu.Unlock()
		if _, err := cf.f.WriteAt(src.data[:2*blockSize], 0); err != nil {
			t.Fatal(err)
		}
		cf.have[0], cf.have[1], cf.missing = true, true, cf.missing-2
		ro, err := os.Open(cf.f.Name())
		if err != nil {
			t.Fatal(err)
		}
		cf.f.Close()
		cf.f = ro
	}
	full("f", "abc")
	for _, from := range []int{0, 3*blockSize + 7} {
		rec := get(c, "f", size, fmt.Sprintf("bytes=%d-", from))
		if rec.Code != 206 || !bytes.Equal(rec.Body.Bytes(), src.data[from:]) {
			t.Errorf("from %d: status %d, %d of %d bytes", from, rec.Code, rec.Body.Len(), size-from)
		}
	}
	full("g", version)
	var out bytes.Buffer
	if err := c.Copy(context.Background(), &out, "g", version, size); err != nil || !bytes.Equal(out.Bytes(), src.data) {
		t.Errorf("copy: %v, %d bytes", err, out.Len())
	}
	src.data[size-1]++
	full("h", version)
	if err := c.Copy(context.Background(), io.Discard, "h", version, size); !errors.Is(err, ErrChanged) {
		t.Errorf("copy of other content: %v", err)
	}
}
