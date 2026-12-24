package storage

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/storage/storagetest"
)

func managedOneDrive(t *testing.T) (*storagetest.Graph, string, Dest) {
	t.Helper()
	ctx := context.Background()
	g := fakeGraph(t)
	odChunk = 10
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
	return g, data, dest
}

// A folder made on OneDrive and deleted there is made again for the next file, not looked for by the
// number it had until a restart.
func TestOneDriveFolderDeleted(t *testing.T) {
	ctx := context.Background()
	g, data, dest := managedOneDrive(t)
	put := func(name, content string) error {
		p, sha := file(t, data, name, content)
		_, err := dest.Put(ctx, PutFile{Path: p, Dir: "library/X/Y", Name: name, Size: int64(len(content)), SHA256: sha})
		return err
	}
	if err := put("01.flac", "fLaC-small"); err != nil {
		t.Fatal(err)
	}
	for i, at := range []string{"Kanade/library/X/Y", "Kanade/library/X"} {
		id := g.Find(at).ID
		g.Delete(id)
		g.Fail = func(r *http.Request) int {
			if strings.Contains(r.URL.EscapedPath(), "/items/"+url.PathEscape(id)) || strings.Contains(r.URL.Path, "/items/"+id) {
				return http.StatusNotFound // as Graph answers for one in the recycle bin
			}
			return 0
		}
		if err := put([]string{"02.flac", "03.flac"}[i], "fLaC-other"); err != nil {
			t.Errorf("%s deleted: %v", at, err)
		}
	}
}

// A full OneDrive (507) is said to be full, not busy, and not asked again and again.
func TestOneDriveFull(t *testing.T) {
	ctx := context.Background()
	g, data, dest := managedOneDrive(t)
	p, sha := file(t, data, "a.flac", "fLaC-small")
	for _, where := range []string{"createUploadSession", "/upload/"} {
		asked := 0
		g.Fail = func(r *http.Request) int {
			if strings.Contains(r.URL.Path, where) && r.Method != http.MethodGet {
				asked++
				return http.StatusInsufficientStorage
			}
			return 0
		}
		_, err := dest.Put(ctx, PutFile{Path: p, Dir: "library/X/Y", Name: "01.flac", Size: 10, SHA256: sha})
		if !errors.Is(err, ErrNoRoom) || errors.Is(err, ErrOffline) || asked != 1 {
			t.Errorf("507 at %s: %v, asked %d times", where, err, asked)
		}
	}
}

// An upload cut off whose name another file took meanwhile is sent again under a free one.
func TestOneDriveNameTakenMeanwhile(t *testing.T) {
	ctx := context.Background()
	g, data, dest := managedOneDrive(t)
	content := strings.Repeat("0123456789", 5) + "end"
	p, sha := file(t, data, "c.flac", content)
	cut := false
	g.Fail = func(r *http.Request) int {
		if r.Method == http.MethodPut && strings.HasPrefix(r.Header.Get("Content-Range"), "bytes 20-") && !cut {
			cut = true
			return http.StatusBadRequest
		}
		return 0
	}
	f := PutFile{Path: p, Dir: "library/X/Y", Name: "01.flac", Size: int64(len(content)), SHA256: sha, Sessions: &testSessions{}}
	if _, err := dest.Put(ctx, f); err == nil {
		t.Fatal("not cut off")
	}
	p2, sha2 := file(t, data, "b.flac", "fLaC-other")
	other, err := dest.Put(ctx, PutFile{Path: p2, Dir: "library/X/Y", Name: "01.flac", Size: 10, SHA256: sha2})
	if err != nil {
		t.Fatal(err)
	}
	if ref, err := dest.Put(ctx, f); err != nil || ref == other {
		t.Errorf("%s (%v), the other at %s", ref, err, other)
	}
}

// A bucket that sends half of an object, or takes half of one, and then stands still with its
// connection open is given up.
func TestStoreStandsStill(t *testing.T) {
	defer func(d time.Duration, w func(int) time.Duration) { stallAfter, s3Backoff = d, w }(stallAfter, s3Backoff)
	stallAfter, s3Backoff = 100*time.Millisecond, func(int) time.Duration { return time.Millisecond }
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			io.ReadFull(r.Body, make([]byte, 1000))
			<-stop
			return
		}
		w.Header().Set("Content-Length", "1000")
		w.Write(make([]byte, 500))
		w.(http.Flusher).Flush()
		<-stop
	}))
	defer srv.Close()
	defer close(stop)
	b, err := newS3("R2", Managed, S3Config{Endpoint: srv.URL, Bucket: "music"}, S3Secret{AccessKey: "a", SecretKey: "b"}, storeClient)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	within := func(what string, fn func() error) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- fn() }()
		select {
		case err := <-done:
			if !errors.Is(err, ErrOffline) {
				t.Errorf("%s: %v", what, err)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: still waiting", what)
		}
	}
	within("reading", func() error {
		rc, err := b.Open(ctx, "x.flac", 0, -1)
		if err != nil {
			return err
		}
		defer rc.Close()
		time.Sleep(2 * stallAfter) // its reader taking its time is no standing still
		if _, err := io.ReadFull(rc, make([]byte, 500)); err != nil {
			t.Errorf("the half that came: %v", err)
		}
		_, err = io.Copy(io.Discard, rc)
		return err
	})
	big, sha := file(t, t.TempDir(), "big", strings.Repeat("x", 32<<20)) // more than the connection's buffers hold
	within("sending", func() error {
		return b.putWhole(ctx, PutFile{Path: big, Size: 32 << 20, SHA256: sha}, "x.flac")
	})
}

// A folder that can be listed but not entered: what is in it could not be read, it is not gone.
func TestWalkFolderNotEntered(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root enters every folder")
	}
	root := t.TempDir()
	album := filepath.Join(root, "Album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(album, "01.flac"), filepath.Join(root, "other.flac")} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	os.Chmod(album, 0o644)
	defer os.Chmod(album, 0o755)
	l := newLocal("NAS", Source, LocalConfig{Root: root}, func(string) int64 { return 0 })
	var seen []string
	err := l.Walk(context.Background(), func(o Object) error { seen = append(seen, o.Key); return nil })
	var partial *PartialError
	if len(seen) != 1 || !errors.As(err, &partial) || !partial.Covers("Album/01.flac") {
		t.Errorf("saw %v, %v", seen, err)
	}
}

// Names longer than a file system takes are cut, between characters, the extension kept.
func TestLongNamesInFolderStore(t *testing.T) {
	ctx := context.Background()
	s, data := newSet(t)
	cfg, _ := json.Marshal(LocalConfig{Root: t.TempDir()})
	if _, err := s.Add(ctx, NewStore{Kind: KindLocal, Name: "Disk", Mode: Managed, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	dest, err := s.Destination(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, content := range []string{"one", "another"} {
		p, sha := file(t, data, content, content)
		ref, err := dest.Put(ctx, PutFile{Path: p, Dir: "library/A/" + strings.Repeat("長", 120), Name: strings.Repeat("名", 84) + ".flac",
			Size: int64(len(content)), SHA256: sha})
		if err != nil || path.Ext(ref) != ".flac" || !strings.Contains(ref, strings.Repeat("長", 80)) || read(t, s, ref, 0, -1) != content {
			t.Errorf("%q %v", ref, err)
		}
		seen[ref] = true
	}
	if len(seen) != 2 {
		t.Errorf("%v", seen)
	}
}
