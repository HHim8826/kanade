package importer

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HHim8826/kanade/server/internal/names"
	"github.com/HHim8826/kanade/server/internal/storage"
)

// A backslash is a character like others in a tag and in a file's name: what has one is imported to
// a folder, and played from a source.
func TestBackslashNames(t *testing.T) {
	ctx := context.Background()
	im, _, _ := setup(t)
	set := withStores(t, im)
	addFolder(t, set, t.TempDir(), storage.Managed)
	set.SetDefault(ctx, "1")
	src := t.TempDir()
	taggedMP3(t, filepath.Join(src, `Folder/01 \(^o^)_.mp3`), map[string]string{"TIT2": "One", "TPE1": `A\B`, "TALB": `Smile \(^o^)/`, "TRCK": "1"})
	b, _, err := im.CreateBatch(ctx, "local", "", src, false)
	if err != nil {
		t.Fatal(err)
	}
	runUntilDone(t, im, b)

	nas := t.TempDir()
	taggedMP3(t, filepath.Join(nas, `Smile \(^o^)`, "01.mp3"), map[string]string{"TIT2": "Two", "TPE1": "Band", "TALB": "Album", "TRCK": "1"})
	st := addFolder(t, set, nas, storage.Source)
	res, err := im.ScanSource(ctx, set, st.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	runUntilDone(t, im, res.Batch)

	refs := assetRefs(t, im)
	for _, title := range []string{"One", "Two"} {
		ref := strings.TrimPrefix(refs[title], "verified ")
		rc, err := set.Open(ctx, ref, 0, -1)
		if err != nil {
			t.Errorf("%s at %q: %v", title, ref, err)
			continue
		}
		rc.Close()
	}
	if strings.Contains(refs["One"], `\`) {
		t.Errorf("a backslash in the name Kanade gave: %q", refs["One"])
	}
}

// Two images in a folder, their names too long for files and cut when they came: each CUE sheet, whose
// FILE line has the whole name, finds its own.
func TestCueLongImageNames(t *testing.T) {
	long := strings.Repeat("長い名前", 25) // 300 bytes
	for how, cut := range map[string]func(string) string{
		"downloaded":           func(p string) string { return names.DistinctPathIn(p, names.Downloaded) },
		"unpacked or uploaded": names.DistinctPath,
	} {
		var audio []audioItem
		for i, d := range []string{"1", "2"} {
			audio = append(audio, audioItem{id: int64(i + 1), rel: cut("Set/" + long + " Disc " + d + ".flac")})
		}
		for i, d := range []string{"1", "2"} {
			if got := resolveCueFile("Set", long+" Disc "+d+".wav", audio, true); got == nil || got.id != int64(i+1) {
				t.Errorf("%s, disc %s: its image is not found (%v)", how, d, got)
			}
		}
	}
}
