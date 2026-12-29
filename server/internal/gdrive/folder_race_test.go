package gdrive

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// Those that need a folder at once (the first inbox scan and a cover kept, just after Drive is
// connected) make it once, and the platform's own folder: Drive takes two of one name.
func TestFoldersMadeOnce(t *testing.T) {
	ctx := context.Background()
	fake := &fakeFolders{files: map[string]*File{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Millisecond) // Drive takes a while
		fake.ServeHTTP(w, r)
	}))
	defer srv.Close()
	c := newClient(t)
	c.UseHTTPClient(&http.Client{Transport: rewrite{srv.URL}})
	c.ImportToken(ctx, Token{AccessToken: "at", RefreshToken: "rt", Expiry: time.Now().Add(time.Hour)})
	paths := []string{"inbox", "inbox", "covers"}
	got := make([]string, len(paths))
	var wg sync.WaitGroup
	wg.Go(func() { // the settings page, for its link
		if _, err := c.Root(ctx); err != nil {
			t.Error(err)
		}
	})
	for i, p := range paths {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			if got[i], err = c.Folder(ctx, p); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	names := map[string]int{}
	for _, f := range fake.files {
		names[f.Name]++
	}
	if got[0] != got[1] {
		t.Errorf("two inboxes: %v", got)
	}
	for n, k := range names {
		if k != 1 {
			t.Errorf("%d folders %q", k, n)
		}
	}
}
