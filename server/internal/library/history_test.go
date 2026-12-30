package library

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// The history shows and plays each song in the album it was played from as that is now: merged into
// another, and that into a third, it is the third's; taken apart again, its own. The playback keeps
// what it was, and the pages stay in order (review #344).
func TestHistoryFollowsMerges(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	titles := []string{"Harbor", "Quiet", "Atlas"}
	var albums []int64
	for i, title := range titles {
		r := publish(t, s, title, EntryInput{Title: title, Album: title, AlbumArtist: "X", TrackNo: i + 1})
		album := albumOf(t, s, r.EntryID)
		albums = append(albums, album)
		if _, err := s.db.Exec(`INSERT INTO plays (session, asset_id, track_id, album_id, started_at, updated_at, listened_ms, counted)
			SELECT ?, asset_id, track_id, album_id, ?, ?, 60000, 1 FROM album_entries WHERE id = ?`, title, i, 1000+i, r.EntryID); err != nil {
			t.Fatal(err)
		}
	}
	// shown is each playback's album, the oldest first, read a page of one at a time.
	shown := func() []string {
		t.Helper()
		var out []string
		var before, beforeID int64
		for {
			h, err := s.History(ctx, 1, before, beforeID)
			if err != nil {
				t.Fatal(err)
			}
			if len(h) == 0 {
				slices.Reverse(out)
				return out
			}
			if h[0].Title != titles[len(titles)-1-len(out)] || h[0].AlbumID != albums[slices.Index(titles, h[0].Album)] {
				t.Fatalf("play %d: %+v", len(out), h[0])
			}
			out = append(out, h[0].Album)
			before, beforeID = h[0].UpdatedAt, h[0].PlayID
		}
	}
	if got := shown(); !slices.Equal(got, titles) {
		t.Fatalf("before: %v", got)
	}
	var groups []int64
	for i, want := range [][]string{{"Quiet", "Quiet", "Atlas"}, {"Atlas", "Atlas", "Atlas"}} {
		g, err := s.MergeAlbum(ctx, albums[i], albums[i+1])
		if err != nil {
			t.Fatal(err)
		}
		groups = append(groups, g)
		if got := shown(); !slices.Equal(got, want) {
			t.Fatalf("after merge %d: %v", i+1, got)
		}
	}
	for i, want := range [][]string{{"Quiet", "Quiet", "Atlas"}, titles} {
		if _, _, err := s.Undo(ctx, groups[1-i]); err != nil {
			t.Fatal(err)
		}
		if got := shown(); !slices.Equal(got, want) {
			t.Fatalf("after undo %d: %v", i+1, got)
		}
	}
}

// A page of the history is found through the index of the plays' times: neither the files nor the
// whole history are read for it, nor sorted, with the statistics of a library of many songs (which
// had SQLite start from the files) as without any (review #345).
func TestHistoryReadsOnlyItsPage(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	exec := func(q string) {
		t.Helper()
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	const upTo = `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3000) `
	exec(upTo + `INSERT INTO tracks (id, title, artist, created_at, updated_at) SELECT i, 'Song ' || i, 'X', 1, 1 FROM n`)
	exec(upTo + `INSERT INTO assets (id, sha256, size, format, codec, file_ref, state, created_at) SELECT i, 's' || i, 1, 'flac', 'flac', 'd' || i, 'verified', 1 FROM n`)
	for _, session := range []string{"a", "b"} {
		exec(upTo + `INSERT INTO plays (session, asset_id, track_id, started_at, updated_at, listened_ms) SELECT '` + session + `' || i, i, i, i * 1000, i * 1000, 60000 FROM n`)
	}
	for _, before := range []int64{1<<62 - 1, 2_000_000, 0} {
		if before == 0 {
			exec(`ANALYZE`)
			before = 1<<62 - 1
		}
		rows, err := s.db.QueryContext(ctx, `EXPLAIN QUERY PLAN `+historySQL, before, 1<<62-1, 50)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		has := func(step string) bool {
			return slices.ContainsFunc(plan, func(p string) bool { return strings.HasPrefix(p, step) })
		}
		if !has("SEARCH plays USING INDEX plays_recent (updated_at<?)") || has("SCAN a") || has("SCAN t") || has("SCAN plays") {
			t.Fatalf("plan:\n%s", strings.Join(plan, "\n"))
		}
	}
}
