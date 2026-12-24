package vocals

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/library"
)

// addAs has the library know a song whose file was one content, at ref, where the source has now.
func addAs(t *testing.T, lib *library.Store, src *source, ref, format string, was, now []byte) int64 {
	t.Helper()
	ctx := context.Background()
	sum := sha256.Sum256(was)
	a, err := lib.CreateAsset(ctx, library.Asset{SHA256: hex.EncodeToString(sum[:]), Size: int64(len(was)), Format: format, Codec: format, DurationMS: 3000})
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.MarkVerified(ctx, a.ID, ref); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Publish(ctx, a.ID, library.EntryInput{Title: ref, Artist: "A", Album: "Album"}); err != nil {
		t.Fatal(err)
	}
	src.files[ref] = now
	return a.ID
}

func numbered(b []byte, n int) []byte { return append(append([]byte{}, b...), byte(n)) }

// An album retagged where it is (MP4s of another size, copied first) is not its location failing:
// the songs after it are analyzed.
func TestRetaggedAlbumIsNotTheLocation(t *testing.T) {
	useTinyModels(t)
	s, lib, src, _ := setup(t)
	ctx := context.Background()
	whole := testdata(t, "tone.m4a")
	now := append(append([]byte{}, whole...), 0, 0, 0, 16, 'f', 'r', 'e', 'e', 0, 0, 0, 0, 0, 0, 0, 0)
	for i := range maxFailures {
		addAs(t, lib, src, fmt.Sprintf("s3:1:album/%d", i), "m4a", numbered(whole, i), now)
	}
	good := addAs(t, lib, src, "s3:1:good", "m4a", whole, whole)
	c := s.Config(ctx)
	c.On = true
	if err := s.SetConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the scan", func() bool { return s.Have() && !s.State().Running && s.State().Done+s.State().Failed > 0 })
	if known, err := lib.VocalsKnown(ctx, good, ModelName); err != nil || !known || s.State().Reason != "changed" {
		t.Errorf("known %v (%v), %+v", known, err, s.State())
	}
}

// Turned off and on again while a song is analyzed: the scan goes on.
func TestScanOffAndOn(t *testing.T) {
	useTinyModels(t)
	s, lib, src, _ := setup(t)
	ctx := context.Background()
	const songs = 15
	for i := range songs {
		b := numbered(testdata(t, "tone.flac"), i)
		addAs(t, lib, src, fmt.Sprintf("r%d", i), "flac", b, b)
	}
	c := s.Config(ctx)
	for _, on := range []bool{true, false, true} {
		if !on {
			waitFor(t, "a scan on its way", func() bool { return s.Have() && s.State().Done > 1 })
		}
		c.On = on
		if err := s.SetConfig(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if left, err := lib.Unanalyzed(ctx, 0, 100, false, ModelName); err != nil || len(left) == 0 {
			waitFor(t, "its end", func() bool { return !s.State().Running })
			return
		}
	}
	t.Fatalf("on, and %+v", s.State())
}

// Settings that cannot be read are not kept as the defaults by a change of one of them.
func TestSettingsNotRead(t *testing.T) {
	useTinyModels(t)
	s, _, _, _ := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	changed := false
	_, err := s.ChangeConfig(ctx, func(c *Config) error { changed = true; return nil })
	if bad := (*BadConfig)(nil); err == nil || changed || errors.As(err, &bad) {
		t.Errorf("changed %v: %v", changed, err)
	}
	if _, err := s.ChangeConfig(context.Background(), func(c *Config) error { c.Threads = 0; return nil }); !errors.As(err, new(*BadConfig)) {
		t.Errorf("no threads: %v", err)
	}
}
