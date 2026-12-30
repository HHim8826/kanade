package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// A playlist changed since it was shown is not deleted: the answer is 409, known as changed since,
// and the playlist stays; as it is now, or without saying how it was shown, it goes (review #343).
func TestDeletePlaylistChangedSince(t *testing.T) {
	s, h := newTestServer(t)
	token := loginToken(t, s, h)
	type list struct {
		ID, UpdatedAt int64
	}
	read := func(body []byte) (l list) {
		var v struct {
			ID        int64 `json:"id"`
			UpdatedAt int64 `json:"updated_at"`
		}
		if err := json.Unmarshal(body, &v); err != nil || v.ID == 0 || v.UpdatedAt == 0 {
			t.Fatalf("%s: %v", body, err)
		}
		return list{v.ID, v.UpdatedAt}
	}
	shown := read(do(t, h, "POST", "/api/v1/playlists", token, map[string]any{"name": "Trip"}).Body.Bytes())
	at := fmt.Sprintf("/api/v1/playlists/%d", shown.ID)
	now := read(do(t, h, "PATCH", at, token, map[string]any{"name": "Keep"}).Body.Bytes())
	rec := do(t, h, "DELETE", fmt.Sprintf("%s?updated_at=%d", at, shown.UpdatedAt), token, nil)
	var said struct{ Reason string }
	json.Unmarshal(rec.Body.Bytes(), &said)
	if rec.Code != http.StatusConflict || said.Reason != "changed_since" {
		t.Fatalf("changed since: %d %s", rec.Code, rec.Body)
	}
	if r := do(t, h, "GET", at, token, nil); r.Code != http.StatusOK {
		t.Fatalf("it is gone: %d", r.Code)
	}
	if r := do(t, h, "DELETE", at+"?updated_at=x", token, nil); r.Code != http.StatusBadRequest {
		t.Fatalf("no time: %d", r.Code)
	}
	if r := do(t, h, "DELETE", fmt.Sprintf("%s?updated_at=%d", at, now.UpdatedAt), token, nil); r.Code != http.StatusNoContent {
		t.Fatalf("as shown: %d %s", r.Code, r.Body)
	}
	again := read(do(t, h, "POST", "/api/v1/playlists", token, map[string]any{"name": "Trip"}).Body.Bytes())
	if r := do(t, h, "DELETE", fmt.Sprintf("/api/v1/playlists/%d", again.ID), token, nil); r.Code != http.StatusNoContent {
		t.Fatalf("not said how it was shown: %d %s", r.Code, r.Body)
	}
}
