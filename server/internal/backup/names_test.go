package backup

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/storage"
)

// playlists is what a copy holds of the playlists' names.
func playlists(t *testing.T, copied []byte) []string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "copy.sqlite")
	if err := os.WriteFile(p, copied, 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := sql.Open("sqlite", "file:"+p+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	rows, err := d.Query(`SELECT name FROM playlists ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		rows.Scan(&v)
		out = append(out, v)
	}
	return out
}

// Copies made one right after the other, in one second: each has a name of its own, the one said to
// be the last holds what was last written, and the older ones go first (review #349).
func TestCopiesInOneSecond(t *testing.T) {
	ctx := context.Background()
	for _, where := range []string{"folder", "drive"} {
		t.Run(where, func(t *testing.T) {
			s, fd, _ := setup(t)
			s.Keep = 3
			root := t.TempDir()
			// read is what is kept under a name now ("": nothing).
			read := func(name string) []byte {
				b, _ := os.ReadFile(filepath.Join(root, Folder, name))
				return b
			}
			if where == "drive" {
				read = func(name string) []byte {
					for id, f := range fd.files {
						if f.Name == name && !f.Trashed {
							return fd.data[id]
						}
					}
					return nil
				}
			} else {
				set := &storage.Set{DB: s.DB, DataDir: t.TempDir()}
				s.Places = set
				cfg, _ := json.Marshal(map[string]string{"root": root})
				st, err := set.Add(ctx, storage.NewStore{Kind: storage.KindLocal, Name: "NAS", Mode: storage.Managed, Config: cfg})
				if err != nil {
					t.Fatal(err)
				}
				if err := s.SetPlace(ctx, fmt.Sprint(st.ID)); err != nil {
					t.Fatal(err)
				}
			}
			var names, want []string
			for i := range 6 {
				want = append(want, fmt.Sprint("Checkpoint ", i+1))
				if _, err := s.DB.Exec(`INSERT INTO playlists (name, description, created_at, updated_at) VALUES (?, '', 1, 1)`, want[i]); err != nil {
					t.Fatal(err)
				}
				if err := s.Now(ctx); err != nil {
					t.Fatal(err)
				}
				st := s.State(ctx)
				if slices.Contains(names, st.Name) || st.Kept != min(i+1, 3) {
					t.Fatalf("copy %d: %+v after %v", i+1, st, names)
				}
				names = append(names, st.Name)
				if got := playlists(t, read(st.Name)); !slices.Equal(got, want) {
					t.Fatalf("copy %d (%s) holds %v", i+1, st.Name, got)
				}
			}
			for i, n := range names {
				if kept := len(read(n)) > 0; kept != (i >= 3) {
					t.Fatalf("copy %d of 6 kept: %v", i+1, kept)
				}
			}
		})
	}
}

// A place that has a file of the copy's name already gives the copy a name of its own: that is the
// one said, and of two of one second the later one stays (review #349).
func TestCopyBesideItsName(t *testing.T) {
	ctx := context.Background()
	s, _, _ := setup(t)
	s.Keep = 1
	set := &storage.Set{DB: s.DB, DataDir: t.TempDir()}
	s.Places = set
	root := t.TempDir()
	cfg, _ := json.Marshal(map[string]string{"root": root})
	st, err := set.Add(ctx, storage.NewStore{Kind: storage.KindLocal, Name: "NAS", Mode: storage.Managed, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetPlace(ctx, fmt.Sprint(st.ID)); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(root, Folder), 0o700)
	now := time.Now().UTC()
	for i := range 120 { // another server's, of the coming two minutes
		os.WriteFile(filepath.Join(root, Folder, prefix+now.Add(time.Duration(i)*time.Second).Format(nameTime)+suffix), []byte("another's"), 0o600)
	}
	if err := s.Now(ctx); err != nil {
		t.Fatal(err)
	}
	name := s.State(ctx).Name
	if at, n, ok := madeAt(name); !ok || n != 2 {
		t.Fatalf("said to be %q (%s %d)", name, at, n)
	}
	b, err := os.ReadFile(filepath.Join(root, Folder, name))
	if err != nil || !bytes.HasPrefix(b, []byte("SQLite format 3")) {
		t.Fatalf("%s: %v", name, err)
	}
	if left, _ := os.ReadDir(filepath.Join(root, Folder)); len(left) != 1 {
		t.Fatalf("%d kept", len(left))
	}
}

// Files a person put in Drive's backups folder stay, and take no copy's place, though named much
// like one (review #346).
func TestRotateLeavesOthersInDrive(t *testing.T) {
	ctx := context.Background()
	s, fd, _ := setup(t)
	for i := range 13 {
		fd.add(fmt.Sprintf("kanade-db-202501%02d-000000.sqlite", i+1))
	}
	mine := []string{"kanade-db-before-upgrade.sqlite", "kanade-db-20241201-000000-manual.sqlite", "notes.sqlite"}
	for _, n := range mine {
		fd.add(n)
	}
	for i := range 2 { // the 14th copy, then one too many
		if err := s.Now(ctx); err != nil {
			t.Fatal(err)
		}
		var trashed []string
		for _, f := range fd.files {
			if f.Trashed {
				trashed = append(trashed, f.Name)
			}
		}
		if st := s.State(ctx); st.Kept != 14 || len(trashed) != i || i == 1 && trashed[0] != "kanade-db-20250101-000000.sqlite" {
			t.Fatalf("after %d: %d kept, in the trash %v", i+1, st.Kept, trashed)
		}
	}
}

func TestCopyNames(t *testing.T) {
	now := time.Date(2026, 5, 4, 3, 0, 0, 5e8, time.UTC)
	name := func(at string) string { return prefix + at + suffix }
	for _, c := range []struct{ last, want string }{
		{"", "20260504-030000"},
		{"old", "20260504-030000"},
		{name("20260504-025959"), "20260504-030000"},
		{name("20260504-030000"), "20260504-030001"},
		{name("20260504-030007 (2)"), "20260504-030008"},
		{name("20260601-000000"), "20260504-030000"}, // the clock was ahead
	} {
		if got := stamp(now, c.last).Format(nameTime); got != c.want {
			t.Errorf("after %q: %s, want %s", c.last, got, c.want)
		}
	}
	first, second, tenth := name("20260504-030000"), name("20260504-030000 (2)"), name("20260504-030000 (10)")
	if !newer(second, first, now) || newer(first, second, now) || !newer(tenth, second, now) || newer(first, first, now) {
		t.Error("two of one second are not in the order made")
	}
}
