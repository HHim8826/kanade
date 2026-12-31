package rss

import (
	"encoding/xml"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// What a feed says of a torrent beyond RSS itself has no one form: Nyaa, SubsPlease, Mikan, the ezRSS
// and Torznab namespaces and others each have elements of their own, Tokyo Tosho writes it into the
// description. So it is read by what the elements are called, whatever their namespace, and then from
// the description.

type xmlExtra struct {
	XMLName  xml.Name
	Attrs    []xml.Attr `xml:",any,attr"`
	Text     string     `xml:",chardata"`
	Children []xmlExtra `xml:",any"`
}

func (x xmlExtra) attr(name string) string {
	for _, a := range x.Attrs {
		if strings.EqualFold(a.Name.Local, name) {
			return a.Value
		}
	}
	return ""
}

type extra struct {
	size, seeders, hash, magnet, date string
}

func (f *extra) read(list []xmlExtra) {
	for _, x := range list {
		name, value := x.XMLName.Local, x.Text
		if name == "attr" { // <torznab:attr name="size" value="1234"/>
			name, value = x.attr("name"), x.attr("value")
		}
		switch strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(name)) {
		case "size", "contentlength", "filesize":
			f.size = first(f.size, value)
		case "seeders", "seeds", "seeder":
			f.seeders = first(f.seeders, value)
		case "infohash", "btih":
			f.hash = first(f.hash, value)
		case "magneturi", "magneturl", "magnet", "magnetlink":
			f.magnet = first(f.magnet, value)
		case "pubdate":
			if value = strings.TrimSpace(value); strings.Contains(x.XMLName.Space, "mikan") && zoneless.MatchString(value) {
				value += "+08:00" // Mikan's clock, which it does not say
			}
			f.date = first(f.date, value)
		case "content": // <media:content fileSize="1234" url="….torrent"/>, not one of a picture
			if strings.Contains(x.attr("type"), "bittorrent") || isTorrent(x.attr("url")) {
				f.size = first(f.size, x.attr("fileSize"))
			}
		case "torrent", "group":
			f.read(x.Children)
		}
	}
}

// finish fills in what the item's own links did not tell: the download, its hash, size and seeders.
func (e *Entry) finish(x extra, link, guid, about string) {
	if e.Download == "" && isMagnet(x.magnet) {
		e.Download = strings.TrimSpace(x.magnet)
	}
	links := hrefs(about)
	if e.Download == "" {
		for _, l := range links { // a .torrent before a magnet: it comes with its files
			if isTorrent(l) || e.Download == "" && isMagnet(l) {
				if e.Download = fixLink(l); isTorrent(l) {
					break
				}
			}
		}
	}
	if e.InfoHash == "" {
		e.InfoHash = first(magnetHash(e.Download), magnetHash(x.magnet))
	}
	if e.InfoHash == "" { // the magnet beside this very download in the description; others there may be of other torrents
		hash, same, more := "", false, false
		for _, l := range links {
			same = same || fixLink(l) == e.Download
			if h := magnetHash(l); h != "" {
				more = more || hash != "" && hash != h
				hash = h
			}
		}
		if same && !more {
			e.InfoHash = hash
		}
	}
	if e.Download == "" && fetches(link) {
		e.Download = fixLink(link)
	}
	if e.InfoHash == "" && e.Download != "" && !isWeb(guid) { // SubsPlease's ids are the hashes; an article's may only look like one
		e.InfoHash = normHash(guid)
	}
	switch {
	case e.Download != "":
	case e.InfoHash != "": // a hash alone is enough for a magnet link
		e.Download = "magnet:?xt=urn:btih:" + e.InfoHash + "&dn=" + url.QueryEscape(e.Title)
	}
	e.Size = first64(readSize(x.size), e.Size, sizeIn(about), magnetSize(e.Download))
	if n, err := strconv.Atoi(strings.TrimSpace(x.seeders)); err == nil && n >= 0 {
		e.Seeders = n
	}
}

func first64(v ...int64) int64 {
	for _, n := range v {
		if n != 0 {
			return n
		}
	}
	return 0
}

var (
	hrefRe = regexp.MustCompile(`(?i)href\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	tagRe  = regexp.MustCompile(`<[^>]*>`)
)

// hrefs are the links of a description.
func hrefs(about string) []string {
	var out []string
	for _, m := range hrefRe.FindAllStringSubmatch(about, 200) {
		out = append(out, strings.TrimSpace(html.UnescapeString(m[1]+m[2])))
	}
	return out
}

var (
	entityRe = regexp.MustCompile(`&(?:#[0-9]+|#[xX][0-9a-fA-F]+|[a-zA-Z][a-zA-Z0-9]*);`)
	unseen   = strings.NewReplacer("\u200b", "", "\u2060", "", "\ufeff", "", "\u00ad", "")
)

// cleanTitle is a title in one line, without marks nobody sees, and once more unescaped where the site
// escaped it twice.
func cleanTitle(s string) string {
	return clean(unseen.Replace(entityRe.ReplaceAllStringFunc(s, html.UnescapeString)))
}

const (
	leastSize    = 1 << 10 // no torrent holds less: a number put there for want of one
	leastContent = 1 << 20 // an enclosure's length may be that of the .torrent file itself
)

// contentSize is an enclosure's length where it can be that of what the torrent holds.
func contentSize(s string) int64 {
	if n := readSize(s); n >= leastContent {
		return n
	}
	return 0
}

// readSize reads bytes ("1234567") or a size with its unit; 0 when it is none.
func readSize(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		n = parseSize(s)
	}
	if n < leastSize {
		return 0
	}
	return n
}

var (
	sizeRe  = regexp.MustCompile(`(?i)^\s*([0-9][0-9.,]*)\s*([KMGT]?)(I?)(?:B|bytes?)\s*$`)
	sizesRe = regexp.MustCompile(`(?i)(?:\b(?:file ?)?size|大小|[体體][积積]|容量|サイズ)\s*[:：]\s*([0-9][0-9.,]*\s*[KMGT]?I?B)\b`)
)

// sizeIn is the size a description gives by name ("Size: 316.91MB"), when it gives only one.
func sizeIn(about string) int64 {
	if len(about) > 64<<10 {
		about = about[:64<<10]
	}
	var size int64
	for _, m := range sizesRe.FindAllStringSubmatch(html.UnescapeString(tagRe.ReplaceAllString(about, " ")), 20) {
		n := parseSize(m[1])
		if n < leastContent || size != 0 && size != n {
			return 0
		}
		size = n
	}
	return size
}

// magnetSize is a magnet link's exact length (xl), which some have.
func magnetSize(link string) int64 {
	if !isMagnet(link) {
		return 0
	}
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil {
		return 0
	}
	return contentSize(u.Query().Get("xl"))
}

// parseSize reads "155.3 MiB", "3.1 GiB", "700 MB" or "1,234.5 MB".
func parseSize(s string) int64 {
	m := sizeRe.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	num := m[1]
	if i := strings.LastIndexByte(num, ','); i >= 0 {
		if strings.Contains(num, ".") || len(num)-i == 4 { // thousands
			num = strings.ReplaceAll(num, ",", "")
		} else { // a decimal comma
			num = strings.Replace(num, ",", ".", 1)
		}
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0
	}
	base := 1000.0
	if m[3] != "" {
		base = 1024
	}
	exp := strings.Index("KMGT", strings.ToUpper(m[2])) + 1
	if m[2] == "" {
		exp = 0
	}
	for i := 0; i < exp; i++ {
		v *= base
	}
	if v > 1<<60 {
		return 0
	}
	return int64(v)
}

var (
	zoneless = regexp.MustCompile(`^\d{4}-\d\d-\d\d[T ]\d\d:\d\d(:\d\d(\.\d+)?)?$`)
	zoneName = regexp.MustCompile(`\b(UT|EST|EDT|CST|CDT|MST|MDT|PST|PDT|JST|KST|HKT|CET|CEST|BST)$`)
	zones    = map[string]string{"UT": "+0000", "EST": "-0500", "EDT": "-0400", "CST": "+0800", "CDT": "-0500", "MST": "-0700", "MDT": "-0600",
		"PST": "-0800", "PDT": "-0700", "JST": "+0900", "KST": "+0900", "HKT": "+0800", "CET": "+0100", "CEST": "+0200", "BST": "+0100"}
	layouts = []string{"Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST", "Mon, 2 Jan 2006 15:04 -0700", "Mon, 2 Jan 2006 15:04 MST",
		"2 Jan 2006 15:04:05 -0700", "2 Jan 2006 15:04:05 MST", "Mon, 2 Jan 06 15:04:05 -0700", "Mon, 2 Jan 06 15:04:05 MST", "Monday, 2 January 2006 15:04:05 -0700",
		time.RFC3339, "2006-01-02T15:04:05Z0700", "2006-01-02T15:04Z07:00", "2006-01-02 15:04:05 -0700", "2006-01-02 15:04:05Z07:00", "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"}
)

// parseTime reads the forms feeds write a time in, 0 when it is none of them. Go takes a zone's name
// it does not know for UTC, so those of RFC 822 and a few more are said as numbers first (CST as China's: the sites
// this is for that write it are there).
func parseTime(s string) int64 {
	s = zoneName.ReplaceAllStringFunc(clean(s), func(z string) string { return zones[z] })
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil && t.Year() > 1970 {
			return t.UnixMilli()
		}
	}
	return 0
}
