package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// A small file made to take long: a FLAC naming tens of thousands of composers, an M4A of millions of
// empty boxes. The first are read up to a length, the second without being listed.
func TestHostileTags(t *testing.T) {
	le := binary.LittleEndian
	const composers = 60_000
	c := le.AppendUint32(nil, 0)
	c = le.AppendUint32(c, composers)
	for i := range composers {
		s := fmt.Sprintf("COMPOSER=%07d", i)
		c = append(le.AppendUint32(c, uint32(len(s))), s...)
	}
	info := make([]byte, 34)
	copy(info[10:], []byte{0x0a, 0xc4, 0x42, 0xf0, 0, 0, 0x10, 0})
	f := append([]byte("fLaC\x00\x00\x00\x22"), info...)
	f = append(f, 0x84, byte(len(c)>>16), byte(len(c)>>8), byte(len(c)))
	f = append(f, c...)
	got, err := Probe(bytes.NewReader(f), int64(len(f)))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got.Tags.Composer); n > maxCredit+len("、") || !strings.HasPrefix(got.Tags.Composer, "0000000、0000001、") {
		t.Errorf("%d bytes of composers: %.40s", n, got.Tags.Composer)
	}

	const size = 32 << 20
	m := append([]byte("\x00\x00\x00\x10ftypM4A \x00\x00\x00\x00"), binary.BigEndian.AppendUint32(nil, size+8)...)
	m = append(m, "moov"...)
	m = append(m, bytes.Repeat([]byte("\x00\x00\x00\x08free"), size/8)...)
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	if _, err := Probe(bytes.NewReader(m), int64(len(m))); err == nil {
		t.Error("an M4A without a song in it was read")
	}
	runtime.ReadMemStats(&b)
	if used := b.TotalAlloc - a.TotalAlloc; used > 6*size { // the race detector alone takes three times the size
		t.Errorf("%d MB of boxes took %d MB", size>>20, used>>20)
	}
}
