// Package vocals tells whether songs have a singing voice, and whether they are talk: Essentia's
// YAMNet with its voice/instrumental classifier (MTG, Universitat Pompeu Fabra; CC BY-NC-SA 4.0),
// run in plain Go on the audio FFmpeg decodes. The models (15.3 MB) are not part of Kanade: they are
// downloaded when the detection is turned on, and checked against their SHA-256.
//
// Each file is scored once: from the stream cache once playing has cached it whole (nothing more to
// read), and by a scan of the library (at start, every Every, and when asked), streamed from Drive
// or a bucket into FFmpeg without being kept. One song at a time, its patches over Threads
// goroutines, at low priority. Songs of talk are left out.
package vocals

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/ffmpeg"
	"github.com/HHim8826/kanade/server/internal/library"
	"github.com/HHim8826/kanade/server/internal/reason"
	"github.com/HHim8826/kanade/server/internal/staging"
	"github.com/HHim8826/kanade/server/internal/storage"
)

// Files are the model files, where they come from and what they must be.
var Files = []struct {
	Name, URL, SHA256 string
	Size              int64
}{
	{YamnetFile, "https://essentia.upf.edu/models/audio-event-recognition/yamnet/" + YamnetFile,
		"9bc15ac91426e431527196ee6663de78dffcc7db53ac002d5afbda61429b456f", 14934724},
	{YamnetHeadFile, "https://essentia.upf.edu/models/classification-heads/voice_instrumental/" + YamnetHeadFile,
		"f619b35a95a44d8c3ec27a205d4c93ec988401fca443ff552ed007b3f1c018a0", 411715},
}

// earlierFiles are model files no longer used: deleted (Discogs-EffNet's classifier of a voice,
// then Discogs-EffNet itself, whose styles told talk).
var earlierFiles = []string{"voice_instrumental-discogs-effnet-1.onnx", "discogs-effnet-bsdynamic-1.onnx"}

func (s *Service) removeEarlier() {
	for _, name := range earlierFiles {
		os.Remove(s.path(name))
	}
}

// Source opens a byte range of a stored file; end < 0 means to the end (the stream cache's source).
type Source interface {
	OpenRange(ctx context.Context, id string, start, end int64) (*http.Response, error)
}

type Service struct {
	Lib    *library.Store
	DB     *sql.DB
	FF     *ffmpeg.Tool // nil: nothing is analyzed
	Source Source
	// Hold gives the path of a wholly cached copy of a file with that SHA-256, kept until release.
	Hold   func(ref, sha string) (path string, release func(), ok bool)
	Temp   string          // where a file that must be read with seeking (MP4) is put while it is analyzed
	Budget *staging.Budget // the staging budget such a copy takes its room from; nil: none
	Dir    string          // where the model files are kept
	Client *http.Client    // downloads the model files
	Every  time.Duration   // how often the library is scanned while the detection is on; 0: only when asked
	Log    *slog.Logger

	turn   chan struct{} // one song at a time
	queue  chan string
	cfg    sync.Mutex // the settings, changed one change at a time (review #306)
	mu     sync.Mutex
	queued map[string]bool
	model  *Analyzer
	get    *Download // the model files being downloaded, or how that ended
	scan   *scan
	last   ScanState
}

// Config is what the settings say of the detection.
type Config struct {
	On      bool    `json:"on"`
	Threads int     `json:"threads"` // goroutines a song's patches are shared by
	Lo      float64 `json:"lo"`      // below: instrumental
	Hi      float64 `json:"hi"`      // from here: sung
	Talk    float64 `json:"talk"`    // from this share sounding like talk: talk
	Album   bool    `json:"album"`   // a song not told goes with most of its album
}

// thresholds are c's for the library: the scores of the model before go by what was set for it.
func (s *Service) thresholds(ctx context.Context, c Config) library.VocalThresholds {
	earlier := library.EarlierVocalCuts
	if s.DB != nil {
		lo, err1 := strconv.ParseFloat(s.setting(ctx, keyEarlierLo), 64)
		hi, err2 := strconv.ParseFloat(s.setting(ctx, keyEarlierHi), 64)
		if c := (library.VocalCuts{Lo: lo, Hi: hi}); err1 == nil && err2 == nil && c.Valid() {
			earlier = c
		}
	}
	return library.VocalThresholds{Lo: c.Lo, Hi: c.Hi, Talk: c.Talk, Album: c.Album, EarlierModel: EarlierModel, Earlier: earlier}
}

func (s *Service) setting(ctx context.Context, key string) string {
	v, _ := db.GetSetting(ctx, s.DB, key)
	return v
}

const (
	keyOn      = "vocals.on"
	keyThreads = "vocals.threads"
	keyLo      = "vocals.yamnet.lo" // YAMNet's (ModelName)
	keyHi      = "vocals.yamnet.hi"
	keyTalk    = "vocals.talk"
	keyAlbum   = "vocals.album"
	// The thresholds set for the model before (EarlierModel): its scores go by them until made again.
	keyEarlierLo = "vocals.lo"
	keyEarlierHi = "vocals.hi"
)

// MaxThreads is the most goroutines a song's patches are shared by: this machine's cores.
func MaxThreads() int { return max(runtime.NumCPU(), 1) }

// DefaultThreads leaves most of the machine to the rest.
func DefaultThreads() int { return min(2, MaxThreads()) }

// ScanState is a scan of the library: running, how far it got, and its errors.
type ScanState struct {
	Running bool   `json:"running"`
	Done    int    `json:"done"`
	Failed  int    `json:"failed"`
	Error   string `json:"error,omitempty"`
	Reason  string `json:"reason,omitempty"` // as loudness.ScanState's
}

// MarshalJSON puts what Error is known as beside it (D17).
func (v ScanState) MarshalJSON() ([]byte, error) {
	type plain ScanState
	return json.Marshal(struct {
		plain
		reason.Is
	}{plain(v), reason.For(v.Error)})
}

type scan struct {
	ScanState
	cancel   context.CancelFunc
	stopping bool // Stop was called; it ends after the song it is at
	again    bool // Scan was called since: another starts when it ends
	failed   bool // with those that could not be before
}

// Download is the model files being downloaded.
type Download struct {
	Running bool   `json:"running"`
	Got     int64  `json:"got"`
	Size    int64  `json:"size"`
	Error   string `json:"error,omitempty"`
}

// MarshalJSON puts what Error is known as beside it (D17).
func (v Download) MarshalJSON() ([]byte, error) {
	type plain Download
	return json.Marshal(struct {
		plain
		reason.Is
	}{plain(v), reason.For(v.Error)})
}

var firstScan = time.Minute // a variable for the tests

// Available reports whether there is an FFmpeg to decode with.
func (s *Service) Available() bool { return s != nil && s.FF != nil }

func (s *Service) init() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.queue == nil {
		s.queue = make(chan string, 256)
		s.queued = map[string]bool{}
		s.turn = make(chan struct{}, 1)
	}
}

// Config reads the settings: the defaults for those that cannot be.
func (s *Service) Config(ctx context.Context) Config {
	c, _ := s.read(ctx)
	return c
}

func (s *Service) read(ctx context.Context) (Config, error) {
	d := library.DefaultVocalThresholds
	c := Config{Threads: DefaultThreads(), Lo: d.Lo, Hi: d.Hi, Talk: d.Talk}
	if s.DB == nil {
		return c, nil
	}
	var failed error
	get := func(k string) string {
		v, err := db.GetSetting(ctx, s.DB, k)
		failed = cmp.Or(failed, err)
		return v
	}
	c.On = get(keyOn) == "on"
	c.Album = get(keyAlbum) == "on"
	if n, err := strconv.Atoi(get(keyThreads)); err == nil && n >= 1 {
		c.Threads = min(n, MaxThreads())
	}
	lo, err1 := strconv.ParseFloat(get(keyLo), 64)
	hi, err2 := strconv.ParseFloat(get(keyHi), 64)
	if t := (library.VocalThresholds{Lo: lo, Hi: hi, Talk: d.Talk}); err1 == nil && err2 == nil && t.Valid() {
		c.Lo, c.Hi = lo, hi
	}
	if talk, err := strconv.ParseFloat(get(keyTalk), 64); err == nil && (library.VocalThresholds{Hi: 1, Talk: talk}).Valid() {
		c.Talk = talk
	}
	return c, failed
}

// BadConfig is settings asked for that cannot be: what was asked, not Kanade, is at fault.
type BadConfig struct{ error }

func (e *BadConfig) Unwrap() error { return e.error }

// Apply has the library count songs by the thresholds set: at start.
func (s *Service) Apply(ctx context.Context) {
	library.SetVocalThresholds(s.thresholds(ctx, s.Config(ctx)))
}

// SetConfig keeps c. Turned on, the model files are downloaded if need be and the library is
// scanned; turned off, a scan running stops (what was found is kept).
func (s *Service) SetConfig(ctx context.Context, c Config) error {
	s.cfg.Lock()
	defer s.cfg.Unlock()
	return s.setConfig(ctx, c)
}

// ChangeConfig changes the settings as they are now by change, and keeps them as SetConfig: one
// change at a time, so that two at once, of different settings, both hold, and the thresholds the
// library counts by are those kept last (review #306). It says the settings kept.
func (s *Service) ChangeConfig(ctx context.Context, change func(*Config) error) (Config, error) {
	s.cfg.Lock()
	defer s.cfg.Unlock()
	c, err := s.read(ctx)
	if err != nil {
		return c, err // not the defaults, which would be kept in place of what is set
	}
	if err := change(&c); err != nil {
		return c, &BadConfig{err}
	}
	return c, s.setConfig(ctx, c)
}

func (s *Service) setConfig(ctx context.Context, c Config) error {
	if c.Threads < 1 || c.Threads > MaxThreads() {
		return &BadConfig{fmt.Errorf("threads: 1 to %d", MaxThreads())}
	}
	if !(library.VocalThresholds{Lo: c.Lo, Hi: c.Hi, Talk: c.Talk}).Valid() {
		return &BadConfig{errors.New("thresholds: from 0 to 1, the lower first; talk above 0")}
	}
	if c.On && !s.Available() {
		return &BadConfig{errors.New("FFmpeg is not installed, so songs cannot be analyzed")}
	}
	onOff := func(b bool) string {
		if b {
			return "on"
		}
		return "off"
	}
	tx, err := s.DB.BeginTx(ctx, nil) // all of them or none
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, v := range map[string]string{keyOn: onOff(c.On), keyAlbum: onOff(c.Album), keyThreads: strconv.Itoa(c.Threads),
		keyLo: strconv.FormatFloat(c.Lo, 'f', -1, 64), keyHi: strconv.FormatFloat(c.Hi, 'f', -1, 64),
		keyTalk: strconv.FormatFloat(c.Talk, 'f', -1, 64)} {
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	library.SetVocalThresholds(s.thresholds(ctx, c))
	if !c.On {
		s.Stop()
		return nil
	}
	if s.Have() {
		return s.Scan(false)
	}
	s.Fetch()
	return nil
}

// ---- the model files ----

func (s *Service) path(name string) string { return filepath.Join(s.Dir, name) }

// Have reports whether the model files are here.
func (s *Service) Have() bool {
	for _, f := range Files {
		if st, err := os.Stat(s.path(f.Name)); err != nil || st.Size() != f.Size {
			return false
		}
	}
	return true
}

// DownloadState is how the download of the model files is going, or how it ended.
func (s *Service) DownloadState() *Download {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.get == nil {
		return nil
	}
	d := *s.get
	return &d
}

// Fetch downloads the model files in the background, then scans the library; one download at a time.
func (s *Service) Fetch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.get != nil && s.get.Running {
		return
	}
	var total int64
	for _, f := range Files {
		total += f.Size
	}
	d := &Download{Running: true, Size: total}
	s.get = d
	go func() {
		err := s.fetch(d)
		s.mu.Lock()
		d.Running = false
		if err != nil {
			d.Error = err.Error()
		}
		s.mu.Unlock()
		if err != nil {
			s.Log.Warn("vocal model download", "err", err)
			return
		}
		s.Log.Info("vocal model downloaded")
		if s.Config(context.Background()).On {
			if err := s.Scan(false); err != nil {
				s.Log.Warn("vocals scan", "err", err)
			}
		}
	}()
}

func (s *Service) fetch(d *Download) error {
	if s.Client == nil {
		return errors.New("no way to download")
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	s.removeEarlier()
	var before int64
	for _, f := range Files {
		if err := s.fetchFile(f.Name, f.URL, f.SHA256, f.Size, func(n int64) {
			s.mu.Lock()
			d.Got = before + n
			s.mu.Unlock()
		}); err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		before += f.Size
	}
	return nil
}

func (s *Service) fetchFile(name, url, sum string, size int64, progress func(int64)) error {
	if ok, _ := fileSum(s.path(name), sum); ok {
		progress(size)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the server answered %s", resp.Status)
	}
	tmp, err := os.CreateTemp(s.Dir, ".get-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), &progressReader{r: io.LimitReader(resp.Body, size+1), f: progress})
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n != size || hex.EncodeToString(h.Sum(nil)) != sum {
		return errors.New("the file is not the one expected (size or SHA-256)")
	}
	return os.Rename(tmp.Name(), s.path(name))
}

type progressReader struct {
	r io.Reader
	n int64
	f func(int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.n += int64(n)
	p.f(p.n)
	return n, err
}

func fileSum(path, want string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == want, nil
}

// analyzer loads the models once: checked against their SHA-256 first.
func (s *Service) analyzer() (*Analyzer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.model != nil {
		return s.model, nil
	}
	for _, f := range Files {
		ok, err := fileSum(s.path(f.Name), f.SHA256)
		if err != nil {
			return nil, errNoModel
		}
		if !ok {
			os.Remove(s.path(f.Name)) // downloaded again when turned on
			return nil, errNoModel
		}
	}
	a, err := LoadAnalyzer(s.path(YamnetFile), s.path(YamnetHeadFile))
	if err != nil {
		return nil, err
	}
	s.model = a
	return a, nil
}

var errNoModel = errors.New("the model files are not downloaded")

// Remove deletes the model files (the detection is off): what was found is kept.
func (s *Service) Remove() error {
	s.Stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.get != nil && s.get.Running {
		return errors.New("the model files are being downloaded")
	}
	s.model, s.get = nil, nil
	for _, f := range Files {
		if err := os.Remove(s.path(f.Name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	s.removeEarlier()
	return nil
}

// ---- analyzing ----

// Run analyzes the songs playing has cached, as they come, and scans the library while the
// detection is on, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	s.init()
	if s.Temp != "" {
		os.RemoveAll(s.Temp) // copies left by a stop
	}
	var scanAt <-chan time.Time
	if s.Available() {
		scanAt = time.After(firstScan)
	}
	for {
		select {
		case <-ctx.Done():
			s.Stop()
			return
		case <-scanAt:
			switch on := s.Config(ctx).On; {
			case on && s.Have():
				s.removeEarlier() // an update that drops a model
				if err := s.Scan(false); err != nil {
					s.Log.Warn("vocals scan", "err", err)
				}
			case on:
				s.Fetch() // a model this version adds (then a scan)
			}
			scanAt = nil
			if s.Every > 0 {
				scanAt = time.After(s.Every)
			}
		case ref := <-s.queue:
			s.mu.Lock()
			delete(s.queued, ref)
			s.mu.Unlock()
			s.analyzeCached(ctx, ref)
		}
	}
}

// Cached is told of a file the stream cache now holds whole (stream.Cache.OnWhole): it is analyzed
// from there unless it was. Never blocks; a full queue drops it (a scan analyzes it).
func (s *Service) Cached(ref string) {
	if !s.Available() {
		return
	}
	s.init()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.queued[ref] {
		return
	}
	select {
	case s.queue <- ref:
		s.queued[ref] = true
	default:
	}
}

func (s *Service) analyzeCached(ctx context.Context, ref string) {
	if !s.Config(ctx).On || !s.Have() {
		return
	}
	asset, sha, err := s.Lib.AssetByRef(ctx, ref)
	if err != nil || asset == 0 {
		return
	}
	list, err := s.Lib.Unanalyzed(ctx, asset-1, 1, false, ModelName)
	if err != nil || len(list) == 0 || list[0].AssetID != asset {
		return // analyzed already, or not music
	}
	if err := s.fromCache(ctx, list[0], sha); err != nil && !errors.Is(err, errNotCached) {
		s.Log.Warn("analyze vocals", "asset", asset, "err", err)
	}
}

var errNotCached = errors.New("not cached whole")

// mine waits for the turn to analyze a song, and gives it back with done.
func (s *Service) mine(ctx context.Context) (done func(), err error) {
	s.init()
	select {
	case s.turn <- struct{}{}:
		return func() { <-s.turn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Service) fromCache(ctx context.Context, u library.ToAnalyze, sha string) error {
	if s.Hold == nil {
		return errNotCached
	}
	path, release, ok := s.Hold(u.Ref, sha)
	if !ok {
		return errNotCached
	}
	defer release()
	return s.analyze(ctx, u, path, nil)
}

// errTransient is an analysis that did not get the whole file (Drive, the network) or no FFmpeg to
// run: nothing is recorded, so it is tried again later.
type errTransient struct{ err error }

func (e errTransient) Error() string { return e.err.Error() }
func (e errTransient) Unwrap() error { return e.err }

// analyze scores the song at path, or in (giving u.Size bytes) when given, and records it. FFmpeg
// failing on a whole file, or a song too short, is recorded as the reason it could not be.
func (s *Service) analyze(ctx context.Context, u library.ToAnalyze, path string, in io.Reader) error {
	a, err := s.analyzer()
	if err != nil {
		return err
	}
	done, err := s.mine(ctx)
	if err != nil {
		return err
	}
	defer done()
	threads := s.Config(ctx).Threads
	var count *storage.Content // what is read of the file: u.Size bytes of content u.SHA256 (review #307)
	if in != nil {
		count = storage.ReadContent(in, u.SHA256)
		in = count
	}
	scanning := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	pr, pw := io.Pipe()
	decoded := make(chan error, 1)
	go func() {
		err := s.FF.PCM(ctx, path, in, pw, SampleRate)
		pw.CloseWithError(err)
		decoded <- err
	}()
	score, err := a.Analyze(ctx, pr, float64(u.DurationMS)/1000, threads)
	pr.CloseWithError(errors.New("analyzed"))
	cancel()
	ffErr := <-decoded
	if err == nil && ffErr != nil && ctx.Err() == nil {
		err = ffErr
	}
	undecoded := err != nil && ffErr != nil && !errors.Is(ffErr, context.Canceled) && !errors.Is(err, context.Canceled)
	if undecoded && errors.Is(ffErr, ffmpeg.ErrNotRun) && scanning.Err() == nil {
		return errTransient{ffErr}
	}
	told := err == nil || undecoded || errors.Is(err, ErrTooShort) // something of the bytes read
	if told && count != nil && count.Err == nil && scanning.Err() == nil {
		io.Copy(io.Discard, count) // the rest: other bytes than the file's are no failure of it, and no score
	}
	switch {
	case count != nil && count.Err != nil:
		return errTransient{fmt.Errorf("reading the file: %w", count.Err)}
	case scanning.Err() != nil:
		return scanning.Err()
	case count != nil && told && (count.N != u.Size || !count.Same()): // read to its end: a connection cut short is an error
		return storage.ErrChangedContent
	case undecoded:
		return s.failed(u.AssetID, ffErr)
	case errors.Is(err, ErrTooShort):
		return s.failed(u.AssetID, err)
	case err != nil:
		return err
	}
	return s.Lib.SetVocals(context.Background(), u.AssetID,
		library.VocalScore{Voice: score.Voice, Share: score.Share, Speech: score.Speech, Talk: score.Talk}, ModelName)
}

func (s *Service) failed(asset int64, err error) error {
	if rerr := s.Lib.VocalsFailed(context.Background(), asset, err.Error(), ModelName); rerr != nil {
		return rerr
	}
	return err
}

// ---- scanning the library ----

// Scan starts analyzing every song not analyzed yet (with failed, also those that could not be),
// until done or Stop; one scan at a time.
func (s *Service) Scan(failed bool) error {
	if !s.Available() {
		return errors.New("FFmpeg is not installed, so songs cannot be analyzed")
	}
	if !s.Have() {
		return errNoModel
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scan != nil { // already running, or about to end
		s.scan.again, s.scan.failed = s.scan.stopping, s.scan.failed || failed
		return nil
	}
	s.start(failed)
	return nil
}

// start starts a scan, with mu held.
func (s *Service) start(failed bool) {
	ctx, cancel := context.WithCancel(context.Background())
	s.scan = &scan{ScanState: ScanState{Running: true}, cancel: cancel}
	go s.runScan(ctx, s.scan, failed)
}

// Stop ends a scan after the song it is analyzing.
func (s *Service) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scan != nil {
		s.scan.stopping, s.scan.again, s.scan.failed = true, false, false
		s.scan.cancel()
	}
}

// State is the running scan's, or the last one's.
func (s *Service) State() ScanState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scan != nil {
		return s.scan.ScanState
	}
	return s.last
}

// maxFailures in a row from a location give it up for the rest of a scan: it is not going to work
// now. The files of the others are still analyzed (review #285).
const maxFailures = 5

func (s *Service) runScan(ctx context.Context, sc *scan, failed bool) {
	var after int64
	var firstErr error
	places := &storage.Places{Max: maxFailures}
	gaveUp := false // a location: what the scan says
	finish := func(msg, reason string) {
		s.mu.Lock()
		sc.Running = false
		if msg != "" {
			sc.Error, sc.Reason = msg, reason
		}
		st := sc.ScanState
		s.last, s.scan = st, nil
		if sc.again {
			s.start(sc.failed)
		}
		s.mu.Unlock()
		sc.cancel()
		if st.Failed > 0 || st.Error != "" {
			s.Log.Warn("vocals scan ended", "analyzed", st.Done, "failed", st.Failed, "reason", st.Reason, "first_err", firstErr)
		} else if st.Done > 0 {
			s.Log.Info("vocals scan ended", "analyzed", st.Done)
		}
	}
	for {
		list, err := s.Lib.Unanalyzed(ctx, after, 50, failed, ModelName)
		if err != nil {
			if ctx.Err() != nil {
				finish("", "")
			} else {
				finish(err.Error(), "")
			}
			return
		}
		if len(list) == 0 {
			finish("", "")
			return
		}
		for _, u := range list {
			after = u.AssetID
			if places.Down(u.Ref) {
				continue // analyzed on another scan
			}
			err := s.fromCache(ctx, u, u.SHA256)
			if errors.Is(err, errNotCached) {
				err = s.fromSource(ctx, u)
			}
			if ctx.Err() != nil {
				finish("", "")
				return
			}
			if errors.Is(err, errNoModel) {
				finish(err.Error(), "model")
				return
			}
			if errors.Is(err, errNoRoom) {
				s.mu.Lock()
				sc.Error, sc.Reason = "no staging room to copy some files; they are analyzed on another scan", "room"
				s.mu.Unlock()
				continue
			}
			var t errTransient
			down, reason := false, ""
			transient := errors.As(err, &t)
			if transient {
				down, reason = places.Failed(u.Ref, err)
				if errors.Is(err, ffmpeg.ErrNotRun) {
					reason = "ffmpeg"
				}
			} else {
				places.Read(u.Ref)
			}
			s.mu.Lock()
			if err != nil {
				sc.Failed++
				if firstErr == nil {
					firstErr = err
				}
				s.Log.Debug("analyze vocals", "asset", u.AssetID, "err", err)
				switch {
				case down:
					sc.Error, sc.Reason, gaveUp = "files could not be read: "+err.Error(), reason, true
				case transient && !gaveUp:
					sc.Error, sc.Reason = "some files could not be read; they are analyzed on another scan", reason
				case errors.Is(err, storage.ErrChangedContent) && !gaveUp:
					sc.Error, sc.Reason = "some files are not those the library read; they are analyzed once they are again", "changed"
				}
			} else {
				sc.Done++
			}
			s.mu.Unlock()
		}
	}
}

var errNoRoom = errors.New("no staging room")

// seeking are the formats FFmpeg may need to seek in (MP4 keeps its index at the end at times):
// they are analyzed from a copy.
var seeking = map[string]bool{"m4a": true, "mp4": true, "alac": true}

func (s *Service) fromSource(ctx context.Context, u library.ToAnalyze) error {
	if s.Source == nil {
		return errTransient{errors.New("no source")}
	}
	rctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	resp, err := s.Source.OpenRange(rctx, u.Ref, 0, -1)
	if err != nil {
		return errTransient{err}
	}
	defer resp.Body.Close()
	if !seeking[u.Format] {
		return s.analyze(ctx, u, "", resp.Body)
	}
	if s.Budget != nil {
		release, err := s.Budget.HoldRequest(ctx, staging.Request{Need: u.Size, Alone: true})
		if err != nil {
			return fmt.Errorf("%w: %v", errNoRoom, err)
		}
		defer release()
	}
	if err := os.MkdirAll(s.Temp, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.Temp, "vocals-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	copied := storage.ReadContent(resp.Body, u.SHA256)
	n, err := io.Copy(f, copied)
	f.Close()
	if err != nil {
		return errTransient{fmt.Errorf("copying the file: %d of %d bytes: %w", n, u.Size, err)}
	}
	if n != u.Size || !copied.Same() {
		return storage.ErrChangedContent
	}
	return s.analyze(ctx, u, filepath.Clean(f.Name()), nil)
}
