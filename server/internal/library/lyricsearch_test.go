package library

import (
	"context"
	"testing"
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
