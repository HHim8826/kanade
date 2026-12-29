// Package stream serves audio to players from a local cache that is filled from Drive in the
// background (decision D7): playing a track downloads the whole file once, so seeks after the
// first few seconds are local reads instead of 0.6-second Drive round trips.
//
// The budget is a hard limit on the space the cached files may take (their full sizes, as each
// grows to it). When files being played leave no room, a request is passed straight through from
// Drive instead of cached, and a prefetch is skipped.
package stream

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	blockSize = 256 << 10
	// A request waits for a running download that will reach its block within this distance;
	// a seek further ahead starts a second download at that point.
	fillerReach = 2 << 20
	maxFillers  = 3 // per file
	idleGrace   = 30 * time.Second
	// A prefetch waits its turn: with this many downloads running it is skipped (review #153).
	// Those a request waits for always start.
	busyFills = 3
)

// retryAfter is how long a download waits before trying again after n failures in a row
// (review #167): 0.5 s, then 1 s, 2 s.
func retryAfter(n int) time.Duration { return 500 * time.Millisecond << min(n-1, 4) }

// Source opens a byte range of a remote file; end < 0 means to the end of the file.
type Source interface {
	OpenRange(ctx context.Context, id string, start, end int64) (*http.Response, error)
}

// Local is a Source some of whose files are on the server (a folder store, #99): those are read
// where they are instead of copied into the cache; ok is false for a file elsewhere.
type Local interface {
	LocalFile(ctx context.Context, id string) (f *os.File, ok bool, err error)
	LocalPath(ctx context.Context, id string) (path string, ok bool, err error)
}

// ErrChanged is a file on the server whose size is not the library's: other bytes are there now.
var ErrChanged = errors.New("the file in the storage location changed since it was imported")

// localFile opens id when it is on the server, checked to have the size the library knows.
func (c *Cache) localFile(ctx context.Context, id string, size int64) (f *os.File, ok bool, err error) {
	l, isLocal := c.src.(Local)
	if !isLocal {
		return nil, false, nil
	}
	if f, ok, err = l.LocalFile(ctx, id); !ok || err != nil {
		return nil, ok, err
	}
	if st, err := f.Stat(); err != nil || st.Size() != size {
		f.Close()
		return nil, true, cmp.Or(err, ErrChanged)
	}
	return f, true, nil
}

type Stats struct {
	SourceRequests atomic.Int64
	SourceBytes    atomic.Int64
	ServedBytes    atomic.Int64
}

type Cache struct {
	src    Source
	dir    string
	budget int64
	log    *slog.Logger
	Stats  Stats

	// OnWhole, when set, is told of a file once it is wholly cached (its id), from a goroutine of
	// its own: a copy that can be read through (Hold) without fetching it again.
	OnWhole func(id string)
	// Explain, when set, names why the source failed, for a player to say (review #167): a short
	// code, and whether trying again later can help.
	Explain func(err error) (reason string, lasting bool)
	// Heads, when set, keeps the starts of songs read ahead (Warm): a file begins from its start
	// kept there, the rest fetched at once.
	Heads *Heads

	mu      sync.Mutex
	files   map[string]*file
	retired map[*file]bool // forgotten while being read; still counted until the last reader leaves
	seq     int64          // names cache files, so a new copy never reuses an old one's
	lean    atomic.Bool    // low disk: keep only what is being played
	// The file requested last and the one prefetched last: the song playing and the next one,
	// which keep downloading when no request holds them (review #153).
	current, next string
}

// NewCache starts with an empty cache directory: block maps are not persisted, so a
// leftover file could not be trusted after a restart.
func NewCache(src Source, dir string, budget int64, log *slog.Logger) (*Cache, error) {
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Cache{src: src, dir: dir, budget: budget, log: log, files: map[string]*file{}, retired: map[*file]bool{}}, nil
}

type filler struct {
	pos    int64
	done   bool
	cancel context.CancelFunc
}

type file struct {
	c        *Cache
	id       string
	size     int64
	f        *os.File
	mu       sync.Mutex
	cond     *sync.Cond
	have     []bool
	missing  int // blocks not cached yet
	fillers  []*filler
	failures int
	lastErr  error
	lastUse  time.Time
	readers  int  // requests and prefetches holding it; it is not dropped while held
	stale    bool // its Drive file changed: dropped once the last reader leaves, never handed out again
	// version is the content cached (the asset's SHA-256): a request for other content at the same
	// place (a source's file imported again with other bytes) has the copy dropped and fetched anew.
	version string
	// whole is every block there and checked to be that content (verify); checked is closed once
	// verify has told, either way.
	whole   bool
	checked chan struct{}
}

// errFull means the file does not fit in the budget beside the files in use.
var errFull = errors.New("the stream cache is full")

// diskError is this server's disk failing the cache, not the place a file is read from.
type diskError struct{ err error }

func (e *diskError) Error() string { return "the stream cache cannot be written: " + e.err.Error() }
func (e *diskError) Unwrap() error { return e.err }

// uncached says whether a file is to be read straight from its source: the cache has no room for
// it, or cannot be written (said in the log).
func (c *Cache) uncached(id string, err error) bool {
	var d *diskError
	if errors.As(err, &d) {
		c.log.Error("stream cache", "file", id, "err", err)
		return true
	}
	return errors.Is(err, errFull)
}

// acquire returns the cached file for id with content version, adding it if room can be made, and
// holds it (readers) until release. A copy of other content there is forgotten first: the place
// stays, the bytes there changed (review #214). errFull: no room, even after dropping everything not
// in use. diskError: the cache's folder cannot be written.
func (c *Cache) acquire(id, version string, size int64) (*file, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cf, ok := c.files[id]; ok {
		cf.mu.Lock()
		if cf.version == version {
			defer cf.mu.Unlock()
			if cf.size != size {
				return nil, fmt.Errorf("cached size %d differs from %d", cf.size, size)
			}
			cf.readers++
			cf.lastUse = time.Now()
			return cf, nil
		}
		cf.mu.Unlock()
		c.forgetLocked(id)
	}
	if size > c.budget {
		return nil, errFull
	}
	if !c.evictLocked(size, c.lean.Load()) { // lean: everything not in use goes first
		return nil, errFull
	}
	f, err := os.OpenFile(c.path(id), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, &diskError{err}
	}
	if err := f.Truncate(size); err != nil { // sparse: disk use grows only as blocks arrive
		f.Close()
		os.Remove(f.Name())
		return nil, &diskError{err}
	}
	blocks := int((size + blockSize - 1) / blockSize)
	cf := &file{c: c, id: id, version: version, size: size, f: f, have: make([]bool, blocks), missing: blocks, lastUse: time.Now(), readers: 1,
		checked: make(chan struct{})}
	cf.cond = sync.NewCond(&cf.mu)
	c.files[id] = cf
	if c.Heads != nil {
		if head := c.Heads.Head(version); len(head) > 0 {
			cf.seed(head)
		}
	}
	return cf, nil
}

// seed puts the start of the file kept apart (Heads) in place, in whole blocks, and starts fetching
// what follows at once: a request reading on finds it on its way rather than waiting for the
// source's first answer then.
func (cf *file) seed(head []byte) {
	n := int64(len(head))
	if n > cf.size {
		return // not this file's
	}
	if n < cf.size {
		n = n / blockSize * blockSize
	}
	if n == 0 {
		return
	}
	if _, err := cf.f.WriteAt(head[:n], 0); err != nil {
		return
	}
	cf.mu.Lock()
	defer cf.mu.Unlock()
	blocks := (n + blockSize - 1) / blockSize
	for b := range blocks {
		if !cf.have[b] {
			cf.have[b] = true
			cf.missing--
		}
	}
	if cf.missing == 0 {
		go cf.verify()
		return
	}
	if !cf.coveredLocked(blocks) {
		cf.startFillerLocked(blocks)
	}
}

// Warm asks Heads for the starts of files a player may play soon (the songs on screen, those coming
// up): not those read where they are (a folder store), nor those whose start is cached, nor any while
// the disk is low.
func (c *Cache) Warm(jobs []HeadJob) {
	if c.Heads == nil || c.lean.Load() {
		return
	}
	l, _ := c.src.(Local)
	var want []HeadJob
	for _, j := range jobs {
		if l != nil {
			if _, local, _ := l.LocalPath(context.Background(), j.ID); local {
				continue
			}
		}
		if c.begun(j.ID, j.Version) {
			continue
		}
		want = append(want, j)
	}
	c.Heads.Warm(want)
}

// begun reports whether the cache holds the start of file id of content version.
func (c *Cache) begun(id, version string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	cf, ok := c.files[id]
	if !ok {
		return false
	}
	cf.mu.Lock()
	defer cf.mu.Unlock()
	return cf.version == version && !cf.stale && len(cf.have) > 0 && cf.have[0]
}

// Hold returns the path of id's cached copy of content version when the whole file is there, kept
// (not dropped or evicted) until release is called.
func (c *Cache) Hold(id, version string) (path string, release func(), ok bool) {
	if l, isLocal := c.src.(Local); isLocal {
		if p, local, err := l.LocalPath(context.Background(), id); local {
			return p, func() {}, err == nil
		}
	}
	c.mu.Lock()
	cf, found := c.files[id]
	c.mu.Unlock()
	if found {
		cf.mu.Lock()
		all := cf.missing == 0
		cf.mu.Unlock()
		if all {
			<-cf.checked // a moment: its checksum is being made (verify)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if cf, found = c.files[id]; !found {
		return "", nil, false
	}
	cf.mu.Lock()
	defer cf.mu.Unlock()
	if !cf.whole || cf.stale || cf.version != version {
		return "", nil, false
	}
	cf.readers++
	return cf.f.Name(), func() { c.release(cf) }, true
}

// path is where a copy of file id goes: a name of one length whatever the file's own, which can be a
// whole path in a bucket, longer than a file's name may be (review #327).
func (c *Cache) path(id string) string {
	c.seq++
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(c.dir, hex.EncodeToString(sum[:16])+"."+strconv.FormatInt(c.seq, 10))
}

// release lets go of a file from acquire.
func (c *Cache) release(cf *file) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cf.mu.Lock()
	cf.readers--
	cf.lastUse = time.Now()
	drop := cf.stale && cf.readers == 0
	cf.mu.Unlock()
	if drop {
		c.dropLocked(cf)
	}
	c.settleLocked()
}

// settleLocked stops the downloads of files nobody plays any more (review #153): no request holds
// them, and they are neither the file requested last nor the one prefetched last (a song skipped
// after a few seconds). What they have stays; a request later goes on from there.
func (c *Cache) settleLocked() {
	for _, cf := range c.files {
		if cf.id == c.current || cf.id == c.next {
			continue
		}
		cf.mu.Lock()
		if cf.readers == 0 {
			for _, fl := range cf.fillers {
				fl.cancel()
				fl.done = true
			}
			cf.fillers = nil
		}
		cf.mu.Unlock()
	}
}

// fillingLocked is how many downloads are running.
func (c *Cache) fillingLocked() int {
	n := 0
	for _, cf := range c.files {
		cf.mu.Lock()
		for _, fl := range cf.fillers {
			if !fl.done {
				n++
			}
		}
		cf.mu.Unlock()
	}
	return n
}

// usedLocked is the space taken by every cached file, forgotten ones still being read included.
func (c *Cache) usedLocked() int64 {
	var used int64
	for _, cf := range c.files {
		used += cf.size
	}
	for cf := range c.retired {
		used += cf.size
	}
	return used
}

// evictLocked drops files nobody holds, least recently used first, until need more bytes fit:
// first those idle for a while, then, if that is not enough, recently used ones too. With all, it
// drops every file nobody holds. It reports whether need fits.
func (c *Cache) evictLocked(need int64, all bool) bool {
	type entry struct {
		cf      *file
		lastUse time.Time
		readers int
	}
	used := c.usedLocked()
	list := make([]entry, 0, len(c.files))
	for _, cf := range c.files {
		cf.mu.Lock() // lastUse and readers change under the file's own lock
		list = append(list, entry{cf, cf.lastUse, cf.readers})
		cf.mu.Unlock()
	}
	sort.Slice(list, func(i, j int) bool { return list[i].lastUse.Before(list[j].lastUse) })
	for pass := 0; pass < 2; pass++ {
		for i, e := range list {
			if !all && used+need <= c.budget {
				return true
			}
			// Nobody can take a reader while c.mu is held, so a file seen free stays free.
			if e.cf == nil || e.readers > 0 || (pass == 0 && time.Since(e.lastUse) < idleGrace) {
				continue
			}
			c.dropLocked(e.cf)
			used -= e.cf.size
			list[i].cf = nil
		}
	}
	return used+need <= c.budget
}

// dropLocked removes a file from the cache, stopping its downloads.
func (c *Cache) dropLocked(cf *file) {
	cf.mu.Lock()
	for _, fl := range cf.fillers {
		fl.cancel()
	}
	cf.mu.Unlock()
	cf.f.Close()
	os.Remove(cf.f.Name())
	if c.files[cf.id] == cf {
		delete(c.files, cf.id)
	}
	delete(c.retired, cf)
}

// Used is the space the cached files take once complete; never more than the budget.
func (c *Cache) Used() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.usedLocked()
}

// Trim drops every file nobody is using, and the starts kept (Heads), and returns how many bytes
// that freed (the disk guard).
func (c *Cache) Trim() int64 {
	var heads int64
	if c.Heads != nil {
		heads = c.Heads.Trim()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	before := c.usedLocked()
	c.evictLocked(0, true)
	return heads + before - c.usedLocked()
}

// Forget drops what is cached of a Drive file whose content changed or that is gone: at once, or
// when its last reader leaves. Later requests fetch it afresh.
func (c *Cache) Forget(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.forgetLocked(id)
}

func (c *Cache) forgetLocked(id string) {
	cf, ok := c.files[id]
	if !ok {
		return
	}
	cf.mu.Lock()
	cf.stale = true
	held := cf.readers > 0
	cf.mu.Unlock()
	if !held {
		c.dropLocked(cf)
		return
	}
	delete(c.files, id)
	c.retired[cf] = true
}

// Moved finds what is cached of a file moved to another place (the same bytes, kept and checked
// there) under its new reference: a whole copy goes on being played from the cache instead of
// fetched again. One still being fetched stays under the old reference, let go of as any other.
func (c *Cache) Moved(from, to string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cf, ok := c.files[from]
	if _, taken := c.files[to]; !ok || taken {
		return
	}
	cf.mu.Lock()
	defer cf.mu.Unlock()
	if !cf.whole || cf.stale {
		return
	}
	for _, fl := range cf.fillers {
		if !fl.done {
			return
		}
	}
	cf.id = to
	delete(c.files, from)
	c.files[to] = cf
	if c.current == from {
		c.current = to
	}
	if c.next == from {
		c.next = to
	}
}

// Budget is the most the cache keeps.
func (c *Cache) Budget() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.budget
}

// SetBudget changes the most the cache keeps; files nobody is using go until the cache fits it
// (review #74).
func (c *Cache) SetBudget(n int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.budget = n
	c.evictLocked(0, false)
}

// Playing is what the cache goes on downloading without a request: the file played last and the
// one preloaded last.
func (c *Cache) Playing() (current, next string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.current, c.next
}

// Play makes file id the one played without a request for it here: a song lite mode re-encodes,
// its original read by Copy, if at all. The download of the one played before stops unless a
// request holds it (review #208).
func (c *Cache) Play(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current != id {
		c.current = id
		c.settleLocked()
	}
}

// SetLean keeps the cache to the files being played while the disk is low; prefetching stops.
func (c *Cache) SetLean(on bool) { c.lean.Store(on) }

// Unprefetch lets go of the file prefetched last: the next track is another one now, or none, so
// its download stops unless a request holds it (review #193).
func (c *Cache) Unprefetch() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next = ""
	c.settleLocked()
}

// Prefetch starts filling a file (of content version) without a client request (plan: preload at
// most the next track).
func (c *Cache) Prefetch(id, version string, size int64) error {
	if c.lean.Load() {
		return nil
	}
	if _, local := c.src.(Local); local {
		if f, ok, _ := c.localFile(context.Background(), id, size); ok {
			if f != nil {
				f.Close()
			}
			return nil // read where it is when played
		}
	}
	c.mu.Lock()
	c.next = id
	c.settleLocked()
	busy := c.fillingLocked() >= busyFills
	c.mu.Unlock()
	if busy {
		return nil
	}
	cf, err := c.acquire(id, version, size)
	if c.uncached(id, err) {
		return nil // the track will be passed through when played
	}
	if err != nil {
		return err
	}
	defer c.release(cf)
	cf.mu.Lock()
	defer cf.mu.Unlock()
	if !cf.have[0] && !cf.coveredLocked(0) {
		cf.startFillerLocked(0)
	}
	return nil
}

func (cf *file) coveredLocked(blk int64) bool {
	off := blk * blockSize
	for _, fl := range cf.fillers {
		if !fl.done && fl.pos <= off && off-fl.pos <= fillerReach {
			return true
		}
	}
	return false
}

func (cf *file) startFillerLocked(blk int64) {
	live := cf.fillers[:0]
	for _, fl := range cf.fillers {
		if !fl.done {
			live = append(live, fl)
		}
	}
	cf.fillers = live
	if len(cf.fillers) >= maxFillers {
		cf.fillers[0].cancel()
		cf.fillers[0].done = true
		cf.fillers = cf.fillers[1:]
	}
	ctx, cancel := context.WithCancel(context.Background())
	fl := &filler{pos: blk * blockSize, cancel: cancel}
	cf.fillers = append(cf.fillers, fl)
	go cf.fill(ctx, fl)
}

// fill downloads from fl.pos toward the end, stopping at a block that is already cached
// (another filler got there first) so nothing is fetched twice.
func (cf *file) fill(ctx context.Context, fl *filler) {
	var err error
	defer func() {
		cf.mu.Lock()
		fl.done = true
		if err != nil && !errors.Is(err, context.Canceled) {
			cf.failures++
			cf.lastErr = err
			cf.c.log.Warn("stream fill failed", "file", cf.id, "at", fl.pos, "err", err)
		}
		cf.cond.Broadcast()
		cf.mu.Unlock()
		fl.cancel()
	}()
	cf.mu.Lock()
	failed := cf.failures
	cf.mu.Unlock()
	if failed > 0 {
		t := time.NewTimer(retryAfter(failed))
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			err = ctx.Err()
			return
		}
	}
	cf.c.Stats.SourceRequests.Add(1)
	resp, err := cf.c.src.OpenRange(ctx, cf.id, fl.pos, -1)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	buf := make([]byte, blockSize)
	for pos := fl.pos; pos < cf.size; {
		blk := pos / blockSize
		cf.mu.Lock()
		already := cf.have[blk]
		cf.mu.Unlock()
		if already {
			return
		}
		n := min(int64(blockSize), cf.size-pos)
		if _, err = io.ReadFull(resp.Body, buf[:n]); err != nil {
			return
		}
		cf.c.Stats.SourceBytes.Add(n)
		if _, err = cf.f.WriteAt(buf[:n], pos); err != nil {
			err = &diskError{err}
			return
		}
		pos += n
		cf.mu.Lock()
		if !cf.have[blk] {
			cf.have[blk] = true
			if cf.missing--; cf.missing == 0 {
				go cf.verify()
			}
		}
		cf.failures = 0
		fl.pos = pos
		cf.cond.Broadcast()
		cf.mu.Unlock()
	}
}

// verify checks a file cached whole is the content asked for, its SHA-256, before it is handed out
// whole (Hold) or told of (OnWhole) (review #293): a source's file replaced where it is by other
// bytes of the same size would otherwise be kept, and played and re-encoded, as the one the library
// read. Other content is dropped, never handed out again; the next request fetches it anew.
func (cf *file) verify() {
	ok := true
	if isSHA256(cf.version) {
		h := sha256.New()
		_, err := io.Copy(h, io.NewSectionReader(cf.f, 0, cf.size))
		ok = err == nil && hex.EncodeToString(h.Sum(nil)) == cf.version
	}
	c := cf.c
	c.mu.Lock()
	cf.mu.Lock()
	if ok {
		cf.whole = true
	} else {
		cf.lastErr = ErrChanged
	}
	close(cf.checked)
	cf.mu.Unlock()
	id := cf.id // under mu: Moved renames it
	if !ok {
		c.log.Warn("stream cache: other content than the library read", "file", id)
		if c.files[id] == cf {
			c.forgetLocked(id)
		}
	}
	c.mu.Unlock()
	if ok && c.OnWhole != nil {
		c.OnWhole(id)
	}
}

// isSHA256 says whether a version is a SHA-256 (hex), which a file's content can be checked to have.
func isSHA256(v string) bool {
	if len(v) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(v)
	return err == nil
}

// copyChecked copies n bytes of r to w, ending in ErrChanged when they are not content version (a
// SHA-256): a file read straight from its source or where it is (review #293).
func copyChecked(w io.Writer, r io.Reader, n int64, version string) (int64, error) {
	if !isSHA256(version) {
		return io.Copy(w, io.LimitReader(r, n))
	}
	h := sha256.New()
	got, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(r, n))
	if err == nil && got == n && hex.EncodeToString(h.Sum(nil)) != version {
		err = ErrChanged
	}
	return got, err
}

// await waits until block blk is cached, starting a download for it when none will reach it, and
// gives up when the downloads keep failing or ctx ends. The caller holds the file (acquire).
func (cf *file) await(ctx context.Context, blk int64) error {
	stop := context.AfterFunc(ctx, func() {
		cf.mu.Lock()
		cf.cond.Broadcast()
		cf.mu.Unlock()
	})
	defer stop()
	cf.mu.Lock()
	defer cf.mu.Unlock()
	for !cf.have[blk] {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !cf.coveredLocked(blk) {
			var disk *diskError // trying again soon does not help: the caller reads the source itself
			if cf.failures >= 3 || cf.failures > 0 && errors.As(cf.lastErr, &disk) {
				err := cf.lastErr
				cf.failures = 0 // let a later request try again
				return &sourceError{err}
			}
			cf.startFillerLocked(blk)
		}
		cf.cond.Wait()
	}
	cf.lastUse = time.Now()
	return nil
}

// sourceError is where the file is (Drive, a storage location) failing again and again.
type sourceError struct{ err error }

func (e *sourceError) Error() string { return "reading the file keeps failing: " + e.err.Error() }
func (e *sourceError) Unwrap() error { return e.err }

// copyRange writes bytes [start, end] to w as they become available; the rest straight from the source
// once this server's disk fails (full: the files are sparse, so only a block's write says so).
// The caller holds the file (acquire).
func (cf *file) copyRange(ctx context.Context, w io.Writer, start, end int64) error {
	buf := make([]byte, blockSize)
	for off := start; off <= end; {
		blk := off / blockSize
		n := min((blk+1)*blockSize, end+1) - off
		err := cf.await(ctx, blk)
		if err == nil {
			if _, rerr := cf.f.ReadAt(buf[:n], off); rerr != nil {
				err = &diskError{rerr}
			}
		}
		cf.mu.Lock()
		id := cf.id // Moved renames it
		cf.mu.Unlock()
		if err != nil && cf.c.uncached(id, err) {
			return cf.c.direct(ctx, w, id, off, end)
		}
		if err != nil {
			return err
		}
		if _, err := w.Write(buf[:n]); err != nil {
			return err
		}
		cf.c.Stats.ServedBytes.Add(n)
		off += n
	}
	return nil
}

// parseRange handles the single-range forms players send: bytes=a-b, bytes=a-, bytes=-n.
func parseRange(h string, size int64) (start, end int64, partial bool, err error) {
	if h == "" {
		return 0, size - 1, false, nil
	}
	spec, ok := strings.CutPrefix(h, "bytes=")
	if !ok || strings.Contains(spec, ",") {
		return 0, 0, false, errors.New("unsupported range")
	}
	a, b, _ := strings.Cut(spec, "-")
	if a == "" {
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false, errors.New("bad range")
		}
		return max(size-n, 0), size - 1, true, nil
	}
	start, err = strconv.ParseInt(a, 10, 64)
	if err != nil || start < 0 || start >= size {
		return 0, 0, false, errors.New("range not satisfiable")
	}
	end = size - 1
	if b != "" {
		if end, err = strconv.ParseInt(b, 10, 64); err != nil || end < start {
			return 0, 0, false, errors.New("bad range")
		}
		end = min(end, size-1)
	}
	return start, end, true, nil
}

// Serve answers a GET or HEAD for a remote file of the given size: the file played.
// etag identifies the content version (the asset's SHA-256), as the cached copy does.
func (c *Cache) Serve(w http.ResponseWriter, r *http.Request, id string, size int64, contentType, etag string) {
	c.serve(w, r, id, size, contentType, etag, false)
}

// ServeAhead answers for the file a player loads ahead, to start it the moment the one playing ends
// (gapless playback): it is the file preloaded, and the one played keeps its download, until Play
// says it is played.
func (c *Cache) ServeAhead(w http.ResponseWriter, r *http.Request, id string, size int64, contentType, etag string) {
	c.serve(w, r, id, size, contentType, etag, true)
}

func (c *Cache) serve(w http.ResponseWriter, r *http.Request, id string, size int64, contentType, etag string, ahead bool) {
	h := w.Header()
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", "private, max-age=86400")
	if etag != "" {
		h.Set("ETag", `"`+etag+`"`)
	}
	want := r.Header.Get("Range")
	if v := r.Header.Get("If-Range"); v != "" && v != h.Get("ETag") {
		want = "" // it holds a part of something else (the song re-encoded, say): the whole of this
	}
	start, end, partial, err := parseRange(want, size)
	if err != nil {
		h.Set("Content-Range", fmt.Sprintf("bytes */%d", size))
		http.Error(w, err.Error(), http.StatusRequestedRangeNotSatisfiable)
		return
	}
	status := http.StatusOK
	if partial {
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		status = http.StatusPartialContent
	}
	h.Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	if f, ok, err := c.localFile(r.Context(), id, size); ok {
		if !ahead {
			c.Play(id)
		}
		if err != nil {
			c.log.Warn("stream", "file", id, "err", err)
			c.Unavailable(w, err)
			return
		}
		defer f.Close()
		w.WriteHeader(status)
		if r.Method != http.MethodHead {
			n, err := io.Copy(w, io.NewSectionReader(f, start, end-start+1))
			c.Stats.ServedBytes.Add(n)
			if err != nil && r.Context().Err() == nil {
				c.log.Warn("stream", "file", id, "err", err)
			}
		}
		return
	}
	if r.Method == http.MethodHead {
		w.WriteHeader(status)
		return
	}
	cf, err := c.acquire(id, etag, size)
	if c.uncached(id, err) {
		c.passThrough(w, r, id, start, end, status)
		return
	}
	if err != nil {
		c.Unavailable(w, err)
		return
	}
	defer c.release(cf)
	c.mu.Lock()
	if ahead {
		c.next = id // goes on downloading after the request, as a preload does
	} else {
		c.current = id
	}
	c.settleLocked()
	c.mu.Unlock()
	// The answer waits for its first bytes (review #167): Drive failing is a 503 that says why,
	// not a 200 cut short.
	if err := cf.await(r.Context(), start/blockSize); err != nil {
		if r.Context().Err() == nil && c.uncached(id, err) {
			c.passThrough(w, r, id, start, end, status)
		} else if r.Context().Err() == nil {
			c.log.Warn("stream", "file", id, "err", err)
			c.Unavailable(w, err)
		}
		return
	}
	w.WriteHeader(status)
	if err := cf.copyRange(r.Context(), w, start, end); err != nil && r.Context().Err() == nil {
		c.log.Warn("stream", "file", id, "err", err)
	}
}

// Copy writes the whole of file id (content version) to w as it arrives, through the cache (left there
// for the next time), or straight from its source when the cache has no room or cannot be written: an
// original read to be re-encoded for lite mode. The source failing again and again ends it, as it does
// a request; other content than version's ends it in ErrChanged, as what is made of it is kept.
func (c *Cache) Copy(ctx context.Context, w io.Writer, id, version string, size int64) error {
	if f, ok, err := c.localFile(ctx, id, size); ok {
		if err != nil {
			return err
		}
		defer f.Close()
		_, err := copyChecked(w, f, size, version)
		return err
	}
	h := sha256.New()
	out := io.MultiWriter(w, h)
	cf, err := c.acquire(id, version, size)
	if c.uncached(id, err) {
		err = c.direct(ctx, out, id, 0, size-1)
	} else if err == nil {
		err = cf.copyRange(ctx, out, 0, size-1)
		c.release(cf)
	}
	if err == nil && isSHA256(version) && hex.EncodeToString(h.Sum(nil)) != version {
		err = ErrChanged
	}
	return err
}

// direct writes bytes [start, end] of file id to w straight from its source.
func (c *Cache) direct(ctx context.Context, w io.Writer, id string, start, end int64) error {
	c.Stats.SourceRequests.Add(1)
	resp, err := c.src.OpenRange(ctx, id, start, end)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	n, err := io.Copy(w, io.LimitReader(resp.Body, end-start+1))
	c.Stats.SourceBytes.Add(n)
	if err == nil && n < end-start+1 {
		err = io.ErrUnexpectedEOF
	}
	return err
}

// Unavailable answers 503 for a file that cannot be read now, with why as JSON ({"error",
// "reason"}) and, unless the reason lasts (Drive not connected, the file gone), when to try again.
func (c *Cache) Unavailable(w http.ResponseWriter, err error) {
	h := w.Header()
	for _, k := range []string{"Content-Length", "Content-Range", "ETag", "Accept-Ranges"} {
		h.Del(k)
	}
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "application/json")
	reason, lasting := "", false
	var disk *diskError
	switch {
	case errors.As(err, &disk):
		reason = "cache"
	case errors.Is(err, ErrChanged):
		reason, lasting = "gone", true
	case c.Explain != nil:
		reason, lasting = c.Explain(err)
	}
	if !lasting {
		h.Set("Retry-After", "5")
	}
	w.WriteHeader(http.StatusServiceUnavailable) // not 502: Cloudflare replaces those
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error(), "reason": reason})
}

// passThrough serves a range straight from Drive, without caching, when the cache has no room.
func (c *Cache) passThrough(w http.ResponseWriter, r *http.Request, id string, start, end int64, status int) {
	c.Stats.SourceRequests.Add(1)
	resp, err := c.src.OpenRange(r.Context(), id, start, end)
	if err != nil {
		if r.Context().Err() == nil {
			c.Unavailable(w, err)
		}
		return
	}
	defer resp.Body.Close()
	w.WriteHeader(status)
	n, err := io.Copy(w, io.LimitReader(resp.Body, end-start+1))
	c.Stats.SourceBytes.Add(n)
	c.Stats.ServedBytes.Add(n)
	if err != nil && r.Context().Err() == nil {
		c.log.Warn("stream pass-through", "file", id, "err", err)
	}
}
