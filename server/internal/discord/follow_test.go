package discord

import (
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/presence"
)

// One failed reading of the link (the table is away for a moment here) does not end the following for
// good.
func TestFollowAfterOneFailedRead(t *testing.T) {
	s, f, hub, _ := setup(t)
	link(t, s)
	hub.Put(1, 7, "tab-a-1234", playing(1, presence.Playing, "One", 0))
	f.next(2)
	f.next(3)
	if _, err := s.DB.Exec(`ALTER TABLE discord_links RENAME TO away`); err != nil {
		t.Fatal(err)
	}
	hub.Put(1, 7, "tab-a-1234", playing(2, presence.Playing, "Two", 0))
	time.Sleep(300 * time.Millisecond)
	if _, err := s.DB.Exec(`ALTER TABLE away RENAME TO discord_links`); err != nil {
		t.Fatal(err)
	}
	for len(f.frames) > 0 {
		<-f.frames
	}
	hub.Put(1, 7, "tab-a-1234", playing(3, presence.Playing, "Three", 0))
	for range 100 {
		if len(f.frames) > 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("what plays is not shown any more")
}
