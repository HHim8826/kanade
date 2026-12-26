package library

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/storage"
)

// Sidecar is a file kept with an album in Drive, such as a CUE sheet or a rip log (decision D2 §5).
type Sidecar struct {
	ID      int64  `json:"id"`
	AlbumID int64  `json:"album_id,omitempty"`
	Name    string `json:"name"`
	Kind    string `json:"kind"` // cue | log
	Size    int64  `json:"size"`
	Ref     string `json:"-"`
}

// mergedFrom is the album and every album merged into it, directly or through others: their
// sidecars are the album's (review #27). Undoing a merge gives them back by itself.
const mergedFrom = `WITH RECURSIVE family(id) AS (SELECT ?1 UNION SELECT a.id FROM albums a JOIN family f ON a.merged_into = f.id)`

// FindSidecar returns the sidecar with this content on this album (or one merged into it), if it
// was kept before.
func (s *Store) FindSidecar(ctx context.Context, albumID int64, sha string, size int64) (*Sidecar, error) {
	if albumID == 0 {
		return scanSidecar(s.db.QueryRowContext(ctx, `SELECT id, coalesce(album_id, 0), name, kind, size, file_ref FROM sidecars
			WHERE sha256 = ? AND size = ? AND album_id IS NULL`, sha, size))
	}
	return scanSidecar(s.db.QueryRowContext(ctx, mergedFrom+` SELECT id, coalesce(album_id, 0), name, kind, size, file_ref FROM sidecars
		WHERE sha256 = ?2 AND size = ?3 AND album_id IN (SELECT id FROM family) ORDER BY id LIMIT 1`, albumID, sha, size))
}

func (s *Store) AddSidecar(ctx context.Context, albumID int64, name, kind, sha string, size int64, driveFileID string) (int64, error) {
	return addSidecar(ctx, s.db, albumID, name, kind, sha, size, driveFileID)
}

// KeepSidecar is AddSidecar for a file just kept at ref by a Put that began at since (keepableTx).
func (s *Store) KeepSidecar(ctx context.Context, albumID int64, name, kind, sha string, size int64, ref string, since int64) (int64, error) {
	var id int64
	err := s.keep(ctx, ref, since, func(tx *sql.Tx) (err error) {
		id, err = addSidecar(ctx, tx, albumID, name, kind, sha, size, ref)
		return err
	})
	return id, err
}

func addSidecar(ctx context.Context, q querier, albumID int64, name, kind, sha string, size int64, ref string) (int64, error) {
	r, err := q.ExecContext(ctx, `INSERT INTO sidecars (album_id, name, kind, sha256, size, file_ref, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, nullID(albumID), name, kind, sha, size, ref, db.Now())
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

func (s *Store) Sidecar(ctx context.Context, id int64) (*Sidecar, error) {
	return scanSidecar(s.db.QueryRowContext(ctx, `SELECT id, coalesce(album_id, 0), name, kind, size, file_ref FROM sidecars
		WHERE id = ?`, id))
}

func (s *Store) albumSidecars(ctx context.Context, albumID int64) ([]Sidecar, error) {
	// With the albums merged into it; the same file kept twice is listed once.
	rows, err := s.db.QueryContext(ctx, mergedFrom+` SELECT min(id), coalesce(album_id, 0), name, kind, size, file_ref FROM sidecars
		WHERE album_id IN (SELECT id FROM family) GROUP BY sha256, size ORDER BY kind, name`, albumID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Sidecar{}
	for rows.Next() {
		var c Sidecar
		if err := rows.Scan(&c.ID, &c.AlbumID, &c.Name, &c.Kind, &c.Size, &c.Ref); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanSidecar(row *sql.Row) (*Sidecar, error) {
	var c Sidecar
	err := row.Scan(&c.ID, &c.AlbumID, &c.Name, &c.Kind, &c.Size, &c.Ref)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &c, err
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// SourcePiece is one output a source gives: a CUE track number and the cut that makes it (its
// sample range in the disc image), or number 0 and no cut for a converted file.
type SourcePiece struct {
	Number int
	Cut    string
}

// SourceComplete reports whether a source was imported in full and still is (decision D2 §2–3,
// review #19): every output it should give, by the same cut, is a verified library file that a
// song uses. Then the source is skipped; a partial import, an output since deleted or missing from
// Drive, or a CUE sheet that now cuts elsewhere makes it import again.
func (s *Store) SourceComplete(ctx context.Context, sha string, size int64, pieces []SourcePiece) (bool, error) {
	if len(pieces) == 0 {
		return false, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT src.piece, src.cut FROM import_sources src JOIN assets a ON a.id = src.asset_id
		WHERE src.sha256 = ? AND src.size = ? AND a.state = ? AND EXISTS (SELECT 1 FROM track_assets ta WHERE ta.asset_id = a.id)`,
		sha, size, AssetVerified)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	have := map[SourcePiece]bool{}
	for rows.Next() {
		var p SourcePiece
		if err := rows.Scan(&p.Number, &p.Cut); err != nil {
			return false, err
		}
		have[p] = true
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	for _, p := range pieces {
		if !have[p] {
			return false, nil
		}
	}
	return true, nil
}

// AddSource records that an asset was made from a source file by piece: the CUE track number and
// cut, or 0 and no cut for a conversion.
func (s *Store) AddSource(ctx context.Context, sha string, size, assetID int64, kind string, piece SourcePiece) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO import_sources (sha256, size, asset_id, kind, piece, cut, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (sha256, size, asset_id) DO UPDATE SET piece = excluded.piece, cut = excluded.cut`,
		sha, size, assetID, kind, piece.Number, piece.Cut, db.Now())
	return err
}

// DriveObservation is what Drive says about one library file.
type DriveObservation struct {
	ID      string
	Present bool   // exists and is not in the trash
	SHA256  string // hex; "" when Drive did not say
	Size    int64  // 0 when Drive did not say
}

// ObserveDriveFile records what Drive says about a library file. A file that is there with the
// asset's content keeps (or gets back) verified; one that is gone, or whose bytes were replaced
// under the same file ID, is missing: the library never trusts content it has not checked. It
// reports how many assets changed state and whether they are now missing.
func (s *Store) ObserveDriveFile(ctx context.Context, o DriveObservation) (changed int, missing bool, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, sha256, size, state FROM assets WHERE file_ref = ? AND state IN (?, ?)`,
		o.ID, AssetVerified, AssetMissing)
	if err != nil {
		return 0, false, err
	}
	type asset struct {
		id         int64
		sha, state string
		size       int64
	}
	var list []asset
	for rows.Next() {
		var a asset
		if err := rows.Scan(&a.id, &a.sha, &a.size, &a.state); err != nil {
			rows.Close()
			return 0, false, err
		}
		list = append(list, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, false, err
	}
	for _, a := range list {
		same := o.Present && (o.SHA256 == "" || strings.EqualFold(o.SHA256, a.sha)) && (o.Size <= 0 || o.Size == a.size)
		to := AssetVerified
		if !same {
			to = AssetMissing
		}
		missing = !same
		if a.state == to {
			continue
		}
		r, err := s.db.ExecContext(ctx, `UPDATE assets SET state = ? WHERE id = ? AND state = ?`, to, a.id, a.state)
		if err != nil {
			return changed, missing, err
		}
		if n, _ := r.RowsAffected(); n > 0 {
			changed++
		}
	}
	return changed, missing, nil
}

// DriveFiles lists the Drive file IDs of library files that should be there (verified or missing);
// files in other places (#99) have references with a colon.
func (s *Store) DriveFiles(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT file_ref, state FROM assets WHERE file_ref IS NOT NULL AND instr(file_ref, ':') = 0
		AND state IN (?, ?)`,
		AssetVerified, AssetMissing)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, state string
		if err := rows.Scan(&id, &state); err != nil {
			return nil, err
		}
		out[id] = state
	}
	return out, rows.Err()
}

// MissingItem is a library song whose file is gone from where it was.
type MissingItem struct {
	TrackID int64  `json:"track_id"`
	Title   string `json:"title"`
	Artist  string `json:"artist"`
	Album   string `json:"album,omitempty"`
	AlbumID int64  `json:"album_id,omitempty"`
	Format  string `json:"format"`
	Size    int64  `json:"size"`
	Ref     string `json:"-"`
}

func (s *Store) Missing(ctx context.Context) ([]MissingItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, t.title, t.artist, coalesce(al.title, ''), coalesce(al.id, 0), a.format, a.size,
		coalesce(a.file_ref, '') FROM assets a JOIN track_assets ta ON ta.asset_id = a.id JOIN tracks t ON t.id = ta.track_id
		LEFT JOIN album_entries e ON e.id = (SELECT min(id) FROM album_entries WHERE asset_id = a.id)
		LEFT JOIN albums al ON al.id = e.album_id
		WHERE a.state = ? ORDER BY al.title, t.title`, AssetMissing)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MissingItem{}
	for rows.Next() {
		var m MissingItem
		if err := rows.Scan(&m.TrackID, &m.Title, &m.Artist, &m.Album, &m.AlbumID, &m.Format, &m.Size, &m.Ref); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ---- the Drive trash owed (review #26) ----

// trashMu orders moving files to the Drive trash against a re-import taking the same file up again
// (review #44): one process, one lock. It is held for the database only: a file being moved is in
// moving meanwhile, and only what concerns that file waits for it (lockTrash), not every import while
// a storage location takes its time to answer (review #225).
var (
	trashMu sync.Mutex
	moving  = map[string]chan struct{}{} // closed once the move is over
)

// lockTrash takes trashMu once file is not being moved to the trash.
func lockTrash(ctx context.Context, file string) error {
	for {
		trashMu.Lock()
		over, busy := moving[file]
		if !busy {
			return nil
		}
		trashMu.Unlock()
		select {
		case <-over:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// ErrInTrash is a file that went to the trash after it left the library; a re-import (or a move)
// that found it just before must keep the file again.
var ErrInTrash = errors.New("this file was just moved to the trash; it is uploaded again on retry")

// PastTrash returns once the millisecond in which ErrInTrash was told is over: the move to the
// trash it told of is recorded in it or before, and a Put begun now began after it.
func PastTrash() {
	for t := db.Now(); db.Now() <= t; {
		time.Sleep(time.Millisecond)
	}
}

// keep has the library take up a file just kept at ref, by a Put that began at since, with publish,
// in one transaction under the trash lock (keepableTx).
func (s *Store) keep(ctx context.Context, ref string, since int64, publish func(tx *sql.Tx) error) error {
	if err := lockTrash(ctx, ref); err != nil {
		return err
	}
	defer trashMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := keepableTx(ctx, tx, ref, since); err != nil {
		return err
	}
	if err := publish(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// keepableTx checks, in tx with the trash lock held, that a file just kept at ref by a Put that
// began at since can be taken up, and drops what was owed to the trash for it. Its store must be
// there still: one removed meanwhile is ErrStoreGone (review #236). A Put finds a copy there with
// the same bytes rather than writing it again, one owed to the trash too: one that went to the
// trash after since may be that copy, and is ErrInTrash, to be kept again (reviews #241, #243); one
// that went before was written anew. A Drive file that went to the trash a short while ago is
// ErrInTrash whenever it went (a new one has another ID); since 0 is a Put not known to be later.
func keepableTx(ctx context.Context, tx *sql.Tx, ref string, since int64) error {
	if store, ok := refStore(ref); ok {
		var there int
		switch err := tx.QueryRowContext(ctx, `SELECT 1 FROM stores WHERE id = ?`, store).Scan(&there); {
		case errors.Is(err, sql.ErrNoRows):
			return ErrStoreGone
		case err != nil:
			return err
		}
	}
	var done int64
	switch err := tx.QueryRowContext(ctx, `SELECT done_at FROM file_trash WHERE file_id = ?`, ref).Scan(&done); {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return err
	case done > db.Now()-trashMemory.Milliseconds() && (done >= since || !strings.Contains(ref, ":")):
		return ErrInTrash
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM file_trash WHERE file_id = ?`, ref)
	return err
}

// owedAgain has a debt written anew take the place of the one there was.
const owedAgain = ` ON CONFLICT (file_id) DO UPDATE SET created_at = excluded.created_at, next_at = excluded.next_at, done_at = 0,
	tries = 0, last_error = '', size = excluded.size, sha256 = excluded.sha256, kept_at = excluded.kept_at`

// oweTx owes the file at ref to its trash in tx, from at (ms; 0: now), with what it was while the
// library kept it (keptTx): what is there when it is moved is another file if it is not that (review #322).
func oweTx(ctx context.Context, tx *sql.Tx, ref string, kept storage.Kept, at int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO file_trash (file_id, created_at, next_at, size, sha256, kept_at) VALUES (?, ?, ?, ?, ?, ?)`+owedAgain,
		ref, db.Now(), at, kept.Size, kept.SHA256, kept.At)
	return err
}

// keptTx is what the library keeps at ref: read before what uses it goes.
func keptTx(ctx context.Context, tx *sql.Tx, ref string) (storage.Kept, error) {
	var k storage.Kept
	err := tx.QueryRowContext(ctx, `SELECT size, sha256, coalesce(at, 0) FROM (
		SELECT size, sha256, verified_at AS at FROM assets WHERE file_ref = ?1
		UNION ALL SELECT size, sha256, created_at FROM album_images WHERE file_ref = ?1
		UNION ALL SELECT size, sha256, created_at FROM sidecars WHERE file_ref = ?1
		UNION ALL SELECT 0, sha256, created_at FROM covers WHERE file_ref = ?1
	) ORDER BY size DESC LIMIT 1`, ref).Scan(&k.Size, &k.SHA256, &k.At)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return k, err
}

// trashMemory is how long a file moved to the trash is remembered: long enough for a re-import
// that found it just before, short enough that a file the user restored from the trash later can
// be taken up again.
const trashMemory = time.Hour

// TrashDue lists files owed to the Drive trash whose next try is due.
func (s *Store) TrashDue(ctx context.Context, limit int) ([]string, error) {
	s.db.ExecContext(ctx, `DELETE FROM file_trash WHERE done_at > 0 AND done_at < ?`, db.Now()-trashMemory.Milliseconds())
	rows, err := s.db.QueryContext(ctx, `SELECT file_id FROM file_trash WHERE done_at = 0 AND next_at <= ? ORDER BY created_at LIMIT ?`,
		db.Now(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Trash outcomes.
const (
	TrashSkipped   = iota // nothing owed (done already, or taken up again)
	Trashed               // in the Drive trash now, or gone from Drive
	TrashReused           // the library uses the file again: the debt is dropped
	TrashReplaced         // another file is in its place now, and stays: the debt is dropped (review #322)
	TrashFailedTry        // Drive refused; tried again later
)

// TrashFile moves a file owed to the Drive trash there with trash (which reports a file Drive no
// longer has as success). Under the trash lock it first checks the debt still stands and that
// nothing in the library uses the file again (a re-import found it in Drive and took it up): then
// the debt is dropped instead. A re-import taking the file waits for its move, so it either cancels
// the debt first or sees that the file went to the trash (review #44); the move itself is made
// without the lock (review #225).
func (s *Store) TrashFile(ctx context.Context, fileID string, trash func(context.Context, string) error) (int, error) {
	if err := lockTrash(ctx, fileID); err != nil { // moved by another meanwhile: settled below
		return TrashSkipped, err
	}
	outcome, err := s.owedTrash(ctx, fileID)
	if outcome != Trashed {
		trashMu.Unlock()
		return outcome, err
	}
	over := make(chan struct{})
	moving[fileID] = over
	trashMu.Unlock()

	err = trash(ctx, fileID)
	trashMu.Lock()
	defer trashMu.Unlock()
	delete(moving, fileID)
	close(over)
	ctx = context.WithoutCancel(ctx) // what became of the move is recorded
	if errors.Is(err, storage.ErrReplaced) {
		_, err = s.db.ExecContext(ctx, `DELETE FROM file_trash WHERE file_id = ?`, fileID)
		return TrashReplaced, err
	}
	if err != nil {
		s.TrashFailed(ctx, fileID, err)
		return TrashFailedTry, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE file_trash SET done_at = ?, last_error = '' WHERE file_id = ?`, db.Now(), fileID)
	return Trashed, err
}

// owedTrash says, with trashMu held, whether fileID is to be moved to the trash now (Trashed), or why
// not: nothing owed, or the library uses it again (the debt dropped).
func (s *Store) owedTrash(ctx context.Context, fileID string) (int, error) {
	var done int64
	if err := s.db.QueryRowContext(ctx, `SELECT done_at FROM file_trash WHERE file_id = ?`, fileID).Scan(&done); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return TrashSkipped, nil
		}
		return TrashSkipped, err
	}
	if done > 0 {
		return TrashSkipped, nil
	}
	// A song, a cover, a sidecar or a gallery's picture (#134) of the library uses it.
	if used, err := refUsedTx(ctx, s.db, fileID); err != nil {
		return TrashSkipped, err
	} else if used {
		_, err := s.db.ExecContext(ctx, `DELETE FROM file_trash WHERE file_id = ?`, fileID)
		return TrashReused, err
	}
	return Trashed, nil
}

// TrashFailed records a failed try; the next waits longer (a minute, doubling, at most a day).
func (s *Store) TrashFailed(ctx context.Context, fileID string, cause error) error {
	_, err := s.db.ExecContext(ctx, `UPDATE file_trash SET tries = tries + 1, last_error = ?,
		next_at = ? + min(60000 << min(tries, 11), 86400000) WHERE file_id = ? AND done_at = 0`, cause.Error(), db.Now(), fileID)
	return err
}

// TrashPending counts files still owed to the Drive trash.
func (s *Store) TrashPending(ctx context.Context) (int, string, error) {
	var n int
	var last string
	err := s.db.QueryRowContext(ctx, `SELECT count(*), coalesce((SELECT last_error FROM file_trash WHERE done_at = 0 AND last_error != ''
		ORDER BY next_at DESC LIMIT 1), '') FROM file_trash WHERE done_at = 0`).Scan(&n, &last)
	return n, last, err
}
