package rss

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/db"
)

func made(items string) string {
	return `<rss version="2.0"><channel>` + items + `</channel></rss>`
}

func parseOne(t *testing.T, item string) Entry {
	t.Helper()
	list, err := Parse(strings.NewReader(made(`<item>` + item + `</item>`)))
	if err != nil || len(list) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	return list[0]
}

// What an older version read wrong of an item (the .torrent file's length as the size, Japan's time as
// UTC, a link no request takes) is put right by the feed once Kanade is brought up to date.
func TestKnownItemsArePutRight(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db.sqlite")
	d, err := db.OpenVersion(ctx, path, 62)
	if err != nil {
		t.Fatal(err)
	}
	var conditional bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conditional = conditional || r.Header.Get("If-None-Match") != ""
		io.WriteString(w, made(`<item><title>A</title><guid>a</guid><pubDate>Thu, 31 Dec 2020 10:00:00 JST</pubDate><enclosure url="https://s.example/a.torrent" length="35000" type="application/x-bittorrent"/></item>
			<item><title>B</title><guid>b</guid><enclosure url="https://s.example/b 100% live.torrent" length="1" type="application/x-bittorrent"/></item>`))
	}))
	defer srv.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	now, wrong := time.Now().UnixMilli(), time.Date(2020, 12, 31, 10, 0, 0, 0, time.UTC).UnixMilli()
	exec(`INSERT INTO rss_sources (id, name, url, interval_min, enabled, baseline, next_poll_at, created_at, updated_at, etag) VALUES (1, 's', ?, 30, 1, 0, ?, ?, ?, 'x')`, srv.URL, now+1e9, now, now)
	item := `INSERT INTO rss_items (id, source_id, guid, title, page, download, info_hash, size, seeders, published_at, first_seen_at, baseline) VALUES (?, 1, ?, ?, '', ?, '', ?, -1, ?, ?, 0)`
	exec(item, 1, "a", "A", "https://s.example/a.torrent", 35000, wrong, now)
	exec(item, 2, "b", "B", "https://s.example/b 100% live.torrent", 1, 0, now)
	exec(item, 3, "c", "C", "https://s.example/c.torrent", 700_000_000, wrong, now) // no longer in the feed
	d.Close()
	if d, err = db.Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := New(d, &fakeDL{db: d}, "x", slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.http = http.DefaultClient
	if r, err := s.Poll(ctx, 1); err != nil || r.New != 0 || conditional {
		t.Fatalf("poll %+v %v, only what changed asked for: %v", r, err, conditional)
	}
	got := map[string]*Item{}
	for id := range int64(3) {
		it, err := s.item(ctx, id+1)
		if err != nil {
			t.Fatal(err)
		}
		got[it.Title] = it
	}
	if a := got["A"]; a.Size != 0 || a.Published != wrong-9*3600_000 {
		t.Errorf("A: size %d, published %s", a.Size, time.UnixMilli(a.Published).UTC())
	}
	if b := got["B"]; b.Size != 0 || b.Download != "https://s.example/b 100%25 live.torrent" {
		t.Errorf("B: %+v", b)
	}
	if c := got["C"]; c.Size != 700_000_000 || c.Published != wrong {
		t.Errorf("C, which the feed says nothing of: %+v", c)
	}
}

// An earlier release's magnet in an item's text is not this item's: taken for it, the item would count
// as downloaded and never be.
func TestOthersMagnetIsNotTheItems(t *testing.T) {
	ctx := context.Background()
	s, dl, _, _ := newService(t)
	var items string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/2.torrent" {
			io.WriteString(w, "torrent")
			return
		}
		io.WriteString(w, made(items))
	}))
	defer srv.Close()
	src, err := s.Create(ctx, SourceInput{Name: str("T"), URL: str(srv.URL + "/rss"), Include: str("flac"), AutoDownload: yes(true)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Poll(ctx, src.ID); err != nil { // the baseline
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO downloads (source, name, state, dir, files, info_hash, created_at, updated_at) VALUES ('magnet:', 'Vol. 1', 'completed', '', '[]', ?, 0, 0)`, madeHash); err != nil {
		t.Fatal(err)
	}
	items = `<item><title>Vol. 2 FLAC</title><link>` + srv.URL + `/t/2</link><guid>` + srv.URL + `/t/2</guid><enclosure url="` + srv.URL + `/2.torrent" type="application/x-bittorrent"/>
		<description><![CDATA[<a href="` + srv.URL + `/t/2">Vol. 2</a> Last week: <a href="magnet:?xt=urn:btih:` + madeHash + `">Vol. 1</a>]]></description></item>`
	if r, err := s.Poll(ctx, src.ID); err != nil || r.Downloaded != 1 || len(dl.added) != 1 {
		t.Fatalf("poll %+v %v, added %v", r, err, dl.added)
	}

	// A hash taken wrongly before is let go of.
	if _, err := s.db.Exec(`UPDATE rss_items SET info_hash = ?`, madeHash); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Poll(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := s.Items(ctx, ItemQuery{}); err != nil || len(list) != 1 || list[0].InfoHash != "" {
		t.Fatalf("after the next fetch: %+v %v", list, err)
	}
}

func TestLinksAndIDsThatOnlyLookLikeTorrents(t *testing.T) {
	const hash = "da39a3ee5e6b4b0d3255bfef95601890afd80709"
	magnet := "magnet:?xt=urn:btih:" + madeHash
	if e := parseOne(t, `<title>Harbor Lights</title><link>https://blog.example/post/1</link><description><![CDATA[<a href="`+magnet+`">Magnet</a> Tags: <a href="https://blog.example/tag/torrent">torrent</a>]]></description>`); e.Download != magnet || e.InfoHash != madeHash {
		t.Errorf("a tag's page beside the magnet: %+v", e)
	}
	if e := parseOne(t, `<title>Post</title><link>https://blog.example/post/2</link><guid>`+hash+`</guid>`); e.Download != "" || e.InfoHash != "" {
		t.Errorf("an article whose id is a SHA-1: %+v", e)
	}
	if e := parseOne(t, `<title>Harbor Lights</title><link>https://site.example/50% off.torrent</link><guid>`+hash+`</guid>`); e.Download != "https://site.example/50%25 off.torrent" || e.InfoHash != hash || e.Page != "" {
		t.Errorf("a stray %% in the item's own link: %+v", e)
	}
	for in, want := range map[string]string{
		"https://s.example/100%%.torrent":               "https://s.example/100%25%25.torrent",
		"https://s.example/%%%.torrent":                 "https://s.example/%25%25%25.torrent",
		"https://s.example/%a%b.torrent":                "https://s.example/%25a%25b.torrent",
		"https://s.example/a%20b%2.torrent":             "https://s.example/a%20b%252.torrent",
		"https://s.example/a%":                          "https://s.example/a%25",
		"https://s.example/a #1.torrent":                "https://s.example/a %231.torrent",
		"https://s.example/a.torrent#x":                 "https://s.example/a.torrent#x",
		"https://s.example/dl.php?name=a #1&id=5":       "https://s.example/dl.php?name=a %231&id=5",
		"https://s.example/曲 #1 100%.torrent?key=1#top": "https://s.example/曲 %231 100%25.torrent?key=1#top",
	} {
		got := fixLink(in)
		if _, err := http.NewRequest(http.MethodGet, got, nil); got != want || err != nil {
			t.Errorf("%s: %s, want %s (%v)", in, got, want, err)
		}
	}
}

// The next page goes on from where the last one ended, also when its last item is gone meanwhile.
func TestItemsGoOnAfterOneThatIsGone(t *testing.T) {
	ctx := context.Background()
	s, _, _, feed := newService(t)
	src, err := s.Create(ctx, SourceInput{Name: str("T"), URL: str(feed)})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	for i := range 12 { // two of each time
		if _, err := s.db.Exec(`INSERT INTO rss_items (source_id, guid, title, page, download, info_hash, size, seeders, published_at, first_seen_at, baseline)
			VALUES (?, ?1 || '-' || ?2, ?2, '', '', '', 0, -1, ?, ?, 0)`, src.ID, i, now-int64(i/2)*1000, now); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.Items(ctx, ItemQuery{Limit: 5})
	if err != nil || len(first) != 5 {
		t.Fatalf("%v %v", first, err)
	}
	last := first[4]
	whole, err := s.Items(ctx, ItemQuery{Before: last.ID, BeforeAt: last.At})
	if err != nil || len(whole) != 7 {
		t.Fatalf("the next page: %d %v", len(whole), err)
	}
	if old, err := s.Items(ctx, ItemQuery{Before: last.ID}); err != nil || fmt.Sprint(old) != fmt.Sprint(whole) {
		t.Fatalf("asked by the id alone: %d %v", len(old), err)
	}
	if _, err := s.db.Exec(`DELETE FROM rss_items WHERE id = ?`, last.ID); err != nil {
		t.Fatal(err)
	}
	if gone, err := s.Items(ctx, ItemQuery{Before: last.ID, BeforeAt: last.At}); err != nil || fmt.Sprint(gone) != fmt.Sprint(whole) {
		t.Fatalf("its last item gone: %d, want %d (%v)", len(gone), len(whole), err)
	}
}

// An item known by another id is not a new one: what was there before automatic download is not
// downloaded for it. Two items of one feed stay two.
func TestAnItemKnownByAnotherID(t *testing.T) {
	ctx := context.Background()
	s, dl, _, _ := newService(t)
	var items string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, made(items)) }))
	defer srv.Close()
	src, err := s.Create(ctx, SourceInput{Name: str("T"), URL: str(srv.URL + "/rss"), Include: str("flac"), AutoDownload: yes(true)})
	if err != nil {
		t.Fatal(err)
	}
	item := func(guid string) string {
		return `<item><title>Old FLAC</title><guid>` + guid + `</guid><enclosure url="` + srv.URL + `/1.torrent" type="application/x-bittorrent"/></item>`
	}
	items = item("one")
	if r, err := s.Poll(ctx, src.ID); err != nil || r.New != 1 { // the baseline
		t.Fatalf("%+v %v", r, err)
	}
	items = item("two")
	for range 2 {
		if r, err := s.Poll(ctx, src.ID); err != nil || r.New != 0 || r.Downloaded != 0 || len(dl.added) != 0 {
			t.Fatalf("under another id: %+v %v, added %v", r, err, dl.added)
		}
	}
	if list, err := s.Items(ctx, ItemQuery{}); err != nil || len(list) != 1 || list[0].GUID != "two" {
		t.Fatalf("%+v %v", list, err)
	}
	items = item("three") + item("two")
	if r, err := s.Poll(ctx, src.ID); err != nil || r.New != 1 {
		t.Fatalf("beside the one known: %+v %v", r, err)
	}
}

// A feed's address may hold a key: when it cannot be reached, the error says the site alone.
func TestErrorsDoNotSayTheKey(t *testing.T) {
	ctx := context.Background()
	s, _, _, _ := newService(t)
	srv := httptest.NewServer(nil)
	site := srv.URL
	srv.Close()
	src, err := s.Create(ctx, SourceInput{Name: str("T"), URL: str(site + "/rss?passkey=MADEUPKEY&q=")})
	if err != nil {
		t.Fatal(err)
	}
	_, polled := s.Poll(ctx, src.ID)
	_, searched := s.Search(ctx, src.ID, "flac")
	_, added := s.DownloadLink(ctx, src.ID, site+"/1.torrent?passkey=MADEUPKEY")
	_, broken := s.DownloadLink(ctx, src.ID, site+"/%zz.torrent?passkey=MADEUPKEY")
	src, err = s.Source(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{polled, searched, added, broken, fmt.Errorf("%s", src.LastError)} {
		if err == nil || strings.Contains(err.Error(), "MADEUPKEY") || !strings.Contains(err.Error(), `"`+site+`"`) {
			t.Errorf("said %v", err)
		}
	}
}
