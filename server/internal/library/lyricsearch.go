package library

import (
	"cmp"
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/HHim8826/kanade/server/internal/db"
)

// LyricHit is a song whose lyrics have the words searched for: the first line that does, and where
// in the song it is sung (-1 when the lyrics carry no times).
type LyricHit struct {
	Track TrackItem `json:"track"`
	Line  string    `json:"line"`
	AtMS  int64     `json:"at_ms"`
}

var (
	lrcTag    = regexp.MustCompile(`\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]`)
	lrcOffset = regexp.MustCompile(`(?i)^\s*\[offset:\s*([+-]?\d+)\s*\]`)
	lrcAny    = regexp.MustCompile(`\[[^\]]*\]|<\d{1,3}:\d{1,2}(?:[.:]\d{1,3})?>`)
)

type lyricLine struct {
	text string
	at   int64
}

// lyricLines reads lyrics as the player does (parseLRC in js/views/player.js): with times, only the lines
// that have one, a line sung more than once at its first.
func lyricLines(text string) []lyricLine {
	synced := IsSynced(text)
	var offset int64
	var out []lyricLine
	for _, raw := range strings.Split(text, "\n") {
		if m := lrcOffset.FindStringSubmatch(raw); m != nil {
			offset, _ = strconv.ParseInt(m[1], 10, 64)
			continue
		}
		at := int64(-1)
		for _, m := range lrcTag.FindAllStringSubmatch(raw, -1) {
			min, _ := strconv.ParseInt(m[1], 10, 64)
			sec, _ := strconv.ParseInt(m[2], 10, 64)
			ms, _ := strconv.ParseInt((m[3] + "000")[:3], 10, 64)
			if t := (min*60+sec)*1000 + ms; at < 0 || t < at {
				at = t
			}
		}
		if synced && at < 0 {
			continue
		}
		if at >= 0 {
			at = max(at-offset, 0)
		}
		if words := strings.TrimSpace(lrcAny.ReplaceAllString(raw, "")); words != "" {
			out = append(out, lyricLine{words, at})
		}
	}
	return out
}

// minLyricQuery is how many letters a search needs before the lyrics are looked through: two of
// Japanese or Chinese, three otherwise (two Latin letters are in every song).
func minLyricQuery(q string) int {
	if len(q) == utf8.RuneCountInString(q) {
		return 3
	}
	return 2
}

// lyricText is lyrics as they are searched: each line normalized, one a line.
func lyricText(text string) string {
	var b strings.Builder
	for _, line := range lyricLines(text) {
		b.WriteString(Normalize(line.text))
		b.WriteByte('\n')
	}
	return b.String()
}

// lyricIndexVersion changes whenever what lyricText makes does: EnsureLyricIndex then makes all anew.
const lyricIndexVersion = "1"

func indexLyrics(ctx context.Context, q querier, trackID int64, text string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO lyric_index (track_id, text) VALUES (?, ?)
		ON CONFLICT (track_id) DO UPDATE SET text = excluded.text`, trackID, lyricText(text))
	return err
}

// EnsureLyricIndex makes the search text of the lyrics that have none (kept before there was any, or
// by an older version), some at a time: tens of thousands take a while, which nothing waits for
// (review #319). Until then a search finds those that are done.
func (s *Store) EnsureLyricIndex(ctx context.Context) (made int, err error) {
	if v, err := db.GetSetting(ctx, s.db, "lyric_index"); err != nil {
		return 0, err
	} else if v != lyricIndexVersion {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM lyric_index`); err != nil {
			return 0, err
		}
		if err := db.SetSetting(ctx, s.db, "lyric_index", lyricIndexVersion); err != nil {
			return 0, err
		}
	}
	for {
		n, err := s.indexSomeLyrics(ctx, 100)
		if made += n; err != nil || n == 0 {
			return made, err
		}
	}
}

func (s *Store) indexSomeLyrics(ctx context.Context, most int) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT track_id, text FROM lyrics
		WHERE track_id NOT IN (SELECT track_id FROM lyric_index) LIMIT ?`, most)
	if err != nil {
		return 0, err
	}
	texts := map[int64]string{}
	for rows.Next() {
		var id int64
		var text string
		if err := rows.Scan(&id, &text); err != nil {
			rows.Close()
			return 0, err
		}
		texts[id] = text
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for id, text := range texts {
		if err := indexLyrics(ctx, tx, id, text); err != nil {
			return 0, err
		}
	}
	return len(texts), tx.Commit()
}

// SearchLyrics finds songs by a line of their lyrics, written the way titles are searched (width,
// case, kana, spaces and punctuation aside); songs played more come first.
func (s *Store) SearchLyrics(ctx context.Context, q string, limit int) ([]LyricHit, error) {
	hits := []LyricHit{}
	key := Normalize(q)
	if utf8.RuneCountInString(key) < minLyricQuery(key) {
		return hits, nil
	}
	ids, err := idsTx(ctx, s.db, `SELECT l.track_id FROM lyric_index l WHERE instr(l.text, ?) > 0
		AND EXISTS (SELECT 1 FROM track_assets ta JOIN assets a ON a.id = ta.asset_id WHERE ta.track_id = l.track_id AND a.state = 'verified')
		ORDER BY (SELECT count(*) FROM plays p WHERE p.track_id = l.track_id) DESC, l.track_id LIMIT ?`, key, limit)
	if err != nil || len(ids) == 0 {
		return hits, err
	}
	list, _ := json.Marshal(ids)
	tracks, err := scanTracks(s.db.QueryContext(ctx, trackSQL+` WHERE t.id IN (SELECT value FROM json_each(?))`, string(list)))
	if err != nil {
		return nil, err
	}
	slices.SortFunc(tracks, func(a, b TrackItem) int { return cmp.Compare(slices.Index(ids, a.ID), slices.Index(ids, b.ID)) })
	for _, t := range tracks {
		l, err := s.Lyrics(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		if l == nil {
			continue
		}
		var best *lyricLine
		for _, line := range lyricLines(l.Text) {
			if strings.Contains(Normalize(line.text), key) && (best == nil || line.at < best.at) {
				best = &line
			}
		}
		if best != nil {
			hits = append(hits, LyricHit{Track: t, Line: best.text, AtMS: best.at})
		}
	}
	return hits, nil
}
