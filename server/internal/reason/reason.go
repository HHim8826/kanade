// Package reason tells what went wrong as a code and its parameters, for a client to say in the
// user's language (D17). The errors themselves stay English sentences, in the log, the database
// and the API's "error"; which of them are known, and by what code, is in one table here, so those
// stored before there were codes have one too.
package reason

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Reason is a known error. Detail is what it says beyond that: a Reason again, or a text (a
// diagnosis, of another service often).
type Reason struct {
	Code   string            `json:"reason"`
	Params map[string]string `json:"params,omitempty"`
	Detail any               `json:"detail,omitempty"`
}

// Is goes in the JSON of what has an error, beside it.
type Is struct {
	ErrorIs *Reason `json:"error_is,omitempty"`
}

func For(text string) Is { return Is{Of(text)} }

// pattern is a text of the table with parameters. {error} in it is the detail, and {more} is left out.
type pattern struct {
	code, head string // head: the text up to the first parameter
	re         *regexp.Regexp
	names      []string
}

type known struct {
	exact    map[string]string // text -> code
	exacts   []string          // in the table's order
	patterns []pattern
}

var param = regexp.MustCompile(`\{(\w+)\}`)

var table = sync.OnceValue(func() known {
	k := known{exact: map[string]string{}}
	for _, r := range reasons {
		for _, text := range r.texts {
			at := param.FindAllStringSubmatchIndex(text, -1)
			if at == nil {
				k.exact[text] = r.code
				k.exacts = append(k.exacts, text)
				continue
			}
			p := pattern{code: r.code, head: text[:at[0][0]]}
			expr, from := "(?s)^", 0
			for i, m := range at {
				expr += regexp.QuoteMeta(text[from:m[0]])
				switch {
				case text[m[2]:m[3]] == "more":
					expr += "(.*)"
				case i == len(at)-1:
					expr += "(.+)"
				default:
					expr += "(.+?)"
				}
				p.names = append(p.names, text[m[2]:m[3]])
				from = m[1]
			}
			p.re = regexp.MustCompile(expr + regexp.QuoteMeta(text[from:]) + "$")
			k.patterns = append(k.patterns, p)
		}
	}
	return k
})

// wrappers come before what is wrong and say nothing of it.
var wrappers = []string{"invalid request: ", "invalid setting: ", "invalid source: ", "this file cannot be uploaded: ", "another file was sent as this one: ",
	"reading the file: ", "reading the original: ", "reading the file keeps failing: "}

// Of is what text, an error's, is known as; nil when it is not.
func Of(text string) *Reason {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	for _, w := range wrappers {
		if rest, ok := strings.CutPrefix(text, w); ok {
			return Of(rest)
		}
	}
	if r := whole(text); r != nil {
		return r
	}
	// Known within: "its name: what is wrong", as errors are wrapped.
	for at := 0; ; {
		i := strings.Index(text[at:], ": ")
		if i < 0 {
			return nil
		}
		at += i + 2
		if r := whole(text[at:]); r != nil {
			return &Reason{Code: "of", Params: map[string]string{"what": text[:at-2]}, Detail: r}
		}
	}
}

func whole(text string) *Reason {
	k := table()
	if code, ok := k.exact[text]; ok {
		return &Reason{Code: code}
	}
	for _, p := range k.patterns {
		if !strings.HasPrefix(text, p.head) {
			continue
		}
		m := p.re.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		r := &Reason{Code: p.code}
		for i, name := range p.names {
			switch name {
			case "error":
				r.Detail = detail(m[i+1])
			case "more":
			default:
				if r.Params == nil {
					r.Params = map[string]string{}
				}
				v := m[i+1]
				if q, err := strconv.Unquote(v); err == nil && v[0] == '"' {
					v = q
				}
				r.Params[name] = v
			}
		}
		return r
	}
	// One with more said after it: "what is wrong: why", "what is wrong (why)".
	for _, t := range k.exacts {
		if rest, ok := strings.CutPrefix(text, t); ok {
			if d, ok := strings.CutPrefix(rest, ": "); ok {
				return &Reason{Code: k.exact[t], Detail: detail(d)}
			}
			if d, ok := strings.CutPrefix(rest, " ("); ok {
				return &Reason{Code: k.exact[t], Detail: detail(strings.TrimSuffix(d, ")"))}
			}
		}
	}
	return nil
}

func detail(text string) any {
	if r := Of(text); r != nil {
		return r
	}
	return text
}
