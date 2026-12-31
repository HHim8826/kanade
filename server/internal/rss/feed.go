// Package rss polls RSS and Atom sources of torrents (plan §3, P2-5): parsing, de-duplication,
// keyword rules and optional automatic download.
package rss

import (
	"encoding/base32"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/text/encoding/htmlindex"
)

// Limits for one fetch (plan §3: bounded response size and item count).
const (
	maxFeedBytes = 5 << 20
	maxEntries   = 500
)

// Entry is one item of a feed.
type Entry struct {
	GUID      string `json:"guid"`
	Title     string `json:"title"`
	Page      string `json:"page,omitempty"`     // the item's web page
	Download  string `json:"download,omitempty"` // a .torrent URL or magnet link; "" when there is only a page
	InfoHash  string `json:"info_hash,omitempty"`
	Size      int64  `json:"size,omitempty"` // bytes; 0 when unknown
	Seeders   int    `json:"seeders"`        // -1 when unknown
	Published int64  `json:"published_at,omitempty"`
}

type enclosure struct {
	URL    string `xml:"url,attr"`
	Type   string `xml:"type,attr"`
	Length string `xml:"length,attr"`
}

// xmlText is an element that may come more than once under one name, from several namespaces.
type xmlText struct {
	XMLName xml.Name
	Text    string `xml:",chardata"`
}

type xmlItem struct {
	Titles       []xmlText   `xml:"title"`
	Links        []xmlText   `xml:"link"`
	GUID         string      `xml:"guid"`
	PubDate      string      `xml:"pubDate"`
	DCDate       string      `xml:"http://purl.org/dc/elements/1.1/ date"`
	Descriptions []xmlText   `xml:"description"`
	Encoded      string      `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
	Enclosures   []enclosure `xml:"enclosure"`
	More         []xmlExtra  `xml:",any"` // what sites add in namespaces of their own (extra.go)
}

type xmlEntry struct {
	Title string `xml:"title"`
	ID    string `xml:"id"`
	Links []struct {
		Href   string `xml:"href,attr"`
		Rel    string `xml:"rel,attr"`
		Type   string `xml:"type,attr"`
		Length string `xml:"length,attr"`
	} `xml:"link"`
	Updated   string     `xml:"updated"`
	Published string     `xml:"published"`
	Summary   string     `xml:"summary"`
	Content   string     `xml:"content"`
	More      []xmlExtra `xml:",any"`
}

type xmlFeed struct {
	XMLName xml.Name
	Channel struct {
		Items []xmlItem `xml:"item"`
	} `xml:"channel"`
	Items   []xmlItem  `xml:"item"`  // RSS 1.0 keeps items outside the channel
	Entries []xmlEntry `xml:"entry"` // Atom
}

var ErrTooLarge = fmt.Errorf("the feed is larger than %d MB", maxFeedBytes>>20)

// Parse reads an RSS 2.0, RSS 1.0 or Atom document, keeping at most 500 entries.
func Parse(r io.Reader) ([]Entry, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxFeedBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFeedBytes {
		return nil, ErrTooLarge
	}
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	dec.Strict = false
	dec.CharsetReader = func(label string, in io.Reader) (io.Reader, error) {
		enc, err := htmlindex.Get(label)
		if err != nil {
			return nil, err
		}
		return enc.NewDecoder().Reader(in), nil
	}
	var f xmlFeed
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("not an RSS or Atom feed: %w", err)
	}
	switch f.XMLName.Local {
	case "rss", "feed", "RDF":
	default:
		return nil, errors.New("not an RSS or Atom feed")
	}
	out := []Entry{}
	for _, it := range append(f.Channel.Items, f.Items...) {
		out = append(out, fromItem(it))
	}
	for _, e := range f.Entries {
		out = append(out, fromAtom(e))
	}
	if len(out) > maxEntries {
		out = out[:maxEntries]
	}
	return out, nil
}

// own is the item's own element of those under one name: the feed's, not a media:title or atom:link.
func own(list []xmlText) string {
	var other string
	for _, x := range list {
		switch x.XMLName.Space {
		case "", "http://purl.org/rss/1.0/":
			if t := strings.TrimSpace(x.Text); t != "" {
				return t
			}
		}
		other = first(other, x.Text)
	}
	return other
}

func fromItem(it xmlItem) Entry {
	e := Entry{Title: cleanTitle(own(it.Titles)), Seeders: -1}
	link, guid := own(it.Links), strings.TrimSpace(it.GUID)
	var x extra
	x.read(it.More)
	about := it.Encoded
	for _, d := range it.Descriptions {
		about += " " + d.Text
	}
	var enclosed string // the download as the feed has it: an item without an id is known by that
	for _, enc := range it.Enclosures {
		u := fixLink(enc.URL)
		if e.Download == "" && (strings.Contains(enc.Type, "bittorrent") || isTorrent(u) || isMagnet(u) || !isMedia(enc.Type) && fetches(u)) {
			e.Download, e.Size, enclosed = u, contentSize(enc.Length), enc.URL
		}
	}
	if l := fixLink(link); e.Download == "" && (isTorrent(l) || isMagnet(l)) {
		e.Download = l
	}
	e.InfoHash = first(normHash(x.hash), magnetHash(e.Download))
	e.finish(x, link, guid, about)
	switch {
	case isWeb(guid) && guid != e.Download:
		e.Page = guid
	case isWeb(link) && (fixLink(link) != e.Download || !isTorrent(e.Download)):
		e.Page = link
	}
	e.Published = first64(parseTime(first(it.PubDate, it.DCDate)), parseTime(x.date))
	e.GUID = first(guid, link, enclosed, e.Download, e.Title+"|"+strings.TrimSpace(it.PubDate))
	return e
}

func fromAtom(a xmlEntry) Entry {
	e := Entry{Title: cleanTitle(a.Title), Seeders: -1}
	var x extra
	x.read(a.More)
	for _, l := range a.Links {
		h := fixLink(l.Href)
		switch {
		case e.Download == "" && (l.Rel == "enclosure" || strings.Contains(l.Type, "bittorrent")) && (isTorrent(h) || isMagnet(h) || strings.Contains(l.Type, "bittorrent")):
			e.Download, e.Size = h, contentSize(l.Length)
		case e.Page == "" && (l.Rel == "" || l.Rel == "alternate") && isWeb(h):
			if isTorrent(h) || isMagnet(h) {
				if e.Download == "" {
					e.Download = h
				}
			} else {
				e.Page = h
			}
		}
	}
	id := strings.TrimSpace(a.ID)
	e.InfoHash = first(normHash(x.hash), magnetHash(e.Download))
	e.finish(x, e.Page, id, a.Summary+" "+a.Content)
	e.Published = first64(parseTime(first(a.Published, a.Updated)), parseTime(x.date))
	e.GUID = first(id, e.Page, e.Download, e.Title)
	return e
}

func first(v ...string) string {
	for _, s := range v {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

func isWeb(s string) bool { return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") }

func isMagnet(s string) bool { return strings.HasPrefix(strings.TrimSpace(s), "magnet:?") }

// isTorrent reports whether a link is to a .torrent file: by its name, or as Nyaa's /view/1/torrent (a
// page about torrents, /tag/torrent, is none).
func isTorrent(s string) bool {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || !isWeb(s) {
		return false
	}
	p := strings.ToLower(u.Path)
	return strings.HasSuffix(p, ".torrent") || numbered.MatchString(p)
}

// fetches reports whether a link looks like one that gives a file rather than a page: a tracker's
// download.php?id=1, /torrents/download/1 or torrents.php?action=download.
func fetches(s string) bool {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || !isWeb(s) {
		return false
	}
	for _, part := range strings.Split(strings.ToLower(u.Path), "/") {
		switch part {
		case "download", "download.php", "downloadtorrent", "dl", "dl.php":
			return true
		}
	}
	return strings.EqualFold(u.Query().Get("action"), "download") || strings.EqualFold(u.Query().Get("do"), "download")
}

func isMedia(t string) bool {
	return strings.HasPrefix(t, "audio/") || strings.HasPrefix(t, "video/") || strings.HasPrefix(t, "image/")
}

// fixLink is a link as a request can use it: some sites put the title into it as it is, with a "%" that
// starts no code, or a "#" in the middle of the name or before more of the address.
func fixLink(s string) string {
	s = strings.TrimSpace(s)
	if !isWeb(s) || !strings.ContainsAny(s, "%#") {
		return s
	}
	hex := func(i int) bool { return i < len(s) && strings.IndexByte("0123456789abcdefABCDEF", s[i]) >= 0 }
	more := max(strings.LastIndex(strings.ToLower(s), ".torrent"), strings.LastIndexByte(s, '&'))
	var b strings.Builder
	for i := range len(s) {
		switch {
		case s[i] == '%' && !(hex(i+1) && hex(i+2)):
			b.WriteString("%25")
		case s[i] == '#' && i < more:
			b.WriteString("%23")
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

var (
	hexHash    = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
	base32Hash = regexp.MustCompile(`^[A-Za-z2-7]{32}$`)
	numbered   = regexp.MustCompile(`/[0-9]+/torrent$`)
	btihParam  = regexp.MustCompile(`(?i)urn:btih:([0-9a-z]+)`)
)

// normHash turns a hex or base32 info hash into lowercase hex.
func normHash(s string) string {
	s = strings.TrimSpace(s)
	switch {
	case hexHash.MatchString(s):
		return strings.ToLower(s)
	case base32Hash.MatchString(s):
		if b, err := base32.StdEncoding.DecodeString(strings.ToUpper(s)); err == nil {
			return hex.EncodeToString(b)
		}
	}
	return ""
}

func magnetHash(link string) string {
	if !isMagnet(link) {
		return ""
	}
	if m := btihParam.FindStringSubmatch(link); m != nil {
		return normHash(m[1])
	}
	return ""
}
