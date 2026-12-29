package bangumi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/db"
)

// What Bangumi said while the clock was ahead is old: not told just now, and what it says, or the owner
// saves, once the clock is right takes its place.
func TestKeptWhileClockAhead(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.Exec(`INSERT INTO users (id, username, password_hash, created_at) VALUES (1, 'a', 'x', 0)`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Write([]byte(`{"subject_id":7,"subject_type":3,"type":2,"rate":9,"tags":[],"comment":"","private":false}`))
	}))
	defer srv.Close()
	c := New("test")
	c.Base, c.Site, c.Gap = srv.URL, srv.URL, 0
	a := NewAccounts(d, c, "https://music.example")
	if _, err := d.Exec(`INSERT INTO bangumi_links (user_id, bgm_id, username, nickname, access_token, refresh_token, expires_at, linked_at)
		VALUES (1, 7, 'someone', '', 'acc', 'ref', ?, 1)`, time.Now().Add(400*24*time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	s, err := a.Session(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.keep(ctx, s, time.Now().Add(40*24*time.Hour).UnixMilli(), map[string]any{subjectKey(7): &Collection{SubjectID: 7, Type: 1, Rate: 3, Tags: []string{}}}); err != nil {
		t.Fatal(err)
	}
	if _, at := a.Known(ctx, 1, 7); time.Since(time.UnixMilli(at)) <= Recent {
		t.Error("it counts as told just now")
	}
	fresh, _, err := a.Read(ctx, s, 7)
	if err != nil {
		t.Fatal(err)
	}
	k, _ := a.Known(ctx, 1, 7)
	if k.Rate != fresh.Rate {
		t.Error("Bangumi's answer is not kept")
	}
	rate := 10
	_, err = a.Save(ctx, s, 7, CollectionChange{Rate: &rate})
	if err != nil {
		t.Fatal(err)
	}
	k, _ = a.Known(ctx, 1, 7)
	if k.Rate != 10 {
		t.Error("the owner's change is not shown")
	}
}
