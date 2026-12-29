package library

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

func said(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Every code the server says is in the table, with the parameters its sentence names.
func TestSummariesAreComplete(t *testing.T) {
	call := regexp.MustCompile(`Say\("(\w+\.\w+|undo)"((?:, "\w+", (?:[^,()]|\((?:[^()]|\([^()]*\))*\))+)*)\)`)
	named := regexp.MustCompile(`, "(\w+)", `)
	used := map[string]bool{}
	for _, f := range []string{"same.go", "categories.go", "works.go", "stores.go", "batch.go", "sections.go", "folders.go", "credits.go",
		"organize.go", "../downloader/service.go", "../api/organize.go", "said.go"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range call.FindAllStringSubmatch(string(src), -1) {
			sentence, ok := summaries[m[1]]
			if !ok {
				t.Errorf("%s: no sentence for %s", f, m[1])
				continue
			}
			used[m[1]] = true
			params := named.FindAllStringSubmatch(m[2], -1)
			for _, p := range params {
				if !strings.Contains(sentence, "{"+p[1]+"}") {
					t.Errorf("%s: %s does not say %s", f, m[1], p[1])
				}
			}
			if len(params) != strings.Count(sentence, "{") {
				t.Errorf("%s: %s is given %d parameters: %s", f, m[1], len(params), sentence)
			}
		}
	}
	for code := range summaries {
		if !used[code] {
			t.Errorf("%s is never said", code)
		}
	}
}

// An edit is kept as a code with what it was about, and as the sentence older versions show; one
// from before the codes keeps its sentence, undone too.
func TestEditCodes(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	tv, err := s.Publish(ctx, verifiedAsset(t, s, "a"), EntryInput{Title: "The {n} Song", Artist: "X", Album: "Album"})
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.EditTrack(ctx, tv.TrackID, TrackEdit{Artist: Str("Y")})
	if err != nil {
		t.Fatal(err)
	}
	last := func(id int64) *EditGroup {
		t.Helper()
		eg, err := s.EditGroup(ctx, id)
		if err != nil || eg == nil {
			t.Fatal(eg, err)
		}
		return eg
	}
	eg := last(g)
	if eg.Summary != "編輯歌曲「The {n} Song」" || eg.Code != "track.edit" || string(eg.Params) != `{"title":"The {n} Song"}` {
		t.Fatalf("%+v", eg)
	}
	u, _, err := s.Undo(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	again, _, err := s.Undo(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	if eg = last(again); eg.Summary != "撤回：撤回：編輯歌曲「The {n} Song」" || eg.Code != "undo" ||
		string(eg.Params) != `{"what":{"code":"undo","params":{"what":{"code":"track.edit","params":{"title":"The {n} Song"}}}}}` {
		t.Fatalf("%+v %s", eg, eg.Params)
	}

	if _, err := s.db.Exec(`UPDATE edit_groups SET summary = '以前的一句話', code = '', params = NULL WHERE id = ?`, again); err != nil {
		t.Fatal(err)
	}
	if eg = last(again); eg.Summary != "以前的一句話" || eg.Code != "" || eg.Params != nil {
		t.Fatalf("%+v", eg)
	}
	if u, _, err = s.Undo(ctx, again); err != nil {
		t.Fatal(err)
	}
	if eg = last(u); eg.Summary != "撤回：以前的一句話" || string(eg.Params) != `{"what":"以前的一句話"}` {
		t.Fatalf("%+v %s", eg, eg.Params)
	}
}
