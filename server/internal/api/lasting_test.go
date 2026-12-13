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

// An album removed with its songs keeps its number, emptied, and songs imported again with its
// name and artist go back to it: a page left open on it as it was, asking to delete it with its
// songs, deletes nothing (review #305). Nor does one shown before a song was added to it, alone or
// selected among others.
func TestRemoveAlbumAsShown(t *testing.T) {
	ctx := context.Background()
	s, h := newTestServer(t)
	tok := loginToken(t, s, h)
	song := func(sha, title string) library.PublishResult {
		t.Helper()
		a, err := s.lib.CreateAsset(ctx, library.Asset{SHA256: sha, Size: 1, Format: "flac", Codec: "flac"})
		if err != nil {
			t.Fatal(err)
		}
		s.lib.MarkVerified(ctx, a.ID, "d-"+sha)
		r, err := s.lib.Publish(ctx, a.ID, library.EntryInput{Title: title, Artist: "Artist", Album: "Reissue", AlbumArtist: "Artist", TrackNo: 1})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	albumOf := func(r library.PublishResult) (id int64) {
		s.db.QueryRow(`SELECT album_id FROM album_entries WHERE id = ?`, r.EntryID).Scan(&id)
		return id
	}
	shown := func(id int64) string {
		t.Helper()
		rec := do(t, h, "GET", "/api/v1/albums/"+itoa(id), tok, nil)
		var a struct{ Members string }
		json.Unmarshal(rec.Body.Bytes(), &a)
		if rec.Code != 200 || a.Members == "" {
			t.Fatalf("album %d: %d %s", id, rec.Code, rec.Body)
		}
		return a.Members
	}
	before := song("before", "Before")
	album := albumOf(before)
	left := shown(album) // the page left open
	if rec := do(t, h, "DELETE", "/api/v1/albums/"+itoa(album)+"?tracks=1&members="+shown(album), tok, nil); rec.Code != 200 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	after := song("after", "After")
	if albumOf(after) != album {
		t.Fatalf("imported again into album %d, not %d: the case is not made", albumOf(after), album)
	}
	if rec := do(t, h, "PUT", "/api/v1/favorites/tracks/"+itoa(after.TrackID), tok, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("favorite: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, "DELETE", "/api/v1/albums/"+itoa(album)+"?tracks=1&members="+left, tok, nil); rec.Code != http.StatusConflict {
		t.Fatalf("the page left open deleted: %d %s", rec.Code, rec.Body)
	}
	// Shown, then a song added.
	left = shown(album)
	extra := song("extra", "Extra")
	if rec := do(t, h, "DELETE", "/api/v1/albums/"+itoa(album)+"?members="+left, tok, nil); rec.Code != http.StatusConflict {
		t.Fatalf("removed though a song was added: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, "POST", "/api/v1/albums/remove", tok, map[string]any{"albums": []int64{album}, "delete_tracks": true,
		"members": map[string]string{itoa(album): left}}); rec.Code != http.StatusConflict {
		t.Fatalf("selected, removed though a song was added: %d %s", rec.Code, rec.Body)
	}
	var n int
	s.db.QueryRow(`SELECT (SELECT count(*) FROM album_entries WHERE album_id = ?1) + (SELECT count(*) FROM favorite_tracks WHERE track_id = ?2)
		+ (SELECT count(*) FROM tracks WHERE id IN (?2, ?3))`, album, after.TrackID, extra.TrackID).Scan(&n)
	if n != 5 {
		t.Fatalf("the songs added lost something: %d of 5", n)
	}
	// As the list shows it now: removed, with both.
	rec := do(t, h, "GET", "/api/v1/albums?limit=10", tok, nil)
	var list []struct {
		ID      int64
		Members string
	}
	json.Unmarshal(rec.Body.Bytes(), &list)
	now := ""
	for _, a := range list {
		if a.ID == album {
			now = a.Members
		}
	}
	if now != shown(album) {
		t.Fatalf("the list names it %q, its page %q", now, shown(album))
	}
	rec = do(t, h, "POST", "/api/v1/albums/remove", tok, map[string]any{"albums": []int64{album}, "delete_tracks": true,
		"members": map[string]string{itoa(album): now}})
	var res struct{ Deleted []int64 }
	json.Unmarshal(rec.Body.Bytes(), &res)
	if rec.Code != 200 || len(res.Deleted) != 2 {
		t.Fatalf("remove as shown: %d %s", rec.Code, rec.Body)
	}
}
