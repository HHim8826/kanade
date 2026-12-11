package stream

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Heads keeps the starts of songs a player may play soon (the tracks of the album or playlist on
// screen, the songs coming up in the queue), read from Drive or a bucket ahead of a request: a song
// played then starts from here while the rest is fetched, instead of after the source's first
// answer (0.6 to 0.8 seconds for Drive). Each start is a file named after its content's checksum,
// so it stays good across changes elsewhere; the folder is held to a budget, the starts used
// longest ago going first. A few are fetched at a time, the newest wishes first.
type Heads struct {
	dir    string
	budget int64
	src    Source
	log    *slog.Logger

	mu      sync.Mutex
	queue   []HeadJob // waiting, the newest wish first
	running int
	busy    map[string]bool // checksums being fetched
	used    int64           // -1 until counted
	// Trim lets go of what is fetched then: the fetches end (ctx), and what they read is not kept
	// (gen changed, review #286).
	gen    int
	ctx    context.Context
	cancel context.CancelFunc
}

// HeadJob is the start of a file to keep: the first Bytes of file ID, of content Version (its
// SHA-256), Size bytes in all. Check is the version the source gave the file when it was read as
// that content (Versioned), for a file whose content can change where it is (a source location's):
// a start read when it says another is not kept (review #284). A start that is the whole file is
// checked against Version instead.
type HeadJob struct {
	ID, Version string
	Bytes, Size int64
	Check       string
}

// Versioned is a Source that says which version of a file it holds now (Object.Version: an ETag, a
// cTag, a modification time).
type Versioned interface {
	FileVersion(ctx context.Context, id string) (string, error)
}

// errChanged is a start read of other content than the one asked for: the file changed at the
// source since the library read it.
var errChanged = errors.New("the file changed at its source: not the content asked for")

const (
	headWorkers = 2
	headQueue   = 64
	// MaxHead is the most of a song's start kept: a few seconds of a high-resolution file.
	MaxHead = 2 << 20
)

// NewHeads keeps starts in dir (made if need be), at most budget bytes, read from src.
func NewHeads(dir string, budget int64, src Source, log *slog.Logger) (*Heads, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	des, _ := os.ReadDir(dir)
	for _, de := range des { // what a stop left half written
		if strings.HasPrefix(de.Name(), ".") {
			os.Remove(filepath.Join(dir, de.Name()))
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Heads{dir: dir, budget: budget, src: src, log: log, busy: map[string]bool{}, used: -1, ctx: ctx, cancel: cancel}, nil
}

// HeadBytes is how much of a song's start to keep: about six seconds at its bitrate (bits a second,
// 0 when not known), in whole cache blocks, at least one, at most MaxHead and never more than the
// file.
func HeadBytes(bitrate int, size int64) int64 {
	n := int64(1 << 20)
	if bitrate > 0 {
		n = int64(bitrate) / 8 * 6
	}
	n = min(max((n+blockSize-1)/blockSize*blockSize, blockSize), MaxHead)
	return min(n, size)
}

func (h *Heads) path(version string) string { return filepath.Join(h.dir, version) }

// Head is the start kept of content version, nil when there is none; it counts as used now.
func (h *Heads) Head(version string) []byte {
	if h == nil || version == "" || strings.ContainsAny(version, `/\.`) {
		return nil
	}
	p := h.path(version)
	b, err := os.ReadFile(p)
	if err != nil || len(b) == 0 {
		return nil
	}
	now := time.Now()
	os.Chtimes(p, now, now)
	return b
}

// Has reports whether the start of content version is kept.
func (h *Heads) Has(version string) bool {
	_, err := os.Stat(h.path(version))
	return err == nil
}

// Warm asks for the starts of jobs, the first the most wanted: those kept already or being fetched
// are skipped, and they go before what was asked for earlier and is still waiting (a page seen
// before), of which the oldest are dropped past a limit.
func (h *Heads) Warm(jobs []HeadJob) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var fresh []HeadJob
	seen := map[string]bool{}
	for _, j := range jobs {
		if j.Version == "" || strings.ContainsAny(j.Version, `/\.`) || j.Bytes <= 0 || seen[j.Version] || h.busy[j.Version] || h.Has(j.Version) {
			continue
		}
		seen[j.Version] = true
		fresh = append(fresh, j)
	}
	for _, j := range h.queue {
		if !seen[j.Version] {
			seen[j.Version] = true
			fresh = append(fresh, j)
		}
	}
	h.queue = fresh[:min(len(fresh), headQueue)]
	for h.running < headWorkers && len(h.queue) > 0 {
		h.running++
		go h.work()
	}
}

func (h *Heads) work() {
	for {
		h.mu.Lock()
		if len(h.queue) == 0 {
			h.running--
			h.mu.Unlock()
			return
		}
		j := h.queue[0]
		h.queue = h.queue[1:]
		h.busy[j.Version] = true
		ctx, gen := h.ctx, h.gen
		h.mu.Unlock()
		err := h.fetch(ctx, gen, j)
		h.mu.Lock()
		delete(h.busy, j.Version)
		h.mu.Unlock()
		if err != nil && ctx.Err() == nil {
			h.log.Info("stream head", "file", j.ID, "err", err)
		}
	}
}

// fetch reads the start of a file from its source and keeps it, unless it is not the content asked
// for or a Trim came since gen.
func (h *Heads) fetch(ctx context.Context, gen int, j HeadJob) error {
	if h.Has(j.Version) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := h.src.OpenRange(ctx, j.ID, 0, j.Bytes-1)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b := make([]byte, j.Bytes)
	if _, err := io.ReadFull(resp.Body, b); err != nil {
		return err
	}
	if err := h.check(ctx, j, b); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(h.dir, ".new-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(b)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if werr == nil && h.gen != gen {
		werr = context.Canceled // trimmed meanwhile
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), h.path(j.Version))
	}
	if werr != nil {
		os.Remove(tmp.Name())
		return werr
	}
	if h.used < 0 {
		h.used = h.countLocked()
	} else {
		h.used += j.Bytes
	}
	if h.used > h.budget {
		h.evictLocked(h.budget * 8 / 10)
	}
	return nil
}

// check says whether start b read for j is of the content j asks for: the whole file has its
// checksum; a part, read from a source that says its version, the version the library read.
func (h *Heads) check(ctx context.Context, j HeadJob, b []byte) error {
	if j.Size > 0 && int64(len(b)) >= j.Size {
		if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != j.Version {
			return errChanged
		}
		return nil
	}
	v, ok := h.src.(Versioned)
	if j.Check == "" || !ok {
		return nil
	}
	now, err := v.FileVersion(ctx, j.ID)
	if err != nil {
		return err
	}
	if now != j.Check {
		return errChanged
	}
	return nil
}

type headFile struct {
	path string
	size int64
	mod  time.Time
}

func (h *Heads) list() []headFile {
	des, _ := os.ReadDir(h.dir)
	var out []headFile
	for _, de := range des {
		if strings.HasPrefix(de.Name(), ".") {
			continue
		}
		if info, err := de.Info(); err == nil && info.Mode().IsRegular() {
			out = append(out, headFile{filepath.Join(h.dir, de.Name()), info.Size(), info.ModTime()})
		}
	}
	return out
}

func (h *Heads) countLocked() int64 {
	var n int64
	for _, f := range h.list() {
		n += f.size
	}
	return n
}

// evictLocked removes the starts used longest ago until the folder holds at most target bytes, and
// returns the bytes freed.
func (h *Heads) evictLocked(target int64) int64 {
	list := h.list()
	var total, freed int64
	for _, f := range list {
		total += f.size
	}
	sort.Slice(list, func(i, j int) bool { return list[i].mod.Before(list[j].mod) })
	for _, f := range list {
		if total <= target {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
			freed += f.size
		}
	}
	h.used = total
	return freed
}

// Used is the space the starts take.
func (h *Heads) Used() int64 {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.used < 0 {
		h.used = h.countLocked()
	}
	return h.used
}

// Trim removes every start kept (the disk guard, and emptying the cache from the settings page) and
// says how many bytes that freed. Those waiting are dropped, and those being fetched are not kept:
// only starts asked for after take room again (review #286).
func (h *Heads) Trim() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.queue = nil
	h.gen++
	h.cancel()
	h.ctx, h.cancel = context.WithCancel(context.Background())
	return h.evictLocked(0)
}
