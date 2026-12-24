package library

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// LyricHit is a song whose lyrics have the words searched for: the first line that does, and where
// in the song it is sung (-1 when the lyrics carry no times).
type LyricHit struct {
	Track TrackItem `json:"track"`
	Line  string    `json:"line"`
	AtMS  int64     `json:"at_ms"`
}

// lyricKeys is a song's lyrics as searched: each line normalized, one a line, as of updated.
type lyricKeys struct {
	updated int64
	text    string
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

// SearchLyrics finds songs by a line of their lyrics, written the way titles are searched (width,
// case, kana, spaces and punctuation aside); songs played more come first.
func (s *Store) SearchLyrics(ctx context.Context, q string, limit int) ([]LyricHit, error) {
	hits := []LyricHit{}
	key := Normalize(q)
	if utf8.RuneCountInString(key) < minLyricQuery(key) {
		return hits, nil
	}
	ids, err := s.lyricsWith(ctx, key)
	if err != nil || len(ids) == 0 {
		return hits, err
	}
	in := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids), len(ids)+1)
	for i, id := range ids {
		args[i] = id
	}
	tracks, err := scanTracks(s.db.QueryContext(ctx, trackSQL+` WHERE t.id IN (`+in+`)
		ORDER BY (SELECT count(*) FROM plays p WHERE p.track_id = t.id) DESC, t.id LIMIT ?`, append(args, limit)...))
	if err != nil {
		return nil, err
	}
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

// lyricsWith is the songs with key in a line of their lyrics. The normalized lyrics are kept in
// memory (a kilobyte or two a song); each search reads again those changed since.
func (s *Store) lyricsWith(ctx context.Context, key string) ([]int64, error) {
	s.lyricMu.Lock()
	defer s.lyricMu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT track_id, updated_at FROM lyrics`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stamps := map[int64]int64{}
	for rows.Next() {
		var id, updated int64
		if err := rows.Scan(&id, &updated); err != nil {
			return nil, err
		}
		stamps[id] = updated
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if s.lyricKeys == nil {
		s.lyricKeys = map[int64]lyricKeys{}
	}
	for id := range s.lyricKeys {
		if _, ok := stamps[id]; !ok {
			delete(s.lyricKeys, id)
		}
	}
	var ids []int64
	for id, updated := range stamps {
		k, ok := s.lyricKeys[id]
		if !ok || k.updated != updated {
			l, err := s.Lyrics(ctx, id)
			if err != nil {
				return nil, err
			}
			if l == nil {
				continue
			}
			var b strings.Builder
			for _, line := range lyricLines(l.Text) {
				b.WriteString(Normalize(line.text))
				b.WriteByte('\n')
			}
			k = lyricKeys{l.UpdatedAt, b.String()}
			s.lyricKeys[id] = k
		}
		if strings.Contains(k.text, key) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, nil
}
