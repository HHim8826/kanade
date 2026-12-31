package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HHim8826/kanade/server/internal/auth"
)

// A page of another site cannot log the browser in, or use up the address's passkey requests; the
// web client's same-site logins and the apps' token logins work.
func TestLoginRefusesOtherSites(t *testing.T) {
	s, h := newTestServer(t)
	if err := s.auth.CreateUser(context.Background(), "admin", "correct horse battery", false); err != nil {
		t.Fatal(err)
	}
	send := func(path, body string, header map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest("POST", "https://music.example"+path, strings.NewReader(body))
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	sessions := func() int {
		var n int
		s.db.QueryRow(`SELECT count(*) FROM sessions`).Scan(&n)
		return n
	}
	const cookieLogin = `{"username":"admin","password":"correct horse battery","cookie":true}`
	web := map[string]string{"Content-Type": "application/json", "Origin": "https://music.example", "Sec-Fetch-Site": "same-origin", "X-Requested-With": "kanade"}
	for _, c := range []struct {
		name   string
		header map[string]string
	}{
		// What a form on another site sends: text/plain, cross-site, no custom header.
		{"form of another site", map[string]string{"Content-Type": "text/plain", "Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}},
		{"another site, with the header", map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site", "X-Requested-With": "kanade"}},
		{"another subdomain", map[string]string{"Origin": "https://evil.music.example", "Sec-Fetch-Site": "same-site", "X-Requested-With": "kanade"}},
		{"another origin, older browser", map[string]string{"Origin": "https://evil.example", "X-Requested-With": "kanade"}},
		{"same site without the header", map[string]string{"Origin": "https://music.example", "Sec-Fetch-Site": "same-origin"}},
	} {
		if rec := send("/api/v1/login", cookieLogin, c.header); rec.Code != http.StatusForbidden || rec.Header().Get("Set-Cookie") != "" {
			t.Errorf("%s: %d %q", c.name, rec.Code, rec.Header().Get("Set-Cookie"))
		}
	}
	if n := sessions(); n != 0 {
		t.Fatalf("refused logins made %d sessions", n)
	}
	// Refused passkey requests take no challenge from the address's budget.
	for range 10 {
		if rec := send("/api/v1/passkeys/login/options", `{}`, map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}); rec.Code != http.StatusForbidden {
			t.Fatalf("options from another site: %d", rec.Code)
		}
	}
	if rec := send("/api/v1/passkeys/login/options", `{}`, web); rec.Code != http.StatusOK {
		t.Fatalf("options from the site: %d %s", rec.Code, rec.Body)
	}
	if rec := send("/api/v1/passkeys/login", `{"cookie":true}`, map[string]string{"Origin": "https://music.example", "Sec-Fetch-Site": "same-origin"}); rec.Code != http.StatusForbidden {
		t.Fatalf("passkey cookie login without the header: %d", rec.Code)
	}

	rec := send("/api/v1/login", cookieLogin, web)
	cookie := rec.Result().Cookies() // the login, and the browser marked as known (review #182)
	if rec.Code != http.StatusOK || len(cookie) != 2 || cookie[0].Name != sessionCookie || !cookie[0].HttpOnly || !cookie[0].Secure ||
		cookie[0].SameSite != http.SameSiteStrictMode || cookie[0].MaxAge != int(auth.SessionLifetime/time.Second) ||
		cookie[1].Name != knownCookie || !cookie[1].HttpOnly || !cookie[1].Secure || cookie[1].SameSite != http.SameSiteStrictMode {
		t.Fatalf("web login %d %+v", rec.Code, cookie)
	}
	// An app sends no Origin and asks for the token.
	if rec := send("/api/v1/login", `{"username":"admin","password":"correct horse battery"}`, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "token") {
		t.Fatalf("app login %d %s", rec.Code, rec.Body)
	}
}

// Through a proxy on this machine that passes on the client's own headers (review #148): an
// address made up in each request is no new client, and passkey requests are never used up.
func TestSpoofedAddressesAreOneClient(t *testing.T) {
	s, h := newTestServer(t)
	if err := s.auth.CreateUser(context.Background(), "admin", "correct horse battery", false); err != nil {
		t.Fatal(err)
	}
	send := func(path, body string, i int) int {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set("CF-Connecting-IP", fmt.Sprintf("192.0.2.%d", i))
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d, 127.0.0.1", i))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	codes := []int{}
	for i := range 7 {
		codes = append(codes, send("/api/v1/login", `{"username":"admin","password":"wrong password!"}`, i))
	}
	if codes[5] != http.StatusTooManyRequests || codes[6] != http.StatusTooManyRequests {
		t.Fatalf("rotating addresses: %v", codes)
	}
	for i := range 300 {
		if code := send("/api/v1/passkeys/login/options", `{}`, i); code != http.StatusOK {
			t.Fatalf("passkey request %d: %d", i, code)
		}
	}
}

// A browser in use stays logged in: when a request renews the login, the browser is given its cookie
// for as long again. Logging out takes it, also in the request that renewed it.
func TestCookieIsRenewedWithTheLogin(t *testing.T) {
	s, h := newTestServer(t)
	if err := s.auth.CreateUser(context.Background(), "admin", "correct horse battery", false); err != nil {
		t.Fatal(err)
	}
	token, err := s.auth.Login(context.Background(), "admin", "correct horse battery", "web", "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path string, cookie bool) (int, []*http.Cookie) {
		t.Helper()
		req := httptest.NewRequest(method, "https://music.example"+path, nil)
		req.Header.Set("X-Requested-With", "kanade")
		if cookie {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Result().Cookies()
	}
	unused := func(d time.Duration) {
		t.Helper()
		if _, err := s.db.Exec(`UPDATE sessions SET created_at = 0, last_used_at = ?`, time.Now().Add(-d).UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	renewed := func(c []*http.Cookie) bool {
		return len(c) == 2 && c[0].Name == sessionCookie && c[0].Value == token && c[0].MaxAge == int(auth.SessionLifetime/time.Second) &&
			c[0].HttpOnly && c[0].Secure && c[0].SameSite == http.SameSiteStrictMode && c[1].Name == knownCookie
	}
	if code, c := send("GET", "/api/v1/sessions", true); code != http.StatusOK || len(c) != 0 {
		t.Fatalf("just logged in: %d %v", code, c)
	}
	unused(auth.SessionLifetime - time.Minute)
	if code, c := send("GET", "/api/v1/sessions", true); code != http.StatusOK || !renewed(c) {
		t.Fatalf("a request renews the login: %d %v", code, c)
	}
	if code, c := send("GET", "/api/v1/sessions", true); code != http.StatusOK || len(c) != 0 {
		t.Fatalf("the next one: %d %v", code, c)
	}
	// A song playing is use too: there is no such song here, which is told only to who is logged in.
	unused(2 * time.Hour)
	if code, c := send("GET", "/api/v1/stream/1", true); code == http.StatusUnauthorized || !renewed(c) {
		t.Fatalf("a song played renews the login: %d %v", code, c)
	}
	unused(2 * time.Hour)
	if code, c := send("GET", "/api/v1/sessions", false); code != http.StatusOK || len(c) != 0 {
		t.Fatalf("an app has no cookie: %d %v", code, c)
	}
	unused(auth.SessionLifetime + time.Minute)
	if code, c := send("GET", "/api/v1/sessions", true); code != http.StatusUnauthorized || len(c) != 0 {
		t.Fatalf("unused for its lifetime: %d %v", code, c)
	}
	if token, err = s.auth.Login(context.Background(), "admin", "correct horse battery", "web", "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	unused(2 * time.Hour)
	if code, c := send("POST", "/api/v1/logout", true); code != http.StatusNoContent || len(c) != 1 || c[0].Name != sessionCookie || c[0].Value != "" || c[0].MaxAge >= 0 {
		t.Fatalf("logging out: %d %v", code, c)
	}
}

// An answer that took long does not bring back the login the browser had when it asked: it logged out
// and in again meanwhile.
func TestLateAnswerKeepsTheNewLogin(t *testing.T) {
	s, h := newTestServer(t)
	if err := s.auth.CreateUser(context.Background(), "admin", "correct horse battery", false); err != nil {
		t.Fatal(err)
	}
	login := func() string {
		t.Helper()
		token, err := s.auth.Login(context.Background(), "admin", "correct horse battery", "web", "192.0.2.1")
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	send := func(token, path string, body io.Reader) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "https://music.example"+path, body)
		req.Header.Set("X-Requested-With", "kanade")
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, ended := range []bool{true, false} {
		token := login()
		if _, err := s.db.Exec(`UPDATE sessions SET last_used_at = ?`, time.Now().Add(-2*time.Hour).UnixMilli()); err != nil {
			t.Fatal(err)
		}
		slow, body := io.Pipe()
		late := make(chan *httptest.ResponseRecorder)
		go func() { late <- send(token, "/api/v1/account/password", slow) }()
		io.WriteString(body, `{"current":"not it",`) // read only once the request is let in
		if ended {
			if rec := send(token, "/api/v1/logout", nil); rec.Code != http.StatusNoContent {
				t.Fatal(rec.Code)
			}
			login()
		}
		io.WriteString(body, `"password":"another one entirely"}`)
		body.Close()
		if c := (<-late).Result().Cookies(); ended != (len(c) == 0) {
			t.Errorf("logged out meanwhile %v: the late answer's cookies %v", ended, c)
		}
	}
}
