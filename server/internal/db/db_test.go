package db

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A database's schema is read without changing it, while it is open and after; one a newer Kanade
// upgraded is not opened, so that the program from before a failed update does not read tables it
// does not know (review #255).
func TestSchemaOfAndNewer(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	p := filepath.Join(dir, "db.sqlite")
	d, err := OpenVersion(ctx, p, 39)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := SchemaOf(ctx, p); err != nil || v != 39 {
		t.Fatalf("while open: %d %v", v, err)
	}
	d.Close()
	if v, err := SchemaOf(ctx, p); err != nil || v != 39 {
		t.Fatalf("closed: %d %v", v, err)
	}
	if d, err = Open(ctx, p); err != nil {
		t.Fatal(err)
	}
	if v, err := SchemaOf(ctx, p); err != nil || v != Latest() || Latest() < 47 {
		t.Fatalf("upgraded: %d %v, latest %d", v, err, Latest())
	}
	// A newer Kanade's migration.
	if _, err := d.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, 0)`, Latest()+1); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err := Open(ctx, p); !errors.Is(err, ErrNewerSchema) {
		if d != nil {
			d.Close()
		}
		t.Fatalf("a newer database opened: %v", err)
	}
	if v, err := SchemaOf(ctx, p); err != nil || v != Latest()+1 {
		t.Fatalf("newer: %d %v", v, err)
	}
	empty := filepath.Join(dir, "empty.sqlite")
	os.WriteFile(empty, nil, 0o600)
	if v, err := SchemaOf(ctx, empty); err != nil || v != 0 {
		t.Fatalf("empty: %d %v", v, err)
	}
	if _, err := SchemaOf(ctx, filepath.Join(dir, "none.sqlite")); err == nil {
		t.Fatal("no file: no error")
	}
	if _, err := os.Stat(filepath.Join(dir, "none.sqlite")); !os.IsNotExist(err) {
		t.Fatal("reading made a file")
	}
}

// Remaking the tables whose numbers are never given again (review #300) keeps every row and what
// refers to it, gives no number used before, and leaves the foreign keys on.
func TestLastingIDs(t *testing.T) {
	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "db.sqlite")
	d, err := OpenVersion(ctx, p, 52)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO tracks (id, title, created_at, updated_at) VALUES (1, 'a', 1, 1), (2, 'b', 1, 1), (3, 'c', 1, 1)`,
		`INSERT INTO assets (id, sha256, size, format, codec, file_ref, state, created_at) VALUES
			(1, 'x', 1, 'flac', 'flac', 'r1', 'verified', 1), (2, 'y', 1, 'flac', 'flac', 'r2', 'verified', 1), (3, 'z', 1, 'flac', 'flac', 'r3', 'verified', 1)`,
		`INSERT INTO track_assets (track_id, asset_id) VALUES (1, 1), (2, 2), (3, 3)`,
		`INSERT INTO albums (id, title, created_at, updated_at) VALUES (1, 'A', 1, 1), (2, 'B', 1, 1)`,
		`INSERT INTO album_entries (id, album_id, track_id, asset_id, created_at) VALUES (1, 1, 1, 1, 1), (2, 1, 2, 2, 1), (3, 2, 3, 3, 1)`,
		`INSERT INTO playlists (id, name, created_at, updated_at) VALUES (1, 'p', 1, 1), (2, 'q', 1, 1)`,
		`INSERT INTO playlist_items (id, playlist_id, pos, track_id, album_id, asset_id, added_at) VALUES (1, 1, 0, 1, 1, 1, 1), (2, 2, 0, 3, 2, 3, 1)`,
		`INSERT INTO favorite_tracks (track_id, created_at) VALUES (1, 1)`,
		`INSERT INTO lyrics (track_id, source, text, updated_at) VALUES (2, 'file', 'la', 1)`,
		`INSERT INTO edit_groups (id, source, created_at) VALUES (1, 'user', 1)`,
		`INSERT INTO edits (group_id, target, target_id, field) VALUES (1, 'track', 9, 'row'), (1, 'entry', 7, 'row')`,
		// the largest of each, gone before the update: SQLite would give 3 (2, 2) again
		`DELETE FROM album_entries WHERE id = 3`, `DELETE FROM albums WHERE id = 2`, `DELETE FROM playlists WHERE id = 2`,
		`DELETE FROM tracks WHERE id = 3`, `DELETE FROM assets WHERE id = 3`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	count := func(d *sql.DB, q string) (n int) {
		t.Helper()
		if err := d.QueryRowContext(ctx, q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	tables := []string{"tracks", "assets", "track_assets", "albums", "album_entries", "playlists", "playlist_items", "favorite_tracks", "lyrics"}
	before := map[string]int{}
	for _, tb := range tables {
		before[tb] = count(d, `SELECT count(*) FROM `+tb)
	}
	d.Close()

	if d, err = Open(ctx, p); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, tb := range tables {
		if n := count(d, `SELECT count(*) FROM `+tb); n != before[tb] {
			t.Errorf("%s: %d rows, %d before", tb, n, before[tb])
		}
	}
	if n := count(d, `SELECT count(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Errorf("%d broken references", n)
	}
	// Each connection has the foreign keys on, the one that migrated too.
	for range 4 {
		if n := count(d, `PRAGMA foreign_keys`); n != 1 {
			t.Fatal("foreign keys left off")
		}
	}
	// A number given and its row deleted is not given again, nor one the edit log names.
	for _, c := range []struct {
		table, insert string
		above         int64
	}{
		{"tracks", `INSERT INTO tracks (title, created_at, updated_at) VALUES ('new', 2, 2)`, 9},
		{"assets", `INSERT INTO assets (sha256, size, format, codec, state, created_at) VALUES ('w' || random(), 1, 'flac', 'flac', 'verified', 2)`, 2},
		{"albums", `INSERT INTO albums (title, created_at, updated_at) VALUES ('C', 2, 2)`, 1},
		{"playlists", `INSERT INTO playlists (name, created_at, updated_at) VALUES ('r', 2, 2)`, 1},
		{"album_entries", `INSERT INTO album_entries (album_id, track_id, asset_id, track_no, created_at) VALUES (1, 1, 1, abs(random() % 1000) + 1, 2)`, 7},
		{"playlist_items", `INSERT INTO playlist_items (playlist_id, pos, track_id, added_at) VALUES (1, 1, 1, 2)`, 1},
	} {
		last := c.above
		for range 2 {
			r, err := d.ExecContext(ctx, c.insert)
			if err != nil {
				t.Fatalf("%s: %v", c.insert, err)
			}
			id, _ := r.LastInsertId()
			if id <= last {
				t.Errorf("%s: number %d given again (more than %d expected)", c.table, id, last)
			}
			if _, err := d.ExecContext(ctx, `DELETE FROM `+c.table+` WHERE id = ?`, id); err != nil {
				t.Fatal(err)
			}
			last = id
		}
	}
	// What refers to them still does: removing a song takes its favorite and items with it.
	if _, err := d.ExecContext(ctx, `DELETE FROM album_entries WHERE track_id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(ctx, `DELETE FROM tracks WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if n := count(d, `SELECT count(*) FROM favorite_tracks`) + count(d, `SELECT count(*) FROM playlist_items WHERE track_id = 1`); n != 0 {
		t.Errorf("%d rows left referring to a song removed", n)
	}
	if _, err := d.ExecContext(ctx, `INSERT INTO track_assets (track_id, asset_id) VALUES (99, 1)`); err == nil {
		t.Error("a song that is not there referred to")
	}
}

// The songs filed spoken only by a radio in their file's name (a radio version, a title with the
// word) go back to music; a drama, a radio show's folder or album, a genre, the user's own choice,
// a file not known, and a name without radio keep spoken.
func TestRadioVersions(t *testing.T) {
	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "db.sqlite")
	d, err := OpenVersion(ctx, p, 53)
	if err != nil {
		t.Fatal(err)
	}
	info := func(genre, album string) string {
		return `{"tags":{"genre":"` + genre + `","album":"` + album + `"}}`
	}
	cases := []struct {
		kind, rel string
		info      any
		edited    bool
		want      string
	}{
		{"spoken", "Harbor Unit/Night Ferry (FLAC)/02 Night Ferry (Radio Version).flac", info("Hip Hop", "Night Ferry"), false, "music"},
		{"spoken", "OST 3/05 - Radio Lullaby.flac", info("Soundtrack", "Deep Sea Original Soundtrack 3"), false, "music"},
		{"spoken", "03 ラジオ.flac", info("", ""), false, "music"},
		{"spoken", "Character CD Vol.3/03 Original Drama 'Village Radio'.flac", info("Anime", "Character CD Vol.3"), false, "spoken"},
		{"spoken", "Night Owl Radio 1/CD 1/01 Radio.flac", info("", "x"), false, "spoken"},
		{"spoken", "x/01 Radio.flac", info("", "Night Owl Radio 1"), false, "spoken"},
		{"spoken", "x/01 Radio.flac", info("Drama", "x"), false, "spoken"},
		{"spoken", "x/02 Song (Radio Version).flac", info("", "x"), true, "spoken"},
		{"spoken", "x/02 Song (Radio Version).flac", nil, false, "spoken"},
		{"spoken", "x/02 Episode 1.flac", info("", "x"), false, "spoken"},
		{"music", "x/02 Song (Radio Version).flac", info("", "x"), false, "music"},
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO import_batches (id, kind, state, created_at) VALUES (1, 'local', 'done', 1)`)
	exec(`INSERT INTO edit_groups (id, source, created_at) VALUES (1, 'user', 1)`)
	for i, c := range cases {
		exec(`INSERT INTO tracks (id, title, kind, created_at, updated_at) VALUES (?, 'x', ?, 1, 1)`, i+1, c.kind)
		exec(`INSERT INTO import_items (batch_id, local_path, rel_path, state, info, track_id, updated_at) VALUES (1, '', ?, 'published', ?, ?, 1)`,
			c.rel, c.info, i+1)
		if c.edited {
			exec(`INSERT INTO edits (group_id, target, target_id, field, old_value, new_value) VALUES (1, 'track', ?, 'kind', 'music', 'spoken')`, i+1)
		}
	}
	// a song from no import known keeps what it is
	exec(`INSERT INTO tracks (id, title, kind, created_at, updated_at) VALUES (99, 'Song (Radio Version)', 'spoken', 1, 1)`)
	d.Close()

	if d, err = Open(ctx, p); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for i, c := range cases {
		var kind string
		if err := d.QueryRowContext(ctx, `SELECT kind FROM tracks WHERE id = ?`, i+1).Scan(&kind); err != nil {
			t.Fatal(err)
		}
		if kind != c.want {
			t.Errorf("%s (%v, edited %v): %s, want %s", c.rel, c.info, c.edited, kind, c.want)
		}
	}
	var kind string
	if d.QueryRowContext(ctx, `SELECT kind FROM tracks WHERE id = 99`).Scan(&kind); kind != "spoken" {
		t.Errorf("no import: %s", kind)
	}
}

// The import records of songs put on an album of their folder name their entries (0056), of songs
// added to an album by hand not; and a deleted song's number is not given again while its listening
// is kept.
func TestFolderEntries(t *testing.T) {
	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "db.sqlite")
	d, err := OpenVersion(ctx, p, 52)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO tracks (id, title, created_at, updated_at) VALUES (1, 'folder', 1, 1), (2, 'by hand', 1, 1), (3, 'tagged', 1, 1), (4, 'deleted', 1, 1)`,
		`INSERT INTO assets (id, sha256, size, format, codec, file_ref, state, created_at) VALUES
			(1, 'x', 1, 'flac', 'flac', 'r1', 'verified', 1), (2, 'y', 1, 'flac', 'flac', 'r2', 'verified', 1), (3, 'z', 1, 'flac', 'flac', 'r3', 'verified', 1)`,
		`INSERT INTO albums (id, title, created_at, updated_at) VALUES (1, 'A', 1, 1)`,
		`INSERT INTO album_entries (id, album_id, track_id, asset_id, created_at, origin) VALUES (1, 1, 1, 1, 1, 'A'), (2, 1, 2, 2, 1, NULL), (3, 1, 3, 3, 1, 'A')`,
		`INSERT INTO import_batches (id, kind, source, state, created_at) VALUES (1, 'local', '', 'done', 1)`,
		`INSERT INTO import_items (id, batch_id, local_path, rel_path, state, track_id, asset_id, entry_id, updated_at) VALUES
			(1, 1, '', 'a', 'published', 1, 1, NULL, 1), (2, 1, '', 'b', 'published', 2, 2, NULL, 1), (3, 1, '', 'c', 'published', 3, 3, 3, 1),
			(4, 1, '', 'd', 'duplicate', 1, 1, NULL, 1), (5, 1, '', 'e', 'published', 3, 3, NULL, 1)`,
		`INSERT INTO listening (bucket, track_id, ms, counted) VALUES (0, 4, 60000, 1)`,
		`DELETE FROM tracks WHERE id = 4`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	d.Close()
	if d, err = Open(ctx, p); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var got string
	if err := d.QueryRowContext(ctx, `SELECT group_concat(coalesce(entry_id, 0), ' ') FROM (SELECT entry_id FROM import_items ORDER BY id)`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "1 0 3 0 0" {
		t.Errorf("entries named: %s", got)
	}
	r, err := d.ExecContext(ctx, `INSERT INTO tracks (title, created_at, updated_at) VALUES ('new', 1, 1)`)
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := r.LastInsertId(); id != 5 {
		t.Errorf("the new song is %d, the deleted one was 4", id)
	}
}

// A test binary copies one database the migrations made for each new one: each is the latest
// schema, and its own.
func TestFromTemplate(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	var dbs []*sql.DB
	for _, name := range []string{"a.sqlite", "b.sqlite"} {
		d, err := Open(ctx, filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		dbs = append(dbs, d)
	}
	if template.data == nil {
		t.Fatal("no template")
	}
	for _, d := range dbs {
		var v int
		if err := d.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&v); err != nil || v != Latest() {
			t.Fatalf("schema %d, %v", v, err)
		}
	}
	if err := SetSetting(ctx, dbs[0], "only_a", "1"); err != nil {
		t.Fatal(err)
	}
	if v, err := GetSetting(ctx, dbs[1], "only_a"); err != nil || v != "" {
		t.Fatalf("shared: %q %v", v, err)
	}
	if st, err := os.Stat(filepath.Join(dir, "a.sqlite")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", st, err)
	}
}

// Logins that had ended 90 days after they were made stay ended now that use renews them, and those
// still good or renewed since are kept.
func TestEndedLoginsStayEnded(t *testing.T) {
	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "db.sqlite")
	d, err := OpenVersion(ctx, p, 64)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, created_at) VALUES (1, 'admin', 'x', 1)`); err != nil {
		t.Fatal(err)
	}
	const day = 24 * 3600 * 1000
	for i, c := range []struct {
		name       string
		made, used int64 // days ago
	}{{"ended", 100, 20}, {"in use", 89, 0}, {"renewed since", 100, 5}, {"unused", 200, 199}} {
		if _, err := d.ExecContext(ctx, `INSERT INTO sessions (user_id, token_hash, name, created_at, last_used_at) VALUES (1, ?, ?, ?, ?)`,
			[]byte{byte(i)}, c.name, Now()-c.made*day, Now()-c.used*day); err != nil {
			t.Fatal(err)
		}
	}
	d.Close()
	if d, err = Open(ctx, p); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var kept string
	if err := d.QueryRowContext(ctx, `SELECT group_concat(name, ', ' ORDER BY id) FROM sessions`).Scan(&kept); err != nil || kept != "in use, renewed since" {
		t.Errorf("kept %q %v", kept, err)
	}
}
