package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/HHim8826/kanade/server/internal/auth"
	"github.com/HHim8826/kanade/server/internal/config"
	"github.com/HHim8826/kanade/server/internal/db"
)

// aria2c installed in tools/aria2/ of a checkout anywhere is found from there (review #10).
func TestDefaultAria2FindsToolsDir(t *testing.T) {
	repo := t.TempDir()
	bin := filepath.Join(repo, "tools", "aria2", "aria2c")
	os.MkdirAll(filepath.Dir(bin), 0o755)
	os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755)
	os.MkdirAll(filepath.Join(repo, "server"), 0o755)
	t.Setenv("KANADE_ARIA2", "")
	t.Setenv("PATH", "")
	t.Chdir(filepath.Join(repo, "server")) // like running ./bin/kanade from server/
	if got := defaultAria2(); got != bin {
		t.Fatalf("found %q, want %q", got, bin)
	}
	t.Setenv("KANADE_ARIA2", "/opt/aria2c")
	if got := defaultAria2(); got != "/opt/aria2c" {
		t.Fatalf("env ignored: %q", got)
	}
	t.Setenv("KANADE_ARIA2", "")
	t.Chdir(t.TempDir())
	if got := defaultAria2(); got != "" {
		t.Fatalf("found %q with none installed", got)
	}
}

// A backup is a whole copy of the database, made while it is open, private to the owner; an
// existing file is not overwritten.
func TestBackupCopiesTheDatabase(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{DataDir: filepath.Join(t.TempDir(), "data")}
	if err := cfg.Prepare(); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := auth.New(d).CreateUser(ctx, "admin", "correct horse battery", false); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "backup.sqlite")
	if err := backupCmd(ctx, cfg, []string{dst}); err != nil {
		t.Fatal(err)
	}
	if err := backupCmd(ctx, cfg, []string{dst}); err == nil {
		t.Fatal("overwrote an existing file")
	}
	if st, _ := os.Stat(dst); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
	b, err := db.Open(ctx, dst)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var n int
	if b.QueryRow(`SELECT count(*) FROM users`).Scan(&n); n != 1 {
		t.Fatalf("users in the copy: %d", n)
	}
}

// Where the library's music is, for the manage script (review #326): each place and how many songs.
func TestPlaces(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{DataDir: filepath.Join(t.TempDir(), "data")}
	if err := cfg.Prepare(); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`INSERT INTO stores (id, kind, name, mode, config, created_at) VALUES
		(1, 'local', 'My	disk', 'managed', '{"root":"/srv/music","mark":"x"}', 0), (2, 's3', 'R2', 'managed', '{"bucket":"b"}', 0)`); err != nil {
		t.Fatal(err)
	}
	for i, ref := range []string{"local:1:library/a.flac", "local:1:library/b.flac", "drivefile"} {
		if _, err := d.Exec(`INSERT INTO assets (sha256, size, format, codec, file_ref, state, created_at) VALUES (?, 1, 'flac', 'flac', ?, 'verified', 0)`,
			strconv.Itoa(i), ref); err != nil {
			t.Fatal(err)
		}
	}
	var out strings.Builder
	if err := placesCmd(ctx, cfg, &out); err != nil {
		t.Fatal(err)
	}
	if want := "drive\tmanaged\t1\tGoogle Drive\t\nlocal\tmanaged\t2\tMy disk\t/srv/music\ns3\tmanaged\t0\tR2\t\n"; out.String() != want {
		t.Fatalf("%q", out.String())
	}
}

// A copy that could not be made whole (here a damaged database; a disk with no room as well) is not
// left behind.
func TestBackupLeavesNoHalfCopy(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{DataDir: filepath.Join(t.TempDir(), "data")}
	if err := cfg.Prepare(); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`CREATE TABLE filler AS WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 400)
		SELECT i, hex(randomblob(4000)) AS x FROM n`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	b, err := os.ReadFile(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	for i := len(b) - 200<<10; i < len(b)-100<<10; i++ {
		b[i] = 0xAA
	}
	if err := os.WriteFile(cfg.DBPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := backupCmd(ctx, cfg, []string{filepath.Join(dir, "backup.sqlite")}); err == nil {
		t.Fatal("a damaged database was copied")
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}
