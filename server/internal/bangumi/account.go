package bangumi

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/reason"
)

// Accounts are the Bangumi accounts Kanade's accounts are linked to (review #94), so that their
// owners manage their collections from the library: what they ask to change is written to
// Bangumi, nothing else.

const (
	appIDKey     = "bangumi.app_id"
	appSecretKey = "bangumi.app_secret"
)

var (
	ErrInvalid   = errors.New("invalid")
	ErrNotLinked = errors.New("not linked to Bangumi")
	ErrState     = errors.New("this link request is unknown or expired: start again from the settings page")
)

// Link is a Kanade account's link to a Bangumi account.
type Link struct {
	User     int64  `json:"-"`
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Access   string `json:"-"`
	Refresh  string `json:"-"`
	Expires  int64  `json:"-"`
	LinkedAt int64  `json:"linked_at"`
	Error    string `json:"error,omitempty"`
}

// MarshalJSON puts what Error is known as beside it (D17).
func (v Link) MarshalJSON() ([]byte, error) {
	type plain Link
	return json.Marshal(struct {
		plain
		reason.Is
	}{plain(v), reason.For(v.Error)})
}

type Accounts struct {
	DB        *sql.DB
	Client    *Client
	PublicURL string

	mu       sync.Mutex
	pending  map[string]pending
	renewals map[int64]*sync.Mutex // one renewal of a user's tokens at a time (review #172)
	asked    map[askKey]*asking    // what is being asked of Bangumi (kept.go)
}

type pending struct {
	user    int64
	expires time.Time
}

func NewAccounts(d *sql.DB, c *Client, publicURL string) *Accounts {
	return &Accounts{DB: d, Client: c, PublicURL: strings.TrimRight(publicURL, "/"), pending: map[string]pending{},
		renewals: map[int64]*sync.Mutex{}, asked: map[askKey]*asking{}}
}

// RedirectURI is where Bangumi sends the person back: the application's callback address.
func (a *Accounts) RedirectURI() string { return a.PublicURL + "/oauth/bangumi/callback" }

func (a *Accounts) App(ctx context.Context) App {
	id, _ := db.GetSetting(ctx, a.DB, appIDKey)
	secret, _ := db.GetSetting(ctx, a.DB, appSecretKey)
	return App{ID: id, Secret: secret, RedirectURI: a.RedirectURI()}
}

// SetApp sets the Bangumi application; an empty secret keeps the one set.
func (a *Accounts) SetApp(ctx context.Context, id, secret string) error {
	id, secret = strings.TrimSpace(id), strings.TrimSpace(secret)
	if len(id) > 100 || len(secret) > 200 || strings.ContainsAny(id+secret, " \t\n") {
		return fmt.Errorf("%w: the App ID or App Secret is not right", ErrInvalid)
	}
	if err := db.SetSetting(ctx, a.DB, appIDKey, id); err != nil {
		return err
	}
	if secret != "" || id == "" {
		return db.SetSetting(ctx, a.DB, appSecretKey, secret)
	}
	return nil
}

func (a *Accounts) Link(ctx context.Context, user int64) (*Link, error) {
	var l Link
	err := a.DB.QueryRowContext(ctx, `SELECT user_id, bgm_id, username, nickname, access_token, refresh_token, expires_at, linked_at, error
		FROM bangumi_links WHERE user_id = ?`, user).Scan(&l.User, &l.ID, &l.Username, &l.Nickname, &l.Access, &l.Refresh, &l.Expires, &l.LinkedAt, &l.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &l, err
}

// Begin starts linking: the address to send the person to.
func (a *Accounts) Begin(ctx context.Context, user int64) (string, error) {
	app := a.App(ctx)
	if !app.Ready() {
		return "", fmt.Errorf("%w: set the Bangumi application's App ID and App Secret first", ErrInvalid)
	}
	b := make([]byte, 24)
	rand.Read(b)
	state := base64.RawURLEncoding.EncodeToString(b)
	a.mu.Lock()
	now := time.Now()
	for k, p := range a.pending {
		if now.After(p.expires) {
			delete(a.pending, k)
		}
	}
	a.pending[state] = pending{user: user, expires: now.Add(10 * time.Minute)}
	a.mu.Unlock()
	return a.Client.AuthorizeURL(app, state), nil
}

// Finish completes linking with what Bangumi sent back.
func (a *Accounts) Finish(ctx context.Context, state, code string) (int64, error) {
	a.mu.Lock()
	p, ok := a.pending[state]
	delete(a.pending, state)
	a.mu.Unlock()
	if !ok || time.Now().After(p.expires) {
		return 0, ErrState
	}
	tok, err := a.Client.Exchange(ctx, a.App(ctx), code)
	if err != nil {
		return p.user, err
	}
	me, err := a.Client.Me(ctx, tok.Access)
	if err != nil {
		return p.user, err
	}
	_, err = a.DB.ExecContext(ctx, `INSERT INTO bangumi_links (user_id, bgm_id, username, nickname, access_token, refresh_token, expires_at, linked_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET bgm_id = excluded.bgm_id, username = excluded.username, nickname = excluded.nickname,
			access_token = excluded.access_token, refresh_token = excluded.refresh_token, expires_at = excluded.expires_at,
			linked_at = excluded.linked_at, error = ''`,
		p.user, me.ID, me.Username, me.Nickname, tok.Access, tok.Refresh, tok.Expires.UnixMilli(), db.Now())
	if err == nil { // what was kept may be another account's
		_, err = a.DB.ExecContext(ctx, `DELETE FROM bangumi_kept WHERE user_id = ?`, p.user)
	}
	return p.user, err
}

// Unlink forgets the link (Bangumi has no way to take a token back: it expires within a week).
func (a *Accounts) Unlink(ctx context.Context, user int64) error {
	_, err := a.DB.ExecContext(ctx, `DELETE FROM bangumi_links WHERE user_id = ?`, user)
	return err
}

// Session is a linked person, for asking Bangumi as them.
type Session struct {
	Access, Username string
	user, linkedAt   int64
}

func (l *Link) session(access string) *Session {
	return &Session{Access: access, Username: l.Username, user: l.User, linkedAt: l.LinkedAt}
}

// Session is how to ask Bangumi as a user's linked person, its token renewed when near its end;
// ErrNotLinked when there is no working link (a refused one is marked so).
func (a *Accounts) Session(ctx context.Context, user int64) (*Session, error) {
	for range 3 {
		l, err := a.Link(ctx, user)
		if err != nil {
			return nil, err
		}
		if l == nil || l.Error != "" {
			return nil, ErrNotLinked
		}
		if time.Until(time.UnixMilli(l.Expires)) > 24*time.Hour {
			return l.session(l.Access), nil
		}
		s, err := a.renew(ctx, l)
		if !errors.Is(err, errChanged) {
			return s, err
		}
	}
	return nil, errChanged
}

// errChanged is a link renewed or made again while it was being renewed: it is looked at again.
var errChanged = fmt.Errorf("%w (the link changed meanwhile)", ErrUnavailable)

// renew renews l's tokens: one renewal of a user's at a time, and only of the link as it was. One
// that answers after the link was renewed by another, or made again (another account, or the same
// anew), changes nothing and fails nothing of it (review #172).
func (a *Accounts) renew(ctx context.Context, l *Link) (*Session, error) {
	a.mu.Lock()
	lock := a.renewals[l.User]
	if lock == nil {
		lock = &sync.Mutex{}
		a.renewals[l.User] = lock
	}
	a.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	same := func() bool {
		now, err := a.Link(ctx, l.User)
		return err == nil && now != nil && now.LinkedAt == l.LinkedAt && now.Refresh == l.Refresh && now.Error == ""
	}
	if !same() {
		return nil, errChanged
	}
	// Seen through though the page asking is closed: the old refresh token is spent once Bangumi answers.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), longest)
	defer cancel()
	tok, err := a.Client.Refresh(ctx, a.App(ctx), l.Refresh)
	if err != nil && !same() {
		return nil, errChanged
	}
	if errors.Is(err, ErrAuth) {
		a.fail(l.User, "refresh_token", l.Refresh)
		return nil, ErrNotLinked
	}
	if err != nil {
		if time.Now().Before(time.UnixMilli(l.Expires)) {
			return l.session(l.Access), nil // still good a while: renewed next time
		}
		return nil, err
	}
	res, err := a.DB.ExecContext(ctx, `UPDATE bangumi_links SET access_token = ?, refresh_token = ?, expires_at = ?
		WHERE user_id = ? AND linked_at = ? AND refresh_token = ?`, tok.Access, tok.Refresh, tok.Expires.UnixMilli(), l.User, l.LinkedAt, l.Refresh)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errChanged
	}
	return l.session(tok.Access), nil
}

// Failed marks a user's link as one Bangumi no longer accepts, as it refused s: a link made again
// since is left alone (review #172).
func (a *Accounts) Failed(user int64, s *Session) {
	a.fail(user, "access_token", s.Access)
}

func (a *Accounts) fail(user int64, column, token string) {
	a.DB.Exec(`UPDATE bangumi_links SET error = ? WHERE user_id = ? AND `+column+` = ?`,
		ErrAuth.Error(), user, token)
}
