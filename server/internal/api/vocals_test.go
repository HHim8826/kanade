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
		if sha == "s1" {
			s.lib.SetVocals(ctx, a.ID, library.VocalScore{Voice: 0.9, Share: 0.9}, vocals.ModelName)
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
	// 0.9 is under the upper threshold 0.95 now: nothing is sung, so all songs come.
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
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &tv) != nil || tv.Class != "yes" || tv.Set != "" || tv.Voice == nil || *tv.Voice != 0.9 {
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
}
