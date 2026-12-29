package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/HHim8826/kanade/server/internal/library"
	"github.com/HHim8826/kanade/server/internal/storage"
	"github.com/HHim8826/kanade/server/internal/storage/storagetest"
)

// Several albums deleted with their songs let go of their pictures, as one deleted by itself does.
func TestDeleteAlbumsLetsGoOfTheirFiles(t *testing.T) {
	ctx := context.Background()
	s, h, token, album, upload := galleryAlbum(t, t.TempDir())
	upload(album, "back.png", pictureData(t, "png", 31, 30))
	upload(album, "front.jpg", pictureData(t, "jpeg", 31, 32))
	if rec := do(t, h, "POST", "/api/v1/albums/remove", token, map[string]any{"albums": []int64{album}, "delete_tracks": true}); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var shown int
	s.db.QueryRow(`SELECT count(*) FROM album_images WHERE album_id = ? AND hidden = 0`, album).Scan(&shown)
	if u, err := s.lib.StoreUse(ctx, storage.KindLocal, 1); err != nil || shown != 0 || u.Others != 0 {
		t.Errorf("%d pictures shown, %d other files in the store, %v", shown, u.Others, err)
	}
}

// Albums deleted with their songs are deleted with all of them, though the page that asked is closed
// while they go: else the rest are left as loose songs nobody asked for.
func TestDeleteAlbumOutlivesItsRequest(t *testing.T) {
	for _, batch := range []bool{false, true} {
		t.Run(fmt.Sprintf("batch=%v", batch), func(t *testing.T) {
			ctx := context.Background()
			s, h := newTestServer(t)
			tok := loginToken(t, s, h)
			const n = 40
			for i := range n {
				a, _ := s.lib.CreateAsset(ctx, library.Asset{SHA256: fmt.Sprint("s", i), Size: 1, Format: "flac", Codec: "flac"})
				s.lib.MarkVerified(ctx, a.ID, fmt.Sprint("d", i))
				if _, err := s.lib.Publish(ctx, a.ID, library.EntryInput{Title: fmt.Sprint("t", i), Artist: "x", Album: "A", AlbumArtist: "y", TrackNo: i + 1}); err != nil {
					t.Fatal(err)
				}
			}
			var album int64
			s.db.QueryRow(`SELECT id FROM albums LIMIT 1`).Scan(&album)
			left := func() (songs int) {
				s.db.QueryRow(`SELECT count(*) FROM tracks`).Scan(&songs)
				return
			}
			req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/v1/albums/%d?tracks=1", album), nil)
			if batch {
				b, _ := json.Marshal(map[string]any{"albums": []int64{album}, "delete_tracks": true})
				req = httptest.NewRequest("POST", "/api/v1/albums/remove", bytes.NewReader(b))
			}
			rctx, cancel := context.WithCancel(ctx)
			defer cancel()
			req = req.WithContext(rctx)
			req.Header.Set("Authorization", "Bearer "+tok)
			go func() {
				for rctx.Err() == nil {
					if left() < n {
						cancel()
					}
				}
			}()
			h.ServeHTTP(httptest.NewRecorder(), req)
			if songs := left(); songs != 0 {
				t.Errorf("%d of %d songs left loose", songs, n)
			}
		})
	}
}

// A OneDrive that fails, or a folder gone from it, is never answered with a 502: Cloudflare would put
// its own page in place of what went wrong.
func TestStoreFailureStatus(t *testing.T) {
	_, h, token := storageServer(t)
	g := storagetest.NewGraph(t)
	t.Cleanup(storage.UseMicrosoft(g.Login(), g.API()))
	do(t, h, "POST", "/api/v1/storage", token, map[string]any{"kind": "onedrive", "name": "OD", "mode": "managed",
		"config": map[string]string{"client_id": g.ClientID}, "secret": map[string]string{"client_secret": g.ClientSecret}})
	var c struct{ URL string }
	json.Unmarshal(do(t, h, "POST", "/api/v1/storage/1/connect", token, nil).Body.Bytes(), &c)
	u, _ := url.Parse(c.URL)
	cb := httptest.NewRecorder()
	h.ServeHTTP(cb, httptest.NewRequest("GET", "/oauth/onedrive/callback?"+url.Values{"state": {u.Query().Get("state")}, "code": {g.Code}}.Encode(), nil))
	if cb.Code != 200 {
		t.Fatalf("callback %d %s", cb.Code, cb.Body)
	}
	if rec := do(t, h, "GET", "/api/v1/storage/1/folders?parent=GONE!1", token, nil); rec.Code != 404 {
		t.Errorf("folder gone: %d %s", rec.Code, rec.Body)
	}
	g.Fail = func(*http.Request) int { return 403 }
	if rec := do(t, h, "GET", "/api/v1/storage/1/folders", token, nil); rec.Code != 503 {
		t.Errorf("refused: %d %s", rec.Code, rec.Body)
	}
}

// An upload handed to an import twice (a tab sending again, two tabs) makes one batch.
func TestUploadImportedOnce(t *testing.T) {
	s, h := newTestServer(t)
	tok := loginToken(t, s, h)
	for i := range 5 {
		group, data := fmt.Sprintf("phone-abcdef0%d", i), fmt.Append(nil, "fLaC-not-really", i)
		sum := sha256.Sum256(data)
		var c struct{ Upload struct{ ID int64 } }
		json.Unmarshal(do(t, h, "POST", "/api/v1/uploads", tok,
			map[string]any{"group": group, "path": "A/1.flac", "size": len(data), "sha256": hex.EncodeToString(sum[:])}).Body.Bytes(), &c)
		req := httptest.NewRequest("PUT", fmt.Sprintf("/api/v1/uploads/%d?offset=0", c.Upload.ID), bytes.NewReader(data))
		req.Header.Set("Authorization", "Bearer "+tok)
		h.ServeHTTP(httptest.NewRecorder(), req)
		if r := do(t, h, "POST", fmt.Sprintf("/api/v1/uploads/%d/complete", c.Upload.ID), tok, nil); r.Code != 200 {
			t.Fatalf("complete: %d %s", r.Code, r.Body)
		}
		type answer struct {
			code      int
			ID, Files int64
		}
		got := make(chan answer, 2)
		ask := func() {
			r := do(t, h, "POST", "/api/v1/imports", tok, map[string]string{"upload_group": group})
			a := answer{code: r.Code}
			json.Unmarshal(r.Body.Bytes(), &a)
			got <- a
		}
		go ask()
		go ask()
		a, b := <-got, <-got
		if a.code+b.code != 201+200 || a.ID == 0 || a.ID != b.ID || a.Files != b.Files {
			t.Errorf("answers %+v and %+v", a, b)
		}
		if ask(); (<-got).ID != a.ID { // later: the answer was lost
			t.Error("asked again, it is another import")
		}
		var n int
		if s.db.QueryRow(`SELECT count(*) FROM import_batches WHERE source = ?`, group).Scan(&n); n != 1 {
			t.Errorf("%d batches of one upload", n)
		}
	}
}
