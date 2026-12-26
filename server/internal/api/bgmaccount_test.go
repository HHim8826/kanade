package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/library"
)

// fakeBgmAccount is Bangumi's OAuth and the API of one person (ser1ka) and their collections.
type fakeBgmAccount struct {
	mu       sync.Mutex
	access   string
	expired  bool
	collects map[string]map[string]any // by subject
	posted   []map[string]any
	hold     chan struct{} // answers of a collection wait for it, when set
	asked    int           // questions of a collection
}

func (f *fakeBgmAccount) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		if r.URL.Path == "/v0/users/ser1ka/collections/9001" {
			f.asked++
			if hold := f.hold; hold != nil {
				said, there := f.collects["9001"] // as it is now, told later
				f.mu.Unlock()
				<-hold
				if !there {
					http.Error(w, `{"title":"Not Found"}`, 404)
					return
				}
				json.NewEncoder(w).Encode(said)
				return
			}
		}
		defer f.mu.Unlock()
		authed := r.Header.Get("Authorization") == "Bearer "+f.access && !f.expired
		switch {
		case r.URL.Path == "/oauth/access_token":
			r.ParseForm()
			if r.Form.Get("client_secret") != "sec" || r.Form.Get("code") != "good" || !strings.HasSuffix(r.Form.Get("redirect_uri"), "/oauth/bangumi/callback") {
				http.Error(w, `{"error":"invalid_grant"}`, 400)
				return
			}
			w.Write([]byte(`{"access_token":"tok","expires_in":604800,"token_type":"Bearer","refresh_token":"ref","user_id":7}`))
		case r.URL.Path == "/v0/me":
			if !authed {
				http.Error(w, "{}", 401)
				return
			}
			w.Write([]byte(`{"id":7,"username":"ser1ka","nickname":"Seri"}`))
		case r.URL.Path == "/v0/subjects/531":
			w.Write([]byte(`{"id":531,"type":2,"name":"ARIA The ANIMATION","images":null}`))
		case r.URL.Path == "/v0/subjects/9001":
			w.Write([]byte(`{"id":9001,"type":3,"name":"Rainbow","name_cn":"","date":"2005-11-23","platform":"Single","images":null,
				"rating":{"rank":0,"total":12,"score":7.9},"tags":[{"name":"ARIA","count":9},{"name":"OP ED","count":3},{"name":"2005","count":2}]}`))
		case r.URL.Path == "/v0/users/ser1ka/collections/9001":
			if !authed {
				http.Error(w, "{}", 401)
				return
			}
			c, ok := f.collects["9001"]
			if !ok {
				http.Error(w, `{"title":"Not Found"}`, 404)
				return
			}
			json.NewEncoder(w).Encode(c)
		case r.URL.Path == "/v0/users/-/collections/9001" && r.Method == "POST":
			if !authed {
				http.Error(w, "{}", 401)
				return
			}
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.posted = append(f.posted, body)
			now := map[string]any{"subject_id": 9001, "subject_type": 3}
			for _, from := range []map[string]any{f.collects["9001"], body} {
				for k, v := range from {
					now[k] = v
				}
			}
			f.collects["9001"] = now
			w.WriteHeader(204)
		case r.URL.Path == "/v0/users/ser1ka/collections":
			if !authed {
				http.Error(w, "{}", 401)
				return
			}
			if r.URL.Query().Get("subject_type") != "3" {
				t.Errorf("collections of %s", r.URL.RawQuery)
			}
			data := []map[string]any{{"subject_id": 9001, "type": 2, "rate": 9, "tags": []string{"鱼韵", "OST"}, "subject": map[string]any{"id": 9001, "type": 3, "name": "Rainbow", "score": 7.9}},
				{"subject_id": 9002, "type": 1, "rate": 0, "tags": []string{"OST"}, "subject": map[string]any{"id": 9002, "type": 3, "name": "Not here"}}}
			json.NewEncoder(w).Encode(map[string]any{"total": 2, "limit": 50, "offset": 0, "data": data})
		default:
			http.NotFound(w, r)
		}
	})
}

// A Bangumi account (review #94): the application set without the secret ever coming back; linked
// by OAuth with a state only it knows; an album made a music subject (not an anime); its collection
// read and written only as asked, with the subject's and the owner's tags to pick from; the owner's
// collections listed with the library's albums of them; a token no longer accepted says so.
func TestBangumiAccount(t *testing.T) {
	ctx := context.Background()
	s, h := newTestServer(t)
	tok := loginToken(t, s, h)
	f := &fakeBgmAccount{access: "tok", collects: map[string]map[string]any{}}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	s.bgm.Base, s.bgm.Site, s.bgm.Gap = srv.URL, srv.URL, 0

	call := func(method, path string, body any, out any) int {
		t.Helper()
		rec := do(t, h, method, path, tok, body)
		if out != nil {
			json.Unmarshal(rec.Body.Bytes(), out)
		}
		return rec.Code
	}
	if code := call("POST", "/api/v1/bangumi/link", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("no application: %d", code)
	}
	call("PUT", "/api/v1/bangumi/app", map[string]string{"app_id": "bgm123", "app_secret": "sec"}, nil)
	rec := do(t, h, "GET", "/api/v1/bangumi/account", tok, nil)
	if strings.Contains(rec.Body.String(), `"sec"`) || !strings.Contains(rec.Body.String(), `"has_secret":true`) {
		t.Fatalf("account %s", rec.Body)
	}
	var begun struct{ URL string }
	call("POST", "/api/v1/bangumi/link", nil, &begun)
	u, _ := url.Parse(begun.URL)
	if u.Path != "/oauth/authorize" || u.Query().Get("client_id") != "bgm123" || u.Query().Get("state") == "" {
		t.Fatalf("authorize %s", begun.URL)
	}
	for q, want := range map[string]string{"?state=forged&code=good": "expired", "?error=access_denied": "denied"} {
		if rec := do(t, h, "GET", "/oauth/bangumi/callback"+q, "", nil); rec.Header().Get("Location") != "/app/#/settings?s=linked&bangumi="+want {
			t.Fatalf("%s: %s", q, rec.Header().Get("Location"))
		}
	}
	if rec := do(t, h, "GET", "/oauth/bangumi/callback?state="+u.Query().Get("state")+"&code=good", "", nil); rec.Header().Get("Location") != "/app/#/settings?s=linked&bangumi=linked" {
		t.Fatalf("linked: %s", rec.Header().Get("Location"))
	}
	var acct struct {
		Link struct{ Username, Nickname string }
	}
	if call("GET", "/api/v1/bangumi/account", nil, &acct); acct.Link.Username != "ser1ka" {
		t.Fatalf("link %+v", acct)
	}

	a, _ := s.lib.CreateAsset(ctx, library.Asset{SHA256: "r", Size: 1, Format: "flac", Codec: "flac"})
	s.lib.MarkVerified(ctx, a.ID, "d-r")
	pub, _ := s.lib.Publish(ctx, a.ID, library.EntryInput{Title: "Rainbow", Artist: "Round Table", Album: "Rainbow", AlbumArtist: "Round Table"})
	var album int64
	s.db.QueryRow(`SELECT album_id FROM album_entries WHERE id = ?`, pub.EntryID).Scan(&album)
	path := "/api/v1/albums/" + itoa(album)
	if code := call("GET", path+"/collection", nil, nil); code != http.StatusNotFound {
		t.Fatalf("no subject yet: %d", code)
	}
	if code := call("PUT", path+"/subject", map[string]string{"source_id": "531"}, nil); code != http.StatusBadRequest {
		t.Fatalf("an anime as the album's subject: %d", code)
	}
	var set struct {
		Group     int64
		Collected string
		Status    int
	}
	if code := call("PUT", path+"/subject", map[string]string{"source_id": "https://bgm.tv/subject/9001"}, &set); code != 200 || set.Group == 0 || set.Collected != "" {
		t.Fatalf("subject: %d %+v", code, set)
	}
	var detail library.AlbumDetail
	if call("GET", path, nil, &detail); detail.Subject == nil || detail.Subject.Name != "Rainbow" || detail.Subject.Score != 7.9 {
		t.Fatalf("album subject %+v", detail.Subject)
	}
	var col struct {
		Linked     bool
		Collection *struct {
			Type, Rate int
			Tags       []string
		}
		Known, Stale bool
		SubjectTags  []string `json:"subject_tags"`
		MyTags       []string `json:"my_tags"`
	}
	if call("GET", path+"/collection", nil, &col); !col.Linked || col.Known || !col.Stale || f.asked != 0 {
		t.Fatalf("nothing told yet: %+v, asked %d times", col, f.asked)
	}
	if call("GET", path+"/collection?fresh=1", nil, &col); !col.Linked || !col.Known || col.Stale || col.Collection != nil || f.asked != 1 {
		t.Fatalf("collection %+v, asked %d times", col, f.asked)
	}
	// The tags to pick from are asked for apart, and waited for (review #185).
	var mine struct {
		Tags        []string
		SubjectTags []string `json:"subject_tags"`
		Pending     bool
	}
	if call("GET", "/api/v1/bangumi/tags?subject=9001", nil, &mine); mine.Pending || strings.Join(mine.Tags, ",") != "OST,鱼韵" ||
		strings.Join(mine.SubjectTags, ",") != "ARIA,2005" {
		t.Fatalf("tags %+v", mine)
	}
	if len(f.posted) != 0 {
		t.Fatal("reading wrote")
	}
	for _, bad := range []map[string]any{{"type": 0}, {"type": 2, "rate": 11}, {"type": 2, "tags": []string{"has space"}}} {
		if code := call("PUT", path+"/collection", bad, nil); code != http.StatusBadRequest {
			t.Fatalf("%v: %d", bad, code)
		}
	}
	var saved struct {
		Collection struct {
			Type, Rate int
			Comment    string
			Tags       []string
		}
	}
	if code := call("PUT", path+"/collection", map[string]any{"type": 2, "rate": 9, "comment": " 好聽 ", "private": true, "tags": []string{"ARIA", "鱼韵", "ARIA"}}, &saved); code != 200 ||
		saved.Collection.Rate != 9 || saved.Collection.Comment != "好聽" || strings.Join(saved.Collection.Tags, ",") != "ARIA,鱼韵" {
		t.Fatalf("write: %d %+v", code, saved)
	}
	// The tags saved count with the person's own, with no gathering them again.
	if call("GET", "/api/v1/bangumi/tags", nil, &mine); mine.Pending || strings.Join(mine.Tags, ",") != "OST,ARIA,鱼韵" {
		t.Fatalf("my tags after saving %+v", mine)
	}
	if len(f.posted) != 1 || f.posted[0]["type"] != 2.0 || f.posted[0]["comment"] != "好聽" || f.posted[0]["private"] != true ||
		len(f.posted[0]["tags"].([]any)) != 2 {
		t.Fatalf("posted %v", f.posted)
	}
	// What was saved is known at once, with the tags to pick from; Bangumi says the same.
	if call("GET", path+"/collection", nil, &col); !col.Known || col.Stale || col.Collection == nil || col.Collection.Rate != 9 ||
		strings.Join(col.SubjectTags, ",") != "ARIA,2005" || strings.Join(col.MyTags, ",") != "OST,ARIA,鱼韵" {
		t.Fatalf("known %+v", col)
	}
	if call("GET", path+"/collection?fresh=1", nil, &col); col.Collection == nil || col.Collection.Rate != 9 {
		t.Fatalf("read back %+v", col)
	}
	// Only what is changed is written.
	if code := call("PUT", path+"/collection", map[string]any{"type": 2, "rate": 8}, &saved); code != 200 || saved.Collection.Rate != 8 ||
		saved.Collection.Comment != "好聽" || strings.Join(saved.Collection.Tags, ",") != "ARIA,鱼韵" || len(f.posted[1]) != 2 {
		t.Fatalf("a change: %d %+v, posted %v", code, saved, f.posted[1])
	}
	var list struct {
		Total int
		Items []struct {
			SubjectID int64 `json:"subject_id"`
			Name      string
			Albums    []library.AlbumSummary
		}
	}
	if call("GET", "/api/v1/bangumi/collections?type=2", nil, &list); list.Total != 2 || len(list.Items) != 2 || list.Items[0].Name != "Rainbow" ||
		len(list.Items[0].Albums) != 1 || list.Items[0].Albums[0].ID != album || len(list.Items[1].Albums) != 0 {
		t.Fatalf("collections %+v", list)
	}
	// Bound by an edit: undone.
	if code := call("POST", "/api/v1/edits/"+itoa(set.Group)+"/undo", nil, nil); code != 200 {
		t.Fatalf("undo: %d", code)
	}
	if call("GET", path, nil, &detail); detail.Subject != nil {
		t.Fatal("undone subject")
	}
	// Bound again, asking to collect it: it is collected already, so it stays as it is.
	f.mu.Lock()
	n := len(f.posted)
	f.mu.Unlock()
	if call("PUT", path+"/subject", map[string]any{"source_id": "9001", "collect": 1}, &set); set.Collected != "kept" || set.Status != 2 || len(f.posted) != n {
		t.Fatalf("collected already: %+v, %d posts", set, len(f.posted)-n)
	}
	f.mu.Lock()
	delete(f.collects, "9001")
	f.mu.Unlock()
	call("DELETE", path+"/subject", nil, nil)
	if call("PUT", path+"/subject", map[string]any{"source_id": "9001", "collect": 2}, &set); set.Collected != "added" || set.Status != 2 ||
		len(f.posted) != n+1 || f.posted[n]["type"] != 2.0 || f.posted[n]["rate"] != nil {
		t.Fatalf("collected on binding: %+v %v", set, f.posted[len(f.posted)-1])
	}
	if code := call("PUT", path+"/subject", map[string]any{"source_id": "9001", "collect": 9}, nil); code != http.StatusBadRequest {
		t.Fatalf("a collect that is none: %d", code)
	}
	// A token no longer accepted (and not renewed: it is not near its end): the link says so.
	f.mu.Lock()
	f.expired = true
	f.mu.Unlock()
	var e struct{ Reason string }
	if code := call("GET", path+"/collection?fresh=1", nil, &e); code != http.StatusConflict || e.Reason != "not_linked" {
		t.Fatalf("expired: %d %+v", code, e)
	}
	var after struct{ Link struct{ Error string } }
	if call("GET", "/api/v1/bangumi/account", nil, &after); after.Link.Error == "" {
		t.Fatal("the link does not say it failed")
	}
}

// Bangumi can take half a minute to answer: what it last told is shown meanwhile, those who ask at
// the same time share one question, and its answer is kept though nobody waits any more; one from
// before a change does not undo it. A link made again starts from nothing.
func TestBangumiSlow(t *testing.T) {
	ctx := context.Background()
	s, h := newTestServer(t)
	tok := loginToken(t, s, h)
	f := &fakeBgmAccount{access: "tok", collects: map[string]map[string]any{"9001": {"subject_id": 9001, "type": 1, "rate": 0, "tags": []string{}}}}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	s.bgm.Base, s.bgm.Site, s.bgm.Gap = srv.URL, srv.URL, 0
	link := func(at int64) {
		t.Helper()
		if _, err := s.db.Exec(`INSERT INTO bangumi_links (user_id, bgm_id, username, access_token, refresh_token, expires_at, linked_at)
			SELECT id, 7, 'ser1ka', 'tok', 'ref', ?, ? FROM users LIMIT 1`, time.Now().Add(100*time.Hour).UnixMilli(), at); err != nil {
			t.Fatal(err)
		}
	}
	link(1)
	a, _ := s.lib.CreateAsset(ctx, library.Asset{SHA256: "r", Size: 1, Format: "flac", Codec: "flac"})
	s.lib.MarkVerified(ctx, a.ID, "d-r")
	pub, _ := s.lib.Publish(ctx, a.ID, library.EntryInput{Title: "Rainbow", Artist: "Round Table", Album: "Rainbow", AlbumArtist: "Round Table"})
	var album int64
	s.db.QueryRow(`SELECT album_id FROM album_entries WHERE id = ?`, pub.EntryID).Scan(&album)
	path := "/api/v1/albums/" + itoa(album)
	do(t, h, "PUT", path+"/subject", tok, map[string]string{"source_id": "9001"})
	type answer struct {
		Known, Stale bool
		Collection   *struct{ Type, Rate int }
	}
	get := func(q string) answer {
		t.Helper()
		var v answer
		if rec := do(t, h, "GET", path+"/collection"+q, tok, nil); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v) != nil {
			t.Errorf("collection%s: %d %s", q, rec.Code, rec.Body)
		}
		return v
	}
	held := func() chan struct{} {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.hold, f.asked = make(chan struct{}), 0
		return f.hold
	}
	asked := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.asked
	}
	letGo := func(hold chan struct{}) {
		f.mu.Lock()
		f.hold = nil
		f.mu.Unlock()
		close(hold)
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for range 500 {
			if ok() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(what)
	}

	// Two pages ask, one gives up: one question, its answer kept for the next.
	hold := held()
	got := make(chan answer, 1)
	go func() { got <- get("?fresh=1") }()
	until("the first question", func() bool { return asked() == 1 })
	left, leave := context.WithCancel(ctx)
	gone := make(chan struct{})
	go func() {
		req := httptest.NewRequest("GET", path+"/collection?fresh=1", nil).WithContext(left)
		req.Header.Set("Authorization", "Bearer "+tok)
		h.ServeHTTP(httptest.NewRecorder(), req)
		close(gone)
	}()
	if v := get(""); v.Known || !v.Stale {
		t.Fatalf("before any answer: %+v", v)
	}
	leave()
	<-gone
	letGo(hold)
	if v := <-got; v.Collection == nil || v.Collection.Type != 1 || asked() != 1 {
		t.Fatalf("the answer: %+v, asked %d times", v, asked())
	}
	if v := get(""); !v.Known || v.Collection.Type != 1 {
		t.Fatalf("kept: %+v", v)
	}
	// Asked, then changed before the answer (as it was before the change) comes: the change stays.
	hold = held()
	go func() { got <- get("?fresh=1") }()
	until("the second question", func() bool { return asked() == 1 })
	time.Sleep(5 * time.Millisecond)
	if rec := do(t, h, "PUT", path+"/collection", tok, map[string]any{"type": 2, "rate": 9}); rec.Code != 200 {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	letGo(hold)
	<-got
	if v := get(""); v.Collection.Type != 2 || v.Collection.Rate != 9 {
		t.Fatalf("an old answer undid the change: %+v", v.Collection)
	}
	// The lists: as told, with what changed since; asked again, as they are.
	page := func(q string) (types []int, stale bool) {
		var v struct {
			Stale bool
			Items []struct{ Type int }
		}
		json.Unmarshal(do(t, h, "GET", "/api/v1/bangumi/collections"+q, tok, nil).Body.Bytes(), &v)
		for _, it := range v.Items {
			types = append(types, it.Type)
		}
		return types, v.Stale
	}
	if types, stale := page("?type=2"); len(types) != 2 || stale { // the fake lists the same whatever is asked
		t.Fatalf("first page %v %v", types, stale)
	}
	time.Sleep(5 * time.Millisecond)
	do(t, h, "PUT", path+"/collection", tok, map[string]any{"type": 4})
	if types, _ := page("?type=2"); len(types) != 1 {
		t.Fatalf("the page still lists what is of another type now: %v", types)
	}
	if types, _ := page("?type=2&fresh=1"); len(types) != 2 {
		t.Fatalf("asked again: %v", types)
	}
	// Linked again: nothing of before is shown.
	s.db.Exec(`DELETE FROM bangumi_links`)
	link(2)
	if v := get(""); v.Known {
		t.Fatalf("kept across links: %+v", v)
	}
}
