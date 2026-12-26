package library

import (
	"context"
	"slices"
	"testing"

	"github.com/HHim8826/kanade/server/internal/db"
)

// A song is found by a line of its lyrics, however it is typed, with the place it is sung first;
// lyrics changed or removed are searched as they are now.
func TestSearchLyrics(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	add := func(sha, title string) int64 {
		a, err := s.CreateAsset(ctx, Asset{SHA256: sha, Size: 1, Format: "flac", Codec: "flac", DurationMS: 200_000})
		if err != nil {
			t.Fatal(err)
		}
		s.MarkVerified(ctx, a.ID, "d-"+sha)
		if _, err := s.Publish(ctx, a.ID, EntryInput{Title: title, Artist: "Singer", Album: "Album", AlbumArtist: "Singer"}); err != nil {
			t.Fatal(err)
		}
		r, err := s.Search(ctx, title, 1)
		if err != nil || len(r.Tracks) != 1 {
			t.Fatalf("%s: %v %v", title, r, err)
		}
		return r.Tracks[0].ID
	}
	one, two := add("a1", "First Song"), add("b2", "Second Song")
	set := func(id int64, text string) {
		if _, err := s.SetLyrics(ctx, id, LyricsManual, text); err != nil {
			t.Fatal(err)
		}
	}
	set(one, "[ti:Paper boats]\n[offset:+500]\n[00:10.00]Good morning, harbor\n[00:42.50][01:30.00]遠い カモメ が 鳴く\n[00:20.5]<00:20.50>sail <00:21.00>on")
	set(two, "Good night, harbor\nno times here")

	find := func(q string) []LyricHit {
		hits, err := s.SearchLyrics(ctx, q, 20)
		if err != nil {
			t.Fatal(err)
		}
		return hits
	}
	if h := find("とおいかもめ"); len(h) != 0 {
		t.Fatalf("a reading is not the words: %+v", h)
	}
	if h := find("遠いかもめが"); len(h) != 1 || h[0].Track.ID != one || h[0].AtMS != 42_000 || h[0].Line != "遠い カモメ が 鳴く" {
		t.Fatalf("a line sung twice, in other kana, no spaces: %+v", h)
	}
	if h := find("SAIL ON"); len(h) != 1 || h[0].AtMS != 20_000 || h[0].Line != "sail on" {
		t.Fatalf("a line with times by word: %+v", h)
	}
	if h := find("harbor"); len(h) != 2 {
		t.Fatalf("both songs: %+v", h)
	}
	if h := find("good night"); len(h) != 1 || h[0].Track.ID != two || h[0].AtMS != -1 {
		t.Fatalf("lyrics without times: %+v", h)
	}
	for _, q := range []string{"on", "boats", "! ?", ""} {
		if h := find(q); len(h) != 0 {
			t.Fatalf("%q finds %+v", q, h)
		}
	}
	s.db.Exec(`UPDATE lyrics SET updated_at = updated_at - 1000`)
	set(two, "another line altogether")
	if h := find("good night"); len(h) != 0 {
		t.Fatalf("lyrics changed since: %+v", h)
	}
	set(two, "")
	if h := find("altogether"); len(h) != 0 {
		t.Fatalf("lyrics removed: %+v", h)
	}
}

// More songs with the words than a statement takes values: the most played of them come first, as
// many as asked for (review #314). Lyrics kept before there was a search text, or changed by a
// statement of their own, are found once EnsureLyricIndex has gone over them, and those of a song
// deleted leave with it (review #319).
func TestSearchLyricsOfMany(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	const n = 33_000
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	const upTo = `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?1) `
	exec(upTo+`INSERT INTO assets (id, sha256, size, format, codec, file_ref, state, created_at) SELECT i, 's' || i, 1, 'flac', 'flac', 'd' || i, 'verified', 1 FROM n`, n)
	exec(upTo+`INSERT INTO tracks (id, title, artist, created_at, updated_at) SELECT i, 'Song ' || i, 'x', 1, 1 FROM n`, n)
	exec(upTo+`INSERT INTO track_assets (track_id, asset_id) SELECT i, i FROM n`, n)
	exec(upTo+`INSERT INTO lyrics (track_id, source, text, updated_at) SELECT i, 'manual', 'Lanterns ON the water', 1 FROM n`, n)
	exec(`INSERT INTO plays (session, asset_id, track_id, started_at, updated_at, listened_ms, counted) VALUES ('p1', 32999, 32999, 1, 1, 1, 1),
		('p2', 32999, 32999, 1, 1, 1, 1), ('p3', 31000, 31000, 1, 1, 1, 1)`)
	find := func(q string) (ids []int64) {
		t.Helper()
		hits, err := s.SearchLyrics(ctx, q, 3)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hits {
			ids = append(ids, h.Track.ID)
		}
		return ids
	}
	if got := find("lanterns"); len(got) != 0 {
		t.Fatalf("found without a search text: %v", got)
	}
	exec(upTo+`INSERT INTO lyric_index (track_id, text) SELECT i, 'lanternsonthewater' || char(10) FROM n WHERE i > 3`, n)
	if err := db.SetSetting(ctx, s.db, "lyric_index", lyricIndexVersion); err != nil {
		t.Fatal(err)
	}
	if made, err := s.EnsureLyricIndex(ctx); err != nil || made != 3 {
		t.Fatalf("made %d of the 3 left: %v", made, err)
	}
	if got := find("Lanterns on"); !slices.Equal(got, []int64{32999, 31000, 1}) {
		t.Fatalf("of %d songs with the words: %v", n, got)
	}
	exec(`UPDATE lyrics SET text = 'Paper kites above' WHERE track_id = 32999`)
	if got := find("Lanterns on"); !slices.Equal(got, []int64{31000, 1, 2}) {
		t.Fatalf("one changed since: %v", got)
	}
	if made, err := s.EnsureLyricIndex(ctx); err != nil || made != 1 {
		t.Fatalf("the one changed: %d %v", made, err)
	}
	if got := find("paper kites"); !slices.Equal(got, []int64{32999}) {
		t.Fatalf("as changed: %v", got)
	}
	if _, err := s.DeleteTrack(ctx, 32999); err != nil {
		t.Fatal(err)
	}
	var left int
	s.db.QueryRow(`SELECT count(*) FROM lyric_index WHERE track_id = 32999`).Scan(&left)
	if got := find("paper kites"); len(got) != 0 || left != 0 {
		t.Fatalf("of a song deleted: %v, %d left", got, left)
	}
	// Another version of the search text: all made anew.
	db.SetSetting(ctx, s.db, "lyric_index", "0")
	exec(`DELETE FROM lyrics WHERE track_id > 5`)
	if made, err := s.EnsureLyricIndex(ctx); err != nil || made != 5 {
		t.Fatalf("made anew: %d %v", made, err)
	}
}
