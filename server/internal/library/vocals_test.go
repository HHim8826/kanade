package library

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// A song is what the user said of it, else instrumental when its title says so, else as the model
// scored the file it plays, by the thresholds (talk first); shuffling and smart playlists pick by that.
// band are thresholds with a band of songs not sure between them (Discogs-EffNet's), which the
// rules for those songs need: the default has none.
var band = VocalThresholds{Lo: 0.3, Hi: 0.6, Talk: 0.1}

func TestVocals(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	t.Cleanup(func() { SetVocalThresholds(DefaultVocalThresholds) })
	SetVocalThresholds(band)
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
	SetVocalThresholds(band)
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
	if c != (VocalCounts{Yes: 1, No: 2, Maybe: 1, Talk: 1, Unknown: 1, Pending: 1}) {
		t.Errorf("counts %+v", c)
	}
	// A model of now that has not analyzed them: the songs go by the scores before, and the files
	// are left to analyze all the same, as many as a scan analyzes (review #310).
	c, err = s.VocalCounts(ctx, "m2")
	if err != nil || c.Unknown != 1 || c.Pending != 6 {
		t.Errorf("counts by another model: %+v %v", c, err)
	}
}

// A song the model is not sure of is sung when its album has its instrumental (the same title) or
// it has lyrics; if set, it goes with most of its album's songs told apart. What the model is sure
// of stays; songs can be said sung or instrumental together, only those not sure if asked.
func TestVocalsNotSure(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	t.Cleanup(func() { SetVocalThresholds(DefaultVocalThresholds) })
	SetVocalThresholds(band)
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
	SetVocalThresholds(band)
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

// What songs are, worked out once a query for all of them (review #298), is what the rules say of
// each, on a library at random: songs on one album or several, twice on one, marked by the user,
// instrumentals of others, with lyrics or not, the album majority on and off.
func TestVocalsByTheRules(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	t.Cleanup(func() { SetVocalThresholds(DefaultVocalThresholds) })
	SetVocalThresholds(band)
	r := rand.New(rand.NewPCG(298, 1))
	type song struct {
		id, asset           int64
		kind, variant, mark string
		key                 string
		scored              bool
		voice, talk         float64
		lyrics              bool
		albums              []int64
	}
	exec := func(q string, args ...any) int64 {
		t.Helper()
		res, err := s.db.ExecContext(ctx, q, args...)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	var albums []int64
	for i := range 8 {
		albums = append(albums, exec(`INSERT INTO albums (title, created_at, updated_at) VALUES (?, 1, 1)`, fmt.Sprint("A", i)))
	}
	keys := []string{"", "a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q"}
	var songs []*song
	for i := range 240 {
		so := &song{kind: "music", key: keys[r.IntN(len(keys))]}
		// The first album: three mostly sung, three mostly instrumental, two mixed.
		home := albums[r.IntN(len(albums))]
		lean := 0.5
		switch slices.Index(albums, home) / 3 {
		case 0:
			lean = 1
		case 1:
			lean = 0
		}
		if r.IntN(30) == 0 {
			so.kind = "spoken"
		}
		if r.IntN(12) == 0 {
			so.variant = "instrumental"
		}
		if r.IntN(12) == 0 {
			so.mark = []string{VocalsYes, VocalsNo, VocalsTalk}[r.IntN(3)]
		}
		so.scored = r.IntN(10) < 9
		switch {
		case r.IntN(3) == 0:
			so.voice = 0.3 + r.Float64()*0.3 // not sure
		case r.Float64() < lean:
			so.voice = 0.6 + r.Float64()*0.4
		default:
			so.voice = r.Float64() * 0.3
		}
		if so.variant == "instrumental" {
			so.voice = r.Float64() * 0.3 // as an instrumental scores
		}
		so.talk = r.Float64() * 0.105
		so.lyrics = r.IntN(15) == 0
		so.id = exec(`INSERT INTO tracks (title, created_at, updated_at, kind, variant, vocals, title_key) VALUES (?, 1, 1, ?, ?, ?, ?)`,
			fmt.Sprint("T", i), so.kind, so.variant, so.mark, so.key)
		so.asset = exec(`INSERT INTO assets (sha256, size, format, codec, file_ref, state, created_at) VALUES (?, 1, 'flac', 'flac', ?, 'verified', 1)`,
			fmt.Sprint("sha", i), fmt.Sprint("ref", i))
		exec(`INSERT INTO track_assets (track_id, asset_id) VALUES (?, ?)`, so.id, so.asset)
		if so.scored {
			exec(`INSERT INTO vocals (asset_id, voice, share, speech, talk, model, analyzed_at) VALUES (?, ?, ?, 0, ?, 'm', 1)`,
				so.asset, so.voice, so.voice, so.talk)
		}
		if so.lyrics {
			exec(`INSERT INTO lyrics (track_id, source, text, updated_at) VALUES (?, 'file', 'la', 1)`, so.id)
		}
		// most on one album (some twice on it), a third on two or three
		in := []int64{home}
		for r.IntN(4) == 0 && len(in) < 3 {
			if al := albums[r.IntN(len(albums))]; !slices.Contains(in, al) {
				in = append(in, al)
			}
		}
		for k, al := range in {
			so.albums = append(so.albums, al)
			exec(`INSERT INTO album_entries (album_id, track_id, asset_id, disc_no, track_no, created_at) VALUES (?, ?, ?, 1, ?, 1)`,
				al, so.id, so.asset, i*10+k)
			if r.IntN(15) == 0 {
				exec(`INSERT INTO album_entries (album_id, track_id, asset_id, disc_no, track_no, created_at) VALUES (?, ?, ?, 2, ?, 1)`,
					al, so.id, so.asset, i*10+k)
			}
		}
		songs = append(songs, so)
	}
	on := func(so *song, al int64) bool { return slices.Contains(so.albums, al) }
	for _, th := range []VocalThresholds{band, {Lo: 0.3, Hi: 0.6, Talk: 0.1, Album: true}} {
		SetVocalThresholds(th)
		told := func(u *song) string {
			switch {
			case u.mark != "":
				return u.mark
			case !u.scored:
				return ""
			case u.talk >= th.Talk:
				return VocalsTalk
			case u.voice >= th.Hi:
				return VocalsYes
			case u.voice < th.Lo:
				return VocalsNo
			}
			return ""
		}
		want := func(so *song) string {
			switch {
			case so.mark != "":
				return so.mark + ":" + VocalsByUser
			case so.variant == "instrumental":
				return VocalsNo + ":" + VocalsByTitle
			case !so.scored:
				return ":"
			case so.talk >= th.Talk, so.voice >= th.Hi, so.voice < th.Lo:
				return told(so) + ":" + VocalsByModel
			}
			for _, u := range songs {
				if so.key != "" && u != so && u.variant == "instrumental" && u.key == so.key && slices.ContainsFunc(so.albums, func(al int64) bool { return on(u, al) }) {
					return VocalsYes + ":" + VocalsByTwin
				}
			}
			if so.lyrics {
				return VocalsYes + ":" + VocalsByLyrics
			}
			if th.Album {
				yes, no := 0, 0
				for _, u := range songs {
					if u == so || u.kind != "music" || u.variant == "instrumental" || !slices.ContainsFunc(so.albums, func(al int64) bool { return on(u, al) }) {
						continue
					}
					switch told(u) {
					case VocalsYes:
						yes++
					case VocalsNo:
						no++
					}
				}
				if n := float64(yes + no); n >= albumMajorityFrom {
					if float64(yes) >= albumMajorityShare*n {
						return VocalsYes + ":" + VocalsByAlbum
					}
					if float64(no) >= albumMajorityShare*n {
						return VocalsNo + ":" + VocalsByAlbum
					}
				}
			}
			return VocalsMaybe + ":" + VocalsByModel
		}
		byAlbum := 0
		for _, so := range songs {
			v, err := s.TrackVocals(ctx, so.id)
			if err != nil {
				t.Fatal(err)
			}
			got := v.Class + ":" + v.By
			if w := want(so); got != w {
				t.Errorf("album %v: song %d (albums %v) is %s, want %s", th.Album, so.id, so.albums, got, w)
			}
			if v.By == VocalsByAlbum {
				byAlbum++
			}
		}
		if th.Album && byAlbum == 0 {
			t.Error("no song went by its album: the test tells nothing of it")
		}
		// Asked for the whole library at once (a smart playlist), and for some songs (review #308),
		// the same.
		for _, class := range []string{VocalsYes, VocalsNo, VocalsMaybe, VocalsTalk} {
			list, _, err := s.SmartTracks(ctx, Rules{Match: "all", Conditions: []Condition{{Field: "vocals", Op: "is", Value: class}}, Sort: "album"}, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			got := map[int64]bool{}
			for _, it := range list {
				got[it.ID] = true
			}
			for _, so := range songs {
				if w := strings.HasPrefix(want(so), class+":"); got[so.id] != w {
					t.Errorf("album %v, all at once: song %d is %s, %s: %v", th.Album, so.id, want(so), class, got[so.id])
				}
			}
		}
		var some []int64
		var w VocalCounts
		for i, so := range songs {
			if i%7 != 0 || so.kind != "music" {
				continue
			}
			some = append(some, so.id)
			switch c, _, _ := strings.Cut(want(so), ":"); c {
			case VocalsYes:
				w.Yes++
			case VocalsNo:
				w.No++
			case VocalsMaybe:
				w.Maybe++
			case VocalsTalk:
				w.Talk++
			default:
				w.Unknown++
			}
			if so.mark != "" {
				w.Set++
			}
		}
		if c, err := s.TracksVocalCounts(ctx, some); err != nil || c != w {
			t.Errorf("album %v, some songs: %+v %v, want %+v", th.Album, c, err, w)
		}
	}
}

// A library of 30,000 songs with a compilation of 3,000, a fifth of them not sure, the album
// majority on (review #298): picking three sung songs, and counting the whole library, look at each
// song's album once, not once a song.
func BenchmarkVocalsBigAlbum(b *testing.B) {
	ctx := context.Background()
	s := newStore(b)
	b.Cleanup(func() { SetVocalThresholds(DefaultVocalThresholds) })
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		b.Fatal(err)
	}
	const songs, big = 30_000, 3_000
	for i := range songs/12 + 1 {
		tx.ExecContext(ctx, `INSERT INTO albums (id, title, created_at, updated_at) VALUES (?, ?, 1, 1)`, i+1, fmt.Sprint("A", i))
	}
	for i := range songs {
		id := i + 1
		album := 1 + (i-big)/12 + 1 // the rest twelve an album
		if i < big {
			album = 1
		}
		voice := []float64{0.9, 0.1, 0.45, 0.8, 0.2}[i%5] // a fifth not sure
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO tracks (id, title, created_at, updated_at, title_key) VALUES (?, ?, 1, 1, ?)`, []any{id, fmt.Sprint("T", i), fmt.Sprint("t", i)}},
			{`INSERT INTO assets (id, sha256, size, format, codec, file_ref, state, created_at) VALUES (?, ?, 1, 'flac', 'flac', ?, 'verified', 1)`, []any{id, fmt.Sprint("s", i), fmt.Sprint("r", i)}},
			{`INSERT INTO track_assets (track_id, asset_id) VALUES (?, ?)`, []any{id, id}},
			{`INSERT INTO album_entries (album_id, track_id, asset_id, track_no, created_at) VALUES (?, ?, ?, ?, 1)`, []any{album, id, id, id}},
			{`INSERT INTO vocals (asset_id, voice, share, speech, talk, model, analyzed_at) VALUES (?, ?, ?, 0, 0, 'm', 1)`, []any{id, voice, voice}},
		} {
			if _, err := tx.ExecContext(ctx, q.sql, q.args...); err != nil {
				b.Fatal(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	SetVocalThresholds(VocalThresholds{Lo: 0.3, Hi: 0.6, Talk: 0.1, Album: true})
	b.Run("random", func(b *testing.B) {
		for b.Loop() {
			if list, err := s.Random(ctx, RandomQuery{N: 3, Kind: "music", Plain: true, Vocals: []string{VocalsYes}}); err != nil || len(list) != 3 {
				b.Fatal(len(list), err)
			}
		}
	})
	b.Run("counts", func(b *testing.B) {
		for b.Loop() {
			if _, err := s.VocalCounts(ctx, "m"); err != nil {
				b.Fatal(err)
			}
		}
	})
	// One song, not sure, of an album of twelve, and that album's songs: only their album is looked
	// at, not the library's (review #308).
	one := int64(big + 3)
	b.Run("one", func(b *testing.B) {
		for b.Loop() {
			if v, err := s.TrackVocals(ctx, one); err != nil || v.Class+":"+v.By != "maybe:model" {
				b.Fatal(v, err)
			}
		}
	})
	b.Run("album", func(b *testing.B) {
		var ids []int64
		for id := int64(big + 1); id <= big+12; id++ {
			ids = append(ids, id)
		}
		for b.Loop() {
			if _, err := s.TracksVocalCounts(ctx, ids); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// While the files are analyzed again by a new model, the scores of the voice model before go by its
// thresholds (Earlier), the album majority too; the others' (the new model's, and one between that
// scored the voice as it does) by one cut: none left not sure.
func TestVocalsByModel(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	t.Cleanup(func() { SetVocalThresholds(DefaultVocalThresholds) })
	th := DefaultVocalThresholds
	th.EarlierModel, th.Earlier = "old", EarlierVocalCuts
	SetVocalThresholds(th)
	n := 0
	pub := func(album string, voice float64, model string) int64 {
		t.Helper()
		n++
		a := verifiedAsset(t, s, fmt.Sprintf("m%d", n))
		p, err := s.Publish(ctx, a, EntryInput{Title: fmt.Sprintf("Song %d", n), Artist: "A", Album: album})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetVocals(ctx, a, VocalScore{Voice: voice, Share: voice}, model); err != nil {
			t.Fatal(err)
		}
		return p.TrackID
	}
	for _, c := range []struct {
		voice       float64
		model, want string
		earlier     bool
	}{
		{0.7, "old", "yes:model", true}, {0.45, "old", "maybe:model", true}, {0.2, "old", "no:model", true},
		{0.95, "new", "yes:model", false}, {0.9, "new", "no:model", false}, {0.45, "new", "no:model", false},
		{0.95, "between", "yes:model", false}, {0.7, "between", "no:model", false},
	} {
		id := pub("A", c.voice, c.model)
		v, err := s.TrackVocals(ctx, id)
		if err != nil || v.Class+":"+v.By != c.want || v.Earlier != c.earlier {
			t.Errorf("%v by %s: %+v %v, want %s", c.voice, c.model, v, err, c.want)
		}
	}
	// An album of four songs the old model found sung and one the new model is not sure of with a
	// band: it goes with them.
	th.Lo, th.Hi, th.Album = 0.5, 0.92, true
	SetVocalThresholds(th)
	for range 4 {
		pub("B", 0.7, "old")
	}
	unsure := pub("B", 0.8, "new")
	if v, _ := s.TrackVocals(ctx, unsure); v.Class+":"+v.By != "yes:album" {
		t.Errorf("not sure on an album sung by the old model's scores: %+v", v)
	}
}
