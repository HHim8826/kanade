package gdrive

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"testing"

	"github.com/HHim8826/kanade/server/internal/media"
)

type inMemory []byte

func (m inMemory) OpenRange(_ context.Context, _ string, start, end int64) (*http.Response, error) {
	return &http.Response{Body: io.NopCloser(bytes.NewReader(m[start:min(end+1, int64(len(m)))]))}, nil
}

// A malformed file read in place, whose own numbers lead before its start, is an error like the same
// file on disk: it used to stop the server, and again at every start.
func TestMalformedReadInPlace(t *testing.T) {
	frame := append([]byte("TIT2\x00\x00\x00\x05\x00\x00"), "\x03Song"...)
	tiny := append([]byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, byte(len(frame))}, frame...) // tags, no audio, shorter than an ID3v1 tag
	box := []byte("\x00\x00\x00\x18ftypM4A \x00\x00\x00\x00M4A mp42\x00\x00\x00\x01free")
	box = append(binary.BigEndian.AppendUint64(box, 1<<63-1), make([]byte, 100)...) // a box to beyond any file's end
	for name, b := range map[string][]byte{"mp3": tiny, "mp4": box} {
		r := NewReaderAt(context.Background(), inMemory(b), "x", int64(len(b)))
		if _, err := media.Probe(r, int64(len(b))); err == nil {
			t.Errorf("%s: read as audio", name)
		}
		if _, err := r.ReadAt(make([]byte, 4), -100); err == nil {
			t.Errorf("%s: read before the start", name)
		}
	}
}
