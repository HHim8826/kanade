package loudness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/ffmpeg"
	"github.com/HHim8826/kanade/server/internal/library"
)

// addAs has the library know a file of the content was, at ref, where the source has now.
func addAs(t *testing.T, lib *library.Store, src *drive, ref, format string, was, now []byte) int64 {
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
	src.files[ref] = now
	return a.ID
}

func scanned(t *testing.T, s *Service) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); s.State().Running; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the scan goes on")
		}
	}
}

// numbered is content with n after it: another file each, that measures the same.
func numbered(b []byte, n int) []byte { return append(append([]byte{}, b...), byte(n)) }

// An album retagged where it is (shorter files, or MP4s of another size, copied first) is not its
// location failing: the songs after it are measured.
func TestRetaggedAlbumIsNotTheLocation(t *testing.T) {
	for _, name := range []string{"tone-cbr.mp3", "tone.m4a"} {
		s, lib, src, _ := setup(t)
		format := filepath.Ext(name)[1:]
		whole := testdata(t, name)
		now := append(append([]byte{}, whole...), 0, 0, 0, 16, 'f', 'r', 'e', 'e', 0, 0, 0, 0, 0, 0, 0, 0) // padded
		if format == "mp3" {
			now = whole[int(whole[6])<<21|int(whole[7])<<14|int(whole[8])<<7|int(whole[9])+10:] // its tag taken off
		}
		for i := range maxDriveFailures {
			addAs(t, lib, src, fmt.Sprintf("s3:1:album/%d", i), format, numbered(whole, i), now)
		}
		good := addAs(t, lib, src, "s3:1:good", format, whole, whole)
		if err := s.Scan(false); err != nil {
			t.Fatal(err)
		}
		scanned(t, s)
		if st := s.State(); st.Done != 1 || st.Failed != maxDriveFailures || st.Reason != "changed" || len(measured(t, lib, good)) != 1 {
			t.Errorf("%s: %+v", name, st)
		}
	}
}

// Turned off and on again while a song is measured: the scan goes on.
func TestScanOffAndOn(t *testing.T) {
	s, lib, src, _ := setup(t)
	ctx := context.Background()
	const songs = 12
	for i := range songs {
		b := numbered(testdata(t, "tone.flac"), i)
		addAs(t, lib, src, fmt.Sprintf("r%d", i), "flac", b, b)
	}
	if err := s.SetAuto(ctx, true); err != nil {
		t.Fatal(err)
	}
	for s.State().Running && s.State().Done < 2 {
		time.Sleep(time.Millisecond)
	}
	for _, on := range []bool{false, true} {
		if err := s.SetAuto(ctx, on); err != nil {
			t.Fatal(err)
		}
	}
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if left, err := lib.Unmeasured(ctx, 0, 100, false); err != nil || len(left) == 0 {
			scanned(t, s)
			return
		}
	}
	t.Fatalf("on, and %+v", s.State())
}

// FFmpeg that cannot run (being replaced, no memory for it) is no failure of the songs; and the
// copies a stop left behind are removed.
func TestNoFFmpegToRun(t *testing.T) {
	s, lib, src, _ := setup(t)
	bin := t.TempDir()
	for _, n := range []string{"ffmpeg", "ffprobe"} {
		if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("KANADE_FFMPEG", filepath.Join(bin, "ffmpeg"))
	s.FF = ffmpeg.Find(t.TempDir())
	os.Remove(filepath.Join(bin, "ffmpeg"))
	b := testdata(t, "tone.flac")
	addAs(t, lib, src, "d1", "flac", b, b)
	if err := s.Scan(false); err != nil {
		t.Fatal(err)
	}
	scanned(t, s)
	if left, err := lib.Unmeasured(context.Background(), 0, 10, false); err != nil || len(left) != 1 || s.State().Reason != "ffmpeg" {
		t.Errorf("left for another scan: %d (%v), %+v", len(left), err, s.State())
	}

	if err := os.MkdirAll(s.Temp, 0o700); err != nil {
		t.Fatal(err)
	}
	left := filepath.Join(s.Temp, "loudness-123")
	if err := os.WriteFile(left, b, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.Run(ctx)
	if _, err := os.Stat(left); err == nil {
		t.Error("a copy left by a stop is still there")
	}
}
