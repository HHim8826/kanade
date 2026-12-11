package library

import (
	"context"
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
	inst, instA := pub("s2", "Song (Instrumental)", "")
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
