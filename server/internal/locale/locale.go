// Package locale is the languages the interface is in (D17), for the few things the server says
// itself: the pages a sign-in elsewhere ends on, and Discord's status. All else is said by the
// client (js/i18n.js), which has the same languages and picks one of a browser's the same way.
package locale

import (
	"slices"
	"strconv"
	"strings"
)

// Base is what is shown until chosen otherwise.
const Base = "zh-Hant"

var Codes = []string{Base, "zh-Hans", "en", "ja"}

// Match is the first language of ours that an Accept-Language header asks for, "" for none.
// Chinese goes by its script, or where none is said by the region; "zh" alone is the base.
func Match(accept string) string {
	type choice struct {
		tag string
		q   float64
	}
	var list []choice
	for part := range strings.SplitSeq(accept, ",") {
		tag, params, _ := strings.Cut(part, ";")
		q := 1.0
		if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			q, _ = strconv.ParseFloat(strings.TrimSpace(v), 64)
		}
		if tag = strings.TrimSpace(tag); tag != "" && q > 0 {
			list = append(list, choice{tag, q})
		}
	}
	slices.SortStableFunc(list, func(a, b choice) int { // those liked alike as they are listed
		switch {
		case a.q > b.q:
			return -1
		case a.q < b.q:
			return 1
		}
		return 0
	})
	for _, c := range list {
		if code := of(c.tag); code != "" {
			return code
		}
	}
	return ""
}

func of(tag string) string {
	parts := strings.Split(strings.ToLower(strings.ReplaceAll(tag, "_", "-")), "-")
	switch parts[0] {
	case "en", "ja":
		return parts[0]
	case "zh":
	default:
		return ""
	}
	for _, p := range parts[1:] {
		switch p {
		case "hant":
			return Base
		case "hans":
			return "zh-Hans"
		}
	}
	for _, p := range parts[1:] {
		if p == "cn" || p == "sg" || p == "my" {
			return "zh-Hans"
		}
	}
	return Base
}
