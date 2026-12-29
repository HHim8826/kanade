package library

import (
	"context"
	"testing"
	"time"
)

// Where summer time begins at midnight that day has no 00:00: each day is listed once,
// and the run of days goes on.
func TestMidnightSummerTime(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct{ zone, from, to string }{
		{"Africa/Cairo", "2026-04-20", "2026-04-30"}, {"Asia/Beirut", "2026-03-25", "2026-04-02"},
		{"America/Santiago", "2026-09-01", "2026-09-10"}, {"America/Santiago", "2026-09-06", "2026-09-10"}, {"America/Havana", "2026-03-05", "2026-03-12"}, {"Asia/Taipei", "2026-03-05", "2026-03-12"},
	} {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		s := newStore(t)
		r := publish(t, s, "m1", EntryInput{Title: "One", Artist: "Band", Album: "Album", AlbumArtist: "Band", TrackNo: 1})
		first, _ := time.Parse(time.DateOnly, c.from)
		last, _ := time.Parse(time.DateOnly, c.to)
		from, to := DayStart(first.Year(), first.Month(), first.Day(), loc), DayStart(last.Year(), last.Month(), last.Day(), loc)
		n := 0
		for noon := from.Add(12 * time.Hour); noon.Before(to); noon = noon.AddDate(0, 0, 1) {
			if _, err := s.db.Exec(`INSERT INTO listening (track_id, bucket, ms) VALUES (?, ?, 600000)`, r.TrackID, noon.UnixMilli()/900000*900000); err != nil {
				t.Fatal(err)
			}
			n++
		}
		tr, err := s.ListeningTrends(ctx, loc, from.UnixMilli(), to.UnixMilli(), "", to.Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]int{}
		for _, d := range tr.Days {
			seen[d.Date]++
		}
		if len(tr.Days) != n || len(seen) != n || tr.Longest != n || tr.Streak != n {
			t.Errorf("%s: %d days heard; %d rows of %d days; streak %d, longest %d", c.zone, n, len(tr.Days), len(seen), tr.Streak, tr.Longest)
		}
		for date, k := range seen {
			if k > 1 {
				t.Errorf("  %s is listed %d times", date, k)
			}
			if dd, err := s.ListeningDay(ctx, loc, date, ""); err != nil || dd.MS != 600000 {
				t.Errorf("  %s: the day's page says %v ms %v", date, dd.MS, err)
			}
		}
	}
}

func TestDayStart(t *testing.T) {
	for zone, want := range map[string]string{"America/Santiago": "2026-09-06T01:00:00-03:00", "Asia/Taipei": "2026-09-06T00:00:00+08:00"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		if got := DayStart(2026, 9, 6, loc).Format(time.RFC3339); got != want {
			t.Errorf("%s: %s, want %s", zone, got, want)
		}
		if got := DayStart(2026, 8, 32, loc).In(loc).Format(time.DateOnly); got != "2026-09-01" {
			t.Errorf("%s: the day after August is %s", zone, got)
		}
	}
}
