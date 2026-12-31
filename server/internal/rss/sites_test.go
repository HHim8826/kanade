package rss

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const madeHash = "a0ad333ad219bc480329b37711496e1f4ab69dd4" // UCWTGOWSDG6EQAZJWN3RCSLOD5FLNHOU

// What each site says of a torrent in its own way is read alike (the items are made up, their form is
// the sites').
func TestParseSites(t *testing.T) {
	at := func(s string) int64 {
		w, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return w.UnixMilli()
	}
	for name, c := range map[string]struct {
		item string
		want Entry
	}{
		"DMHY: every length is 1": {
			`<title>Harbor Lights [FLAC]</title><link>http://site.example/topics/view/1.html</link><pubDate>Thu, 31 Dec 2026 14:11:53 +0800</pubDate>
			<description><![CDATA[<p>作者的話：<a href="magnet:?xt=urn:btih:0000000000000000000000000000000000000000">上一張</a></p>]]></description>
			<enclosure url="magnet:?xt=urn:btih:UCWTGOWSDG6EQAZJWN3RCSLOD5FLNHOU&amp;dn=&amp;tr=x" length="1" type="application/x-bittorrent"/>
			<guid isPermaLink="true">http://site.example/topics/view/1.html</guid>`,
			Entry{GUID: "http://site.example/topics/view/1.html", Page: "http://site.example/topics/view/1.html", Download: "magnet:?xt=urn:btih:UCWTGOWSDG6EQAZJWN3RCSLOD5FLNHOU&dn=&tr=x",
				InfoHash: madeHash, Published: at("2026-12-31T06:11:53Z")}},
		"Tokyo Tosho: all in the description": {
			`<category>Music</category><title>Harbor Lights [FLAC]</title><link>https://files.example/1.torrent</link><description><![CDATA[<a href="https://files.example/1.torrent">Torrent Link</a><br />
			<a href="magnet:?xt=urn:btih:UCWTGOWSDG6EQAZJWN3RCSLOD5FLNHOU&tr=udp://t.example:80">Magnet Link</a><br /> <a href="https://site.example/details.php?id=1">Site</a><br /> Size: 316.91MB<br /> Authorized: N/A]]></description>
			<guid>https://site.example/details.php?id=1</guid><pubDate>Tue, 29 Dec 2026 23:30:42 GMT</pubDate>`,
			Entry{GUID: "https://site.example/details.php?id=1", Page: "https://site.example/details.php?id=1", Download: "https://files.example/1.torrent",
				InfoHash: madeHash, Size: 316_910_000, Published: at("2026-12-29T23:30:42Z")}},
		"Tokyo Tosho: a link to elsewhere": {
			`<title>Harbor Lights [FLAC]</title><link>https://player.example/?x=1</link><description><![CDATA[<a href="https://player.example/?x=1">Torrent Link</a><br />
			<a href="magnet:?xt=urn:btih:UCWTGOWSDG6EQAZJWN3RCSLOD5FLNHOU">Magnet Link</a><br /> Size: 1.2GB]]></description><guid>https://site.example/details.php?id=2</guid>`,
			Entry{GUID: "https://site.example/details.php?id=2", Page: "https://site.example/details.php?id=2", Download: "magnet:?xt=urn:btih:UCWTGOWSDG6EQAZJWN3RCSLOD5FLNHOU",
				InfoHash: madeHash, Size: 1_200_000_000}},
		"Mikan: the time inside its own element, without a zone": {
			`<guid isPermaLink="false">Harbor Lights</guid><link>https://site.example/Home/Episode/1</link><title>Harbor Lights</title><description>Harbor Lights[957.8MB]</description>
			<torrent xmlns="https://mikanani.me/0.1/"><link>https://site.example/Home/Episode/1</link><contentLength>1004326080</contentLength><pubDate>2026-12-31T19:58:00</pubDate></torrent>
			<enclosure type="application/x-bittorrent" length="1004326080" url="https://site.example/Download/1.torrent"/>`,
			Entry{GUID: "Harbor Lights", Page: "https://site.example/Home/Episode/1", Download: "https://site.example/Download/1.torrent", Size: 1004326080, Published: at("2026-12-31T11:58:00Z")}},
		"SubsPlease: a link without .torrent, the hash as the id": {
			`<title>Harbor Lights</title><link>https://site.example/view/1/torrent</link><guid isPermaLink="false">UCWTGOWSDG6EQAZJWN3RCSLOD5FLNHOU</guid>
			<pubDate>Wed, 30 Dec 2026 18:03:33 +0000</pubDate><s:size xmlns:s="https://subs.example/rss">1.29 GiB</s:size>`,
			Entry{GUID: "UCWTGOWSDG6EQAZJWN3RCSLOD5FLNHOU", Download: "https://site.example/view/1/torrent", InfoHash: madeHash, Size: 1385126952, Published: at("2026-12-30T18:03:33Z")}},
		"ACG.RIP: ezRSS and media, no length": {
			`<title>Harbor Lights</title><link>https://site.example/t/1</link><guid>https://site.example/t/1</guid><enclosure url="https://site.example/t/1.torrent" type="application/x-bittorrent"/>
			<torrent:contentLength xmlns:torrent="http://xmlns.ezrss.it/0.1/">90162189176</torrent:contentLength><media:title xmlns:media="http://search.yahoo.com/mrss/">another</media:title>
			<atom:link xmlns:atom="http://www.w3.org/2005/Atom" href="https://site.example/self"/>`,
			Entry{GUID: "https://site.example/t/1", Page: "https://site.example/t/1", Download: "https://site.example/t/1.torrent", Size: 90162189176}},
		"Torznab: attributes": {
			`<title>Harbor Lights</title><link>https://site.example/dl/1?key=x</link><guid>https://site.example/details/1</guid><size>734003200</size>
			<enclosure url="https://site.example/dl/1?key=x" length="734003200" type="application/x-bittorrent"/>
			<z:attr xmlns:z="http://torznab.com/schemas/2015/feed" name="seeders" value="7"/><z:attr xmlns:z="http://torznab.com/schemas/2015/feed" name="infohash" value="A0AD333AD219BC480329B37711496E1F4AB69DD4"/>`,
			Entry{GUID: "https://site.example/details/1", Page: "https://site.example/details/1", Download: "https://site.example/dl/1?key=x", InfoHash: madeHash, Size: 734003200, Seeders: 7}},
		"a tracker's download address, the .torrent's own length, a number that is none": {
			`<title>Rock &amp;amp; Roll &#x200b;100%</title><link>https://site.example/torrents.php?action=download&amp;id=1</link><guid>site-1</guid><size>n/a</size><seeders></seeders>
			<enclosure url="https://site.example/a/100% live #1.torrent" length="35000" type="application/x-bittorrent"/><description>檔案大小：6.17 GB</description>`,
			Entry{GUID: "site-1", Page: "https://site.example/torrents.php?action=download&id=1", Download: "https://site.example/a/100%25 live %231.torrent", Size: 6_170_000_000}},
		"a download link and nothing else": {
			`<title>Harbor Lights</title><link>https://site.example/download.php?id=1</link>`,
			Entry{GUID: "https://site.example/download.php?id=1", Page: "https://site.example/download.php?id=1", Download: "https://site.example/download.php?id=1"}},
		"a post with a podcast and two sizes": {
			`<title>Harbor Lights</title><link>https://site.example/post/1</link><enclosure url="https://site.example/download/1.mp3" length="9000000" type="audio/mpeg"/><description>Size: 1 GB, other size: 2 GB</description>`,
			Entry{GUID: "https://site.example/post/1", Page: "https://site.example/post/1"}},
	} {
		list, err := Parse(strings.NewReader(`<rss version="2.0"><channel><title>x</title><item>` + c.item + `</item></channel></rss>`))
		if err != nil || len(list) != 1 {
			t.Errorf("%s: %v %v", name, list, err)
			continue
		}
		got := list[0]
		if c.want.Title = "Harbor Lights"; strings.Contains(c.item, "[FLAC]") {
			c.want.Title = "Harbor Lights [FLAC]"
		} else if strings.Contains(c.item, "Rock") {
			c.want.Title = "Rock & Roll 100%"
		}
		if c.want.Seeders == 0 {
			c.want.Seeders = -1
		}
		if got != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, c.want)
		}
	}
}

func TestSizesAndTimes(t *testing.T) {
	for s, want := range map[string]int64{"1": 0, "0": 0, "1004326080": 1004326080, "155.3 MiB": 162843852, "700 MB": 700_000_000, "700MB": 700_000_000,
		"1,234.5 MB": 1_234_500_000, "1,234 MB": 1_234_000_000, "1,5 GB": 1_500_000_000, "2 GiB": 2 << 30, "123456 bytes": 123456, "4 201 kb/s": 0, "": 0, "n/a": 0, "1.2.3 GB": 0} {
		if got := readSize(s); got != want {
			t.Errorf("size %q: %d, want %d", s, got, want)
		}
	}
	for s, want := range map[string]string{
		"Thu, 31 Dec 2026 14:11:53 +0800": "2026-12-31T06:11:53Z", "Thu, 1 Jan 2026 04:05:06 GMT": "2026-01-01T04:05:06Z", "Thu, 31 Dec 2026 06:13:02 -0000": "2026-12-31T06:13:02Z",
		"31 Dec 2026 06:13:02 EST": "2026-12-31T11:13:02Z", "Thu, 31 Dec 2026 14:11:53 CST": "2026-12-31T06:11:53Z", "Thu, 31 Dec 26 06:13:02 +0000": "2026-12-31T06:13:02Z",
		"2026-12-31T06:13:02.123456Z": "2026-12-31T06:13:02Z", "2026-12-31 06:13:02": "2026-12-31T06:13:02Z", "2026-12-31": "2026-12-31T00:00:00Z", "soon": "1970-01-01T00:00:00Z",
	} {
		if got := time.UnixMilli(parseTime(s)).UTC().Format(time.RFC3339); got != want {
			t.Errorf("time %q: %s, want %s", s, got, want)
		}
	}
}

// Items are listed by when they are of, also those of a feed's first fetch, a page at a time; what a
// feed did not say before is filled in; and what it never says is taken from another feed's item of
// the same torrent.
func TestItemsOrderAndGaps(t *testing.T) {
	ctx := context.Background()
	s, _, _, _ := newService(t)
	item := func(name, more string) string {
		return "<item><title>" + name + "</title><guid>" + name + "</guid>" + more + "</item>"
	}
	magnet := `<link>magnet:?xt=urn:btih:UCWTGOWSDG6EQAZJWN3RCSLOD5FLNHOU</link>`
	bodies := map[string]string{
		"/a": item("New", "<pubDate>Thu, 31 Dec 2020 10:00:00 GMT</pubDate>"+magnet) + item("Old", "<pubDate>Tue, 1 Dec 2020 10:00:00 GMT</pubDate>"),
		"/b": item("Newer", "<pubDate>Thu, 31 Dec 2020 11:00:00 GMT</pubDate>") +
			item("Middle", "<pubDate>Wed, 30 Dec 2020 10:00:00 GMT</pubDate><size>734003200</size><seeders>7</seeders>"+magnet) + item("Oldest", "<pubDate>Mon, 1 Jun 2020 10:00:00 GMT</pubDate>"),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<rss version="2.0"><channel>` + bodies[r.URL.Path] + `</channel></rss>`))
	}))
	defer srv.Close()
	ids := map[string]int64{}
	for _, p := range []string{"/a", "/b"} {
		src, err := s.Create(ctx, SourceInput{Name: str(p), URL: str(srv.URL + p + "?q=")})
		if err != nil {
			t.Fatal(err)
		}
		ids[p] = src.ID
		if r, err := s.Poll(ctx, src.ID); err != nil || r.New != strings.Count(bodies[p], "<item>") {
			t.Fatalf("poll %s: %+v %v", p, r, err)
		}
	}
	names := func(q ItemQuery) (string, []Item) {
		list, err := s.Items(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var n []string
		for _, it := range list {
			n = append(n, it.Title)
		}
		return strings.Join(n, " "), list
	}
	first, list := names(ItemQuery{Limit: 2})
	if rest, _ := names(ItemQuery{Limit: 9, Before: list[len(list)-1].ID}); first+" | "+rest != "Newer New | Middle Old Oldest" {
		t.Fatalf("in the order %s | %s", first, rest)
	}
	if n := list[1]; n.Size != 734003200 || n.Seeders != 7 { // told by the other feed
		t.Fatalf("the same torrent: %+v", n)
	}
	if live, err := s.Search(ctx, ids["/a"], "new"); err != nil || live[0].Size != 734003200 || live[0].Seeders != 7 || live[1].Size != 0 || live[1].Seeders != -1 {
		t.Fatalf("live: %+v %v", live, err)
	}

	// What the feed says now and did not before; what it no longer says stays.
	bodies["/a"] = item("New", magnet) + item("Old", "<size>2 GiB</size><link>https://site.example/old.torrent</link>")
	if r, err := s.Poll(ctx, ids["/a"]); err != nil || r.New != 0 {
		t.Fatalf("again: %+v %v", r, err)
	}
	if order, list := names(ItemQuery{Source: ids["/a"]}); order != "New Old" || list[1].Size != 2<<30 || list[1].Download != "https://site.example/old.torrent" || list[0].Published == 0 {
		t.Fatalf("filled in: %s %+v", order, list)
	}
}
