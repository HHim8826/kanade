package library

import (
	"context"
	"testing"
)

// TestUndoneRemovalFollowsMerge: a song taken off an album, the album then merged into another, the
// removal undone: the song belongs on the album the first was merged into (as an undone move,
// TestUndoneMoveFollowsMerge), not on the emptied one nobody sees.
func TestUndoneRemovalFollowsMerge(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	one := publish(t, s, "m1", EntryInput{Title: "One", Album: "Disc A", AlbumArtist: "X", TrackNo: 1})
	publish(t, s, "m2", EntryInput{Title: "Two", Album: "Disc A", AlbumArtist: "X", TrackNo: 2})
	other := publish(t, s, "m3", EntryInput{Title: "Three", Album: "Disc B", AlbumArtist: "X", TrackNo: 3})
	a, b := albumOf(t, s, one.EntryID), albumOf(t, s, other.EntryID)
	g, err := s.RemoveEntries(ctx, a, []int64{one.EntryID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MergeAlbum(ctx, a, b); err != nil {
		t.Fatal(err)
	}
	_, conflicts, err := s.Undo(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	at := albumOf(t, s, one.EntryID)
	d, err := s.Album(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 0 || at != b || len(d.Entries) != 3 {
		t.Fatalf("the song is on album %d, want %d, with %d songs; conflicts %+v", at, b, len(d.Entries), conflicts)
	}

	// Merged into an album that has the same file: there is nothing to put back.
	if g, err = s.RemoveEntries(ctx, b, []int64{one.EntryID}); err != nil {
		t.Fatal(err)
	}
	again := publish(t, s, "m1", EntryInput{Title: "One", Album: "Disc C", AlbumArtist: "X", TrackNo: 1})
	c := albumOf(t, s, again.EntryID)
	if _, err := s.MergeAlbum(ctx, b, c); err != nil {
		t.Fatal(err)
	}
	if _, conflicts, err = s.Undo(ctx, g); err != nil || len(conflicts) != 1 || conflicts[0].Reason != "merged" {
		t.Fatalf("a file its album has already: %+v %v", conflicts, err)
	}
	if d, _ = s.Album(ctx, c); len(d.Entries) != 3 {
		t.Fatalf("%d songs, want 3", len(d.Entries))
	}
}

// TestUndoneCategoryFollowsMerge: a category deleted, one of its albums merged into another, the
// deletion undone: the album the first was merged into is in the category, as a merge passes them on.
func TestUndoneCategoryFollowsMerge(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	one := publish(t, s, "m1", EntryInput{Title: "One", Album: "Disc A", AlbumArtist: "X", TrackNo: 1})
	other := publish(t, s, "m3", EntryInput{Title: "Three", Album: "Disc B", AlbumArtist: "X", TrackNo: 3})
	a, b := albumOf(t, s, one.EntryID), albumOf(t, s, other.EntryID)
	_, c, err := s.Categorize(ctx, CategorizeRequest{Albums: []int64{a}, Create: "Live"})
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.DeleteCategory(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MergeAlbum(ctx, a, b); err != nil {
		t.Fatal(err)
	}
	if _, conflicts, err := s.Undo(ctx, g); err != nil || len(conflicts) != 0 {
		t.Fatal(conflicts, err)
	}
	if list, err := s.AlbumCategories(ctx, b); err != nil || len(list) != 1 {
		t.Errorf("the merged album's categories: %+v %v, want Live", list, err)
	}
}
