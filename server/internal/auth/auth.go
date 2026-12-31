// Package auth manages the administrator account and login tokens.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/webauthn"
)

var (
	ErrBadCredentials = errors.New("wrong username or password")
	ErrThrottled      = errors.New("too many failed logins; try again later")
	// ErrThrottledAll is the limit for everyone together reached: someone is guessing passwords.
	ErrThrottledAll  = fmt.Errorf("%w (many wrong passwords from elsewhere: use a passkey, or a browser that logged in here before)", ErrThrottled)
	ErrNoSession     = errors.New("not logged in")
	ErrUsersExist    = errors.New("an account already exists")
	ErrShortPassword = errors.New("password must be at least 10 characters")
)

const (
	minPasswordLen = 10
	maxFailures    = 5
	failureWindow  = 15 * time.Minute
	// From all addresses together (they can change at will, or all be a proxy's), passwords are
	// checked no more than this (review #148): failures within the window, and checks at a time
	// (bcrypt takes the CPU; more wait their turn).
	maxAllFailures = 30
	maxChecks      = 4
	// SessionLifetime is how long a login lasts after it was last used; the web client's cookie lasts
	// as long, and is given anew when the login is renewed.
	SessionLifetime = 90 * 24 * time.Hour
	// renewEvery is how often use renews a login: not a write on every request.
	renewEvery = time.Hour
)

// hashCost is how much work a password's hash is to make and to check. In a test binary it is the
// least there is: under the race detector the real one takes seconds, in nearly every test of the API.
func hashCost() int {
	if testing.Testing() {
		return bcrypt.MinCost
	}
	return bcrypt.DefaultCost
}

var dummyHash = sync.OnceValue(func() []byte {
	h, _ := bcrypt.GenerateFromPassword([]byte("timing-equalizer"), hashCost())
	return h
})

type Service struct {
	db *sql.DB

	mu         sync.Mutex
	failures   map[string][]time.Time // client IP -> recent failed logins
	checking   map[string]int         // client IP -> passwords and passkeys being checked now
	swept      time.Time              // when failures was last cleared of those past the window
	wrong      []time.Time            // recent wrong passwords, from anyone
	passwords  int                    // passwords being checked now
	turns      chan struct{}          // a turn to run bcrypt
	challenges map[string]challenge   // pending passkey requests to add one
	key        []byte                 // signs the challenges to log in with a passkey
	used       map[string]time.Time   // those used, until they expire
	warned     time.Time              // when the limit for everyone was last said to be reached

	Log *slog.Logger
}

func New(d *sql.DB) *Service {
	key := make([]byte, 32)
	rand.Read(key)
	return &Service{db: d, failures: map[string][]time.Time{}, checking: map[string]int{}, turns: make(chan struct{}, maxChecks),
		challenges: map[string]challenge{}, key: key, used: map[string]time.Time{}, Log: slog.New(slog.DiscardHandler)}
}

type knownKey struct{}

// KnownDevice marks a login as made from a browser that logged in here before (a cookie only this
// server can make says so): it is held to its own address's limit, not to the limit for everyone
// together, so guesses from elsewhere cannot keep the owner out (review #182).
func KnownDevice(ctx context.Context) context.Context {
	return context.WithValue(ctx, knownKey{}, true)
}

func known(ctx context.Context) bool {
	k, _ := ctx.Value(knownKey{}).(bool)
	return k
}

// network is what a client's failures count against: its address, or for IPv6 its /64, which
// one machine has all of (review #182).
func network(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil || !a.Is6() || a.Is4In6() {
		return ip
	}
	p, _ := a.Prefix(64)
	return p.String()
}

// account is what an account's own password confirmations count against: one logged in already
// confirming it to change it or add a passkey is no guess from the world (review #182).
func account(id int64) string { return fmt.Sprintf("account %d", id) }

// compare checks a password against a hash, when there is a turn for it.
func (s *Service) compare(ctx context.Context, hash []byte, password string) error {
	select {
	case s.turns <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.turns }()
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil {
		return ErrBadCredentials
	}
	return nil
}

func (s *Service) HasUsers(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n > 0, err
}

// CreateUser adds an account. With onlyIfNone it refuses once any account exists,
// which is how first-run setup works.
func (s *Service) CreateUser(ctx context.Context, username, password string, onlyIfNone bool) error {
	username = strings.TrimSpace(username)
	if username == "" {
		return errors.New("username is empty")
	}
	if len(password) < minPasswordLen {
		return ErrShortPassword
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), hashCost())
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if onlyIfNone {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrUsersExist
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO users (username, password_hash, created_at) VALUES (?, ?, ?)`,
		username, string(hash), db.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) SetPassword(ctx context.Context, username, password string) error {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM users WHERE username = ?`, username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("no such user")
	}
	if err != nil {
		return err
	}
	return s.setPassword(ctx, id, "", password)
}

// setPassword sets an account's password; with was, only if its password hash is still that one
// (no other change came in between).
func (s *Service) setPassword(ctx context.Context, id int64, was, password string) error {
	if len(password) < minPasswordLen {
		return ErrShortPassword
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), hashCost())
	if err != nil {
		return err
	}
	// One transaction: a login checked against the old password either made its session before
	// this (and loses it here) or finds the password changed when it goes to make one.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ? AND (? = '' OR password_hash = ?)`,
		string(hash), id, was, was)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if was != "" {
			return ErrBadCredentials // changed in between
		}
		return errors.New("no such user")
	}
	// A new password ends every existing login.
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ErrSamePassword is a new password that is the current one.
var ErrSamePassword = errors.New("the new password is the current one")

// ChangePassword is an account changing its own password, which it confirms with the current one
// (throttled like a login, review #76). As with SetPassword, every login of the account ends,
// this one too; passkeys stay.
func (s *Service) ChangePassword(ctx context.Context, userID int64, current, password, clientIP string) (err error) {
	done, err := s.attempt(account(userID), false)
	if err != nil {
		return err
	}
	defer func() { done(err) }()
	var hash string
	if err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = ?`, userID).Scan(&hash); err != nil {
		return err
	}
	if err := s.compare(ctx, []byte(hash), current); err != nil {
		return err
	}
	if password == current {
		return ErrSamePassword
	}
	return s.setPassword(ctx, userID, hash, password)
}

// Session is a login of an account, as its owner sees it: never its token.
type Session struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"` // what the client said it is when logging in
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt int64  `json:"last_used_at"` // kept to the hour
	Current    bool   `json:"current"`      // the login asking
}

var (
	ErrNoSuchSession  = errors.New("no such login")
	ErrCurrentSession = errors.New("this is the login in use: log out instead")
)

// Sessions lists an account's logins, the one with token marked, most recently used first.
func (s *Service) Sessions(ctx context.Context, userID int64, token string) ([]Session, error) {
	sum := sha256.Sum256([]byte(token))
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, created_at, last_used_at, token_hash = ? FROM sessions
		WHERE user_id = ? AND last_used_at > ? ORDER BY last_used_at DESC, id DESC`, sum[:], userID, db.Now()-SessionLifetime.Milliseconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var v Session
		if err := rows.Scan(&v.ID, &v.Name, &v.CreatedAt, &v.LastUsedAt, &v.Current); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// EndSession ends one of an account's logins other than the one with token (that one logs out).
func (s *Service) EndSession(ctx context.Context, userID, id int64, token string) error {
	sum := sha256.Sum256([]byte(token))
	var current bool
	err := s.db.QueryRowContext(ctx, `SELECT token_hash = ? FROM sessions WHERE id = ? AND user_id = ?`, sum[:], id, userID).Scan(&current)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNoSuchSession
	case err != nil:
		return err
	case current:
		return ErrCurrentSession
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

// EndOtherSessions ends every login of the account but the one with token, and says how many.
func (s *Service) EndOtherSessions(ctx context.Context, userID int64, token string) (int, error) {
	sum := sha256.Sum256([]byte(token))
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND token_hash != ?`, userID, sum[:])
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// attempt lets a client (key: its network, or an account) check a password or passkey, unless its
// recent failures and the checks it has under way reach the limit: checks still running count, so
// a burst of guesses sent at once is held to the limit too. With everyone, a password is also held
// to a limit for everyone together. done ends the check; a refused one is remembered as a failure.
func (s *Service) attempt(ip string, everyone bool) (done func(err error), err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if now.Sub(s.swept) > time.Minute {
		for k, ts := range s.failures {
			if len(ts) == 0 || now.Sub(ts[len(ts)-1]) >= failureWindow {
				delete(s.failures, k)
			}
		}
		s.swept = now
	}
	recent := within(s.failures[ip], now)
	if len(recent) == 0 {
		delete(s.failures, ip)
	} else {
		s.failures[ip] = recent
	}
	s.wrong = within(s.wrong, now)
	if len(recent)+s.checking[ip] >= maxFailures {
		return nil, ErrThrottled
	}
	if everyone && len(s.wrong)+s.passwords >= maxAllFailures {
		if now.Sub(s.warned) >= failureWindow { // once while it lasts
			s.warned = now
			s.Log.Warn("auth: too many wrong passwords from everywhere; passwords are refused for a while, except from browsers that logged in here before",
				"wrong", len(s.wrong), "window", failureWindow)
		}
		return nil, ErrThrottledAll
	}
	s.checking[ip]++
	if everyone {
		s.passwords++
	}
	return func(err error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.checking[ip]--; s.checking[ip] <= 0 {
			delete(s.checking, ip)
		}
		if everyone {
			s.passwords--
		}
		if refused(err) {
			s.failures[ip] = append(s.failures[ip], time.Now())
			if everyone {
				s.wrong = append(s.wrong, time.Now())
			}
		}
	}, nil
}

// within keeps the times still in the failure window (in place).
func within(ts []time.Time, now time.Time) []time.Time {
	recent := ts[:0]
	for _, t := range ts {
		if now.Sub(t) < failureWindow {
			recent = append(recent, t)
		}
	}
	return recent
}

// refused tells a wrong password or passkey (a failure for the throttle) from a failure here.
func refused(err error) bool {
	return errors.Is(err, ErrBadCredentials) || errors.Is(err, ErrNoPasskey) || errors.Is(err, ErrPasskeyRequest) ||
		errors.Is(err, webauthn.ErrInvalid) || errors.Is(err, webauthn.ErrCloned)
}

// Login checks the password and returns a new login token. clientIP is used for throttling.
func (s *Service) Login(ctx context.Context, username, password, deviceName, clientIP string) (token string, err error) {
	done, err := s.attempt(network(clientIP), !known(ctx))
	if err != nil {
		return "", err
	}
	defer func() { done(err) }()
	id, hash, err := s.checkLogin(ctx, username, password)
	if err != nil {
		return "", err
	}
	return s.passwordSession(ctx, id, hash, deviceName)
}

// checkLogin checks a password, and returns the account and the password hash it matched.
func (s *Service) checkLogin(ctx context.Context, username, password string) (int64, string, error) {
	var id int64
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT id, password_hash FROM users WHERE username = ?`, username).Scan(&id, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		// Spend the same time as a real comparison so usernames cannot be probed by timing.
		if err := s.compare(ctx, dummyHash(), password); !errors.Is(err, ErrBadCredentials) && err != nil {
			return 0, "", err
		}
		return 0, "", ErrBadCredentials
	}
	if err != nil {
		return 0, "", err
	}
	if err := s.compare(ctx, []byte(hash), password); err != nil {
		return 0, "", err
	}
	return id, hash, nil
}

// passwordSession starts a login checked against the password hash, if it is still the account's
// password: a new password set during the check refuses it.
func (s *Service) passwordSession(ctx context.Context, id int64, hash, deviceName string) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var current string
	err = tx.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = ?`, id).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && current != hash) {
		return "", ErrBadCredentials
	}
	if err != nil {
		return "", err
	}
	token, err := newSession(ctx, tx, id, deviceName)
	if err != nil {
		return "", err
	}
	return token, tx.Commit()
}

// newSession starts a login for the user and returns its token; only the token's hash is kept.
func newSession(ctx context.Context, tx *sql.Tx, id int64, deviceName string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	now := db.Now()
	if _, err := tx.ExecContext(ctx, `INSERT INTO sessions (user_id, token_hash, name, created_at, last_used_at)
		VALUES (?, ?, ?, ?, ?)`, id, sum[:], deviceName, now, now); err != nil {
		return "", err
	}
	return token, nil
}

// Use is what a login token stands for, for a request made with it.
type Use struct {
	User, Session int64
	Renewed       bool // it lasts SessionLifetime from now: a cookie that carries it is to be given anew
}

// Authenticate resolves a login token to its user and login, for a request made with it, and renews
// the login: one ends SessionLifetime after it was last used.
func (s *Service) Authenticate(ctx context.Context, token string) (Use, error) {
	u, lastUsed, err := s.session(ctx, token)
	if err != nil {
		return Use{}, err
	}
	if now := db.Now(); now-lastUsed > renewEvery.Milliseconds() {
		if r, err := s.db.ExecContext(ctx, `UPDATE sessions SET last_used_at = ? WHERE id = ?`, now, u.Session); err == nil { // else the next request tries again
			if n, _ := r.RowsAffected(); n == 0 { // ended meanwhile
				return Use{}, ErrNoSession
			}
			u.Renewed = true
		}
	}
	return u, nil
}

// Valid says whether a login still stands (nil, or ErrNoSession), without counting as use of it: a
// connection left open renews nothing, as it could not give the cookie anew.
func (s *Service) Valid(ctx context.Context, token string) error {
	_, _, err := s.session(ctx, token)
	return err
}

// session finds the login with token and when it was last used; one that ended is removed.
func (s *Service) session(ctx context.Context, token string) (u Use, lastUsed int64, err error) {
	if token == "" {
		return Use{}, 0, ErrNoSession
	}
	sum := sha256.Sum256([]byte(token))
	err = s.db.QueryRowContext(ctx, `SELECT id, user_id, last_used_at FROM sessions WHERE token_hash = ?`, sum[:]).
		Scan(&u.Session, &u.User, &lastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return Use{}, 0, ErrNoSession
	}
	if err != nil {
		return Use{}, 0, err
	}
	if ended := db.Now() - SessionLifetime.Milliseconds(); lastUsed <= ended {
		// Unless a request renewed it meanwhile.
		s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ? AND last_used_at <= ?`, u.Session, ended)
		return Use{}, 0, ErrNoSession
	}
	return u, lastUsed, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	sum := sha256.Sum256([]byte(token))
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, sum[:])
	return err
}
