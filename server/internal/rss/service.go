package rss

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/netguard"
	"github.com/HHim8826/kanade/server/internal/reason"
)

const (
	DefaultInterval = 30   // minutes (plan §3)
	MinInterval     = 10   //
	maxInterval     = 1440 //
	maxBackoff      = 6 * time.Hour
	keepItems       = 1000 // per source
	maxAutoPerPoll  = 5    // a rule that suddenly matches everything does not flood the queue
	maxTorrentBytes = 10 << 20
)

// Downloader starts BitTorrent downloads; auto picks the suggested files without asking.
type Downloader interface {
	Add(ctx context.Context, uri string, torrent []byte, auto bool) (int64, error)
	// Retry starts a failed download again, keeping what it imported (review #50).
	Retry(ctx context.Context, id int64) error
}

type Service struct {
	db   *sql.DB
	dl   Downloader
	http *http.Client
	ua   string
	log  *slog.Logger
	wake chan struct{}

	mu      sync.Mutex
	polling map[int64]*sync.Mutex // one poll at a time per source: background and "refresh now" take turns
}

// lockSource serializes polls of one source.
func (s *Service) lockSource(id int64) func() {
	s.mu.Lock()
	if s.polling == nil {
		s.polling = map[int64]*sync.Mutex{}
	}
	m := s.polling[id]
	if m == nil {
		m = &sync.Mutex{}
		s.polling[id] = m
	}
	s.mu.Unlock()
	m.Lock()
	return m.Unlock
}

func New(d *sql.DB, dl Downloader, contact string, log *slog.Logger) *Service {
	return &Service{db: d, dl: dl, log: log, wake: make(chan struct{}, 1),
		ua:   fmt.Sprintf("Kanade/0.2 ( %s )", contact),
		http: &http.Client{Timeout: 30 * time.Second, Transport: netguard.Transport(), CheckRedirect: checkRedirect}}
}

type sourceKey struct{}

// checkRedirect lets a source's login and cookie follow a redirect only to a site allowed to have
// them; Go's own rule (any subdomain, and http after https) is wider.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	req.Header.Del("Authorization")
	req.Header.Del("Cookie")
	if src, ok := req.Context().Value(sourceKey{}).(*Source); ok {
		src.credentials(req)
	}
	return nil
}

var (
	ErrNotFound = errors.New("no such source")
	ErrInvalid  = errors.New("invalid source")
)

// Source is a feed as the client sees it: the password and cookie are only reported as set.
type Source struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	URL          string `json:"url"`
	IntervalMin  int    `json:"interval_min"`
	Enabled      bool   `json:"enabled"`
	AutoDownload bool   `json:"auto_download"`
	Include      string `json:"include"`
	Exclude      string `json:"exclude"`
	AuthUser     string `json:"auth_user"`
	AuthOrigins  string `json:"auth_origins"` // other sites that get the login and cookie, one per line
	HasPassword  bool   `json:"has_password"`
	HasCookie    bool   `json:"has_cookie"`
	SearchURL    string `json:"search_url"`   // where its site is searched, as the user set it: {keyword} stands for the words
	SearchFound  string `json:"search_found"` // the same as its own address tells it
	Searchable   bool   `json:"searchable"`   // one of the two is there
	Baseline     bool   `json:"baseline"`     // the next fetch only records what is there
	NextPollAt   int64  `json:"next_poll_at"`
	LastPollAt   int64  `json:"last_poll_at"`
	LastOKAt     int64  `json:"last_ok_at"`
	Failures     int    `json:"failures"`
	LastError    string `json:"last_error,omitempty"`
	reason.Is           // what LastError is known as (D17)
	Items        int    `json:"items"`
	Matched      int    `json:"matched"` // items the include rules match (computed)
	pass, cookie string
	etag, lm     string
	updatedAt    int64 // changes with every edit: a poll judges what it fetched by the settings of now
}

const sourceCols = `id, name, url, interval_min, enabled, auto_download, include_rules, exclude_rules, auth_user, auth_origins, auth_pass, cookie,
	search_url, etag, last_modified, baseline, next_poll_at, last_poll_at, last_ok_at, failures, last_error, updated_at,
	(SELECT count(*) FROM rss_items i WHERE i.source_id = rss_sources.id)`

func scanSource(sc interface{ Scan(...any) error }) (*Source, error) {
	var s Source
	err := sc.Scan(&s.ID, &s.Name, &s.URL, &s.IntervalMin, &s.Enabled, &s.AutoDownload, &s.Include, &s.Exclude, &s.AuthUser,
		&s.AuthOrigins, &s.pass, &s.cookie, &s.SearchURL, &s.etag, &s.lm, &s.Baseline, &s.NextPollAt, &s.LastPollAt, &s.LastOKAt, &s.Failures, &s.LastError, &s.updatedAt, &s.Items)
	if err != nil {
		return nil, err
	}
	s.HasPassword, s.HasCookie = s.pass != "", s.cookie != ""
	s.Is = reason.For(s.LastError)
	s.SearchFound = foundSearch(s.URL)
	s.Searchable = s.SearchURL != "" || s.SearchFound != ""
	return &s, nil
}

func (s *Service) Sources(ctx context.Context) ([]Source, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+sourceCols+` FROM rss_sources ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *src)
	}
	return out, rows.Err()
}

func (s *Service) source(ctx context.Context, id int64) (*Source, error) {
	src, err := scanSource(s.db.QueryRowContext(ctx, `SELECT `+sourceCols+` FROM rss_sources WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return src, err
}

func (s *Service) Source(ctx context.Context, id int64) (*Source, error) { return s.source(ctx, id) }

// SourceInput creates or changes a source; nil fields stay as they are. An empty password or
// cookie in an edit keeps the stored one; Clear* removes it.
type SourceInput struct {
	Name         *string `json:"name"`
	URL          *string `json:"url"`
	SearchURL    *string `json:"search_url"`
	IntervalMin  *int    `json:"interval_min"`
	Enabled      *bool   `json:"enabled"`
	AutoDownload *bool   `json:"auto_download"`
	Include      *string `json:"include"`
	Exclude      *string `json:"exclude"`
	AuthUser     *string `json:"auth_user"`
	AuthOrigins  *string `json:"auth_origins"`
	AuthPass     *string `json:"auth_pass"`
	Cookie       *string `json:"cookie"`
	ClearAuth    bool    `json:"clear_auth"`
	ClearCookie  bool    `json:"clear_cookie"`
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func checkURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", invalid("the address must be an http or https URL")
	}
	return raw, nil
}

func cleanRules(s string) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n")
}

// apply merges an input into a source, checking it.
func (in SourceInput) apply(src *Source) error {
	if in.Name != nil {
		src.Name = strings.TrimSpace(*in.Name)
	}
	if in.URL != nil {
		u, err := checkURL(*in.URL)
		if err != nil {
			return err
		}
		if u != src.URL {
			src.etag, src.lm = "", ""
		}
		src.URL = u
	}
	if in.SearchURL != nil {
		u, err := checkSearch(*in.SearchURL)
		if err != nil {
			return err
		}
		src.SearchURL = u
	}
	if in.IntervalMin != nil {
		src.IntervalMin = *in.IntervalMin
	}
	if in.Enabled != nil {
		src.Enabled = *in.Enabled
	}
	if in.AutoDownload != nil {
		if *in.AutoDownload && !src.AutoDownload {
			src.Baseline = true // only what appears from now on is downloaded
		}
		src.AutoDownload = *in.AutoDownload
	}
	if in.Include != nil {
		src.Include = cleanRules(*in.Include)
	}
	if in.Exclude != nil {
		src.Exclude = cleanRules(*in.Exclude)
	}
	if in.AuthUser != nil {
		src.AuthUser = strings.TrimSpace(*in.AuthUser)
	}
	if in.AuthOrigins != nil {
		var list []string
		for _, l := range strings.Fields(*in.AuthOrigins) {
			u, err := url.Parse(l)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return invalid("%q is not a site address like https://dl.example.org", l)
			}
			list = append(list, origin(u))
		}
		src.AuthOrigins = strings.Join(list, "\n")
	}
	if in.AuthPass != nil && *in.AuthPass != "" {
		src.pass = *in.AuthPass
	}
	if in.Cookie != nil && strings.TrimSpace(*in.Cookie) != "" {
		src.cookie = strings.TrimSpace(*in.Cookie)
	}
	if in.ClearAuth {
		src.AuthUser, src.pass = "", ""
	}
	if in.ClearCookie {
		src.cookie = ""
	}
	switch {
	case src.Name == "" || utf8.RuneCountInString(src.Name) > 200:
		return invalid("a name of up to 200 characters is needed")
	case src.URL == "":
		return invalid("the address is needed")
	case src.IntervalMin < MinInterval || src.IntervalMin > maxInterval:
		return invalid("the interval is %d to %d minutes", MinInterval, maxInterval)
	case src.AutoDownload && !hasRules(src.Include):
		return invalid("automatic download needs at least one include rule")
	}
	return nil
}

// Create adds a source and fetches it right away; that first fetch is the baseline.
func (s *Service) Create(ctx context.Context, in SourceInput) (*Source, error) {
	src := &Source{IntervalMin: DefaultInterval, Enabled: true, Baseline: true}
	if err := in.apply(src); err != nil {
		return nil, err
	}
	now := db.Now()
	r, err := s.db.ExecContext(ctx, `INSERT INTO rss_sources (name, url, interval_min, enabled, auto_download, include_rules, exclude_rules,
		auth_user, auth_origins, auth_pass, cookie, search_url, baseline, next_poll_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)`,
		src.Name, src.URL, src.IntervalMin, src.Enabled, src.AutoDownload, src.Include, src.Exclude, src.AuthUser, src.AuthOrigins, src.pass, src.cookie,
		src.SearchURL, now, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := r.LastInsertId()
	s.Wake()
	return s.source(ctx, id)
}

func (s *Service) Update(ctx context.Context, id int64, in SourceInput) (*Source, error) {
	src, err := s.source(ctx, id)
	if err != nil {
		return nil, err
	}
	wasEnabled, wasAuto := src.Enabled, src.AutoDownload
	if err := in.apply(src); err != nil {
		return nil, err
	}
	if wasAuto && !src.AutoDownload { // what waited for auto-download is let go; turned on again, only new items count
		if _, err := s.db.ExecContext(ctx, `UPDATE rss_items SET auto_state = '' WHERE source_id = ? AND auto_state = 'pending'`, id); err != nil {
			return nil, err
		}
	}
	next := src.NextPollAt
	if src.Enabled && !wasEnabled {
		next = db.Now()
	}
	_, err = s.db.ExecContext(ctx, `UPDATE rss_sources SET name = ?, url = ?, interval_min = ?, enabled = ?, auto_download = ?,
		include_rules = ?, exclude_rules = ?, auth_user = ?, auth_origins = ?, auth_pass = ?, cookie = ?, search_url = ?, etag = ?, last_modified = ?, baseline = ?,
		next_poll_at = ?, updated_at = max(?, updated_at + 1) WHERE id = ?`,
		src.Name, src.URL, src.IntervalMin, src.Enabled, src.AutoDownload, src.Include, src.Exclude, src.AuthUser, src.AuthOrigins, src.pass, src.cookie,
		src.SearchURL, src.etag, src.lm, src.Baseline, next, db.Now(), id)
	if err != nil {
		return nil, err
	}
	s.Wake()
	return s.source(ctx, id)
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	r, err := s.db.ExecContext(ctx, `DELETE FROM rss_sources WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// due is when a source is next to be fetched: at once when it was last while the clock was ahead.
const due = `CASE WHEN last_poll_at > ? THEN 0 ELSE next_poll_at END`

// Run polls due sources one at a time until ctx ends.
func (s *Service) Run(ctx context.Context) {
	for {
		var id, next int64
		err := s.db.QueryRowContext(ctx, `SELECT id, `+due+` AS due FROM rss_sources WHERE enabled = 1 ORDER BY due, id LIMIT 1`, db.Now()+60_000).
			Scan(&id, &next)
		wait := 5 * time.Minute
		if err == nil {
			if d := time.Until(time.UnixMilli(next)); d <= 0 {
				if _, err := s.Poll(ctx, id); err != nil && ctx.Err() == nil {
					s.log.Info("rss fetch failed", "source", id, "err", err)
				}
				// Not put off (the database cannot be written: the disk is full, say), it is due still:
				// the feed is not to be asked again and again.
				if s.db.QueryRowContext(ctx, `SELECT `+due+` FROM rss_sources WHERE id = ?`, db.Now()+60_000, id).Scan(&next) == nil && time.Until(time.UnixMilli(next)) <= 0 {
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Minute):
					}
				}
				continue
			} else if d < wait {
				wait = d
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-time.After(wait):
		}
	}
}

// PollResult is what one fetch brought.
type PollResult struct {
	Fetched    int `json:"fetched"`
	New        int `json:"new"`
	Downloaded int `json:"downloaded"` // started by auto-download
}

// Poll fetches a source now, records new items and, when auto-download is on and the fetch is
// not a baseline, queues the new items its rules include and starts what is queued.
//
// Polls of one source take turns, and what a fetch brought is judged by the source's settings as
// they are when it returns (review #22): a changed address discards it; auto-download turned off
// meanwhile downloads nothing; one turned on meanwhile keeps its baseline for the next fetch.
func (s *Service) Poll(ctx context.Context, id int64) (*PollResult, error) {
	defer s.lockSource(id)()
	src, err := s.source(ctx, id)
	if err != nil {
		return nil, err
	}
	now := db.Now()
	entries, etag, lm, notModified, ferr := s.fetch(ctx, src, src.URL, true)
	cur, err := s.source(ctx, id)
	if err != nil {
		return nil, err // deleted meanwhile
	}
	if cur.URL != src.URL { // the answer is from the old address: look again at the new one
		s.db.ExecContext(ctx, `UPDATE rss_sources SET next_poll_at = ? WHERE id = ?`, db.Now(), id)
		s.Wake()
		return &PollResult{}, ferr
	}
	if ferr != nil {
		// Exponential backoff: one interval after the first failure, doubling, at most 6 hours.
		backoff := time.Duration(cur.IntervalMin) * time.Minute << min(cur.Failures, 10)
		backoff = min(backoff, maxBackoff)
		s.db.ExecContext(ctx, `UPDATE rss_sources SET last_poll_at = ?, failures = failures + 1, last_error = ?, next_poll_at = ? WHERE id = ?`,
			now, ferr.Error(), now+backoff.Milliseconds(), id)
		res := &PollResult{}
		s.runPending(ctx, cur, res) // what is queued can still start
		return res, ferr
	}
	changed := cur.updatedAt != src.updatedAt
	baseline := src.Baseline || cur.Baseline // items present while a baseline was due are never downloaded
	res := &PollResult{Fetched: len(entries)}
	if !notModified {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		here := map[string]bool{} // the ids in the feed now
		for _, e := range entries {
			here[e.GUID] = true
		}
		for i := len(entries) - 1; i >= 0; i-- { // the oldest first, so that a later id is a later item
			e := entries[i]
			if err := adopt(ctx, tx, id, e, here); err != nil {
				tx.Rollback()
				return nil, err
			}
			pending := ""
			if cur.AutoDownload && !baseline && e.Download != "" && Match(cur.Include, cur.Exclude, e.Title) == "included" {
				pending = "pending"
			}
			r, err := tx.ExecContext(ctx, `INSERT INTO rss_items (source_id, guid, title, page, download, info_hash, size, seeders,
				published_at, first_seen_at, baseline, auto_state) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (source_id, guid) DO NOTHING`,
				id, e.GUID, e.Title, e.Page, e.Download, e.InfoHash, e.Size, e.Seeders, e.Published, now, baseline, pending)
			if err != nil {
				tx.Rollback()
				return nil, err
			}
			if n, _ := r.RowsAffected(); n > 0 {
				res.New++
			} else if _, err := tx.ExecContext(ctx, `UPDATE rss_items SET seeders = CASE WHEN ?3 >= 0 THEN ?3 ELSE seeders END,
				size = CASE WHEN ?4 > 0 THEN ?4 ELSE size END, info_hash = CASE WHEN ?5 != '' OR ?6 != '' THEN ?5 ELSE info_hash END,
				download = CASE WHEN ?6 != '' THEN ?6 ELSE download END, published_at = CASE WHEN ?7 > 0 THEN ?7 ELSE published_at END
				WHERE source_id = ?1 AND guid = ?2 AND (?3 >= 0 AND seeders != ?3 OR ?4 > 0 AND size != ?4 OR (?5 != '' OR ?6 != '') AND info_hash != ?5
					OR ?6 != '' AND download != ?6 OR ?7 > 0 AND published_at != ?7)`,
				id, e.GUID, e.Seeders, e.Size, e.InfoHash, e.Download, e.Published); err != nil {
				// A known item is what the feed says of it now: its seeders, a link that was moved, a time
				// or hash read better than before. What the feed does not say stays.
				tx.Rollback()
				return nil, err
			}
		}
		// Keep the newest items, every item a download came from, and what waits for auto-download.
		if _, err := tx.ExecContext(ctx, `DELETE FROM rss_items WHERE source_id = ? AND download_id IS NULL AND auto_state != 'pending'
			AND id NOT IN (SELECT id FROM rss_items WHERE source_id = ? ORDER BY first_seen_at DESC, id DESC LIMIT ?)`, id, id, keepItems); err != nil {
			tx.Rollback()
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
	}
	next := now + time.Duration(float64(cur.IntervalMin)*float64(time.Minute)*(0.9+0.2*rand.Float64())).Milliseconds()
	if changed {
		next = db.Now() // settings changed during the fetch: look again with them
		s.Wake()
	}
	// A baseline set during the fetch stays for the next one.
	s.db.ExecContext(ctx, `UPDATE rss_sources SET etag = ?, last_modified = ?, baseline = CASE WHEN updated_at = ? THEN 0 ELSE baseline END,
		last_poll_at = ?, last_ok_at = ?, failures = 0, last_error = '', next_poll_at = ? WHERE id = ?`,
		etag, lm, src.updatedAt, now, now, next, id)
	s.runPending(ctx, cur, res)
	return res, nil
}

// adopt keeps an item the one it was when its id is another now (a feed without ids of its own read
// from elsewhere, or a site that changed them): it is known by its title and download, and is no new
// one to download. here are the feed's ids: an item still in it under its own is not taken for another.
func adopt(ctx context.Context, tx *sql.Tx, source int64, e Entry, here map[string]bool) error {
	if e.Download == "" {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, guid FROM rss_items WHERE source_id = ?1 AND download = ?3 AND title = ?4
		AND NOT EXISTS (SELECT 1 FROM rss_items WHERE source_id = ?1 AND guid = ?2) ORDER BY id`, source, e.GUID, e.Download, e.Title)
	if err != nil {
		return err
	}
	defer rows.Close()
	var known int64
	for rows.Next() {
		var id int64
		var guid string
		if err := rows.Scan(&id, &guid); err != nil {
			return err
		}
		if !here[guid] {
			known = id
		}
	}
	if err := rows.Err(); err != nil || known == 0 {
		return err
	}
	rows.Close()
	_, err = tx.ExecContext(ctx, `UPDATE rss_items SET guid = ? WHERE id = ?`, e.GUID, known)
	return err
}

const autoMaxTries = 8

// runPending starts the source's queued auto-downloads, at most maxAutoPerPoll a poll, oldest
// first. A failure waits and tries again later (doubling from 10 minutes, at most 6 hours); after
// autoMaxTries it is shown as failed. Items the rules no longer pick leave the queue. Each start is
// judged by the source as it is then: settings changed while the queue drains (auto-download
// turned off, the rules, the address or login) count from the next item on (review #22).
func (s *Service) runPending(ctx context.Context, src *Source, res *PollResult) {
	if !src.AutoDownload {
		return
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, auto_tries FROM rss_items WHERE source_id = ? AND auto_state = 'pending' AND auto_next <= ?
		ORDER BY first_seen_at, id LIMIT 50`, src.ID, db.Now())
	if err != nil {
		return
	}
	type queued struct {
		id    int64
		tries int
	}
	var list []queued
	for rows.Next() {
		var q queued
		if rows.Scan(&q.id, &q.tries) == nil {
			list = append(list, q)
		}
	}
	rows.Close()
	for _, q := range list {
		if res.Downloaded >= maxAutoPerPoll {
			return
		}
		cur, err := s.source(ctx, src.ID)
		if err != nil || !cur.AutoDownload || !cur.Enabled {
			return // deleted, or auto-download turned off meanwhile
		}
		it, err := s.item(ctx, q.id)
		if err != nil || it == nil || it.AutoState != "pending" {
			continue
		}
		switch {
		case handled(it.DownloadState):
			s.db.ExecContext(ctx, `UPDATE rss_items SET auto_state = 'done', auto_error = '' WHERE id = ?`, q.id)
			continue
		case it.DownloadState == "canceled": // the user stopped this torrent: not started again by itself
			s.db.ExecContext(ctx, `UPDATE rss_items SET auto_state = '', auto_error = 'its download was canceled' WHERE id = ?`, q.id)
			continue
		}
		if Match(cur.Include, cur.Exclude, it.Title) != "included" || it.Download == "" {
			s.db.ExecContext(ctx, `UPDATE rss_items SET auto_state = '' WHERE id = ?`, q.id)
			continue
		}
		if _, err := s.startDownload(ctx, cur, it, true); err != nil {
			s.log.Warn("rss auto-download", "item", q.id, "err", err)
			state, wait := "pending", min(10*time.Minute<<min(q.tries, 10), maxBackoff)
			if q.tries+1 >= autoMaxTries {
				state = "failed"
			}
			s.db.ExecContext(ctx, `UPDATE rss_items SET auto_state = ?, auto_tries = auto_tries + 1, auto_next = ?, auto_error = ? WHERE id = ?`,
				state, db.Now()+wait.Milliseconds(), err.Error(), q.id)
			continue
		}
		s.db.ExecContext(ctx, `UPDATE rss_items SET auto_state = 'done', auto_error = '' WHERE id = ?`, q.id)
		res.Downloaded++
	}
}

// fetch gets and parses a feed. conditional sends the stored ETag and Last-Modified.
func (s *Service) fetch(ctx context.Context, src *Source, rawURL string, conditional bool) (entries []Entry, etag, lm string, notModified bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", "", false, netguard.SiteOnly(err)
	}
	req = s.authorize(req, src)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml;q=0.9, */*;q=0.5")
	if conditional {
		if src.etag != "" {
			req.Header.Set("If-None-Match", src.etag)
		}
		if src.lm != "" {
			req.Header.Set("If-Modified-Since", src.lm)
		}
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, "", "", false, netguard.SiteOnly(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return nil, src.etag, src.lm, true, nil
	}
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, "", "", false, fmt.Errorf("the feed answered HTTP %d", resp.StatusCode)
	}
	entries, err = Parse(resp.Body)
	return entries, resp.Header.Get("ETag"), resp.Header.Get("Last-Modified"), false, err
}

// authorize prepares a request for a source: the login and cookie go only to the source's own site
// (same scheme, host and port) and the sites listed for it, and keep to that on redirects (review
// #17). A torrent link on another site gets neither.
func (s *Service) authorize(req *http.Request, src *Source) *http.Request {
	req.Header.Set("User-Agent", s.ua)
	src.credentials(req)
	return req.WithContext(context.WithValue(req.Context(), sourceKey{}, src))
}

func (src *Source) credentials(req *http.Request) {
	if !src.trusts(req.URL) {
		return
	}
	if src.AuthUser != "" || src.pass != "" {
		req.SetBasicAuth(src.AuthUser, src.pass)
	}
	if src.cookie != "" {
		req.Header.Set("Cookie", src.cookie)
	}
}

// trusts reports whether a site may receive the source's login and cookie.
func (src *Source) trusts(u *url.URL) bool {
	o := origin(u)
	if su, err := url.Parse(src.URL); err == nil && origin(su) == o {
		return true
	}
	for _, l := range strings.Split(src.AuthOrigins, "\n") {
		if l != "" && l == o {
			return true
		}
	}
	return false
}

// origin is scheme://host[:port], lower-cased, without a default port.
func origin(u *url.URL) string {
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return scheme + "://" + host
}

// Item is a feed item with its standing against the source's rules and the downloads.
type Item struct {
	ID       int64  `json:"id,omitempty"` // 0 for a live search result
	SourceID int64  `json:"source_id"`
	Source   string `json:"source"`
	Entry
	FirstSeen  int64  `json:"first_seen_at,omitempty"`
	At         int64  `json:"at,omitempty"`          // when it is of, by which the list is ordered (itemAt)
	Match      string `json:"match"`                 // included | excluded | ""
	DownloadID int64  `json:"download_id,omitempty"` // the download started from it, or of the same torrent
	// DownloadState is that download's state; Downloaded only when it finished (seeding or
	// completed), not when it is under way, failed or canceled (review #50).
	DownloadState string `json:"download_state,omitempty"`
	Downloaded    bool   `json:"downloaded"`
	AutoState     string `json:"auto_state,omitempty"` // pending | done | failed (review #23)
	AutoError     string `json:"auto_error,omitempty"`
	reason.Is            // what AutoError is known as (D17)
}

// Not every feed says how large a torrent is or how many seed it: then what another feed says of the
// same torrent is taken.
var itemSQL = `SELECT i.id, i.source_id, s.name, i.guid, i.title, i.page, i.download, i.info_hash,
	CASE WHEN i.size > 0 OR i.info_hash = '' THEN i.size ELSE (SELECT max(o.size) FROM rss_items o WHERE o.info_hash = i.info_hash) END,
	CASE WHEN i.seeders >= 0 OR i.info_hash = '' THEN i.seeders ELSE (SELECT max(o.seeders) FROM rss_items o WHERE o.info_hash = i.info_hash) END,
	i.published_at, i.first_seen_at, ` + itemAt("i") + `, s.include_rules, s.exclude_rules, coalesce(i.download_id, 0), i.auto_state, i.auto_error
	FROM rss_items i JOIN rss_sources s ON s.id = i.source_id`

// itemAt is when an item is of: published, or first seen when the feed does not say or says a time to come.
func itemAt(t string) string {
	return `(CASE WHEN ` + t + `.published_at BETWEEN 1 AND ` + t + `.first_seen_at THEN ` + t + `.published_at ELSE ` + t + `.first_seen_at END)`
}

// scanItems reads the items keep takes (nil: all), at most limit of them (0: all).
func (s *Service) scanItems(ctx context.Context, rows *sql.Rows, keep func(*Item) bool, limit int) ([]Item, error) {
	defer rows.Close()
	out := []Item{}
	for (limit == 0 || len(out) < limit) && rows.Next() {
		var it Item
		var include, exclude string
		if err := rows.Scan(&it.ID, &it.SourceID, &it.Source, &it.GUID, &it.Title, &it.Page, &it.Download, &it.InfoHash, &it.Size,
			&it.Seeders, &it.Published, &it.FirstSeen, &it.At, &include, &exclude, &it.DownloadID, &it.AutoState, &it.AutoError); err != nil {
			return nil, err
		}
		it.Is = reason.For(it.AutoError)
		it.Match = Match(include, exclude, it.Title)
		if keep == nil || keep(&it) {
			out = append(out, it)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		s.markDownloaded(ctx, &out[i])
	}
	return out, nil
}

// markDownloaded finds the download of this item's torrent: the one it started, or one from any
// source or added by hand. A download under way or finished stands before one that failed or was
// canceled, so a later failed attempt does not hide an earlier success; then the newest.
func (s *Service) markDownloaded(ctx context.Context, it *Item) {
	var id int64
	var state string
	err := s.db.QueryRowContext(ctx, `SELECT id, state FROM downloads WHERE id = ?1 OR (?2 != '' AND lower(info_hash) = ?2)
		OR (?3 != '' AND source = ?3) ORDER BY state IN ('failed', 'canceled'), id DESC LIMIT 1`,
		it.DownloadID, strings.ToLower(it.InfoHash), it.Download).Scan(&id, &state)
	if err != nil {
		return
	}
	it.DownloadID, it.DownloadState = id, state
	it.Downloaded = state == "seeding" || state == "completed"
}

// handled reports whether a download state means the torrent is taken care of: under way or done.
func handled(state string) bool {
	return state != "" && state != "failed" && state != "canceled"
}

func (s *Service) item(ctx context.Context, id int64) (*Item, error) {
	rows, err := s.db.QueryContext(ctx, itemSQL+` WHERE i.id = ?`, id)
	if err != nil {
		return nil, err
	}
	list, err := s.scanItems(ctx, rows, nil, 1)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// ItemQuery filters stored items: by source, by words in the title (normalized like the
// library search), only those the rules include; newest first, a page from the item Before on, which
// was of the time BeforeAt (that item may be gone by now; 0 looks its time up).
type ItemQuery struct {
	Source int64
	Q      string
	Only   string // "included" to see only rule matches
	Limit  int

	Before, BeforeAt int64
}

func (s *Service) Items(ctx context.Context, q ItemQuery) ([]Item, error) {
	if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 100
	}
	where, args := []string{"1 = 1"}, []any{}
	if q.Source != 0 {
		where, args = append(where, "i.source_id = ?"), append(args, q.Source)
	}
	if q.Before > 0 {
		if q.BeforeAt == 0 {
			if err := s.db.QueryRowContext(ctx, `SELECT `+itemAt("i")+` FROM rss_items i WHERE i.id = ?`, q.Before).Scan(&q.BeforeAt); errors.Is(err, sql.ErrNoRows) {
				return []Item{}, nil
			} else if err != nil {
				return nil, err
			}
		}
		where, args = append(where, `(`+itemAt("i")+`, i.id) < (?, ?)`), append(args, q.BeforeAt, q.Before)
	}
	rows, err := s.db.QueryContext(ctx, itemSQL+` WHERE `+strings.Join(where, " AND ")+` ORDER BY `+itemAt("i")+` DESC, i.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	return s.scanItems(ctx, rows, func(it *Item) bool {
		return (q.Q == "" || rulesMatch(q.Q, it.Title)) && (q.Only == "" || it.Match == q.Only)
	}, q.Limit)
}

// Search asks a source's site for this term, live, at the address set for that or, without one, at the
// feed's own; nothing is stored (plan §3: the site's search, not a promise of complete history). The
// login and cookie go with it as with a fetch: to the feed's site and those listed.
func (s *Service) Search(ctx context.Context, id int64, term string) ([]Item, error) {
	src, err := s.source(ctx, id)
	if err != nil {
		return nil, err
	}
	if !src.Searchable {
		return nil, invalid("this source has no search")
	}
	entries, _, _, _, err := s.fetch(ctx, src, searchAddress(cmp.Or(src.SearchURL, src.SearchFound), term), false)
	if err != nil {
		return nil, err
	}
	out := make([]Item, 0, len(entries))
	for _, e := range entries {
		it := Item{SourceID: src.ID, Source: src.Name, Entry: e, Match: Match(src.Include, src.Exclude, e.Title)}
		s.db.QueryRowContext(ctx, `SELECT coalesce(download_id, 0) FROM rss_items WHERE source_id = ? AND guid = ?`, src.ID, e.GUID).
			Scan(&it.DownloadID)
		if it.InfoHash != "" && (it.Size == 0 || it.Seeders < 0) { // as for stored items (itemSQL)
			var size, seeders sql.NullInt64
			s.db.QueryRowContext(ctx, `SELECT max(size), max(seeders) FROM rss_items WHERE info_hash = ?`, it.InfoHash).Scan(&size, &seeders)
			if it.Size == 0 {
				it.Size = size.Int64
			}
			if it.Seeders < 0 && seeders.Valid {
				it.Seeders = int(seeders.Int64)
			}
		}
		s.markDownloaded(ctx, &it)
		out = append(out, it)
	}
	return out, nil
}

// Download starts a download from a stored item, or from a live search result (by its link), the
// user choosing the files.
func (s *Service) Download(ctx context.Context, itemID int64) (int64, error) {
	it, err := s.item(ctx, itemID)
	if err != nil {
		return 0, err
	}
	if it == nil {
		return 0, ErrNotFound
	}
	src, err := s.source(ctx, it.SourceID)
	if err != nil {
		return 0, err
	}
	return s.startDownload(ctx, src, it, false)
}

// DownloadLink starts a download from a live search result of a source.
func (s *Service) DownloadLink(ctx context.Context, sourceID int64, link string) (int64, error) {
	src, err := s.source(ctx, sourceID)
	if err != nil {
		return 0, err
	}
	it := &Item{SourceID: src.ID, Entry: Entry{Download: link}}
	// The stored item of the same link, when there is one, keeps the download it went to.
	s.db.QueryRowContext(ctx, `SELECT id, info_hash, coalesce(download_id, 0) FROM rss_items WHERE source_id = ? AND download = ?
		ORDER BY id DESC LIMIT 1`, src.ID, link).Scan(&it.ID, &it.InfoHash, &it.DownloadID)
	return s.startDownload(ctx, src, it, false)
}

// startDownload fetches a .torrent with the source's credentials (private trackers need them) and
// hands it to the downloader; magnets go as they are. A download of this torrent under way or done
// is not started twice; one that failed is retried, keeping what it imported (review #50).
func (s *Service) startDownload(ctx context.Context, src *Source, it *Item, auto bool) (int64, error) {
	s.markDownloaded(ctx, it)
	switch {
	case handled(it.DownloadState):
		s.link(ctx, it, it.DownloadID)
		return it.DownloadID, nil
	case it.DownloadState == "failed":
		if err := s.dl.Retry(ctx, it.DownloadID); err == nil {
			s.link(ctx, it, it.DownloadID)
			return it.DownloadID, nil
		}
		// nothing left to retry there (or it cannot be): a new download
	}
	link := strings.TrimSpace(it.Download)
	var torrent []byte
	switch {
	case isMagnet(link):
	case isWeb(link):
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
		if err != nil {
			return 0, netguard.SiteOnly(err)
		}
		resp, err := s.http.Do(s.authorize(req, src))
		if err != nil {
			return 0, netguard.SiteOnly(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return 0, fmt.Errorf("the torrent link answered HTTP %d", resp.StatusCode)
		}
		if torrent, err = io.ReadAll(io.LimitReader(resp.Body, maxTorrentBytes+1)); err != nil {
			return 0, err
		}
		if len(torrent) > maxTorrentBytes {
			return 0, errors.New("the .torrent file is too large")
		}
	default:
		return 0, errors.New("this item has no torrent or magnet link; open its page instead")
	}
	id, err := s.dl.Add(ctx, link, torrent, auto)
	if err != nil {
		return 0, err
	}
	s.link(ctx, it, id)
	return id, nil
}

// link records the download a stored item went to.
func (s *Service) link(ctx context.Context, it *Item, id int64) {
	if it.ID != 0 {
		s.db.ExecContext(ctx, `UPDATE rss_items SET download_id = ? WHERE id = ?`, id, it.ID)
	}
}
