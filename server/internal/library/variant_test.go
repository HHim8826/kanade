package library

import (
	"context"
	"testing"
)

func TestVariant(t *testing.T) {
	cases := map[string]string{
		"only my railgun (instrumental)": VariantInstrumental, "Hikaru Nara -Instrumental-": VariantInstrumental,
		"Song (Inst.)": VariantInstrumental, "Song inst": VariantInstrumental, "Song (Off Vocal)": VariantInstrumental,
		"Song (off vocal ver.)": VariantInstrumental, "Song -off vo.-": VariantInstrumental, "Song (offvocal)": VariantInstrumental,
		"Song (Karaoke)": VariantInstrumental, "Song (without vocals)": VariantInstrumental, "Song (Backing Track)": VariantInstrumental,
		"恋愛サーキュレーション（オリジナル・カラオケ）": VariantInstrumental, "曲 (オフボーカル)": VariantInstrumental,
		"曲 (インストゥルメンタル)": VariantInstrumental, "歌 (伴奏)": VariantInstrumental, "ＳＯＮＧ （ＩＮＳＴＲＵＭＥＮＴＡＬ）": VariantInstrumental,
		"Song (TV size)": VariantShort, "Song (TV-Size)": VariantShort, "Song (TVsize)": VariantShort, "Song -TV ver.-": VariantShort,
		"Song (TV Version)": VariantShort, "Song (TV Edit)": VariantShort, "Song (Short Ver.)": VariantShort,
		"Song (short size)": VariantShort, "曲 (TVサイズ)": VariantShort, "曲（ＴＶサイズ）": VariantShort, "Song (Movie Size)": VariantShort,
		"曲 (ショートバージョン)": VariantShort, "Song (Game Size)": VariantShort,
		"Instinct": "", "Installation": "", "Short Story": "", "Turn off the light": "", "Off the voice": "",
		"Karaokee": "", "TVアニメ主題歌": "", "Television": "", "Shortcake": "", "ショート": "", "": "",
		// a cappellas, written as the library has them, and words like them that are not
		"Song (A Cappella)": VariantAcappella, "Song (Acapella)": VariantAcappella, "Song - a capella -": VariantAcappella,
		"Song (Acappella Version)": VariantAcappella, "Song (Acappela)": VariantAcappella, "曲 (アカペラ)": VariantAcappella,
		"Song [A-Cappella]": VariantAcappella, "Song (Accapella)": VariantAcappella, "Song (Accappella)": VariantAcappella, "Song (Instrumental) (A Cappella Mix)": VariantInstrumental,
		"Acapulco": "", "Cappella": "", "Capella Song": "", "無伴奏チェロ組曲": VariantInstrumental, // 無伴奏 is no a cappella
	}
	for title, want := range cases {
		if got := Variant(title, ""); got != want {
			t.Errorf("%q: %q, want %q", title, got, want)
		}
	}
	if Variant("Song", "Off vocal") != VariantInstrumental || Variant("Song", "Live") != "" || Variant("Song", "A Cappella") != VariantAcappella {
		t.Error("the version note is not read")
	}
}

// A song's variant is told when it is published, kept up as its title or note changes, and for
// songs from before variants at start; shuffling plain leaves such songs out unless they are all
// there is.
func TestVariantsKeptAndShuffled(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	vocal, _ := s.Publish(ctx, verifiedAsset(t, s, "v1"), EntryInput{Title: "Song", Artist: "A", Album: "Single"})
	inst, _ := s.Publish(ctx, verifiedAsset(t, s, "v2"), EntryInput{Title: "Song (Instrumental)", Artist: "A", Album: "Single"})
	tv, _ := s.Publish(ctx, verifiedAsset(t, s, "v3"), EntryInput{Title: "Song", Artist: "A", Album: "Single"})
	variant := func(id int64) string {
		var v string
		s.db.QueryRow(`SELECT variant FROM tracks WHERE id = ?`, id).Scan(&v)
		return v
	}
	if variant(vocal.TrackID) != "" || variant(inst.TrackID) != VariantInstrumental {
		t.Fatalf("published: %q %q", variant(vocal.TrackID), variant(inst.TrackID))
	}
	if _, err := s.ApplyChanges(ctx, SourceUser, Say("track.edit", "title", "Song"), []Change{{"track", tv.TrackID, "version", Str("TV size")}}); err != nil {
		t.Fatal(err)
	}
	if variant(tv.TrackID) != VariantShort {
		t.Fatalf("after the note: %q", variant(tv.TrackID))
	}
	key := func(id int64) string {
		var k string
		s.db.QueryRow(`SELECT title_key FROM tracks WHERE id = ?`, id).Scan(&k)
		return k
	}
	if key(vocal.TrackID) != "song" || key(inst.TrackID) != "song" {
		t.Fatalf("title keys: %q %q", key(vocal.TrackID), key(inst.TrackID))
	}
	g, err := s.ApplyChanges(ctx, SourceUser, Say("track.edit", "title", "Song"), []Change{{"track", inst.TrackID, "title", Str("Song (Live)")}})
	if err != nil || variant(inst.TrackID) != "" || key(inst.TrackID) != "songlive" {
		t.Fatalf("after the rename: %q %q %v", variant(inst.TrackID), key(inst.TrackID), err)
	}
	if _, _, err := s.Undo(ctx, g); err != nil || variant(inst.TrackID) != VariantInstrumental || key(inst.TrackID) != "song" {
		t.Fatalf("after undoing it: %q %q %v", variant(inst.TrackID), key(inst.TrackID), err)
	}
	for range 20 {
		list, err := s.RandomTracks(ctx, 5, "music", true, nil)
		if err != nil || len(list) != 1 || list[0].ID != vocal.TrackID {
			t.Fatalf("plain shuffle: %+v %v", list, err)
		}
	}
	if list, _ := s.RandomTracks(ctx, 5, "music", true, []int64{vocal.TrackID}); len(list) != 1 || list[0].ID != vocal.TrackID {
		t.Fatalf("plain shuffle after the only plain song: %+v", list) // rounds again rather than play a variant
	}
	s.db.Exec(`UPDATE tracks SET variant = '' WHERE id = ?`, vocal.TrackID)
	s.db.Exec(`UPDATE tracks SET variant = 'instrumental' WHERE id = ?`, vocal.TrackID)
	if list, _ := s.RandomTracks(ctx, 5, "music", true, nil); len(list) != 3 {
		t.Fatalf("all variants: %d", len(list))
	}
	// Songs from before variants are told at start.
	s.db.Exec(`UPDATE tracks SET variant = '', title_key = ''`)
	s.db.Exec(`UPDATE settings SET value = '1' WHERE key = 'variants'`) // before title keys
	if err := s.EnsureVariants(ctx); err != nil {
		t.Fatal(err)
	}
	if variant(vocal.TrackID) != "" || variant(inst.TrackID) != VariantInstrumental || variant(tv.TrackID) != VariantShort {
		t.Fatalf("at start: %q %q %q", variant(vocal.TrackID), variant(inst.TrackID), variant(tv.TrackID))
	}
	if key(vocal.TrackID) != "song" || key(inst.TrackID) != "song" || key(tv.TrackID) != "song" {
		t.Fatalf("title keys at start: %q %q %q", key(vocal.TrackID), key(inst.TrackID), key(tv.TrackID))
	}
	var albumID int64
	s.db.QueryRow(`SELECT album_id FROM album_entries WHERE id = ?`, vocal.EntryID).Scan(&albumID)
	d, _ := s.Album(ctx, albumID)
	n := 0
	for _, e := range d.Entries {
		if e.Variant != "" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("the album says %d variants", n)
	}
}

// An a cappella (Leo, 2026-12-12) is told by its title, whatever the model made of it (a rap's
// sounds like talk): neither sung nor talk. Shuffling plain keeps it, as any song of music; only
// the sung leave it out. The user's word comes first, and the user can say a song is one.
func TestAcappella(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	t.Cleanup(func() { SetVocalThresholds(DefaultVocalThresholds) })
	SetVocalThresholds(DefaultVocalThresholds)
	pub := func(sha, title string) (track, asset int64) {
		t.Helper()
		a := verifiedAsset(t, s, sha)
		p, err := s.Publish(ctx, a, EntryInput{Title: title, Artist: "A", Album: "Single"})
		if err != nil {
			t.Fatal(err)
		}
		return p.TrackID, a
	}
	sung, sungA := pub("a1", "Night Ferry")
	rap, rapA := pub("a2", "Night Ferry (A Cappella)")
	marked, markedA := pub("a3", "Paper Window (Vocal Only)")
	for _, sc := range []struct {
		asset int64
		score VocalScore
	}{{sungA, VocalScore{Voice: 0.99, Share: 0.9}}, {rapA, VocalScore{Voice: 0.97, Share: 0.9, Speech: 0.8, Talk: 0.85}},
		{markedA, VocalScore{Voice: 0.98, Share: 0.9, Speech: 0.6, Talk: 0.7}}} {
		if err := s.SetVocals(ctx, sc.asset, sc.score, "m"); err != nil {
			t.Fatal(err)
		}
	}
	class := func(id int64) string {
		t.Helper()
		v, err := s.TrackVocals(ctx, id)
		if err != nil || v == nil {
			t.Fatal(v, err)
		}
		return v.Class + ":" + v.By
	}
	if c := class(rap); c != VocalsAcappella+":"+VocalsByTitle {
		t.Errorf("the a cappella: %s", c)
	}
	if c := class(marked); c != VocalsTalk+":"+VocalsByModel {
		t.Errorf("one the title does not tell: %s", c)
	}
	if ok, err := s.SetTrackVocals(ctx, marked, VocalsAcappella); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if c := class(marked); c != VocalsAcappella+":"+VocalsByUser {
		t.Errorf("said an a cappella: %s", c)
	}
	c, err := s.VocalCounts(ctx, "m")
	if err != nil || c.Yes != 1 || c.Acappella != 2 || c.Talk != 0 {
		t.Errorf("counts: %+v %v", c, err)
	}
	seen := map[int64]bool{}
	for range 30 {
		list, err := s.RandomTracks(ctx, 5, "music", true, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range list {
			seen[it.ID] = true
		}
	}
	if len(seen) != 3 {
		t.Errorf("plain shuffle: %v, want all three", seen)
	}
	for range 10 {
		list, _ := s.Random(ctx, RandomQuery{N: 5, Kind: "music", Vocals: []string{VocalsYes, VocalsMaybe, VocalsUnknown}})
		if len(list) != 1 || list[0].ID != sung {
			t.Fatalf("sung only: %+v", list)
		}
	}
	r := Rules{Match: "all", Conditions: []Condition{{Field: "vocals", Op: "is", Value: VocalsAcappella}}, Sort: "album"}
	if list, _, err := s.SmartTracks(ctx, r, nil, 0); err != nil || len(list) != 2 {
		t.Errorf("a smart playlist of a cappellas: %d %v", len(list), err)
	}
	if ok, err := s.SetTrackVocals(ctx, rap, VocalsYes); !ok || err != nil || class(rap) != VocalsYes+":"+VocalsByUser {
		t.Errorf("the user's word first: %s %v", class(rap), err)
	}
	if _, err := s.SetTrackVocals(ctx, sung, VocalsMaybe); err == nil {
		t.Error("not sure is the model's, not the user's")
	}
}
