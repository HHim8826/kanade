// Package db opens the SQLite database and applies the embedded migrations.
package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Open creates the file with mode 0600 if needed (it holds OAuth tokens) and migrates it.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	return OpenVersion(ctx, path, 1<<30)
}

// OpenVersion is Open with the migrations up to version only: a database as an older Kanade left
// it, for tests of upgrading.
func OpenVersion(ctx context.Context, path string, version int) (*sql.DB, error) {
	if version >= Latest() && testing.Testing() {
		fromTemplate(ctx, path)
	}
	return open(ctx, path, version)
}

// template is, in a test binary, a database all the migrations made, copied for each new one: under
// the race detector, migrating one takes seconds, and a package's tests make a hundred. The program
// itself migrates every database; so do tests of upgrading (OpenVersion of an older schema).
var template struct {
	once sync.Once
	data []byte
}

// fromTemplate puts the template at path when nothing is there. Without a template, the database
// is migrated as ever.
func fromTemplate(ctx context.Context, path string) {
	if st, err := os.Stat(path); err == nil && st.Size() > 0 || err != nil && !errors.Is(err, fs.ErrNotExist) {
		return
	}
	template.once.Do(func() {
		dir, err := os.MkdirTemp("", "kanade-db-template-")
		if err != nil {
			return
		}
		defer os.RemoveAll(dir)
		p := filepath.Join(dir, "db.sqlite")
		d, err := open(ctx, p, 1<<30)
		if err != nil {
			return
		}
		_, err = d.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
		if cerr := d.Close(); err != nil || cerr != nil {
			return
		}
		template.data, _ = os.ReadFile(p)
	})
	if template.data != nil {
		os.WriteFile(path, template.data, 0o600)
	}
}

func open(ctx context.Context, path string, version int) (*sql.DB, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	// _txlock=immediate: write transactions take the lock up front, so busy_timeout applies
	// instead of failing when a read transaction later tries to upgrade.
	dsn := "file:" + path + "?_txlock=immediate" +
		"&_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)" +
		"&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if err := migrate(ctx, db, version); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Optimize brings the statistics the query planner goes by up to date (review T3): ANALYZE, within
// a bounded time, of each table never analyzed or whose rows have grown or shrunk a lot since. When
// the service starts and once a day after (Maintain).
func Optimize(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, "PRAGMA optimize=0x10002")
	return err
}

// Maintain runs Optimize now and every period after, until ctx ends. A failure is told to warn
// and tried again next time: statistics a day old serve, and the service goes on without.
func Maintain(ctx context.Context, db *sql.DB, every time.Duration, warn func(error)) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := Optimize(ctx, db); err != nil && ctx.Err() == nil {
			warn(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ErrNewerSchema is a database a newer Kanade upgraded (review #255): this one does not know what it
// made of the tables, and would read them wrong.
var ErrNewerSchema = errors.New("the database was upgraded by a newer Kanade")

type migration struct {
	version int
	name    string // its file
}

// known are the migrations this program has, in order.
func known() ([]migration, error) {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []migration
	for _, name := range names {
		base := strings.TrimPrefix(name, "migrations/")
		version, err := strconv.Atoi(strings.SplitN(base, "_", 2)[0])
		if err != nil {
			return nil, fmt.Errorf("migration %s: name must start with a number", base)
		}
		out = append(out, migration{version, name})
	}
	return out, nil
}

// Latest is the schema this program makes: its last migration's number.
func Latest() int {
	list, err := known()
	if err != nil || len(list) == 0 {
		return 0
	}
	return list[len(list)-1].version
}

// SchemaOf is the schema of the database at path, its last migration's number (0: none), read
// without changing it: after an update that failed, whether the program before can still use it.
func SchemaOf(ctx context.Context, path string) (int, error) {
	if _, err := os.Stat(path); err != nil {
		return 0, err
	}
	d, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(10000)")
	if err != nil {
		return 0, err
	}
	defer d.Close()
	var tables int
	if err := d.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`).Scan(&tables); err != nil {
		return 0, err
	}
	if tables == 0 {
		return 0, nil
	}
	var v int
	err = d.QueryRowContext(ctx, `SELECT coalesce(max(version), 0) FROM schema_migrations`).Scan(&v)
	return v, err
}

func migrate(ctx context.Context, db *sql.DB, upTo int) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL) STRICT`); err != nil {
		return err
	}
	list, err := known()
	if err != nil {
		return err
	}
	var newest int
	if err := db.QueryRowContext(ctx, `SELECT coalesce(max(version), 0) FROM schema_migrations`).Scan(&newest); err != nil {
		return err
	}
	if latest := list[len(list)-1].version; newest > latest {
		return fmt.Errorf("%w (schema %d; this one knows up to %d): run that version, or put back the copy of the database made before the update (kanade-manager restore)",
			ErrNewerSchema, newest, latest)
	}
	for _, m := range list {
		version, name := m.version, m.name
		base := strings.TrimPrefix(name, "migrations/")
		var applied int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations WHERE version = ?`, version).Scan(&applied); err != nil {
			return err
		}
		if applied > 0 || version > upTo {
			continue
		}
		body, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		if err := apply(ctx, db, string(body), version); err != nil {
			return fmt.Errorf("migration %s: %w", base, err)
		}
	}
	return nil
}

// foreignKeysOff is the first line of a migration that remakes tables other tables refer to: it
// runs with the foreign keys off, as dropping the old table would otherwise take the rows referring
// to it, and is kept only if every reference still holds after.
const foreignKeysOff = "-- foreign keys off\n"

// apply runs one migration in a transaction of its own and records it.
func apply(ctx context.Context, db *sql.DB, body string, version int) error {
	conn, err := db.Conn(ctx) // the pragma is the connection's
	if err != nil {
		return err
	}
	defer conn.Close()
	off := strings.HasPrefix(body, foreignKeysOff)
	if off {
		if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
			return err
		}
		defer conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, body); err != nil {
		return err
	}
	if off {
		var table, parent string
		switch err := tx.QueryRowContext(ctx, `SELECT "table", parent FROM pragma_foreign_key_check LIMIT 1`).Scan(&table, &parent); {
		case err == nil:
			return fmt.Errorf("a reference from %s to %s no longer holds", table, parent)
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, version, Now()); err != nil {
		return err
	}
	return tx.Commit()
}

// Now is the timestamp format used in every table: Unix milliseconds.
func Now() int64 { return time.Now().UnixMilli() }

// Setting helpers for the small key/value table.
func GetSetting(ctx context.Context, db *sql.DB, key string) (string, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

func SetSetting(ctx context.Context, db *sql.DB, key, value string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// Secret returns a random key stored in the credentials table, creating it on first use.
func Secret(ctx context.Context, d *sql.DB, name string, size int) ([]byte, error) {
	var v string
	err := d.QueryRowContext(ctx, `SELECT value FROM credentials WHERE name = ?`, name).Scan(&v)
	if err == nil {
		return hex.DecodeString(v)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	key := make([]byte, size)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if _, err := d.ExecContext(ctx, `INSERT INTO credentials (name, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (name) DO NOTHING`, name, hex.EncodeToString(key), Now()); err != nil {
		return nil, err
	}
	return Secret(ctx, d, name, size)
}
