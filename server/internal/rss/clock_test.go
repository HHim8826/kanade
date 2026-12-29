package rss

import (
	"context"
	"testing"
	"time"
)

// A feed fetched while the clock was ahead is not fetched again until then, once it is set right.
func TestFeedAfterClockSetBack(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s, _, fs, feed := newService(t)
	src, err := s.Create(ctx, SourceInput{Name: str("Test"), URL: str(feed), IntervalMin: ptr(30)})
	if err != nil {
		t.Fatal(err)
	}
	s.Poll(ctx, src.ID)
	ahead := time.Now().Add(40 * 24 * time.Hour).UnixMilli()
	s.db.Exec(`UPDATE rss_sources SET last_poll_at = ?, next_poll_at = ?`, ahead, ahead+30*60_000)
	fs.items = append([]string{"New Album FLAC"}, fs.items...)
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	for range 100 {
		if got, _ := s.Source(context.Background(), src.ID); time.Until(time.UnixMilli(got.NextPollAt)) < time.Hour {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	got, _ := s.Source(context.Background(), src.ID)
	if time.Until(time.UnixMilli(got.NextPollAt)) > time.Hour {
		t.Error("the feed waits for the time the clock was wrong by")
	}
}
