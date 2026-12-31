package rss

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The parameter for the words is known by the names sites give it, and the rest of the address stays
// as it is.
func TestFoundSearch(t *testing.T) {
	for feed, want := range map[string]string{
		"https://a.example/?page=rss&c=2_1&f=0&q=":               "https://a.example/?page=rss&c=2_1&f=0&q={keyword}",
		"https://a.example/rss?q=flac":                           "https://a.example/rss?q={keyword}",
		"https://a.example/rss?q":                                "https://a.example/rss?q={keyword}",
		"https://a.example/topics/rss/rss.xml?keyword=":          "https://a.example/topics/rss/rss.xml?keyword={keyword}",
		"https://a.example/rss?keyword=live&sort_id=2&order=a+b": "https://a.example/rss?keyword={keyword}&sort_id=2&order=a+b",
		"https://a.example/RSS/Search?SearchStr=":                "https://a.example/RSS/Search?SearchStr={keyword}",
		"https://a.example/.xml?term=":                           "https://a.example/.xml?term={keyword}",
		"https://a.example/rss?search_text=&cat=1#top":           "https://a.example/rss?search_text={keyword}&cat=1",
		"https://a.example/rss?search=title&word=":               "https://a.example/rss?search=title&word={keyword}", // the empty one of two
		"https://a.example/rss?s=":                               "https://a.example/rss?s={keyword}",
		"https://a.example/rss?s=date":                           "", // an order
		"https://a.example/rss?key=0123abcd":                     "", // a login
		"https://a.example/rss?cat=":                             "",
		"https://a.example/rss":                                  "",
	} {
		if got := foundSearch(feed); got != want {
			t.Errorf("%s\n got %q\nwant %q", feed, got, want)
		}
	}
}

func TestSearchAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"https://a.example/find?wort={keyword}&n=1":        "https://a.example/find?wort=AC%2FDC+%26+%E5%A4%9C&n=1",
		"https://a.example/rss-{keyword}.xml":              "https://a.example/rss-AC%2FDC%20&%20%E5%A4%9C.xml",
		" https://a.example/s/%7Bkeyword%7D/rss?x=1 ":      "https://a.example/s/AC%2FDC%20&%20%E5%A4%9C/rss?x=1",
		"https://a.example/{Keyword}?again={keyword}#here": "https://a.example/AC%2FDC%20&%20%E5%A4%9C?again=AC%2FDC+%26+%E5%A4%9C",
		"https://a.example/other?keyword=":                 "https://a.example/other?keyword=AC%2FDC+%26+%E5%A4%9C",
	} {
		search, err := checkSearch(raw)
		if got := searchAddress(search, " AC/DC & 夜 "); err != nil || got != want {
			t.Errorf("%s\n got %q %v\nwant %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"https://a.example/rss?x=", "https://a.example/rss#{keyword}", "https://{keyword}.example/rss", "ftp://a.example/{keyword}", "{keyword}"} {
		if got, err := checkSearch(raw); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s was taken: %q %v", raw, got, err)
		}
	}
	if got, err := checkSearch("  "); got != "" || err != nil {
		t.Errorf("empty: %q %v", got, err)
	}
}

// A site is searched by its own parameter or at the address set for it, and only the feed's site gets
// the cookie.
func TestSearchElsewhere(t *testing.T) {
	ctx := context.Background()
	s, _, _, _ := newService(t)
	var asked, cookie string
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked, cookie = r.URL.RequestURI(), r.Header.Get("Cookie")
		w.Write([]byte(`<rss version="2.0"><channel><title>t</title><item><title>Made-up Song FLAC</title><guid>1</guid></item></channel></rss>`))
	})
	own, other := httptest.NewServer(h), httptest.NewServer(h)
	defer own.Close()
	defer other.Close()

	src, err := s.Create(ctx, SourceInput{Name: str("Keyword"), URL: str(own.URL + "/rss.xml?keyword=&sort=1"), Cookie: str("a=b")})
	if err != nil || !src.Searchable || src.SearchURL != "" || src.SearchFound != own.URL+"/rss.xml?keyword={keyword}&sort=1" {
		t.Fatalf("create %+v %v", src, err)
	}
	if list, err := s.Search(ctx, src.ID, "夜 song"); err != nil || len(list) != 1 || asked != "/rss.xml?keyword=%E5%A4%9C+song&sort=1" || cookie != "a=b" {
		t.Fatalf("by keyword: %v %v, asked %s with %q", list, err, asked, cookie)
	}

	// An address of its own goes before what was found; the cookie stays at the feed's site.
	if src, err = s.Update(ctx, src.ID, SourceInput{SearchURL: str(other.URL + "/find/{keyword}/rss")}); err != nil || src.SearchURL != other.URL+"/find/{keyword}/rss" {
		t.Fatalf("update %+v %v", src, err)
	}
	if _, err := s.Search(ctx, src.ID, "a b"); err != nil || asked != "/find/a%20b/rss" || cookie != "" {
		t.Fatalf("elsewhere: %v, asked %s with %q", err, asked, cookie)
	}
	if _, err := s.Update(ctx, src.ID, SourceInput{SearchURL: str(own.URL + "/find")}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an address without a place for the words: %v", err)
	}
	// Another change keeps it; emptied, the feed's own counts again.
	if src, err = s.Update(ctx, src.ID, SourceInput{Name: str("Renamed")}); err != nil || src.SearchURL == "" {
		t.Fatalf("renamed %+v %v", src, err)
	}
	if src, err = s.Update(ctx, src.ID, SourceInput{SearchURL: str("")}); err != nil || src.SearchURL != "" || !src.Searchable {
		t.Fatalf("emptied %+v %v", src, err)
	}
	if src, err = s.Update(ctx, src.ID, SourceInput{URL: str(own.URL + "/rss.xml")}); err != nil || src.Searchable {
		t.Fatalf("without a search %+v %v", src, err)
	}
	if _, err := s.Search(ctx, src.ID, "a"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("searched without a search: %v", err)
	}
}
