package library

import (
	"context"
	"testing"
)

// A song's info card has what it is, its files with their loudness, how it counts for shuffling,
// the works and categories it is filed under, and what was done with it.
func TestTrackInfo(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	a := verifiedAsset(t, s, "i1")
	p, err := s.Publish(ctx, a, EntryInput{Title: "Song", Artist: "Singer", Album: "Album", Composer: "Writer"})
	if err != nil {
		t.Fatal(err)
	}
	b := verifiedAsset(t, s, "i2")
	s.db.Exec(`INSERT INTO track_assets (track_id, asset_id) VALUES (?, ?)`, p.TrackID, b)
	var album int64
	s.db.QueryRow(`SELECT album_id FROM album_entries WHERE id = ?`, p.EntryID).Scan(&album)
	if err := s.SetLoudness(ctx, a, -9.5, -0.3, "ebur128"); err != nil {
		t.Fatal(err)
	}
	s.SetVocals(ctx, a, VocalScore{Voice: 0.95, Share: 0.9}, "m1")
	own, _ := s.PutWork(ctx, WorkData{Source: "bangumi", SourceID: "1", Name: "Show", NameCN: "節目"})
	byAlbum, _ := s.PutWork(ctx, WorkData{Source: "bangumi", SourceID: "2", Name: "Game"})
	if _, err := s.SetTrackWorks(ctx, p.TrackID, []TrackWork{{Work: own, Use: "op"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkAlbums(ctx, []int64{album}, byAlbum); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Categorize(ctx, CategorizeRequest{Albums: []int64{album}, Create: "Anime"}); err != nil {
		t.Fatal(err)
	}
	pl, _ := s.CreatePlaylist(ctx, "Mix", "")
	s.AddToPlaylist(ctx, pl, []PlaylistAdd{{TrackID: p.TrackID}})
	s.SetFavorite(ctx, "track", p.TrackID, true)
	s.AddBookmark(ctx, a, 1000, "here", "")
	s.SetLyrics(ctx, p.TrackID, LyricsManual, "[00:01.00]la")
	if err := s.RecordPlay(ctx, PlayReport{Session: "p1", AssetID: a, PositionMS: 59000, ListenedMS: 59000, Finished: true}); err != nil {
		t.Fatal(err)
	}
	in, err := s.TrackInfo(ctx, p.TrackID)
	if err != nil || in == nil {
		t.Fatal(in, err)
	}
	if in.Title != "Song" || in.Composer != "Writer" || len(in.Entries) != 1 || in.CreatedAt == 0 {
		t.Errorf("the song: %+v", in.TrackDetail)
	}
	if len(in.Files) != 2 || !in.Files[0].Playing || in.Files[0].ID != a || in.Files[1].Playing || in.Files[0].SHA256 != "i1" {
		t.Fatalf("files: %+v", in.Files)
	}
	if l := in.Files[0].Loudness; l == nil || *l.LUFS != -9.5 || *l.Peak != -0.3 || in.Files[1].Loudness != nil {
		t.Errorf("loudness: %+v", in.Files)
	}
	if in.Vocals == nil || in.Vocals.Class != VocalsYes || in.Vocals.By != VocalsByModel {
		t.Errorf("vocals: %+v", in.Vocals)
	}
	if len(in.Works) != 2 || in.Works[0] != (InfoWork{ID: own, Name: "節目", Use: "op"}) || in.Works[1] != (InfoWork{ID: byAlbum, Name: "Game", Album: true}) {
		t.Errorf("works: %+v", in.Works)
	}
	if len(in.Categories) != 1 || in.Categories[0].Name != "Anime" || len(in.Playlists) != 1 || in.Playlists[0].Name != "Mix" {
		t.Errorf("filed under: %+v %+v", in.Categories, in.Playlists)
	}
	if !in.Favorite || in.Bookmarks != 1 || in.Plays != 1 || in.ListenedMS != 59000 || in.LastPlayed == 0 {
		t.Errorf("done with it: %+v", in)
	}
	if in.Lyrics == nil || in.Lyrics.Source != LyricsManual || !in.Lyrics.Synced {
		t.Errorf("lyrics: %+v", in.Lyrics)
	}
	if in, err := s.TrackInfo(ctx, 9999); in != nil || err != nil {
		t.Errorf("a song not there: %v %v", in, err)
	}
}

// A file's origin is the import that put it in the library, not a later one that found it had it
// already (review #301); with that history cleared, none is said.
func TestTrackInfoOrigin(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	a := verifiedAsset(t, s, "o1")
	p, err := s.Publish(ctx, a, EntryInput{Title: "Song", Artist: "Singer", Album: "Album"})
	if err != nil {
		t.Fatal(err)
	}
	batch := func(source string, at int64, rel, state string) {
		t.Helper()
		r, err := s.db.ExecContext(ctx, `INSERT INTO import_batches (kind, source, state, created_at) VALUES ('local', ?, 'done', ?)`, source, at)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := r.LastInsertId()
		if _, err := s.db.ExecContext(ctx, `INSERT INTO import_items (batch_id, local_path, rel_path, state, asset_id, updated_at)
			VALUES (?, '', ?, ?, ?, ?)`, b, rel, state, a, at); err != nil {
			t.Fatal(err)
		}
	}
	batch("Original", 100, "one.flac", "published")
	batch("OtherFolder", 200, "copy.flac", "duplicate")
	info, err := s.TrackInfo(ctx, p.TrackID)
	if err != nil {
		t.Fatal(err)
	}
	if o := info.Files[0].Origin; o == nil || o.Source != "Original" || o.Path != "one.flac" || o.At != 100 {
		t.Fatalf("origin: %+v", o)
	}
	s.db.ExecContext(ctx, `DELETE FROM import_batches WHERE source = 'Original'`)
	if info, err = s.TrackInfo(ctx, p.TrackID); err != nil || info.Files[0].Origin != nil {
		t.Fatalf("history cleared: %+v %v", info.Files[0].Origin, err)
	}
}
