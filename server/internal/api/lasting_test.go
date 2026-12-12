package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/HHim8826/kanade/server/internal/library"
)

// A page left open on a song deleted since, asking to delete it, deletes nothing: the newest song
// was deleted and another added, which does not get its number (review #300). Nor does an album's,
// and the song added stays with its favorite and playlist.
func TestDeleteLeftOpen(t *testing.T) {
	ctx := context.Background()
	s, h := newTestServer(t)
	tok := loginToken(t, s, h)
	song := func(sha, title, album string) library.PublishResult {
		t.Helper()
		a, err := s.lib.CreateAsset(ctx, library.Asset{SHA256: sha, Size: 1, Format: "flac", Codec: "flac"})
		if err != nil {
			t.Fatal(err)
		}
		s.lib.MarkVerified(ctx, a.ID, "d-"+sha)
		r, err := s.lib.Publish(ctx, a.ID, library.EntryInput{Title: title, Artist: "x", Album: album, AlbumArtist: "y", TrackNo: 1})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	song("keep", "Keep", "Kept")
	old := song("old", "OldTone", "Old")
	var oldAlbum, oldAsset int64
	s.db.QueryRow(`SELECT album_id, asset_id FROM album_entries WHERE id = ?`, old.EntryID).Scan(&oldAlbum, &oldAsset)

	// The other page deletes it, album and all.
	if rec := do(t, h, "DELETE", "/api/v1/albums/"+itoa(oldAlbum)+"?tracks=1", tok, nil); rec.Code != 200 {
		t.Fatalf("delete album: %d %s", rec.Code, rec.Body)
	}
	fresh := song("new", "NewTone", "New")
	var freshAlbum, freshAsset int64
	s.db.QueryRow(`SELECT album_id, asset_id FROM album_entries WHERE id = ?`, fresh.EntryID).Scan(&freshAlbum, &freshAsset)
	if fresh.TrackID <= old.TrackID || freshAsset <= oldAsset || freshAlbum <= oldAlbum || fresh.EntryID <= old.EntryID {
		t.Fatalf("numbers given again: track %d→%d asset %d→%d album %d→%d entry %d→%d", old.TrackID, fresh.TrackID,
			oldAsset, freshAsset, oldAlbum, freshAlbum, old.EntryID, fresh.EntryID)
	}
	if rec := do(t, h, "PUT", "/api/v1/favorites/tracks/"+itoa(fresh.TrackID), tok, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("favorite: %d %s", rec.Code, rec.Body)
	}
	rec := do(t, h, "POST", "/api/v1/playlists", tok, map[string]any{"name": "P"})
	var pl struct{ ID int64 }
	json.Unmarshal(rec.Body.Bytes(), &pl)
	if rec := do(t, h, "POST", "/api/v1/playlists/"+itoa(pl.ID)+"/items", tok, map[string]any{"items": []map[string]int64{{"track_id": fresh.TrackID}}}); rec.Code >= 300 {
		t.Fatalf("playlist item: %d %s", rec.Code, rec.Body)
	}

	// The page left open asks for the old ones, one by one and all at once.
	if rec := do(t, h, "DELETE", "/api/v1/tracks/"+itoa(old.TrackID), tok, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("song gone: %d %s", rec.Code, rec.Body)
	}
	// (an album emptied stays, for undo: it has nothing left to delete)
	rec = do(t, h, "DELETE", "/api/v1/albums/"+itoa(oldAlbum)+"?tracks=1", tok, nil)
	var album struct {
		DeletedTracks int `json:"deleted_tracks"`
	}
	json.Unmarshal(rec.Body.Bytes(), &album)
	if rec.Code != http.StatusNotFound && (rec.Code != 200 || album.DeletedTracks != 0) {
		t.Fatalf("album gone: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, "POST", "/api/v1/tracks/delete", tok, map[string]any{"tracks": []int64{old.TrackID}})
	var res struct {
		Deleted []int64
		Failed  map[string]string
	}
	json.Unmarshal(rec.Body.Bytes(), &res)
	if rec.Code != 200 || len(res.Deleted) != 0 || len(res.Failed) != 1 {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body)
	}
	var n int
	s.db.QueryRow(`SELECT (SELECT count(*) FROM tracks WHERE id = ?1) + (SELECT count(*) FROM favorite_tracks WHERE track_id = ?1)
		+ (SELECT count(*) FROM playlist_items WHERE track_id = ?1) + (SELECT count(*) FROM assets WHERE id = ?2 AND state = 'verified')
		+ (SELECT count(*) FROM albums WHERE id = ?3)`, fresh.TrackID, freshAsset, freshAlbum).Scan(&n)
	if n != 5 {
		t.Fatalf("the song added lost something: %d of 5", n)
	}
}
