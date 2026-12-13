package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"strconv"
)

// Places keeps what a scan over the library's files (loudness, vocals) learns of the locations the
// files are read from (review #285). A file that alone is not there fails alone: the scan goes on.
// A location that cannot be read (not signed in, removed, offline, or failing file after file) is
// given up for the rest of the scan, and the scan goes on with the files of the others.
type Places struct {
	Max    int // source failures in a row that give a location up
	inARow map[string]int
	down   map[string]bool
}

// place names the location of file ref: a store's ID, or Drive.
func place(ref string) string {
	if _, store, _, ok := Parse(ref); ok {
		return strconv.FormatInt(store, 10)
	}
	return DriveID
}

// Down says whether the scan gave up the location of file ref.
func (p *Places) Down(ref string) bool { return p.down[place(ref)] }

// Read records that file ref was read.
func (p *Places) Read(ref string) { delete(p.inARow, place(ref)) }

// Failed records that file ref could not be read from its location (err); down says whether the
// location is given up now, and reason why, as Explain names it ("store" for one offline but not
// given up yet: a file of it failed).
func (p *Places) Failed(ref string, err error) (down bool, reason string) {
	reason, lasting := Explain(err)
	if reason == "gone" && !errors.Is(err, ErrNoStore) {
		return false, reason // this file, not the location
	}
	at := place(ref)
	if p.inARow == nil {
		p.inARow, p.down = map[string]int{}, map[string]bool{}
	}
	p.inARow[at]++
	if lasting || p.inARow[at] >= p.Max {
		p.down[at] = true
		return true, reason
	}
	if reason == "offline" {
		reason = "store"
	}
	return false, reason
}

// ErrChangedContent is a file whose bytes are not those the library read when it took it in: it was
// replaced where it is (review #307). What a scan made of them is not kept as the file's; the scan
// reads it again another time.
var ErrChangedContent = errors.New("the file there is not the one the library read")

// Content is a file as a scan reads it (loudness, vocals): what was read is counted and, when the
// library knows the file's SHA-256 (hex, as it does of every file it took in), hashed.
type Content struct {
	N   int64 // bytes read
	Err error // the first read error other than EOF
	r   io.Reader
	sha string
	h   hash.Hash
}

// ReadContent reads r, the file whose SHA-256 is sha.
func ReadContent(r io.Reader, sha string) *Content {
	c := &Content{r: r, sha: sha}
	if len(sha) == sha256.Size*2 {
		if _, err := hex.DecodeString(sha); err == nil {
			c.h = sha256.New()
		}
	}
	return c
}

func (c *Content) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.N += int64(n)
	if c.h != nil {
		c.h.Write(p[:n])
	}
	if err != nil && err != io.EOF && c.Err == nil {
		c.Err = err
	}
	return n, err
}

// Same says whether the bytes read, all of the file, are the content its SHA-256 names (so when
// none is known).
func (c *Content) Same() bool {
	return c.h == nil || hex.EncodeToString(c.h.Sum(nil)) == c.sha
}
