package gdrive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type keptSession struct{ uri string }

func (m *keptSession) LoadSession(context.Context) (string, error)     { return m.uri, nil }
func (m *keptSession) SaveSession(_ context.Context, uri string) error { m.uri = uri; return nil }
func (m *keptSession) DeleteSession(context.Context) error             { m.uri = ""; return nil }

// A resumable session that Drive no longer knows in the middle of an upload (404, "start again from
// the beginning" in Google's guide): Upload starts another one and the file goes up.
func TestSessionGoneMidUpload(t *testing.T) {
	ctx := context.Background()
	const size = chunkSize + 1000 // two chunks
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i * 7)
	}
	sum := sha256.Sum256(data)
	path := filepath.Join(t.TempDir(), "song.flac")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var sessions int
	got := map[string][]byte{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			sessions++
			w.Header().Set("Location", fmt.Sprintf("http://drive.example/session/%d", sessions))
		case r.Method == http.MethodGet:
			w.Write([]byte(`{"files":[]}`))
		case r.Method == http.MethodPut:
			id := strings.TrimPrefix(r.URL.Path, "/session/")
			body, _ := io.ReadAll(r.Body)
			if id == "1" && len(got["1"]) > 0 { // the first session is forgotten after its first chunk
				w.WriteHeader(http.StatusNotFound)
				return
			}
			got[id] = append(got[id], body...)
			if len(got[id]) < size {
				w.Header().Set("Range", "bytes=0-"+strconv.Itoa(len(got[id])-1))
				w.WriteHeader(308)
				return
			}
			s := sha256.Sum256(got[id])
			json.NewEncoder(w).Encode(map[string]any{"id": "file1", "name": "song.flac", "size": strconv.Itoa(size), "sha256Checksum": hex.EncodeToString(s[:])})
		}
	}))
	defer srv.Close()
	c := newClient(t)
	c.UseHTTPClient(&http.Client{Transport: rewrite{srv.URL}})
	c.ImportToken(ctx, Token{AccessToken: "at", RefreshToken: "rt", Expiry: time.Now().Add(time.Hour)})
	f, err := c.Upload(ctx, Upload{Path: path, Name: "song.flac", ParentID: "p", MIME: "audio/flac", Size: size, SHA256: hex.EncodeToString(sum[:]), Sessions: &keptSession{}})
	if err != nil || f.ID != "file1" || sessions != 2 {
		t.Fatalf("not uploaded: %v (sessions started: %d)", err, sessions)
	}
}
