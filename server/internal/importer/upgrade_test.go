package importer

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/library"
)

// toVersion22 takes a database back to how migration 22 left it, the data as the importer of then
// wrote it: the tables and columns later migrations added are dropped (whatever they are, by a
// database migrated up to 22 alone), and the plans lose their derived marks.
func toVersion22(t *testing.T, d *sql.DB) {
	t.Helper()
	ctx := context.Background()
	ref, err := db.OpenVersion(ctx, filepath.Join(t.TempDir(), "v22.sqlite"), 22)
	if err != nil {
		t.Fatal(err)
	}
	defer ref.Close()
	columns := func(q interface {
		QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	}) map[string]map[string]bool {
		out := map[string]map[string]bool{}
		rows, err := q.QueryContext(ctx, `SELECT m.name, p.name FROM sqlite_master m, pragma_table_info(m.name) p
			WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%'`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var table, col string
			rows.Scan(&table, &col)
			if out[table] == nil {
				out[table] = map[string]bool{}
			}
			out[table][col] = true
		}
		return out
	}
	then := columns(ref)
	indexes := func(q interface {
		QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	}) map[string]bool {
		out := map[string]bool{}
		rows, err := q.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'index' AND sql IS NOT NULL`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			rows.Scan(&name)
			out[name] = true
		}
		return out
	}
	thenIndexes := indexes(ref)
	conn, err := d.Conn(ctx) // one connection, so foreign keys stay off while tables go
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`PRAGMA foreign_keys = OFF`)
	exec(`DROP TRIGGER lyric_index_stale`)                              // migration 59's: tables go one at a time
	for _, index := range []string{"ref", "later", "group", "folder"} { // migration 61's: so do columns
		exec(`DROP INDEX import_items_` + index)
	}
	// Folded into credits by migration 49: back as it was, from the credits that came of it.
	exec(`CREATE TABLE track_artists (
		track_id  INTEGER NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
		artist_id INTEGER NOT NULL REFERENCES artists (id),
		PRIMARY KEY (track_id, artist_id)) STRICT`)
	exec(`CREATE INDEX track_artists_artist ON track_artists (artist_id)`)
	exec(`INSERT OR IGNORE INTO track_artists SELECT track_id, artist_id FROM credits WHERE role = 'artist'`)
	for _, q := range []string{ // renamed by migration 39: the old names first
		`ALTER TABLE assets RENAME COLUMN file_ref TO drive_file_id`,
		`ALTER TABLE covers RENAME COLUMN file_ref TO drive_file_id`,
		`ALTER TABLE sidecars RENAME COLUMN file_ref TO drive_file_id`,
		`ALTER TABLE file_trash RENAME TO drive_trash`,
		`ALTER TABLE upload_sessions RENAME COLUMN session TO session_uri`,
		`ALTER TABLE upload_sessions RENAME TO drive_uploads`,
	} {
		exec(q)
	}
	for table, cols := range columns(conn) {
		if then[table] == nil {
			exec(`DROP TABLE "` + table + `"`)
			continue
		}
		for col := range cols {
			if !then[table][col] {
				exec(`ALTER TABLE "` + table + `" DROP COLUMN "` + col + `"`)
			}
		}
	}
	for name := range indexes(conn) {
		if !thenIndexes[name] {
			exec(`DROP INDEX "` + name + `"`)
		}
	}
	exec(`UPDATE import_items SET plan = json_remove(plan, '$.derived_artist', '$.tagged.Derived', '$.anchor.Derived', '$.folders')
		WHERE plan IS NOT NULL`)
	exec(`DELETE FROM schema_migrations WHERE version > 22`)
	exec(`PRAGMA foreign_keys = ON`)
}

// A database from before album_scopes keeps telling an album artist worked out from the songs from
// one a tag named: the next round of the same download joins the album, as it does for data the
// current importer wrote (review #85).
func TestUpgradeKeepsDerivedAlbumArtist(t *testing.T) {
	type song struct{ artist, albumArtist string }
	for _, tc := range []struct {
		name         string
		first, later song
		want         []string
	}{
		{"worked out, a tag later", song{"A", ""}, song{"B", "Ensemble"}, []string{"Collection | Ensemble | 2"}},
		{"worked out, another artist later", song{"A", ""}, song{"B", ""}, []string{"Collection | Various Artists | 2"}},
		{"named by a tag", song{"A", "Ensemble"}, song{"B", ""}, []string{"Collection | Ensemble | 2"}},
		{"named, another named later", song{"A", "Ensemble"}, song{"B", "Other"},
			[]string{"Collection | Ensemble | 1", "Collection | Other | 1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "db.sqlite")
			d, err := db.Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			fd := &fakeDrive{files: map[string][]byte{}}
			im := New(d, library.New(d), fd, t.TempDir(), log)
			root := t.TempDir()
			mp3 := func(n int, s song) string {
				frames := map[string]string{"TIT2": fmt.Sprint("Song ", n), "TPE1": s.artist, "TALB": "Collection", "TRCK": fmt.Sprint(n)}
				if s.albumArtist != "" {
					frames["TPE2"] = s.albumArtist
				}
				p := filepath.Join(root, "Collection", fmt.Sprintf("%02d.mp3", n))
				taggedMP3(t, p, frames)
				return p
			}
			b, _, err := im.CreateBatchFiles(ctx, "download", "Box", root, []string{mp3(1, tc.first)}, false)
			if err != nil {
				t.Fatal(err)
			}
			runUntilDone(t, im, b)
			if _, err := d.Exec(`INSERT INTO downloads (source, name, state, dir, files, import_batch_id, created_at, updated_at)
				VALUES ('magnet:', 'Box', 'downloading', ?, json_array(json_object('index', 1, 'path', 'Collection/01.mp3', 'batch', ?)), ?, 0, 0)`,
				root, b, b); err != nil {
				t.Fatal(err)
			}
			toVersion22(t, d)
			d.Close()

			if d, err = db.Open(ctx, path); err != nil { // migrations 23 on
				t.Fatal(err)
			}
			defer d.Close()
			var derived bool
			if err := d.QueryRow(`SELECT derived FROM album_scopes`).Scan(&derived); err != nil {
				t.Fatal(err)
			}
			if derived != (tc.first.albumArtist == "") {
				t.Fatalf("upgraded scope derived=%v", derived)
			}
			im = New(d, library.New(d), fd, t.TempDir(), log)
			b, _, err = im.CreateBatchFiles(ctx, "download", "Box", root, []string{mp3(2, tc.later)}, false)
			if err != nil {
				t.Fatal(err)
			}
			runUntilDone(t, im, b)
			if got := albumsNow(t, im); fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Fatalf("after the next round: %v, want %v", got, tc.want)
			}
		})
	}
}
