package reason

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestOf(t *testing.T) {
	for text, want := range map[string]string{
		"":                             `null`,
		"dial tcp: connection refused": `null`,
		"wrong password":               `{"reason":"wrong_password"}`,
		"the link answered HTTP 403":   `{"reason":"link_http","params":{"status":"403"}}`,
		"invalid request: a category of that name exists": `{"reason":"category_exists"}`,
		"invalid request: “A” already counts as “B”":      `{"reason":"artist_same","params":{"keep":"A","name":"B"}}`,
		"not found: album 12":                             `{"reason":"no_album","params":{"id":"12"}}`,
		"not found: bookmark 3":                           `{"reason":"not_found","detail":"bookmark 3"}`,
		"split into 12 songs by the CUE sheet":            `{"reason":"cue_split","params":{"count":"12"}}`,
		`"a.exe" is not a file that can be imported: a direct download is an audio file or a .zip of them`: `{"reason":"link_type","params":{"name":"a.exe"}}`,
		"cannot fetch it: NAS: the storage location cannot be reached: dial tcp 192.0.2.1:445: i/o timeout": `{"reason":"fetch_failed","detail":` +
			`{"reason":"of","params":{"what":"NAS"},"detail":{"reason":"store_offline","detail":"dial tcp 192.0.2.1:445: i/o timeout"}}}`,
		"the storage location refused its keys or sign-in: invalid_client: AADSTS7000215": `{"reason":"onedrive_secret"}`,
		"the storage location refused its keys or sign-in: 403 Forbidden":                 `{"reason":"store_auth","detail":"403 Forbidden"}`,
		"the sign-in was not completed: access_denied ":                                   `{"reason":"onedrive_denied"}`,
		"the sign-in was not completed: server_error try later":                           `{"reason":"onedrive_failed","detail":"server_error try later"}`,
		"the disk would drop below its free-space reserve (4 GB)":                         `{"reason":"disk_reserve","params":{"gb":"4"}}`,
		"waiting for staging space: not enough staging space: 900 MB needed, more than the 800 MB staging budget": `{"reason":"waits_room","detail":` +
			`{"reason":"no_room_ever","params":{"limit":"800","need":"900"}}}`,
		"MusicBrainz did not answer; try again in a minute (timeout)": `{"reason":"mb_busy","detail":"timeout"}`,
		// As they were stored before the texts were in English.
		"Bangumi 不再接受這個連結（授權過期或被撤銷），請重新連結。": `{"reason":"bgm_refused"}`,
	} {
		got, _ := json.Marshal(Of(text))
		if string(got) != want {
			t.Errorf("%q\n got %s\nwant %s", text, got, want)
		}
	}
}

// What Is adds is beside the fields of the thing it is about.
func TestIs(t *testing.T) {
	type thing struct {
		Error string `json:"error,omitempty"`
	}
	for text, want := range map[string]string{
		"":          `{}`,
		"odd":       `{"error":"odd"}`,
		"not found": `{"error":"not found","error_is":{"reason":"not_found"}}`,
	} {
		got, _ := json.Marshal(struct {
			thing
			Is
		}{thing{text}, For(text)})
		if string(got) != want {
			t.Errorf("%q: %s, want %s", text, got, want)
		}
	}
}

// older are texts no longer written, which stored errors may have, and some that are not written as
// one: what another service says, several values as one.
var older = map[string]bool{
	"the stored copy is not the file ({more}); it was removed":      true,
	"OneDrive's copy is not the file ({more}); it was removed":      true,
	"the sign-in was not completed: access_denied{more}":            true,
	"Bangumi 不再接受這個連結（授權過期或被撤銷），請重新連結。":                             true,
	"Discord 不再接受這個連結（授權被撤銷或已失效），請重新連結。":                            true,
	"Discord 拒絕用這個連結更新狀態，換了新的授權也一樣：請確認應用程式的 Social SDK 仍然開著，再重新連結。": true,
	"「{keep}」已經記為「{name}」":                                          true,
}

// Every text of the table is one the server writes: a change of its words there is one here too.
func TestTextsAreWritten(t *testing.T) {
	verb := regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z]`)
	written := map[string]bool{}
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "reason") {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
				if s, err := strconv.Unquote(l.Value); err == nil {
					s = strings.TrimPrefix(verb.ReplaceAllString(s, "{}"), "{}: ")
					written[strings.TrimSpace(strings.ReplaceAll(s, "{}/{}", "{}"))] = true
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var is func(text string) bool
	is = func(text string) bool { // as one, or put together of others: "one: another", "one (more)"
		text = strings.TrimSpace(text)
		if written[text] || text == "{}" {
			return true
		}
		if head, ok := strings.CutSuffix(text, "{}"); ok { // what follows varies
			for w := range written {
				if strings.HasPrefix(w+" ", head) {
					return true
				}
			}
		}
		for i := range text {
			if (strings.HasPrefix(text[i:], ": ") || strings.HasPrefix(text[i:], " (")) && is(text[:i]) &&
				(is(text[i+2:]) || is(strings.TrimSuffix(text[i+2:], ")")) || written["{}"+text[i:]]) {
				return true
			}
			if strings.HasPrefix(text[i:], "{}") && i > 0 && i+2 < len(text) && is(text[:i]) && is(text[i+2:]) {
				return true
			}
		}
		return false
	}
	seen := map[string]string{}
	for _, r := range reasons {
		for _, text := range r.texts {
			if c, ok := seen[text]; ok {
				t.Errorf("%q is both %s and %s", text, c, r.code)
			}
			seen[text] = r.code
			if !older[text] && !is(param.ReplaceAllString(text, "{}")) {
				t.Errorf("%s: nothing writes %q", r.code, text)
			}
		}
	}
}
