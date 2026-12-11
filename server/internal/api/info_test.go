package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/HHim8826/kanade/server/internal/library"
)

// A song's info card: the library's, with where each file is and what of it is kept here.
func TestTrackInfo(t *testing.T) {
	ctx := context.Background()
	s, h := newTestServer(t)
	tok := loginToken(t, s, h)
	a, _ := s.lib.CreateAsset(ctx, library.Asset{SHA256: "f1", Size: 10, Format: "flac", Codec: "flac", DurationMS: 1000})
	s.lib.MarkVerified(ctx, a.ID, "d-f1")
	p, err := s.lib.Publish(ctx, a.ID, library.EntryInput{Title: "Song", Artist: "x", Album: "A"})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Title string `json:"title"`
		Files []struct {
			SHA256  string `json:"sha256"`
			Playing bool   `json:"playing"`
			Place   *struct {
				ID string `json:"id"`
			} `json:"place"`
			Cached, Start, Lite bool
		} `json:"files"`
		Vocals *library.TrackVocals `json:"vocals"`
	}
	rec := do(t, h, "GET", fmt.Sprintf("/api/v1/tracks/%d/info", p.TrackID), tok, nil)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}
	if got.Title != "Song" || len(got.Files) != 1 || !got.Files[0].Playing || got.Files[0].SHA256 != "f1" ||
		got.Files[0].Place == nil || got.Files[0].Place.ID != "drive" || got.Files[0].Cached || got.Vocals == nil {
		t.Errorf("info: %s", rec.Body)
	}
	if rec := do(t, h, "GET", "/api/v1/tracks/9999/info", tok, nil); rec.Code != http.StatusNotFound {
		t.Errorf("a song not there: %d", rec.Code)
	}
}
