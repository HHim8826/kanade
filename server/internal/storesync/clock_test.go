package storesync

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/library"
	"github.com/HHim8826/kanade/server/internal/storage"
)

// A location last checked while the clock was ahead is looked at again once it
// is set right.
func TestStoreAfterClockSetBack(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	set := &storage.Set{DB: d, Log: log, DataDir: t.TempDir()}
	cfg, _ := json.Marshal(map[string]string{"root": t.TempDir()})
	st, err := set.Add(ctx, storage.NewStore{Kind: storage.KindLocal, Name: "NAS", Mode: storage.Managed, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	s := &Syncer{Set: set, Lib: library.New(d), Log: log}
	for _, was := range []time.Duration{-time.Hour, 40 * 24 * time.Hour} {
		at := time.Now().Add(was).UnixMilli()
		if _, err := d.Exec(`UPDATE stores SET checked_at = ? WHERE id = ?`, at, st.ID); err != nil {
			t.Fatal(err)
		}
		s.round(ctx)
		var now int64
		d.QueryRow(`SELECT checked_at FROM stores WHERE id = ?`, st.ID).Scan(&now)
		if now == at {
			t.Errorf("not checked for %v", was)
		}
	}
}

// One added while the clock was ahead is reconciled once it is set right, and then every so often, not
// each round until the time it was added comes.
func TestStoreAddedWhileClockAhead(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	set := &storage.Set{DB: d, Log: log, DataDir: t.TempDir()}
	cfg, _ := json.Marshal(map[string]string{"root": t.TempDir()})
	st, err := set.Add(ctx, storage.NewStore{Kind: storage.KindLocal, Name: "NAS", Mode: storage.Managed, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE stores SET created_at = ? WHERE id = ?`, time.Now().Add(40*24*time.Hour).UnixMilli(), st.ID); err != nil {
		t.Fatal(err)
	}
	s := &Syncer{Set: set, Lib: library.New(d), Log: log}
	at := func() int64 {
		s.round(ctx)
		list, err := set.Stores(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return lastAt(list[0].Scan)
	}
	first := at()
	if first == 0 {
		t.Fatal("not reconciled")
	}
	time.Sleep(5 * time.Millisecond)
	if again := at(); again != first {
		t.Error("reconciled again the next round")
	}
}
