package library

import (
	"context"
	"fmt"
	"testing"
)

// A lyrics site's page saved by a tagger whose lookup was refused, and a download site's notes.
const (
	blockedPage = "<!DOCTYPE html>\n\n\n\nLyrics Site - The largest lyrics catalog\n\n3\n getCallbackUrl() )\n0)\n  else\n\n" +
		"html,\n\nBack to the site\n\n<!--\n\n-->\n\nWe detected that your IP is blocked.\nIt looks like you're a bot or more likely " +
		"your network may have been blacklisted for some reason.\nPlease confirm you are a human by checking the box."
	siteNotes = "Deep House, Downtempo, Lounge\nhttp://example.com/club12345\n\n" +
		`{"time":201,"artist":"Someone","title":"A Song","genre":0,"album":null,"bitrate":128,"md5":"a0c03de1686131f898766d8aa6328226"}` +
		"\n\nalbum_id:33435277"
)

func TestNotLyrics(t *testing.T) {
	for _, c := range []struct {
		text string
		not  bool
	}{
		{blockedPage, true},
		{"We detected that your IP is blocked.\nPlease confirm you are a human by checking the box.", true}, // the page's text alone
		{"<html><head><title>Lyrics</title></head><body>404</body></html>", true},
		{"Checking your browser before accessing lyrics.example.", true},
		{siteNotes, true},
		{`{"artist":"Someone","title":"A Song"}`, true},
		// lyrics
		{"I'm getting smarter, getting sharper\nWe've got to elevate our minds\nvar is just a word here", false},
		{"[ar:Singer]\n[re:Anime Lyrics: https://www.example.com/song.htm]\n[00:22.53]ボクは\n[00:25.00]ここにいる", false},
		{"We are human after all\nHuman after all\nMuch in common after all", false},
		{"I <3 you\n<chorus>\nla la la", false},
		{"{Chorus}\nSing it loud\nSing it proud", false},
		{"Instrumental", false},
		{"https://example.com/lyrics", false},                                         // an address alone says nothing: left as it is
		{"line one\nline two\nline three\n" + `{"note":"kept by the tagger"}`, false}, // lyrics, a note after them
	} {
		if got := NotLyrics(c.text); got != c.not {
			t.Errorf("NotLyrics(%.60q) = %v", c.text, got)
		}
	}
}

// Text that is not lyrics is not taken from a file, and what was taken before is let go of at
// start: lyrics typed by hand stay, and a song is no longer sung for it.
func TestForgetNotLyrics(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	t.Cleanup(func() { SetVocalThresholds(DefaultVocalThresholds) })
	SetVocalThresholds(band)
	n := 0
	pub := func(title string) int64 {
		t.Helper()
		n++
		a := verifiedAsset(t, s, fmt.Sprintf("nl%d", n))
		p, err := s.Publish(ctx, a, EntryInput{Title: title, Artist: "A", Album: "Album " + title})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetVocals(ctx, a, VocalScore{Voice: 0.45, Share: 0.45}, "m1"); err != nil { // not sure
			t.Fatal(err)
		}
		return p.TrackID
	}
	page, notes, typed, sung, timed := pub("Page"), pub("Notes"), pub("Typed"), pub("Sung"), pub("Timed")
	if ok, err := s.SetLyrics(ctx, page, LyricsEmbedded, blockedPage); ok || err != nil {
		t.Fatalf("a web page taken as lyrics: %v %v", ok, err)
	}
	// as kept before
	keep := func(id int64, source, text string) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, `INSERT INTO lyrics (track_id, source, synced, text, updated_at) VALUES (?, ?, 0, ?, 1)
			ON CONFLICT (track_id) DO UPDATE SET source = excluded.source, text = excluded.text`, id, source, text); err != nil {
			t.Fatal(err)
		}
	}
	keep(page, LyricsEmbedded, blockedPage)
	keep(notes, LyricsLRC, siteNotes)
	keep(typed, LyricsManual, blockedPage) // the listener's own: theirs to keep
	keep(sung, LyricsEmbedded, "la la la\nsing along")
	keep(timed, LyricsLRCLIB, "[00:01.00]found online")
	told := func(id int64) string {
		t.Helper()
		v, err := s.TrackVocals(ctx, id)
		if err != nil || v == nil {
			t.Fatalf("track %d: %v %v", id, v, err)
		}
		return v.Class + ":" + v.By
	}
	if got := told(page); got != "yes:lyrics" {
		t.Fatalf("before: %s", got)
	}
	got, err := s.ForgetNotLyrics(ctx)
	if err != nil || got != 2 {
		t.Fatalf("let go of %d: %v", got, err)
	}
	for id, want := range map[int64]bool{page: false, notes: false, typed: true, sung: true, timed: true} {
		if l, err := s.Lyrics(ctx, id); err != nil || (l != nil) != want {
			t.Errorf("track %d: lyrics %+v %v, want kept %v", id, l, err, want)
		}
	}
	for id, want := range map[int64]string{page: "maybe:model", notes: "maybe:model", typed: "yes:lyrics", sung: "yes:lyrics"} {
		if got := told(id); got != want {
			t.Errorf("track %d: %s, want %s", id, got, want)
		}
	}
	if got, err := s.ForgetNotLyrics(ctx); err != nil || got != 0 {
		t.Fatalf("again: %d %v", got, err)
	}
	// Read once (review #311): at the next start the lyrics are not read again, until NotLyrics
	// changes.
	keep(notes, LyricsLRC, siteNotes)
	if got, err := s.ForgetNotLyrics(ctx); err != nil || got != 0 {
		t.Fatalf("read again at the next start: %d %v", got, err)
	}
	if l, err := s.Lyrics(ctx, notes); err != nil || l == nil {
		t.Fatalf("lyrics read again: %+v %v", l, err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE settings SET value = '0' WHERE key = 'not_lyrics'`); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ForgetNotLyrics(ctx); err != nil || got != 1 {
		t.Fatalf("NotLyrics changed: let go of %d: %v", got, err)
	}
	// Found again in a file (imported anew, its tags read again): still not taken.
	if ok, err := s.SetLyrics(ctx, notes, LyricsLRC, siteNotes); ok || err != nil {
		t.Fatalf("notes taken as lyrics: %v %v", ok, err)
	}
	if ok, err := s.SetLyrics(ctx, page, LyricsEmbedded, "real words\nat last"); !ok || err != nil {
		t.Fatalf("lyrics refused: %v %v", ok, err)
	}
}
