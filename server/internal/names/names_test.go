package names

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFit(t *testing.T) {
	long := strings.Repeat("長", 100)
	for name, want := range map[string]string{
		"short.flac":        "short.flac",
		long + ".flac":      strings.Repeat("長", 78) + ".flac", // 234 bytes and the extension
		"a. " + long:        "a. " + strings.Repeat("長", 79),
		long + "." + long:   strings.Repeat("長", 80), // no extension
		"x" + long + ".mp3": "x" + strings.Repeat("長", 78) + ".mp3",
	} {
		if got := Fit(name, 240); got != want || len(got) > 240 {
			t.Errorf("%q: %q (%d bytes)", name, got, len(got))
		}
	}
}

func TestDistinct(t *testing.T) {
	long := strings.Repeat("長", 90)
	a, b, words := Distinct(long+"一.flac"), Distinct(long+"二.flac"), Distinct(long+"一.lrc")
	if a == b || len(a) > 255 || !utf8.ValidString(a) || !strings.HasSuffix(a, ".flac") {
		t.Errorf("%q and %q", a, b)
	}
	if strings.TrimSuffix(a, ".flac") != strings.TrimSuffix(words, ".lrc") {
		t.Errorf("a song %q and its lyrics %q", a, words)
	}
	if p := DistinctPath("音樂/" + long + "/01.flac"); !strings.HasPrefix(p, "音樂/長") || !strings.HasSuffix(p, "/01.flac") || Distinct(p[7:len(p)-8]) != p[7:len(p)-8] {
		t.Errorf("%q", p)
	}
}
