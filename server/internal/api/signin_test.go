package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/HHim8826/kanade/server/internal/locale"
	"github.com/HHim8826/kanade/server/internal/storage"
	"github.com/HHim8826/kanade/server/internal/storage/storagetest"
)

// Every language says all there is to say, with the same names to fill in.
func TestSignInTexts(t *testing.T) {
	base := signInSaid[locale.Base]
	for _, code := range locale.Codes {
		x := signInSaid[code]
		if x.Done == "" || x.Testing == "" || x.NotDone == "" || x.Failed == "" || !strings.Contains(x.Drive, "{site}") ||
			!strings.Contains(x.OneDrive, "{site}") || !strings.Contains(x.OneDrive, "{store}") || len(x.Reasons) != len(base.Reasons) {
			t.Errorf("%s: %+v", code, x)
		}
		for k := range base.Reasons {
			if x.Reasons[k] == "" {
				t.Errorf("%s: nothing for %s", code, k)
			}
		}
	}
}

// The page a sign-in ends on is in the language it began in, whatever the browser's; one that is
// not known (any more) in the browser's, and in the base for others.
func TestSignInPageLanguage(t *testing.T) {
	_, h, token := storageServer(t)
	g := storagetest.NewGraph(t)
	t.Cleanup(storage.UseMicrosoft(g.Login(), g.API()))
	do(t, h, "POST", "/api/v1/storage", token, map[string]any{"kind": "onedrive", "name": "<NAS>", "mode": "source",
		"config": map[string]string{"client_id": g.ClientID}, "secret": map[string]string{"client_secret": g.ClientSecret}})
	ask := func(method, path, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept-Language", accept)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	begin := func(accept string) string {
		c := decode[struct {
			URL string `json:"url"`
		}](t, ask("POST", "/api/v1/storage/1/connect", accept).Body)
		u, err := url.Parse(c.URL)
		if err != nil {
			t.Fatal(err)
		}
		return u.Query().Get("state")
	}
	end := func(q url.Values, accept string, code int, lang string, says ...string) {
		t.Helper()
		rec := ask("GET", "/oauth/onedrive/callback?"+q.Encode(), accept)
		body := rec.Body.String()
		if rec.Code != code || !strings.Contains(body, `<html lang="`+lang+`">`) || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%d %s", rec.Code, body)
		}
		for _, x := range says {
			if !strings.Contains(body, x) {
				t.Fatalf("no %q in %s", x, body)
			}
		}
	}
	end(url.Values{"state": {begin("ja")}, "error": {"access_denied"}}, "en-US,en;q=0.9", http.StatusBadRequest, "ja", "認証が完了していません", "Microsoft でキャンセル")
	end(url.Values{"state": {begin("zh-Hans")}, "error": {"server_error"}, "error_description": {"<b>later</b>"}}, "en", http.StatusBadRequest, "zh-Hans",
		"授权未完成", "请回到设置页再试一次", "server_error &lt;b&gt;later&lt;/b&gt;")
	end(url.Values{"state": {begin("en")}, "code": {g.Code}}, "ja", http.StatusOK, "en", "connected to OneDrive (&lt;NAS&gt;)")
	end(url.Values{"state": {"onedrive.1.forged"}, "code": {"x"}}, "fr, en;q=0.5", http.StatusForbidden, "en", "expired or was used already")
	end(url.Values{"state": {"onedrive.1.forged"}, "code": {"x"}}, "fr", http.StatusForbidden, "zh-Hant", "這次登入已過期或用過")
}

// An error that is known has its code and parameters beside the sentence, which stays; the rest as
// before.
func TestErrorsHaveReasons(t *testing.T) {
	s, h := newTestServer(t)
	token := loginToken(t, s, h)
	for _, c := range []struct {
		method, path string
		body         any
		want         string
	}{
		{"GET", "/api/v1/albums/99", nil, `{"error":"no such album","reason":"no_album"}`},
		{"POST", "/api/v1/login", map[string]string{"username": "nobody", "password": "x"}, `{"error":"wrong username or password","reason":"wrong_login"}`},
		{"POST", "/api/v1/categories", map[string]string{"name": " "}, `{"error":"invalid request: a category needs a name","reason":"category_name"}`},
	} {
		if got := strings.TrimSpace(do(t, h, c.method, c.path, token, c.body).Body.String()); got != c.want {
			t.Errorf("%s: %s", c.path, got)
		}
	}
}
