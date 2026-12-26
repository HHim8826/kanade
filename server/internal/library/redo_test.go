package library

import (
	"context"
	"testing"
)

// One album merged into another, that undone, the other merged into the first, and the first merge
// redone: the two do not end up merged into each other, which an import with their tags could not
// follow. The same through a restore of an album's own tags, which takes merges apart.
func TestRedoneMergeMakesNoLoop(t *testing.T) {
	ctx := context.Background()
	for _, restore := range []bool{false, true} {
		s := newStore(t)
		one := publish(t, s, "l1", EntryInput{Title: "One", Album: "Disc A", AlbumArtist: "X", TrackNo: 1})
		two := publish(t, s, "l2", EntryInput{Title: "Two", Album: "Disc B", AlbumArtist: "X", TrackNo: 1})
		a, b := albumOf(t, s, one.EntryID), albumOf(t, s, two.EntryID)
		g, err := s.MergeAlbum(ctx, a, b)
		if err != nil {
			t.Fatal(err)
		}
		var apart int64
		if restore {
			apart, err = s.RestoreAlbum(ctx, b, func(context.Context, int64) (*EntryInput, error) { return nil, nil })
		} else {
			apart, _, err = s.Undo(ctx, g)
		}
		if err != nil || albumOf(t, s, one.EntryID) != a {
			t.Fatalf("restore %v: %v, the song on %d", restore, err, albumOf(t, s, one.EntryID))
		}
		if _, err := s.MergeAlbum(ctx, b, a); err != nil {
			t.Fatal(err)
		}
		_, conflicts, err := s.Undo(ctx, apart)
		if err != nil || len(conflicts) != 2 || conflicts[0].Reason != "merged" || conflicts[1].Reason != "merged" {
			t.Errorf("restore %v: conflicts %+v %v", restore, conflicts, err)
		}
		if now, _, err := s.AlbumNow(ctx, b); err != nil || now != a {
			t.Errorf("restore %v: B is album %d (%v), want %d", restore, now, err, a)
		}
		if _, err := s.Publish(ctx, verifiedAsset(t, s, "l3"), EntryInput{Title: "Three", Album: "Disc B", AlbumArtist: "X", TrackNo: 3}); err != nil {
			t.Errorf("restore %v: another song of Disc B: %v", restore, err)
		}
		if d, err := s.Album(ctx, a); err != nil || len(d.Entries) != 3 {
			t.Errorf("restore %v: %+v %v", restore, d, err)
		}
	}
}

// A song moved off an album that was merged away since goes, when that is undone, to the album it was
// merged into.
func TestUndoneMoveFollowsMerge(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	one := publish(t, s, "m1", EntryInput{Title: "One", Album: "Disc A", AlbumArtist: "X", TrackNo: 1})
	publish(t, s, "m2", EntryInput{Title: "Two", Album: "Disc A", AlbumArtist: "X", TrackNo: 2})
	other := publish(t, s, "m3", EntryInput{Title: "Three", Album: "Disc B", AlbumArtist: "X", TrackNo: 3})
	a, b := albumOf(t, s, one.EntryID), albumOf(t, s, other.EntryID)
	_, split, err := s.SplitAlbum(ctx, a, []int64{one.EntryID}, "Apart")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MergeAlbum(ctx, a, b); err != nil {
		t.Fatal(err)
	}
	if _, conflicts, err := s.Undo(ctx, split); err != nil || len(conflicts) != 0 {
		t.Fatal(conflicts, err)
	}
	if at := albumOf(t, s, one.EntryID); at != b {
		t.Errorf("the song is on %d, want %d", at, b)
	}
}

// The same for two artists the user said are one, one way and then the other.
func TestRedoneArtistMergeMakesNoLoop(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	one := publish(t, s, "a1", EntryInput{Title: "Morning", Artist: "Aoi Hoshino", Album: "One"})
	two := publish(t, s, "a2", EntryInput{Title: "Evening", Artist: "Hoshino Aoi", Album: "Two"})
	artist := func(track int64) (int64, string) {
		t.Helper()
		d, err := s.Track(ctx, track)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range d.Credits {
			if c.Role == RoleArtist {
				return c.ArtistID, c.Name
			}
		}
		t.Fatalf("no artist: %+v", d.Credits)
		return 0, ""
	}
	merge := func(from, to int64) int64 {
		t.Helper()
		a, _ := artist(from)
		b, _ := artist(to)
		g, err := s.MergeArtists(ctx, a, b)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	apart, _, err := s.Undo(ctx, merge(one.TrackID, two.TrackID))
	if err != nil {
		t.Fatal(err)
	}
	merge(two.TrackID, one.TrackID)
	if _, conflicts, err := s.Undo(ctx, apart); err != nil || len(conflicts) != 1 || conflicts[0].Reason != "merged" {
		t.Errorf("conflicts %+v %v", conflicts, err)
	}
	_, a := artist(one.TrackID)
	_, b := artist(two.TrackID)
	if a != "Aoi Hoshino" || b != "Aoi Hoshino" {
		t.Errorf("credited to %q and %q", a, b)
	}
}

// An album deleted with its songs and imported again gets its pictures again, but not one the user
// took out of its gallery.
func TestPicturesAfterDeleteAndReimport(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	in := EntryInput{Title: "One", Album: "A", AlbumArtist: "X", TrackNo: 1}
	r := publish(t, s, "g1", in)
	album := albumOf(t, s, r.EntryID)
	add := func(sha string) {
		t.Helper()
		if _, err := s.AddImage(ctx, AlbumImage{AlbumID: album, Path: "Scans/" + sha + ".jpg", Kind: "booklet", SHA256: sha, Size: 10,
			MIME: "image/jpeg", Width: 1, Height: 1, Ref: "drive-" + sha}); err != nil {
			t.Fatal(err)
		}
	}
	add("kept")
	add("out")
	out, err := s.FindImage(ctx, album, "out", 10)
	if err != nil || out == nil {
		t.Fatal(out, err)
	}
	if _, err := s.HideImage(ctx, out.ID); err != nil {
		t.Fatal(err)
	}
	_, _, extras, err := s.RemoveAlbum(ctx, album, AsShown{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteTrack(ctx, r.TrackID); err != nil {
		t.Fatal(err)
	}
	if err := s.LetAlbumFilesGo(ctx, extras); err != nil {
		t.Fatal(err)
	}
	if again := albumOf(t, s, publish(t, s, "g1", in).EntryID); again != album {
		t.Fatalf("album %d, was %d", again, album)
	}
	if have, err := s.FindImage(ctx, album, "kept", 10); err != nil || have != nil {
		t.Errorf("the importer takes the picture for one it has: %+v %v", have, err)
	}
	if have, err := s.FindImage(ctx, album, "out", 10); err != nil || have == nil {
		t.Errorf("the picture taken out is forgotten: %+v %v", have, err)
	}
}

// A song added to a playlist from an album shows the album that was merged into since.
func TestPlaylistFollowsMerges(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	var albums []int64
	var first PublishResult
	for i, title := range []string{"Disc A", "Disc B", "Disc C"} {
		r := publish(t, s, title, EntryInput{Title: title, Album: title, AlbumArtist: "X", TrackNo: i + 1})
		albums = append(albums, albumOf(t, s, r.EntryID))
		if i == 0 {
			first = r
		}
	}
	p, err := s.CreatePlaylist(ctx, "P", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddToPlaylist(ctx, p, []PlaylistAdd{{TrackID: first.TrackID, AlbumID: albums[0]}}); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if _, err := s.MergeAlbum(ctx, albums[i], albums[i+1]); err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.Playlist(ctx, p)
	if err != nil || len(d.Items) != 1 || d.Items[0].AlbumID != albums[2] || d.Items[0].Album != "Disc C" {
		t.Errorf("%+v %v", d, err)
	}
}

// A playlist shows every song it counts, one whose file is missing too, so that it can be put in
// another order.
func TestPlaylistShowsMissing(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	p, err := s.CreatePlaylist(ctx, "P", "")
	if err != nil {
		t.Fatal(err)
	}
	for i, sha := range []string{"p1", "p2", "p3"} {
		r := publish(t, s, sha, EntryInput{Title: sha, Album: "A", AlbumArtist: "X", TrackNo: i + 1})
		if _, err := s.AddToPlaylist(ctx, p, []PlaylistAdd{{TrackID: r.TrackID}}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.MarkRefsMissing(ctx, []string{"drive-p2"}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	d, err := s.Playlist(ctx, p)
	if err != nil || len(d.Items) != 3 || d.Tracks != 3 {
		t.Fatalf("%+v %v", d, err)
	}
	if err := s.ReorderPlaylist(ctx, p, []int64{d.Items[2].ItemID, d.Items[1].ItemID, d.Items[0].ItemID}); err != nil {
		t.Error(err)
	}
}

// What the home page counts to sort out is what the list it opens shows.
func TestAttentionCountsTheList(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	publish(t, s, "n1", EntryInput{Title: "Loose"})
	publish(t, s, "n2", EntryInput{Title: "Loose and gone"})
	if n, err := s.MarkRefsMissing(ctx, []string{"drive-n2"}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	a, err := s.Attention(ctx)
	if err != nil || a.WithoutAlbum != 1 || a.UnknownArtist != 1 || a.Missing != 1 {
		t.Errorf("%+v %v", a, err)
	}
	for _, f := range []string{NoAlbum, NoArtist} {
		if list, err := s.Tracks(ctx, 50, 0, f); err != nil || len(list) != 1 {
			t.Errorf("%s: %d %v", f, len(list), err)
		}
	}
}
