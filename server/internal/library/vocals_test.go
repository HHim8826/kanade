package library

import (
	"context"
	"fmt"
	"testing"
)

// A song is what the user said of it, else instrumental when its title says so, else as the model
// scored the file it plays, by the thresholds (talk first); shuffling and smart playlists pick by that.
func TestVocals(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	t.Cleanup(func() { SetVocalThresholds(DefaultVocalThresholds) })
	pub := func(sha, title, kind string) (track, asset int64) {
		t.Helper()
		a := verifiedAsset(t, s, sha)
		p, err := s.Publish(ctx, a, EntryInput{Title: title, Artist: "A", Album: "Album", Kind: kind})
		if err != nil {
			t.Fatal(err)
		}
		return p.TrackID, a
	}
	sung, sungA := pub("s1", "Song", "")
	inst, instA := pub("s2", "Another Song (Instrumental)", "") // not Song's: that would make Song sung (TestVocalsNotSure)
	maybe, maybeA := pub("s3", "Interlude", "")
	quiet, quietA := pub("s4", "BGM", "")
	unknown, _ := pub("s5", "New", "")
	spoken, _ := pub("s6", "Talk", "spoken")
	drama, dramaA := pub("s7", "Drama Track 01", "") // a drama not marked as one: a voice, talking
	for _, sc := range []struct {
		asset       int64
		voice, talk float64
	}{{sungA, 0.9, 0.01}, {instA, 0.8, 0}, {maybeA, 0.45, 0}, {quietA, 0.1, 0}, {dramaA, 0.85, 0.4}} {
		if err := s.SetVocals(ctx, sc.asset, VocalScore{Voice: sc.voice, Share: sc.voice, Speech: sc.talk / 2, Talk: sc.talk}, "m1"); err != nil {
			t.Fatal(err)
		}
	}
	class := func(id int64) string {
		t.Helper()
		v, err := s.TrackVocals(ctx, id)
		if err != nil || v == nil {
			t.Fatalf("track %d: %v %v", id, v, err)
		}
		return v.Class
	}
	want := map[int64]string{sung: VocalsYes, inst: VocalsNo, maybe: VocalsMaybe, quiet: VocalsNo, unknown: VocalsUnknown,
		spoken: VocalsUnknown, drama: VocalsTalk}
	for id, w := range want {
		if c := class(id); c != w {
			t.Errorf("track %d is %q, want %q", id, c, w)
		}
	}
	pick := func(vocals ...string) map[int64]bool {
		t.Helper()
		list, err := s.Random(ctx, RandomQuery{N: 10, Kind: "music", Vocals: vocals})
		if err != nil {
			t.Fatal(err)
		}
		got := map[int64]bool{}
		for _, it := range list {
			got[it.ID] = true
		}
		return got
	}
	if got := pick(VocalsYes); len(got) != 1 || !got[sung] {
		t.Errorf("only sung: %v", got)
	}
	if got := pick(VocalsYes, VocalsMaybe, VocalsUnknown); len(got) != 3 || got[inst] || got[quiet] || got[drama] {
		t.Errorf("sung, not sure and not known: %v", got)
	}
	if v, _ := s.TrackVocals(ctx, drama); v.Talk == nil || *v.Talk != 0.4 || *v.Speech != 0.2 {
		t.Errorf("the drama's scores: %+v", v)
	}
	// The user says otherwise; then the thresholds move.
	if ok, err := s.SetTrackVocals(ctx, quiet, VocalsYes); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := s.SetTrackVocals(ctx, sung, VocalsNo); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if got := pick(VocalsYes); len(got) != 1 || !got[quiet] {
		t.Errorf("as the user said: %v", got)
	}
	if _, err := s.SetTrackVocals(ctx, sung, "maybe"); err == nil {
		t.Error("a song was set not sure")
	}
	if ok, _ := s.SetTrackVocals(ctx, 9999, VocalsYes); ok {
		t.Error("a song not there was set")
	}
	s.SetTrackVocals(ctx, unknown, VocalsTalk)
	if c := class(unknown); c != VocalsTalk {
		t.Errorf("marked talk: %q", c)
	}
	s.SetTrackVocals(ctx, unknown, "")
	s.SetTrackVocals(ctx, sung, "")
	SetVocalThresholds(VocalThresholds{Lo: 0.2, Hi: 0.4, Talk: 0.1})
	if c := class(maybe); c != VocalsYes {
		t.Errorf("0.45 with the upper threshold at 0.4: %q", c)
	}
	SetVocalThresholds(VocalThresholds{Lo: 0.3, Hi: 0.6, Talk: 0.5})
	if c := class(drama); c != VocalsYes {
		t.Errorf("talk in 40%% with the threshold at 50%%: %q", c)
	}
	// Nothing left: shuffling lets go of the condition rather than play nothing.
	SetVocalThresholds(VocalThresholds{Lo: 0, Hi: 1, Talk: 1})
	s.SetTrackVocals(ctx, quiet, "")
	if got := pick(VocalsYes); len(got) != 6 {
		t.Errorf("none sung: %d songs, want all 6 songs of music", len(got))
	}
	SetVocalThresholds(DefaultVocalThresholds)
	// Smart playlists.
	for v, w := range map[string][]int64{"yes": {sung}, "no": {inst, quiet}, "maybe": {maybe}, "talk": {drama}, "unknown": {unknown, spoken}} {
		r := Rules{Match: "all", Conditions: []Condition{{Field: "vocals", Op: "is", Value: v}}, Sort: "album"}
		list, _, err := s.SmartTracks(ctx, r, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != len(w) {
			t.Errorf("vocals %s: %d songs, want %d", v, len(list), len(w))
		}
	}
	r := Rules{Match: "all", Conditions: []Condition{{Field: "vocals", Op: "not", Value: "yes"}, {Field: "kind", Op: "is", Value: "music"}}, Sort: "album"}
	if list, _, err := s.SmartTracks(ctx, r, nil, 0); err != nil || len(list) != 5 {
		t.Errorf("not sung: %d %v", len(list), err)
	}
	if err := (&Rules{Conditions: []Condition{{Field: "vocals", Op: "is", Value: ""}}}).Check(); err == nil {
		t.Error("an empty class was accepted")
	}
	// What is left to analyze: songs of music only, and not those analyzed by this model.
	list, err := s.Unanalyzed(ctx, 0, 50, false, "m1")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Ref != "drive-s5" || list[0].DurationMS != 60000 {
		t.Errorf("to analyze: %+v", list)
	}
	if list, _ := s.Unanalyzed(ctx, 0, 50, false, "m2"); len(list) != 6 {
		t.Errorf("by another model: %d to analyze, want 6", len(list))
	}
	s.VocalsFailed(ctx, maybeA, "cannot decode", "m1")
	if known, _ := s.VocalsKnown(ctx, maybeA, "m1"); !known {
		t.Error("a failure is not known")
	}
	if list, _ := s.Unanalyzed(ctx, 0, 50, true, "m1"); len(list) != 1 {
		t.Errorf("with failures: %d to analyze, want 1 (a failure keeps its score)", len(list))
	}
	c, err := s.VocalCounts(ctx, "m1")
	if err != nil {
		t.Fatal(err)
	}
	if c != (VocalCounts{Yes: 1, No: 2, Maybe: 1, Talk: 1, Unknown: 1}) {
		t.Errorf("counts %+v", c)
	}
}

// A song the model is not sure of is sung when its album has its instrumental (the same title) or
// it has lyrics; if set, it goes with most of its album's songs told apart. What the model is sure
// of stays; songs can be said sung or instrumental together, only those not sure if asked.
func TestVocalsNotSure(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	t.Cleanup(func() { SetVocalThresholds(DefaultVocalThresholds) })
	n := 0
	pub := func(album, title string, voice float64) int64 {
		t.Helper()
		n++
		a := verifiedAsset(t, s, fmt.Sprintf("n%d", n))
		p, err := s.Publish(ctx, a, EntryInput{Title: title, Artist: "A", Album: album})
		if err != nil {
			t.Fatal(err)
		}
		if voice >= 0 {
			if err := s.SetVocals(ctx, a, VocalScore{Voice: voice, Share: voice}, "m1"); err != nil {
				t.Fatal(err)
			}
		}
		return p.TrackID
	}
	theme := pub("OST", "Theme", 0.45)
	pub("OST", "Theme (Off Vocal)", 0.8)
	piano := pub("OST", "Theme (Piano ver.)", 0.4) // not the instrumental's title: an arrangement
	rap := pub("OST", "Rap", 0.2)
	pub("OST", "Rap -Instrumental-", 0.1)
	words := pub("OST", "Words", 0.5)
	cue := pub("OST", "Cue", 0.4)
	for i := 1; i <= 4; i++ {
		pub("OST", fmt.Sprintf("BGM %d", i), 0.1)
	}
	elsewhere := pub("Single", "Cue", 0.4) // an instrumental on another album is not its own
	pub("Other", "Cue (Instrumental)", 0.1)
	mixed := pub("Mixed", "Track", 0.5)
	for i, v := range []float64{0.9, 0.8, 0.1, 0.2} {
		pub("Mixed", fmt.Sprintf("Track %d", i), v)
	}
	few := pub("Few", "Track", 0.5)
	for i := range 3 {
		pub("Few", fmt.Sprintf("Track %d", i), 0.1)
	}
	if ok, err := s.SetLyrics(ctx, words, LyricsManual, "la la la"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	told := func(id int64) string {
		t.Helper()
		v, err := s.TrackVocals(ctx, id)
		if err != nil || v == nil {
			t.Fatalf("track %d: %v %v", id, v, err)
		}
		return v.Class + ":" + v.By
	}
	want := map[int64]string{theme: "yes:twin", piano: "maybe:model", rap: "no:model", words: "yes:lyrics", cue: "maybe:model",
		elsewhere: "maybe:model", mixed: "maybe:model", few: "maybe:model"}
	for id, w := range want {
		if got := told(id); got != w {
			t.Errorf("track %d: %s, want %s", id, got, w)
		}
	}
	// Most of the album's songs told apart: the instrumentals by their titles and the songs not
	// told do not count.
	SetVocalThresholds(VocalThresholds{Lo: 0.3, Hi: 0.6, Talk: 0.1, Album: true})
	want[cue], want[piano] = "no:album", "no:album"
	for id, w := range want {
		if got := told(id); got != w {
			t.Errorf("by the album, track %d: %s, want %s", id, got, w)
		}
	}
	r := Rules{Match: "all", Conditions: []Condition{{Field: "vocals", Op: "is", Value: "maybe"}}, Sort: "album"}
	if list, _, err := s.SmartTracks(ctx, r, nil, 0); err != nil || len(list) != 3 {
		t.Errorf("not sure by the album: %d %v", len(list), err)
	}
	SetVocalThresholds(DefaultVocalThresholds)
	ost := []int64{theme, piano, rap, words, cue}
	c, err := s.TracksVocalCounts(ctx, ost)
	if err != nil || c != (VocalCounts{Yes: 2, No: 1, Maybe: 2}) {
		t.Errorf("counts of the OST's: %+v %v", c, err)
	}
	if got, err := s.SetTracksVocals(ctx, ost, VocalsNo, true); err != nil || got != 2 {
		t.Errorf("only those not sure: %d changed, %v", got, err)
	}
	if told(cue) != "no:user" || told(piano) != "no:user" || told(theme) != "yes:twin" {
		t.Errorf("after: %s %s %s", told(cue), told(piano), told(theme))
	}
	if got, _ := s.SetTracksVocals(ctx, ost, "", false); got != 2 {
		t.Errorf("back to the model: %d changed", got)
	}
	if got, _ := s.SetTracksVocals(ctx, ost, VocalsYes, false); got != 5 || told(rap) != "yes:user" {
		t.Errorf("all: %d changed, rap %s", got, told(rap))
	}
	if _, err := s.SetTracksVocals(ctx, ost, VocalsMaybe, false); err == nil {
		t.Error("songs were said not sure")
	}
	if _, err := s.SetTracksVocals(ctx, nil, VocalsYes, false); err == nil {
		t.Error("no songs were accepted")
	}
}

func TestTitleKey(t *testing.T) {
	for _, c := range []struct{ title, key string }{
		{"Theme (Off Vocal)", "theme"}, {"Amefuri Hana -Instrumental-", "amefurihana"}, {"Song ～off vocal～", "song"},
		{"Song - Instrumental", "song"}, {"Thanks (Off Vocal Version)", "thanks"}, {"Strive (Monorisick Remix) (Instrumental)", "strive"},
		{"BLUE BLUE WAVE off vocal ver.", "bluebluewave"}, {"恋愛サーキュレーション（オリジナル・カラオケ）", "恋愛サーキュレーション"},
		{"曲【インストゥルメンタル】", "曲"}, {"A-ha Song - Off Vocal", "ahasong"},
		{"Blessing It (Instrumental) (feat. Someone & Other)", "blessingit"}, {"Don't Even Try It (Monorisick Remix) (Instrumental)", "donteventryit"},
		{"Peoples Don't Stray (Remix Instrumental)", "peoplesdontstray"},
		// the same song: a clean, street or original take, remixed, featuring someone, a TV size
		{"Ain't No Mystery (Clean)", "aintnomystery"}, {"Lady Brown (Street Version) (feat. Cise Starr)", "ladybrown"},
		{"Luv(sic) Part 2 (Original Version)", "luvsicpart2"}, {"Luv(sic) Part 2 (Acappela)", "luvsicpart2"},
		{"Day By Day (Nujabes Remix)", "daybyday"}, {"Thank You feat. Someone", "thankyou"}, {"Theme (TV size)", "theme"},
		{"曲 (TVサイズ)", "曲"}, {"Theme -Album Ver.-", "theme"},
		// not: an arrangement, a TV version (the instrumental with the hook, in hip hop), other notes
		{"Theme (Piano ver.)", "themepianover"}, {"Theme (Acoustic Version)", "themeacousticversion"},
		{"Theme (Orchestra Arrange Mix)", "themeorchestraarrangemix"}, {"The Old Light (TV Version)", "theoldlighttvversion"},
		{"Song (Live)", "songlive"}, {"Luv(sic)", "luvsic"},
	} {
		if got := TitleKey(c.title, Variant(c.title, "")); got != c.key {
			t.Errorf("%q: %q, want %q", c.title, got, c.key)
		}
	}
	if got := TitleKey("Song", VariantInstrumental); got != "song" { // its version note says so
		t.Errorf("by the note: %q", got)
	}
}
