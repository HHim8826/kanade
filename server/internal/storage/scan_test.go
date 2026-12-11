package storage

import (
	"fmt"
	"testing"

	"github.com/HHim8826/kanade/server/internal/gdrive"
)

// A file that is not there fails alone; a location that cannot be read is given up, and only it
// (review #285).
func TestPlaces(t *testing.T) {
	p := &Places{Max: 3}
	folder, s3 := Ref(KindLocal, 1, "a.flac"), Ref(KindS3, 2, "b.flac")
	for i := range 10 {
		if down, reason := p.Failed(folder, &Error{Store: "folder", Err: ErrNotFound}); down || reason != "gone" {
			t.Fatalf("missing file %d: down %v, %q", i, down, reason)
		}
	}
	if down, _ := p.Failed("driveid", fmt.Errorf("open: %w", &gdrive.APIError{Status: 404})); down || p.Down("driveid") {
		t.Fatal("a Drive file not there gave Drive up")
	}
	if p.Down(folder) {
		t.Fatal("files not there gave the folder up")
	}
	// Failing file after file: given up at Max, unless one is read meanwhile.
	flaky := &Error{Store: "s3", Err: fmt.Errorf("500")}
	p.Failed(s3, flaky)
	p.Failed(s3, flaky)
	p.Read(s3)
	for i := range 3 {
		down, reason := p.Failed(s3, flaky)
		if down != (i == 2) || reason != "store" {
			t.Fatalf("failure %d: down %v, %q", i, down, reason)
		}
	}
	if !p.Down(Ref(KindS3, 2, "other.flac")) || p.Down(folder) {
		t.Fatalf("down: s3 %v, folder %v", p.Down(s3), p.Down(folder))
	}
	// Not signed in, Drive not connected, the location removed: given up at once.
	for _, c := range []struct {
		ref string
		err error
	}{
		{Ref(KindS3, 7, "c.flac"), &Error{Store: "x", Err: ErrAuth}},
		{Ref(KindLocal, 8, "c.flac"), ErrNoStore},
		{"driveid", gdrive.ErrNotConnected},
	} {
		p := &Places{Max: 3}
		if down, _ := p.Failed(c.ref, c.err); !down || !p.Down(c.ref) {
			t.Fatalf("%v: not given up", c.err)
		}
	}
	// A folder not mounted is offline: given up as it keeps failing.
	p = &Places{Max: 3}
	off := fmt.Errorf("%w: nothing is mounted at /mnt/x", ErrOffline)
	for i := range 3 {
		if down, reason := p.Failed(folder, off); down != (i == 2) || (reason == "offline") != down {
			t.Fatalf("offline %d: down %v, %q", i, down, reason)
		}
	}
}
