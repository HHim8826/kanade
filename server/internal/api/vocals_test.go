package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/HHim8826/kanade/server/internal/library"
	"github.com/HHim8826/kanade/server/internal/vocals"
)

// A song is said sung or instrumental from its menu, shuffling picks by it, and the settings keep
// the detection's thresholds.
func TestVocalsEndpoints(t *testing.T) {
	ctx := context.Background()
	t.Cleanup(func() { library.SetVocalThresholds(library.DefaultVocalThresholds) })
	var vox *vocals.Service
	s, h := newTestServer(t, func(d *Deps) {
		vox = &vocals.Service{Lib: d.Library, DB: d.DB, Dir: filepath.Join(t.TempDir(), "models")}
		d.Vocals = vox
	})
	tok := loginToken(t, s, h)
	song := func(sha, title string) int64 {
		a, _ := s.lib.CreateAsset(ctx, library.Asset{SHA256: sha, Size: 1, Format: "flac", Codec: "flac"})
		s.lib.MarkVerified(ctx, a.ID, "d-"+sha)
		r, err := s.lib.Publish(ctx, a.ID, library.EntryInput{Title: title, Artist: "x", Album: "A", AlbumArtist: "y"})
		if err != nil {
			t.Fatal(err)
		}
		if v := map[string]float64{"s1": 0.93, "s3": 0.45}[sha]; v > 0 {
			s.lib.SetVocals(ctx, a.ID, library.VocalScore{Voice: v, Share: v}, vocals.ModelName)
		}
		return r.TrackID
	}
	sung, other := song("s1", "Sung"), song("s2", "Other")
	var st struct {
		Available bool                `json:"available"`
		Config    vocals.Config       `json:"config"`
		Counts    library.VocalCounts `json:"counts"`
		Model     bool                `json:"model"`
	}
	rec := do(t, h, "GET", "/api/v1/vocals", tok, nil)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &st) != nil || st.Available || st.Model || st.Counts.Yes != 1 || st.Counts.Unknown != 1 {
		t.Fatalf("state: %d %s", rec.Code, rec.Body)
	}
	// No FFmpeg here: the thresholds are kept, turning it on is refused.
	if rec := do(t, h, "PUT", "/api/v1/vocals", tok, map[string]any{"lo": 0.1, "hi": 0.95}); rec.Code != 200 {
		t.Fatalf("thresholds: %d %s", rec.Code, rec.Body)
	}
	if c := vox.Config(ctx); c.Lo != 0.1 || c.Hi != 0.95 || c.On {
		t.Errorf("kept %+v", c)
	}
	if rec := do(t, h, "PUT", "/api/v1/vocals", tok, map[string]any{"on": true}); rec.Code != http.StatusBadRequest || vox.Config(ctx).On {
		t.Errorf("turned on without FFmpeg: %d, kept on: %v", rec.Code, vox.Config(ctx).On)
	}
	if rec := do(t, h, "PUT", "/api/v1/vocals", tok, map[string]any{"lo": 0.9, "hi": 0.2}); rec.Code != http.StatusBadRequest {
		t.Errorf("thresholds the wrong way round: %d", rec.Code)
	}
	if st.Config.Talk != library.DefaultVocalThresholds.Talk {
		t.Errorf("talk threshold %v at first", st.Config.Talk)
	}
	if rec := do(t, h, "PUT", "/api/v1/vocals", tok, map[string]any{"talk": 0}); rec.Code != http.StatusBadRequest {
		t.Errorf("everything talk: %d", rec.Code)
	}
	if rec := do(t, h, "PUT", "/api/v1/vocals", tok, map[string]any{"talk": 0.25}); rec.Code != 200 || vox.Config(ctx).Talk != 0.25 {
		t.Errorf("talk threshold: %d %+v", rec.Code, vox.Config(ctx))
	}
	random := func(q string) map[int64]bool {
		t.Helper()
		rec := do(t, h, "GET", "/api/v1/tracks/random?n=10&"+q, tok, nil)
		var list []library.TrackItem
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &list) != nil {
			t.Fatalf("random %s: %d %s", q, rec.Code, rec.Body)
		}
		got := map[int64]bool{}
		for _, it := range list {
			got[it.ID] = true
		}
		return got
	}
	// 0.93 is under the upper threshold 0.95 now: nothing is sung, so all songs come.
	if got := random("vocals=yes"); len(got) != 2 {
		t.Errorf("sung with the upper threshold at 0.95: %v", got)
	}
	do(t, h, "PUT", "/api/v1/vocals", tok, map[string]any{"lo": 0.3, "hi": 0.6})
	if got := random("vocals=yes"); len(got) != 1 || !got[sung] {
		t.Errorf("sung: %v", got)
	}
	if got := random("vocals=yes,"); len(got) != 2 {
		t.Errorf("sung or not known: %v", got)
	}
	if rec := do(t, h, "GET", "/api/v1/tracks/random?vocals=loud", tok, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("a class that is not: %d", rec.Code)
	}
	// From the song's menu.
	var tv library.TrackVocals
	rec = do(t, h, "PUT", fmt.Sprintf("/api/v1/tracks/%d/vocals", other), tok, map[string]string{"vocals": "yes"})
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &tv) != nil || tv.Class != "yes" || tv.Set != "yes" || tv.Voice != nil {
		t.Fatalf("set: %d %s", rec.Code, rec.Body)
	}
	if got := random("vocals=yes"); len(got) != 2 {
		t.Errorf("sung after it was said: %v", got)
	}
	rec = do(t, h, "GET", fmt.Sprintf("/api/v1/tracks/%d/vocals", sung), tok, nil)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &tv) != nil || tv.Class != "yes" || tv.Set != "" || tv.Voice == nil || *tv.Voice != 0.93 {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, "PUT", fmt.Sprintf("/api/v1/tracks/%d/vocals", sung), tok, map[string]string{"vocals": "maybe"}); rec.Code != http.StatusBadRequest {
		t.Errorf("set not sure: %d", rec.Code)
	}
	if rec := do(t, h, "PUT", "/api/v1/tracks/9999/vocals", tok, map[string]string{"vocals": "no"}); rec.Code != http.StatusNotFound {
		t.Errorf("a song not there: %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/api/v1/tracks/9999/vocals", tok, nil); rec.Code != http.StatusNotFound {
		t.Errorf("a song not there: %d", rec.Code)
	}
	if tv.By != library.VocalsByModel {
		t.Errorf("told by %q", tv.By)
	}
	// Together (an album's, or those chosen): at first only those the model is not sure of.
	if rec := do(t, h, "PUT", "/api/v1/vocals", tok, map[string]any{"album": true}); rec.Code != 200 || !vox.Config(ctx).Album {
		t.Errorf("album majority: %d %+v", rec.Code, vox.Config(ctx))
	}
	do(t, h, "PUT", "/api/v1/vocals", tok, map[string]any{"album": false})
	notSure := song("s3", "Not sure")
	all := []int64{sung, other, notSure}
	var counts library.VocalCounts
	rec = do(t, h, "POST", "/api/v1/tracks/vocals/count", tok, map[string]any{"tracks": all})
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &counts) != nil || counts != (library.VocalCounts{Yes: 2, Maybe: 1, Set: 1}) {
		t.Fatalf("counts: %d %s", rec.Code, rec.Body)
	}
	var res struct {
		Changed int `json:"changed"`
	}
	rec = do(t, h, "POST", "/api/v1/tracks/vocals", tok, map[string]any{"tracks": all, "vocals": "no", "only_not_sure": true})
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &res) != nil || res.Changed != 1 {
		t.Fatalf("only those not sure: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, "POST", "/api/v1/tracks/vocals", tok, map[string]any{"tracks": all, "vocals": ""})
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &res) != nil || res.Changed != 2 {
		t.Fatalf("back to the model: %d %s", rec.Code, rec.Body)
	}
	for _, bad := range []map[string]any{{"tracks": all, "vocals": "maybe"}, {"tracks": []int64{}, "vocals": "no"}} {
		if rec := do(t, h, "POST", "/api/v1/tracks/vocals", tok, bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%v: %d", bad, rec.Code)
		}
	}
	if rec := do(t, h, "POST", "/api/v1/tracks/vocals/count", tok, map[string]any{"tracks": []int64{}}); rec.Code != http.StatusBadRequest {
		t.Errorf("counting no songs: %d", rec.Code)
	}
}

// Two settings changed at once, each by a request of its own, both hold, and the library counts by
// them (review #306).
func TestVocalsSettingsAtOnce(t *testing.T) {
	ctx := context.Background()
	t.Cleanup(func() { library.SetVocalThresholds(library.DefaultVocalThresholds) })
	var vox *vocals.Service
	s, h := newTestServer(t, func(d *Deps) {
		vox = &vocals.Service{Lib: d.Library, DB: d.DB, Dir: filepath.Join(t.TempDir(), "models")}
		d.Vocals = vox
	})
	tok := loginToken(t, s, h)
	a, _ := s.lib.CreateAsset(ctx, library.Asset{SHA256: "s1", Size: 1, Format: "flac", Codec: "flac"})
	s.lib.MarkVerified(ctx, a.ID, "d-s1")
	r, err := s.lib.Publish(ctx, a.ID, library.EntryInput{Title: "Song", Artist: "x", Album: "A", AlbumArtist: "y"})
	if err != nil {
		t.Fatal(err)
	}
	s.lib.SetVocals(ctx, a.ID, library.VocalScore{Voice: 0.62, Share: 0.62}, vocals.ModelName) // sung below 0.62, not sure above
	class := func() string {
		var v library.TrackVocals
		json.Unmarshal(do(t, h, "GET", "/api/v1/tracks/"+itoa(r.TrackID)+"/vocals", tok, nil).Body.Bytes(), &v)
		return v.Class
	}
	for round := range 30 {
		if rec := do(t, h, "PUT", "/api/v1/vocals", tok, map[string]any{"lo": 0.30, "hi": 0.60, "album": false}); rec.Code != 200 {
			t.Fatalf("round %d: %d %s", round, rec.Code, rec.Body)
		}
		codes := make(chan int, 2)
		start := make(chan struct{})
		for _, change := range []map[string]any{{"album": true}, {"hi": 0.65}} {
			go func() {
				<-start
				codes <- do(t, h, "PUT", "/api/v1/vocals", tok, change).Code
			}()
		}
		close(start)
		if a, b := <-codes, <-codes; a != 200 || b != 200 {
			t.Fatalf("round %d: %d %d", round, a, b)
		}
		again := &vocals.Service{Lib: s.lib, DB: s.db} // as read at the next start
		if c := again.Config(ctx); !c.Album || c.Hi != 0.65 || c.Lo != 0.30 {
			t.Fatalf("round %d: kept %+v", round, c)
		}
		if got := class(); got != library.VocalsMaybe {
			t.Fatalf("round %d: counted as %q by the thresholds before", round, got)
		}
	}
}
