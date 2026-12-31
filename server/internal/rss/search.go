package rss

import (
	"net/url"
	"regexp"
	"strings"
)

// keyword stands where the words go in the address of a site's search.
const keyword = "{keyword}"

// Copied from a browser's address bar the mark comes percent-encoded.
var keywordMark = regexp.MustCompile(`(?i)(\{|%7b)keyword(\}|%7d)`)

// What sites call the parameter with the words, without case, "_" and "-".
var searchNames = nameSet(`keyword keywords kw kwd query search searchtext searchstr searchstring searchterm searchterms
	searchkey searchkeyword searchkeywords searchword searchwords searchquery srchtxt term terms word words wd`)

// These mean other things as well (a sort order, an API key): taken for a search only where they are
// left empty.
var maybeNames = nameSet(`s k key find name title text`)

func nameSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(s) {
		m[n] = true
	}
	return m
}

// foundSearch is how to search by a feed's own address: with the words in the parameter that is there
// for them, the rest as it is. Empty when it has none.
func foundSearch(feed string) string {
	u, err := url.Parse(feed)
	if err != nil {
		return ""
	}
	parts := strings.Split(u.RawQuery, "&")
	best, at := 0, -1
	for i, p := range parts {
		raw, value, _ := strings.Cut(p, "=")
		name, err := url.QueryUnescape(raw)
		if err != nil {
			continue
		}
		name = strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(name))
		rank := 0
		switch {
		case name == "q":
			rank = 4
		case searchNames[name] && value == "":
			rank = 3
		case searchNames[name]:
			rank = 2
		case maybeNames[name] && value == "":
			rank = 1
		}
		if rank > best {
			best, at = rank, i
		}
	}
	if at < 0 {
		return ""
	}
	name, _, _ := strings.Cut(parts[at], "=")
	parts[at] = name + "=" + keyword
	u.RawQuery, u.Fragment, u.RawFragment = strings.Join(parts, "&"), "", ""
	return u.String()
}

// checkSearch is a search address as the user gave it, checked: empty, or with the mark in its path or
// its parameters, put there when the parameter for the words is one of those known.
func checkSearch(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	s, err := checkURL(keywordMark.ReplaceAllString(raw, keyword))
	if err != nil {
		return "", err
	}
	if s, _, _ = strings.Cut(s, "#"); strings.Contains(s, keyword) {
		return s, nil
	}
	if s = foundSearch(s); s == "" {
		return "", invalid("the search address must have %s where the words go", keyword)
	}
	return s, nil
}

// searchAddress puts the words into a search address.
func searchAddress(search, term string) string {
	term = strings.TrimSpace(term)
	path, query, has := strings.Cut(search, "?")
	path = strings.ReplaceAll(path, keyword, url.PathEscape(term))
	if !has {
		return path
	}
	return path + "?" + strings.ReplaceAll(query, keyword, url.QueryEscape(term))
}
