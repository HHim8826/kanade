package backup

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/db"
)

// The clock was ahead when the last copy was made, and was then set right: the next is due.
func TestClockSetBack(t *testing.T) {
	ctx := context.Background()
	old := firstRun
	firstRun = 10 * time.Millisecond
	defer func() { firstRun = old }()
	for _, c := range []struct {
		last time.Duration
		made bool
	}{{-25 * time.Hour, true}, {40 * 24 * time.Hour, true}, {-time.Hour, false}} {
		s, fd, _ := setup(t)
		if err := db.SetSetting(ctx, s.DB, lastKey, strconv.FormatInt(time.Now().Add(c.last).UnixMilli(), 10)+" old"); err != nil {
			t.Fatal(err)
		}
		rctx, cancel := context.WithTimeout(ctx, time.Second)
		s.Run(rctx)
		cancel()
		if (len(fd.files) > 0) != c.made {
			t.Errorf("last copy %v from now: %d copies made", c.last, len(fd.files))
		}
	}
}

// Copies made while the clock was ahead are older than all made since, whatever their names say.
func TestNewerCopies(t *testing.T) {
	now := time.Date(2026, 5, 4, 3, 0, 0, 0, time.UTC)
	names := []string{"kanade-db-20270101-000000.sqlite", "kanade-db-20260503-030000.sqlite", "kanade-db-20260504-030000.sqlite", "kanade-db-20270102-000000.sqlite"}
	sort.Slice(names, func(i, j int) bool { return newer(names[i], names[j], now) })
	want := []string{"kanade-db-20260504-030000.sqlite", "kanade-db-20260503-030000.sqlite", "kanade-db-20270102-000000.sqlite", "kanade-db-20270101-000000.sqlite"}
	if !slices.Equal(names, want) {
		t.Errorf("newest first: %v", names)
	}
}
