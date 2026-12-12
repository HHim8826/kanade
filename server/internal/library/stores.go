package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/storage"
)

// Library files in storage locations besides Drive (#99): references "<kind>:<store>:<key>".

// refRange is the range the references of store id are in: from "<kind>:<id>:" up to the same
// ending in the character after the colon.
func refRange(kind string, id int64) (from, to string) {
	from = fmt.Sprintf("%s:%d:", kind, id)
	return from, from[:len(from)-1] + ";"
}

// likeRefs is the condition for column col being a reference in the store whose range is ?1, ?2
// (a range, so the index on the column serves it).
func likeRefs(col string) string { return col + ` >= ?1 AND ` + col + ` < ?2` }

// PlaceAsset makes an asset read from where a source has it (imported in place): the file at ref
// was read and hashed as the asset. Another asset that was there has other bytes now: it is
// missing, and no longer there. An asset the library already has elsewhere stays there (the file
// is a copy of it).
func (s *Store) PlaceAsset(ctx context.Context, assetID int64, ref string) error {
	if err := lockTrash(ctx, ref); err != nil {
		return err
	}
	defer trashMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The store is there still, in the same transaction as its removal would be (review #222).
	if store, ok := refStore(ref); ok {
		var there int
		switch err := tx.QueryRowContext(ctx, `SELECT 1 FROM stores WHERE id = ?`, store).Scan(&there); {
		case errors.Is(err, sql.ErrNoRows):
			return ErrStoreGone
		case err != nil:
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE assets SET state = ?, file_ref = NULL WHERE file_ref = ? AND id != ?`,
		AssetMissing, ref, assetID); err != nil {
		return err
	}
	// A source's file the library let go of before is taken up again: nothing is owed for it.
	if _, err := tx.ExecContext(ctx, `DELETE FROM file_trash WHERE file_id = ?`, ref); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE assets SET state = ?, file_ref = ?, verified_at = ? WHERE id = ? AND state != ?`,
		AssetVerified, ref, db.Now(), assetID, AssetVerified); err != nil {
		return err
	}
	return tx.Commit()
}

// MarkRefsMissing marks the assets at refs missing (their files are gone, or other bytes are
// there); they keep the references, so they come back if the files do (RestoreRefs). It returns
// how many changed.
func (s *Store) MarkRefsMissing(ctx context.Context, refs []string) (int, error) {
	return s.setRefsState(ctx, refs, AssetVerified, AssetMissing)
}

// RestoreRefs marks missing assets at refs verified again: their files are back as they were.
func (s *Store) RestoreRefs(ctx context.Context, refs []string) (int, error) {
	return s.setRefsState(ctx, refs, AssetMissing, AssetVerified)
}

func (s *Store) setRefsState(ctx context.Context, refs []string, from, to string) (int, error) {
	n := 0
	for _, ref := range refs {
		r, err := s.db.ExecContext(ctx, `UPDATE assets SET state = ? WHERE file_ref = ? AND state = ?`, to, ref, from)
		if err != nil {
			return n, err
		}
		k, _ := r.RowsAffected()
		n += int(k)
	}
	return n, nil
}

// MoveRef follows a file that moved within a source, found by its content: what the library had
// at from is at to now (and verified, as it was just read).
func (s *Store) MoveRef(ctx context.Context, from, to string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`UPDATE assets SET file_ref = ?1, state = '` + AssetVerified + `' WHERE file_ref = ?2`,
		`UPDATE covers SET file_ref = ?1 WHERE file_ref = ?2`,
		`UPDATE sidecars SET file_ref = ?1 WHERE file_ref = ?2`,
		`UPDATE album_images SET file_ref = ?1 WHERE file_ref = ?2`,
	} {
		if _, err := tx.ExecContext(ctx, q, to, from); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RefUse is a library file kept in a store, for checking the store holds it.
type RefUse struct {
	Ref     string
	Size    int64
	State   string // an asset's and a picture's: verified | missing; "" for covers and sidecars
	Picture bool   // a gallery's picture (review #246)
}

// StoreRefs lists the library's files in a store: songs, covers, sidecars and the galleries' pictures
// (each file once).
func (s *Store) StoreRefs(ctx context.Context, kind string, id int64) ([]RefUse, error) {
	from, to := refRange(kind, id)
	rows, err := s.db.QueryContext(ctx, `SELECT file_ref, size, state, 0 FROM assets WHERE `+likeRefs("file_ref")+`
		UNION ALL SELECT file_ref, 0, '', 0 FROM covers WHERE `+likeRefs("file_ref")+`
		UNION ALL SELECT file_ref, size, '', 0 FROM sidecars WHERE `+likeRefs("file_ref")+`
		UNION ALL SELECT file_ref, max(size), CASE WHEN min(missing) = 0 THEN '`+AssetVerified+`' ELSE '`+AssetMissing+`' END, 1
			FROM album_images WHERE hidden = 0 AND `+likeRefs("file_ref")+` GROUP BY file_ref`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RefUse
	for rows.Next() {
		var u RefUse
		if err := rows.Scan(&u.Ref, &u.Size, &u.State, &u.Picture); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// StoreUse counts the songs a store holds and their size, and those of them missing.
type StoreUse struct {
	Songs   int   `json:"songs"`
	Bytes   int64 `json:"bytes"`
	Missing int   `json:"missing"`
	Others  int   `json:"others"` // covers, sidecars and the galleries' pictures
}

func (s *Store) StoreUse(ctx context.Context, kind string, id int64) (StoreUse, error) {
	return storeUse(ctx, s.db, kind, id)
}

// StoreUseTx is StoreUse in tx: with the store's removal (review #236).
func (s *Store) StoreUseTx(ctx context.Context, tx *sql.Tx, kind string, id int64) (StoreUse, error) {
	return storeUse(ctx, tx, kind, id)
}

func storeUse(ctx context.Context, q querier, kind string, id int64) (StoreUse, error) {
	from, to := refRange(kind, id)
	return use(ctx, q, likeRefs, from, to)
}

// DriveUse is StoreUse for Google Drive (review #254): the covers, sidecars and pictures there can be
// moved too, a library's songs there or not.
func (s *Store) DriveUse(ctx context.Context) (StoreUse, error) {
	return use(ctx, s.db, func(col string) string { return col + ` != '' AND instr(` + col + `, ':') = 0` })
}

// use is what the library keeps where cond says (on file_ref, with args).
func use(ctx context.Context, q querier, cond func(col string) string, args ...any) (StoreUse, error) {
	var u StoreUse
	err := q.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(size), 0), coalesce(sum(state = '`+AssetMissing+`'), 0) FROM assets
		WHERE `+cond("file_ref"), args...).Scan(&u.Songs, &u.Bytes, &u.Missing)
	if err != nil {
		return u, err
	}
	err = q.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM covers WHERE `+cond("file_ref")+`)
		+ (SELECT count(*) FROM sidecars WHERE `+cond("file_ref")+`)
		+ (SELECT count(*) FROM album_images WHERE hidden = 0 AND missing = 0 AND `+cond("file_ref")+`)`, args...).Scan(&u.Others)
	return u, err
}

// ErrStoreInUse is a managed store that still holds library files: they would have nowhere to be.
var ErrStoreInUse = errors.New("the library still keeps files in this storage location")

// ForgetStore lets go of what the library has from a source being removed, in tx (with the store's
// removal, review #222): songs whose every file is there leave the library (as deleting them does:
// plays, favorites and playlist items with them); a file of a song that has others there too is
// missing; covers there are dropped from their albums, and sidecars and pictures from theirs. The files themselves
// are not touched. The edit log says it once, by the store's name (review #229). It returns how many
// songs left.
func (s *Store) ForgetStore(ctx context.Context, tx *sql.Tx, kind string, id int64, name string) (int, error) {
	from, to := refRange(kind, id)
	// Songs another source has too are read from there (review #294).
	here, err := stringsTx(ctx, tx, `SELECT file_ref FROM assets WHERE `+likeRefs("file_ref"), from, to)
	if err != nil {
		return 0, err
	}
	if _, err := assetsAtElsewhere(ctx, tx, here, func(ref string) bool { return ref >= from && ref < to }); err != nil {
		return 0, err
	}
	tracks, err := idsTx(ctx, tx, `SELECT DISTINCT ta.track_id FROM track_assets ta JOIN assets a ON a.id = ta.asset_id
		WHERE `+likeRefs("a.file_ref")+` AND NOT EXISTS (SELECT 1 FROM track_assets o JOIN assets b ON b.id = o.asset_id
		WHERE o.track_id = ta.track_id AND NOT (`+likeRefs("coalesce(b.file_ref, '')")+`))`, from, to)
	if err != nil {
		return 0, err
	}
	if _, err := deleteTracksTx(ctx, tx, tracks); err != nil { // their files' debts to the trash go below
		return 0, err
	}
	for _, q := range []string{
		`UPDATE assets SET state = '` + AssetMissing + `', file_ref = NULL WHERE ` + likeRefs("file_ref"),
		`UPDATE albums SET cover_id = NULL WHERE cover_id IN (SELECT id FROM covers WHERE ` + likeRefs("file_ref") + `)`,
		`DELETE FROM covers WHERE ` + likeRefs("file_ref") + ` AND id NOT IN (SELECT cover_id FROM albums WHERE cover_id IS NOT NULL)`,
		`DELETE FROM sidecars WHERE ` + likeRefs("file_ref"),
		`DELETE FROM album_images WHERE ` + likeRefs("file_ref"),
		`DELETE FROM file_trash WHERE ` + likeRefs("file_id"),
	} {
		if _, err := tx.ExecContext(ctx, q, from, to); err != nil {
			return 0, fmt.Errorf("%s: %w", strings.Fields(q)[0], err)
		}
	}
	if len(tracks) > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO edit_groups (source, summary, created_at) VALUES (?, ?, ?)`,
			SourceUser, fmt.Sprintf("移除儲存位置「%s」（%d 首）", name, len(tracks)), db.Now()); err != nil {
			return 0, err
		}
	}
	return len(tracks), nil
}

// AssetsElsewhere reads the songs' files at refs (a source's, gone from it, changed there, or in a
// source being removed) from another file of a source with their bytes when there is one (review
// #294): the same file kept twice (in two folders, in two sources) is not a song lost while one copy
// is left. Files away says are not taken (gone or changed at the same scan, in the source being
// removed); one in the same source first. A song moved is there (verified) at its new place. It
// returns how many moved.
func (s *Store) AssetsElsewhere(ctx context.Context, refs []string, away func(ref string) bool) (int, error) {
	if len(refs) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n, err := assetsAtElsewhere(ctx, tx, refs, away)
	if err != nil || n == 0 {
		return n, err
	}
	return n, tx.Commit()
}

func assetsAtElsewhere(ctx context.Context, q querier, refs []string, away func(ref string) bool) (int, error) {
	if len(refs) == 0 {
		return 0, nil
	}
	list, _ := json.Marshal(refs)
	return assetsElsewhere(ctx, q, away, `SELECT id, file_ref, sha256, size FROM assets
		WHERE file_ref IN (SELECT value FROM json_each(?))`, string(list))
}

// MissingElsewhere reads the songs missing whose bytes a source has from there (review #294): a
// copy left when the file they were read from went, before a scan looked for one.
func (s *Store) MissingElsewhere(ctx context.Context) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n, err := assetsElsewhere(ctx, tx, nil, `SELECT id, coalesce(file_ref, ''), sha256, size FROM assets a WHERE state = ?
		AND EXISTS (SELECT 1 FROM source_files f WHERE f.sha256 = a.sha256 AND f.size = a.size AND f.state = 'imported' AND f.gone_at = 0)`,
		AssetMissing)
	if err != nil || n == 0 {
		return n, err
	}
	return n, tx.Commit()
}

// assetsElsewhere moves the assets query lists (id, ref, sha256, size) to another source's file
// with their bytes, but those away says.
func assetsElsewhere(ctx context.Context, q querier, away func(ref string) bool, query string, args ...any) (int, error) {
	type asset struct {
		id       int64
		ref, sha string
		size     int64
		home     int64
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	var assets []asset
	var shas []string
	for rows.Next() {
		var a asset
		if err := rows.Scan(&a.id, &a.ref, &a.sha, &a.size); err != nil {
			rows.Close()
			return 0, err
		}
		a.home, _ = refStore(a.ref)
		assets, shas = append(assets, a), append(shas, a.sha)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(assets) == 0 {
		return 0, err
	}
	// The files with those bytes, there at their source's last scan.
	type file struct {
		ref   string
		store int64
	}
	files := map[string][]file{} // by sha256 and size
	sums, _ := json.Marshal(shas)
	rows, err = q.QueryContext(ctx, `SELECT f.sha256, f.size, st.kind, f.store_id, f.key FROM source_files f JOIN stores st ON st.id = f.store_id
		WHERE f.state = 'imported' AND f.gone_at = 0 AND f.sha256 IN (SELECT value FROM json_each(?)) ORDER BY f.store_id, f.path`, string(sums))
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var sha, kind, key string
		var size, store int64
		if err := rows.Scan(&sha, &size, &kind, &store, &key); err != nil {
			rows.Close()
			return 0, err
		}
		k := sha + ":" + strconv.FormatInt(size, 10)
		files[k] = append(files[k], file{storage.Ref(kind, store, key), store})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, a := range assets {
		var to string
		for _, f := range files[a.sha+":"+strconv.FormatInt(a.size, 10)] {
			if f.ref == a.ref || away != nil && away(f.ref) {
				continue
			}
			if to == "" || f.store == a.home {
				to = f.ref
			}
			if f.store == a.home {
				break
			}
		}
		if to == "" {
			continue
		}
		// A song missing whose file was there once (other bytes then) lets go of the place: this
		// one is read from there now.
		if _, err := q.ExecContext(ctx, `UPDATE assets SET file_ref = NULL WHERE file_ref = ? AND state != ?`, to, AssetVerified); err != nil {
			return n, err
		}
		r, err := q.ExecContext(ctx, `UPDATE assets SET file_ref = ?, state = ?, verified_at = CASE WHEN state = ? THEN verified_at ELSE ? END
			WHERE id = ? AND NOT EXISTS (SELECT 1 FROM assets WHERE file_ref = ?)`, to, AssetVerified, AssetVerified, db.Now(), a.id, to)
		if err != nil {
			return n, err
		}
		if k, _ := r.RowsAffected(); k > 0 {
			n++
		}
	}
	return n, nil
}

// ErrStoreGone is a source's file that cannot be placed: its store was removed (review #222).
var ErrStoreGone = errors.New("the storage location was removed")

// refStore is the store of a reference "<kind>:<store>:<key>"; false for a Drive file ID.
func refStore(ref string) (int64, bool) {
	_, rest, ok := strings.Cut(ref, ":")
	if !ok {
		return 0, false
	}
	n, _, ok := strings.Cut(rest, ":")
	id, err := strconv.ParseInt(n, 10, 64)
	return id, ok && err == nil
}

// A source's pictures are the library's covers where they are (#99); its scans follow them as they
// do its songs (review #221). A cover's content never changes: other bytes at its place are another
// cover, so what was made of the old one (its sizes, kept by its checksum; a browser's copy, kept by
// its ID) is never taken for the new one.

// SourceCover is a cover whose picture is in a source.
type SourceCover struct {
	ID     int64
	SHA256 string
	Ref    string
}

// CoversIn lists the covers whose pictures are in store id.
func (s *Store) CoversIn(ctx context.Context, kind string, id int64) ([]SourceCover, error) {
	from, to := refRange(kind, id)
	rows, err := s.db.QueryContext(ctx, `SELECT id, sha256, file_ref FROM covers WHERE `+likeRefs("file_ref"), from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SourceCover
	for rows.Next() {
		var c SourceCover
		if err := rows.Scan(&c.ID, &c.SHA256, &c.Ref); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// MoveCover has cover id read from to: its picture moved there, or another copy of it is there.
func (s *Store) MoveCover(ctx context.Context, id int64, to string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE covers SET file_ref = ? WHERE id = ?`, to, id)
	return err
}

// LoseCover lets go of cover id, its picture gone or other bytes at its place, with no other copy:
// its albums have none (as when its source is removed), and it goes.
func (s *Store) LoseCover(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE albums SET cover_id = NULL, updated_at = ? WHERE cover_id = ?`, db.Now(), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM covers WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// FolderCover gives the albums of songs below dir in a source ("" for all of it; the paths its scans
// saw) whose cover is from the cover to: the folder's picture has other bytes now. It returns how many
// changed.
func (s *Store) FolderCover(ctx context.Context, kind string, store int64, dir string, from, to int64) (int, error) {
	prefix, _ := refRange(kind, store)
	q := `UPDATE albums SET cover_id = ?1, updated_at = ?2 WHERE cover_id = ?3 AND id IN (SELECT e.album_id FROM album_entries e
		JOIN assets a ON a.id = e.asset_id JOIN source_files f ON f.store_id = ?4 AND a.file_ref = ?5 || f.key`
	args := []any{to, db.Now(), from, store, prefix}
	if dir != "" {
		q += ` WHERE f.path >= ?6 AND f.path < ?7`
		args = append(args, dir+"/", dir+"0") // '0' follows '/'
	}
	r, err := s.db.ExecContext(ctx, q+`)`, args...)
	if err != nil {
		return 0, err
	}
	n, _ := r.RowsAffected()
	return int(n), nil
}
