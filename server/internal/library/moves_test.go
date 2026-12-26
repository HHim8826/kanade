package library

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/storage"
)

// Relocate: the library reads a file elsewhere, the old copy owed to the trash after a while; a copy
// owed to the trash is the library's again; one of a file let go of meanwhile is owed instead; a
// Drive file that just went to the trash is refused, a store's key too when it went after the Put
// began (it may be the copy the Put found: review #243), not before (written anew); a store removed
// meanwhile is refused (review #236).
func TestRelocate(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	id := verifiedAsset(t, s, "aa")
	owed := func(ref string) (bool, int64) {
		var next int64
		err := s.db.QueryRow(`SELECT next_at FROM file_trash WHERE file_id = ? AND done_at = 0`, ref).Scan(&next)
		return err == nil, next
	}
	ref := func() (r string) {
		s.db.QueryRow(`SELECT file_ref FROM assets WHERE id = ?`, id).Scan(&r)
		return
	}
	s.db.Exec(`INSERT INTO stores (id, kind, name, mode, config, created_at) VALUES (1, 'local', 'A', 'managed', '{}', 0), (2, 's3', 'B', 'managed', '{}', 0)`)
	now := time.Now().UnixMilli()
	s.db.Exec(`INSERT INTO file_trash (file_id, created_at) VALUES ('local:1:a.flac', 0)`) // moved away before
	if moved, err := s.Relocate(ctx, "drive-aa", "local:1:a.flac", now, time.Hour); err != nil || !moved || ref() != "local:1:a.flac" {
		t.Fatalf("moved %v %v: at %s", moved, err, ref())
	}
	if o, next := owed("drive-aa"); !o || next < time.Now().Add(50*time.Minute).UnixMilli() {
		t.Fatalf("the old copy owed %v at %d", o, next)
	}
	if o, _ := owed("local:1:a.flac"); o {
		t.Fatal("the library's copy owed to the trash")
	}
	// Moved by another meanwhile: the copy just made goes.
	if moved, err := s.Relocate(ctx, "drive-aa", "s3:2:a.flac", now, 0); err != nil || moved {
		t.Fatalf("moved %v %v", moved, err)
	}
	if o, _ := owed("s3:2:a.flac"); !o {
		t.Fatal("the copy of a file let go of is not owed to the trash")
	}
	s.db.Exec(`INSERT INTO file_trash (file_id, created_at, done_at) VALUES ('drive-new', 0, ?1), ('s3:2:b.flac', 0, ?1)`, now)
	if _, err := s.Relocate(ctx, "local:1:a.flac", "drive-new", now+1, 0); !errors.Is(err, ErrInTrash) {
		t.Fatal(err)
	}
	// Went to the trash after the Put began: maybe the copy it found there.
	if _, err := s.Relocate(ctx, "local:1:a.flac", "s3:2:b.flac", now-1, 0); !errors.Is(err, ErrInTrash) || ref() != "local:1:a.flac" {
		t.Fatalf("to a store's key that went to the trash as it was kept: %v, at %s", err, ref())
	}
	if moved, err := s.Relocate(ctx, "local:1:a.flac", "s3:2:b.flac", now+1, 0); err != nil || !moved || ref() != "s3:2:b.flac" {
		t.Fatalf("to a store's key that went to the trash before: %v %v", moved, err)
	}
	if o, _ := owed("s3:2:b.flac"); o {
		t.Fatal("the library's copy owed to the trash")
	}
	s.db.Exec(`DELETE FROM stores WHERE id = 1`)
	if _, err := s.Relocate(ctx, "s3:2:b.flac", "local:1:b.flac", now, 0); !errors.Is(err, ErrStoreGone) || ref() != "s3:2:b.flac" {
		t.Fatalf("to a store removed meanwhile: %v, at %s", err, ref())
	}
	if o, _ := owed("s3:2:b.flac"); o {
		t.Fatal("a file not moved owed to the trash")
	}
}

// A source's file says the version its scan saw with the library's content, so a start read ahead
// can be checked to be of it (review #284); a file elsewhere says none.
func TestSourceVersion(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	s.db.Exec(`INSERT INTO stores (id, kind, name, mode, config, created_at) VALUES (3, 's3', 'B', 'source', '{}', 0)`)
	s.db.Exec(`INSERT INTO source_files (store_id, key, path, size, version, sha256, state, seen_at) VALUES
		(3, 'a.flac', 'a.flac', 10, 'etag-a', 'sha-a', 'imported', 0), (3, 'b.flac', 'b.flac', 10, 'etag-b2', '', 'queued', 0)`)
	for _, c := range []struct {
		ref, sha, version string
		changed           bool
	}{
		{"s3:3:a.flac", "sha-a", "etag-a", false},
		{"s3:3:b.flac", "sha-b", "", true}, // other content seen there, not read yet
		{"s3:3:c.flac", "sha-c", "", false},
		{"driveid", "sha-d", "", false},
		{"s3:9:a.flac", "sha-a", "", false}, // a managed location's
	} {
		v, changed, err := s.SourceVersion(ctx, c.ref, c.sha)
		if err != nil || v != c.version || changed != c.changed {
			t.Errorf("%s: %q, changed %v, %v", c.ref, v, changed, err)
		}
	}
}

// A deletion writes with the debt what each file was while the library kept it; a file found to be
// another is owed no more, and is not tried again (review #322).
func TestTrashOfAnotherFile(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	r := publish(t, s, "aa", EntryInput{Title: "One", Album: "A", AlbumArtist: "X", TrackNo: 1})
	s.db.Exec(`UPDATE assets SET size = 42, verified_at = 7`)
	files, err := s.DeleteTrack(ctx, r.TrackID)
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	var k storage.Kept
	s.db.QueryRow(`SELECT size, sha256, kept_at FROM file_trash WHERE file_id = ? AND done_at = 0`, files[0]).Scan(&k.Size, &k.SHA256, &k.At)
	if k != (storage.Kept{Size: 42, SHA256: "aa", At: 7}) {
		t.Fatalf("owed as %+v", k)
	}
	if out, err := s.TrashFile(ctx, files[0], func(context.Context, string) error { return fmt.Errorf("A: %w", storage.ErrReplaced) }); err != nil || out != TrashReplaced {
		t.Fatalf("another file there: %d %v", out, err)
	}
	if out, err := s.TrashFile(ctx, files[0], func(context.Context, string) error { t.Fatal("tried again"); return nil }); err != nil || out != TrashSkipped {
		t.Fatalf("again: %d %v", out, err)
	}
}
