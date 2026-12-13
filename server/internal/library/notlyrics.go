package library

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
)

// Lyrics tags now and then hold something else: a lyrics site's page saved when a tagger's lookup
// failed (its HTML, or the page saying the address is blocked and asking to prove one is human), or
// a download site's notes about the file (its address, the file's details as JSON). Such text is
// not kept as a song's lyrics, nor shown; a song is not taken to be sung for it, and lyrics can be
// looked up for it as for one with none. The file keeps its tag.
var (
	notLyricsPage = regexp.MustCompile(`(?i)<!doctype\s+html|<html[\s>]|</html>|<script[\s>]|<head>|<body[\s>]`)
	notLyricsWall = regexp.MustCompile(`(?i)confirm (?:that )?you(?:'re| are) (?:a )?human|verify (?:that )?you(?:'re| are) (?:a )?human|your ip (?:address )?(?:is|has been) blocked|checking your browser before accessing|please enable (?:javascript|cookies) to continue`)
	notLyricsURL  = regexp.MustCompile(`(?i)^(?:https?://|www\.)\S+$`)
	notLyricsKey  = regexp.MustCompile(`^[A-Za-z_]+\s*[:=]\s*\S+$`) // album_id:33435277
)

// NotLyrics says lyrics text is not lyrics: a web page, or a file's notes with hardly a line
// besides them.
func NotLyrics(text string) bool {
	if notLyricsPage.MatchString(text) || notLyricsWall.MatchString(text) {
		return true
	}
	var objects, words int
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || notLyricsURL.MatchString(line) || notLyricsKey.MatchString(line):
		case strings.HasPrefix(line, "{") && strings.HasSuffix(line, "}") && json.Valid([]byte(line)):
			objects++
		default:
			words++
		}
	}
	// A JSON object is never a line of a song; with at most a line or two besides it and the
	// addresses, the text is notes.
	return objects > 0 && words <= 2
}

// notLyricsVersion changes whenever NotLyrics does: ForgetNotLyrics then reads the lyrics again.
const notLyricsVersion = "1"

// ForgetNotLyrics lets go of the lyrics taken from files (their tags, or .lrc files) that are not
// lyrics (NotLyrics), kept before Kanade knew them. Lyrics written or chosen by hand stay. It
// says how many it let go of. It reads the lyrics once for each notLyricsVersion (review #311:
// lyrics taken since are told apart as they come); if it fails, it reads them at the next start.
func (s *Store) ForgetNotLyrics(ctx context.Context) (int, error) {
	var v string
	s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'not_lyrics'`).Scan(&v)
	if v == notLyricsVersion {
		return 0, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT track_id, text FROM lyrics WHERE source IN (?, ?)`, LyricsEmbedded, LyricsLRC)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		var text string
		if err := rows.Scan(&id, &text); err != nil {
			rows.Close()
			return 0, err
		}
		if NotLyrics(text) {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		r, err := s.db.ExecContext(ctx, `DELETE FROM lyrics WHERE track_id = ? AND source IN (?, ?)`, id, LyricsEmbedded, LyricsLRC)
		if err != nil {
			return n, err
		}
		k, _ := r.RowsAffected()
		n += int(k)
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('not_lyrics', ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, notLyricsVersion)
	return n, err
}
