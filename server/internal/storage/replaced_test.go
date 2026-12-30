package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/gdrive"
	"github.com/HHim8826/kanade/server/internal/storage/storagetest"
)

// owe writes that ref is owed to the trash, with what it was.
func owe(t *testing.T, s *Set, ref string, size int64, sha string, at time.Time) {
	t.Helper()
	if _, err := s.DB.Exec(`INSERT INTO file_trash (file_id, created_at, size, sha256, kept_at) VALUES (?1, 0, ?2, ?3, ?4)
		ON CONFLICT (file_id) DO UPDATE SET size = ?2, sha256 = ?3, kept_at = ?4`, ref, size, sha, at.UnixMilli()); err != nil {
		t.Fatal(err)
	}
}

// A song deleted whose file another has taken the place of (its own gone, or written over): the
// other stays where it is, whether of another size or as long, put there before the deletion or
// while the move was owed. The library's own file goes, as does one kept without its SHA-256
// written, once read (review #322).
func TestTrashLeavesAnotherFile(t *testing.T) {
	ctx := context.Background()
	const key = "library/Artist/Album/01 Song.flac"
	fake := storagetest.NewS3(t)
	for _, kind := range []string{KindLocal, KindS3} {
		t.Run(kind, func(t *testing.T) {
			s, data := newSet(t)
			root := t.TempDir()
			full := filepath.Join(root, key)
			// put has another program write the file; there says what is in it ("" none).
			put := func(body string) { file(t, root, key, body) }
			there := func() string { b, _ := os.ReadFile(full); return string(b) }
			remove := func() { os.Remove(full) }
			if kind == KindLocal {
				addLocal(t, s, root, Managed)
			} else {
				if _, err := addBucket(t, s, fake, "kanade", Managed, fake.SecretKey); err != nil {
					t.Fatal(err)
				}
				put = func(body string) { fake.Put("kanade/"+key, []byte(body)) }
				there = func() string {
					if o := fake.Object("kanade/" + key); o != nil {
						return string(o.Data)
					}
					return ""
				}
				remove = func() { fake.Remove("kanade/" + key) }
			}
			dest, err := s.Destination(ctx, "1")
			if err != nil {
				t.Fatal(err)
			}
			p, sha := file(t, data, "a.flac", "the library's")
			keep := func() string {
				t.Helper()
				remove()
				ref, err := dest.Put(ctx, PutFile{Path: p, Dir: "library/Artist/Album", Name: "01 Song.flac", Size: 13, SHA256: sha})
				if err != nil {
					t.Fatal(err)
				}
				owe(t, s, ref, 13, sha, time.Now())
				time.Sleep(20 * time.Millisecond) // a file system's clock ticks every few milliseconds
				return ref
			}
			ref := keep()
			for _, other := range []string{"another, longer song", "another one's"} {
				put(other)
				for range 2 { // tried again, the same
					if err := s.Trash(ctx, ref); !errors.Is(err, ErrReplaced) || there() != other {
						t.Fatalf("%q in its place: %v, there now %q", other, err, there())
					}
				}
			}
			remove()
			if err := s.Trash(ctx, ref); err != nil {
				t.Fatalf("gone already: %v", err)
			}
			keep()
			if err := s.Trash(ctx, ref); err != nil || there() != "" {
				t.Fatalf("its own: %v, there %q", err, there())
			}
			put("the library's") // as kept, by another program: no SHA-256 written with it
			if err := s.Trash(ctx, ref); err != nil || there() != "" {
				t.Fatalf("its own, read: %v, there %q", err, there())
			}
		})
	}
}

// Another tool writing in the bucket while a file goes to the trash: what it wrote stays, whether it
// came before the copy, between the copy and the delete, or (where the service minds the delete's
// condition) as the delete came; and it stays when the move is tried again (review #341).
func TestTrashLeavesWhatCameMeanwhile(t *testing.T) {
	ctx := context.Background()
	const key = "library/Artist/Album/01 Song.flac"
	for _, conditions := range []string{"", "ignored", "refused"} {
		for _, at := range []string{"never", "PUT copy", "HEAD", "DELETE"} {
			for _, other := range []string{"another, longer song", "another one's"} {
				if at == "DELETE" && conditions != "" {
					continue // nothing tells it then
				}
				t.Run(fmt.Sprintf("%s/%s/%d", conditions, at, len(other)), func(t *testing.T) {
					s, data := newSet(t)
					fake := storagetest.NewS3(t)
					fake.Conditions = conditions
					if _, err := addBucket(t, s, fake, "kanade", Managed, fake.SecretKey); err != nil {
						t.Fatal(err)
					}
					dest, err := s.Destination(ctx, "1")
					if err != nil {
						t.Fatal(err)
					}
					p, sha := file(t, data, "a.flac", "the library's")
					ref, err := dest.Put(ctx, PutFile{Path: p, Dir: "library/Artist/Album", Name: "01 Song.flac", Size: 13, SHA256: sha})
					if err != nil {
						t.Fatal(err)
					}
					owe(t, s, ref, 13, sha, time.Now())
					copied, written := false, false
					fake.Fail = func(r *http.Request) int {
						kind := r.Method
						if r.Header.Get("X-Amz-Copy-Source") != "" {
							kind = "PUT copy"
						}
						if kind == at && !written && (kind == "PUT copy" || copied) {
							written = true
							fake.Put("kanade/"+key, []byte(other))
						}
						copied = copied || kind == "PUT copy"
						return 0
					}
					if at == "never" {
						if err := s.Trash(ctx, ref); err != nil || fake.Object("kanade/"+key) != nil {
							t.Fatalf("its own: %v, still there %v", err, fake.Object("kanade/"+key) != nil)
						}
						return
					}
					for range 2 {
						if err := s.Trash(ctx, ref); !errors.Is(err, ErrReplaced) {
							t.Fatalf("another written there: %v", err)
						}
						if o := fake.Object("kanade/" + key); !written || o == nil || string(o.Data) != other {
							t.Fatalf("what was written there is gone (%v)", written)
						}
					}
					if at == "PUT copy" && conditions != "" {
						return // the copy made is the other's, and does no harm
					}
					var kept []string
					for _, n := range fake.Names() {
						if strings.Contains(n, trashDir) {
							kept = append(kept, string(fake.Object(n).Data))
						}
					}
					if want := map[bool]int{true: 0, false: 1}[at == "PUT copy"]; len(kept) != want || want == 1 && kept[0] != "the library's" {
						t.Fatalf("in the trash: %q", kept)
					}
				})
			}
		}
	}
}

// A folder's file not changed since the library kept it goes without being read; one written over or
// put in its place since is read, and stays when it is another, though it is as long and has the
// time of the one that was there (review #333).
func TestTrashReadsOnlyChanged(t *testing.T) {
	ctx := context.Background()
	s, data := newSet(t)
	root := t.TempDir()
	addLocal(t, s, root, Managed)
	dest, err := s.Destination(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	p, sha := file(t, data, "a.flac", "the library's")
	var full string
	// keep puts the file there, and says it is the library's; its SHA-256 is said to be as given, so
	// that reading it shows.
	keep := func(sha256 string, at func() time.Time) string {
		t.Helper()
		ref, err := dest.Put(ctx, PutFile{Path: p, Dir: "library/Band/Album", Name: "01 Song.flac", Size: 13, SHA256: sha})
		if err != nil {
			t.Fatal(err)
		}
		_, _, key, _ := Parse(ref)
		full = filepath.Join(root, filepath.FromSlash(key))
		time.Sleep(20 * time.Millisecond)
		owe(t, s, ref, 13, sha256, at())
		time.Sleep(20 * time.Millisecond)
		return ref
	}
	exists := func() bool { _, err := os.Lstat(full); return err == nil }
	other := strings.Repeat("0", 64) // not the file's: reading it finds another

	if err := s.Trash(ctx, keep(other, time.Now)); err != nil || exists() {
		t.Fatalf("not changed: %v, still there %v (it was read)", err, exists())
	}
	if err := s.Trash(ctx, keep(other, func() time.Time { return time.UnixMilli(0) })); !errors.Is(err, ErrReplaced) || !exists() {
		t.Fatalf("not known since when: %v (it was not read)", err)
	}
	os.Remove(full)

	for _, how := range []string{"written over", "put in its place"} {
		ref := keep(sha, time.Now)
		was, err := os.Stat(full)
		if err != nil {
			t.Fatal(err)
		}
		to := full
		if how == "put in its place" {
			to += ".new"
		}
		if err := os.WriteFile(to, []byte("another one's"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(to, was.ModTime(), was.ModTime()); err != nil { // as cp -p and rsync -t do
			t.Fatal(err)
		}
		if err := os.Rename(to, full); err != nil {
			t.Fatal(err)
		}
		if err := s.Trash(ctx, ref); !errors.Is(err, ErrReplaced) || !exists() {
			t.Fatalf("%s: %v, there %v", how, err, exists())
		}
		os.Remove(full)
	}
}

// The same in OneDrive, where a file written over keeps its ID: one not changed since the library
// kept it is not read (its size and time say it), one changed since is.
func TestTrashLeavesAnotherOneDriveFile(t *testing.T) {
	ctx := context.Background()
	g := fakeGraph(t)
	s, data := newSet(t)
	st := signIn(t, s, g, Managed)
	f, err := s.OneDriveMakeFolder(ctx, st.ID, "", "Kanade")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetFolder(ctx, st.ID, f.ID); err != nil {
		t.Fatal(err)
	}
	dest, err := s.Destination(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	p, sha := file(t, data, "a.flac", "the library's")
	ref, err := dest.Put(ctx, PutFile{Path: p, Dir: "library/A", Name: "01.flac", Size: 13, SHA256: sha})
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimPrefix(ref, "onedrive:1:")
	at := time.Now()
	for _, other := range []string{"another, longer song", "another one's"} {
		if g.Add("Kanade/library/A/01.flac", []byte(other)) != id {
			t.Fatal("written over under another ID")
		}
		owe(t, s, ref, 13, sha, at.Add(-time.Hour)) // kept an hour ago, written over since
		if err := s.Trash(ctx, ref); !errors.Is(err, ErrReplaced) || g.Get(id).Deleted {
			t.Fatalf("%q in its place: %v", other, err)
		}
	}
	g.Add("Kanade/library/A/01.flac", []byte("the library's"))
	owe(t, s, ref, 13, sha, at)
	reads := g.Requests["download"]
	if err := s.Trash(ctx, ref); err != nil || !g.Get(id).Deleted {
		t.Fatalf("its own: %v", err)
	}
	if n := g.Requests["download"] - reads; n != 0 {
		t.Fatalf("its own, not changed since, was read %d times", n)
	}
}

// checkedDrive is a Drive with one file, as GetFile tells of it.
type checkedDrive struct {
	Drive
	sha     string
	trashed int
}

func (d *checkedDrive) Trash(context.Context, string) error { d.trashed++; return nil }
func (d *checkedDrive) GetFile(context.Context, string, string) (gdrive.File, error) {
	if d.sha == "" {
		return gdrive.File{}, &gdrive.APIError{Status: http.StatusNotFound}
	}
	return gdrive.File{ID: "f", SHA256Checksum: d.sha}, nil
}

func TestTrashLeavesAnotherDriveFile(t *testing.T) {
	ctx := context.Background()
	s, _ := newSet(t)
	d := &checkedDrive{sha: "bb"}
	s.Drive = d
	owe(t, s, "drivefileid", 3, "aa", time.Now())
	if err := s.Trash(ctx, "drivefileid"); !errors.Is(err, ErrReplaced) || d.trashed != 0 {
		t.Fatalf("a new version of the file: %v, trashed %d", err, d.trashed)
	}
	d.sha = ""
	if err := s.Trash(ctx, "drivefileid"); err != nil || d.trashed != 0 {
		t.Fatalf("gone: %v, trashed %d", err, d.trashed)
	}
	d.sha = "AA"
	if err := s.Trash(ctx, "drivefileid"); err != nil || d.trashed != 1 {
		t.Fatalf("its own: %v, trashed %d", err, d.trashed)
	}
}

// Stores added at once see each other: of two for one place, or for a folder and one within it, one
// is added, whichever comes first (review #313).
func TestStoresAddedAtOnce(t *testing.T) {
	ctx := context.Background()
	fake := storagetest.NewS3(t)
	// Each connection is held until both have come, or a while: they would both be past their checks.
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond)
		fake.Config.Handler.ServeHTTP(w, r)
	}))
	defer slow.Close()
	for i, two := range [][2]string{{"music", "music"}, {"music", "music/album"}, {"music/album", "music"}} {
		s, _ := newSet(t)
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for j, mode := range []string{Source, Managed} {
			wg.Go(func() {
				cfg, _ := json.Marshal(S3Config{Endpoint: slow.URL, Bucket: fake.Bucket, Prefix: two[j]})
				sec, _ := json.Marshal(S3Secret{AccessKey: fake.AccessKey, SecretKey: fake.SecretKey})
				_, errs[j] = s.Add(ctx, NewStore{Kind: KindS3, Name: mode, Mode: mode, Config: cfg, Secret: sec})
			})
		}
		wg.Wait()
		stores, err := s.Stores(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var bad *ErrInvalid
		refused := errs[0]
		if refused == nil {
			refused = errs[1]
		}
		if len(stores) != 1 || (errs[0] == nil) == (errs[1] == nil) || !errors.As(refused, &bad) {
			t.Errorf("%d: %v added at once: %d stores, %v", i, two, len(stores), errs)
		}
		fake.Remove("music/.kanade-store")
		fake.Remove("music/album/.kanade-store")
	}
}
