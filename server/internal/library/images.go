package library

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"

	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/storage"
)

// AlbumImage is a picture in an album's gallery (#134): a scan of its cover, back, booklet, disc or
// obi, kept as it came.
type AlbumImage struct {
	ID      int64  `json:"id"`
	AlbumID int64  `json:"album_id,omitempty"`
	Path    string `json:"path"` // where it was in the album's folder
	Name    string `json:"name"` // its file name
	Kind    string `json:"kind"` // see ImageKinds; "" not said
	Disc    int    `json:"disc"` // the disc it goes with; 0 the album as a whole
	SHA256  string `json:"-"`
	Size    int64  `json:"size"`
	MIME    string `json:"mime"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Ref     string `json:"-"`

	position int
}

// ImageKinds are what a picture can be said to be.
var ImageKinds = []string{"front", "back", "booklet", "disc", "obi", "other"}

const imageCols = `id, coalesce(album_id, 0), path, kind, disc, position, sha256, size, mime, width, height, file_ref`

func scanImage(sc interface{ Scan(...any) error }) (AlbumImage, error) {
	var m AlbumImage
	err := sc.Scan(&m.ID, &m.AlbumID, &m.Path, &m.Kind, &m.Disc, &m.position, &m.SHA256, &m.Size, &m.MIME, &m.Width, &m.Height, &m.Ref)
	m.Name = path.Base(m.Path)
	return m, err
}

// FindImage returns the picture with this content on this album (or one merged into it), taken out
// of the gallery or not, if it was kept before.
func (s *Store) FindImage(ctx context.Context, albumID int64, sha string, size int64) (*AlbumImage, error) {
	m, err := scanImage(s.db.QueryRowContext(ctx, mergedFrom+` SELECT `+imageCols+` FROM album_images
		WHERE sha256 = ?2 AND size = ?3 AND album_id IN (SELECT id FROM family) ORDER BY id LIMIT 1`, albumID, sha, size))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &m, err
}

// AddImage keeps a picture with an album.
func (s *Store) AddImage(ctx context.Context, m AlbumImage) (int64, error) {
	return addImage(ctx, s.db, m)
}

// KeepImage is AddImage for a picture just kept at m.Ref by a Put that began at since (keepableTx).
func (s *Store) KeepImage(ctx context.Context, m AlbumImage, since int64) (int64, error) {
	var id int64
	err := s.keep(ctx, m.Ref, since, func(tx *sql.Tx) (err error) {
		id, err = addImage(ctx, tx, m)
		return err
	})
	return id, err
}

// PlaceImage takes a picture in a source into its album's gallery where it is (m.Ref), read just
// now as m (review #238). The pictures that were there with other bytes are no longer: they go,
// and m takes the place of the album's one in its gallery (what it is, its disc and order; taken
// out, it stays out). The album having m already, it is read from here if it was missing, and one
// taken out stays out. It reports whether the gallery has a picture more, or back.
func (s *Store) PlaceImage(ctx context.Context, m AlbumImage) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	// The store is there still, in the same transaction as its removal would be (review #222).
	if store, ok := refStore(m.Ref); ok {
		var there int
		switch err := tx.QueryRowContext(ctx, `SELECT 1 FROM stores WHERE id = ?`, store).Scan(&there); {
		case errors.Is(err, sql.ErrNoRows):
			return false, ErrStoreGone
		case err != nil:
			return false, err
		}
	}
	// What was there before, the album's own first.
	var old struct {
		id, position int64
		kind         string
		disc         int
		hidden       bool
	}
	err = tx.QueryRowContext(ctx, mergedFrom+` SELECT id, kind, disc, position, hidden FROM album_images
		WHERE file_ref = ?2 AND NOT (sha256 = ?3 AND size = ?4) ORDER BY album_id IN (SELECT id FROM family) DESC, id LIMIT 1`,
		m.AlbumID, m.Ref, m.SHA256, m.Size).Scan(&old.id, &old.kind, &old.disc, &old.position, &old.hidden)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM album_images WHERE file_ref = ? AND NOT (sha256 = ? AND size = ?)`, m.Ref, m.SHA256, m.Size); err != nil {
		return false, err
	}
	var have int64
	var missing bool
	switch err := tx.QueryRowContext(ctx, mergedFrom+` SELECT id, missing FROM album_images WHERE sha256 = ?2 AND size = ?3
		AND album_id IN (SELECT id FROM family) ORDER BY missing, id LIMIT 1`, m.AlbumID, m.SHA256, m.Size).Scan(&have, &missing); {
	case err == nil:
		if !missing {
			return false, tx.Commit()
		}
		var hidden bool
		if err := tx.QueryRowContext(ctx, `UPDATE album_images SET file_ref = ?, missing = 0 WHERE id = ? RETURNING hidden`, m.Ref, have).Scan(&hidden); err != nil {
			return false, err
		}
		return !hidden, tx.Commit()
	case !errors.Is(err, sql.ErrNoRows):
		return false, err
	}
	if old.id != 0 {
		m.Kind, m.Disc = old.kind, old.disc
	}
	id, err := addImage(ctx, tx, m)
	if err != nil {
		return false, err
	}
	if old.id != 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE album_images SET position = ?, hidden = ? WHERE id = ?`, old.position, old.hidden, id); err != nil {
			return false, err
		}
	}
	return !old.hidden, tx.Commit()
}

// SetImagesMissing says the pictures at refs are gone (or, in a source, have other bytes now, to be
// read again), or back as they were (reviews #238, #246). It returns how many of those in a gallery
// (not taken out) it changed.
func (s *Store) SetImagesMissing(ctx context.Context, refs []string, missing bool) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n := 0
	for _, ref := range refs {
		var shown int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM album_images WHERE file_ref = ? AND missing != ? AND hidden = 0`,
			ref, missing).Scan(&shown); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE album_images SET missing = ? WHERE file_ref = ?`, missing, ref); err != nil {
			return 0, err
		}
		n += shown
	}
	return n, tx.Commit()
}

// ImagesElsewhere reads the pictures at refs, files of a source gone from it or changed there, from
// another file of a source with their bytes when there is one (review #252): the same scan twice
// (in a folder, in two albums merged since) is kept once, at the file read first. Files in away
// (gone or changed at the same scan) are not taken; one in the same source first. What they are,
// where in the gallery, taken out or not, stays. It returns how many files' pictures are read from
// elsewhere now.
func (s *Store) ImagesElsewhere(ctx context.Context, refs []string, away map[string]bool) (int, error) {
	if len(refs) == 0 {
		return 0, nil
	}
	list, _ := json.Marshal(refs)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	type picture struct {
		ref, sha string
		size     int64
	}
	var pictures []picture
	var shas []string
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT file_ref, sha256, size FROM album_images
		WHERE file_ref IN (SELECT value FROM json_each(?)) AND sha256 != ''`, string(list))
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var p picture
		if err := rows.Scan(&p.ref, &p.sha, &p.size); err != nil {
			rows.Close()
			return 0, err
		}
		pictures, shas = append(pictures, p), append(shas, p.sha)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(pictures) == 0 {
		return 0, err
	}
	// The files with those bytes, there at their source's last scan.
	type file struct {
		ref   string
		store int64
	}
	files := map[[2]string][]file{} // by sha256 and size
	sums, _ := json.Marshal(shas)
	rows, err = tx.QueryContext(ctx, `SELECT f.sha256, f.size, st.kind, f.store_id, f.key FROM source_files f JOIN stores st ON st.id = f.store_id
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
		k := [2]string{sha, strconv.FormatInt(size, 10)}
		files[k] = append(files[k], file{kind + ":" + strconv.FormatInt(store, 10) + ":" + key, store})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, p := range pictures {
		home, _ := refStore(p.ref)
		var to string
		for _, f := range files[[2]string{p.sha, strconv.FormatInt(p.size, 10)}] {
			if f.ref == p.ref || away[f.ref] {
				continue
			}
			if to == "" || f.store == home {
				to = f.ref
			}
			if f.store == home {
				break
			}
		}
		if to == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE album_images SET file_ref = ?, missing = 0 WHERE file_ref = ? AND sha256 = ? AND size = ?`,
			to, p.ref, p.sha, p.size); err != nil {
			return 0, err
		}
		n++
	}
	return n, tx.Commit()
}

func addImage(ctx context.Context, q querier, m AlbumImage) (int64, error) {
	r, err := q.ExecContext(ctx, `INSERT INTO album_images (album_id, path, kind, disc, sha256, size, mime, width, height, file_ref, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, nullID(m.AlbumID), m.Path, m.Kind, m.Disc, m.SHA256, m.Size, m.MIME, m.Width, m.Height,
		m.Ref, db.Now())
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

// Image is one picture, and whether it is out of its gallery: taken out, or its file in a source
// gone or changed (review #238).
func (s *Store) Image(ctx context.Context, id int64) (*AlbumImage, bool, error) {
	var m AlbumImage
	var hidden bool
	err := s.db.QueryRowContext(ctx, `SELECT `+imageCols+`, hidden OR missing FROM album_images WHERE id = ?`, id).Scan(&m.ID, &m.AlbumID, &m.Path,
		&m.Kind, &m.Disc, &m.position, &m.SHA256, &m.Size, &m.MIME, &m.Width, &m.Height, &m.Ref, &hidden)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	m.Name = path.Base(m.Path)
	return &m, hidden, err
}

// AlbumImages is an album's gallery, with the albums merged into it (the same picture kept twice is
// there once), in order (sortImages): the album's own pictures, then each disc's; within them as
// arranged, the rest by what they are, then by their paths in natural order.
func (s *Store) AlbumImages(ctx context.Context, albumID int64) ([]AlbumImage, error) {
	rows, err := s.db.QueryContext(ctx, mergedFrom+` SELECT `+imageCols+` FROM album_images
		WHERE id IN (SELECT min(id) FROM album_images WHERE album_id IN (SELECT id FROM family) AND hidden = 0 AND missing = 0 GROUP BY sha256, size)`, albumID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AlbumImage{}
	for rows.Next() {
		m, err := scanImage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sortImages(out)
	return out, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// sortImages puts a gallery in order: by disc; within one, those arranged as they were, then the
// rest by what they are (the front cover first, then the back, the booklet, the discs, the obi and
// the others, ImageKinds' order; those not said, most often a booklet's pages, with the booklet),
// then by path (review #249).
func sortImages(list []AlbumImage) {
	rank := func(m AlbumImage) int {
		if m.Kind == "" {
			return slices.Index(ImageKinds, "booklet")
		}
		return slices.Index(ImageKinds, m.Kind)
	}
	slices.SortStableFunc(list, func(a, b AlbumImage) int {
		return cmp.Or(cmp.Compare(a.Disc, b.Disc), cmp.Compare(boolInt(a.position == 0), boolInt(b.position == 0)), cmp.Compare(a.position, b.position),
			cmp.Compare(rank(a), rank(b)), NaturalCompare(a.Path, b.Path), cmp.Compare(a.ID, b.ID))
	})
}

// albumImageCount counts an album's gallery as AlbumImages lists it.
func (s *Store) albumImageCount(ctx context.Context, albumID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, mergedFrom+` SELECT count(DISTINCT sha256 || '/' || size) FROM album_images
		WHERE album_id IN (SELECT id FROM family) AND hidden = 0 AND missing = 0`, albumID).Scan(&n)
	return n, err
}

// ImagePlace is where a picture goes in its gallery: what it is and the disc it goes with.
type ImagePlace struct {
	ID   int64  `json:"id"`
	Kind string `json:"kind"`
	Disc int    `json:"disc"`
}

// ArrangeImages sets an album's gallery: every picture in it, in the order given, each with what it
// is and its disc. A picture missing or one of another album is refused, so that a gallery
// changed meanwhile (an import, another tab) is not arranged by an old list.
func (s *Store) ArrangeImages(ctx context.Context, albumID int64, list []ImagePlace) error {
	have, err := s.AlbumImages(ctx, albumID)
	if err != nil {
		return err
	}
	if len(list) != len(have) {
		return ErrInvalid
	}
	seen := map[int64]bool{}
	for _, p := range list {
		if seen[p.ID] || !slices.ContainsFunc(have, func(m AlbumImage) bool { return m.ID == p.ID }) ||
			(p.Kind != "" && !slices.Contains(ImageKinds, p.Kind)) || p.Disc < 0 || p.Disc > 99 {
			return ErrInvalid
		}
		seen[p.ID] = true
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, p := range list {
		if _, err := tx.ExecContext(ctx, `UPDATE album_images SET kind = ?, disc = ?, position = ? WHERE id = ?`, p.Kind, p.Disc, i+1, p.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// HideImage takes a picture out of its gallery, and the copies of it kept with the albums merged
// into it alike (the gallery lists them as one). A file in a managed store goes to its trash once
// nothing else uses it; one in a source stays where it is, and the picture stays taken out should
// a scan see it again. It reports the album whose gallery it was in (0: none).
func (s *Store) HideImage(ctx context.Context, id int64) (int64, error) {
	m, hidden, err := s.Image(ctx, id)
	if err != nil || m == nil || hidden {
		return 0, err
	}
	album := m.AlbumID
	if album != 0 {
		if album, _, err = s.AlbumNow(ctx, album); err != nil {
			return 0, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var refs []string // once their pictures are hidden, what the files were is still there to read
	if album != 0 {
		rows, err := tx.QueryContext(ctx, mergedFrom+` SELECT DISTINCT file_ref FROM album_images
			WHERE album_id IN (SELECT id FROM family) AND sha256 = ?2 AND size = ?3 AND hidden = 0`, album, m.SHA256, m.Size)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			var ref string
			if err := rows.Scan(&ref); err != nil {
				rows.Close()
				return 0, err
			}
			refs = append(refs, ref)
		}
		rows.Close()
		if _, err := tx.ExecContext(ctx, mergedFrom+` UPDATE album_images SET hidden = 1
			WHERE album_id IN (SELECT id FROM family) AND sha256 = ?2 AND size = ?3`, album, m.SHA256, m.Size); err != nil {
			return 0, err
		}
	} else {
		refs = []string{m.Ref}
		if _, err := tx.ExecContext(ctx, `UPDATE album_images SET hidden = 1 WHERE id = ?`, id); err != nil {
			return 0, err
		}
	}
	for _, ref := range refs {
		kept, err := keptTx(ctx, tx, ref)
		if err != nil {
			return 0, err
		}
		if err := trashUnusedTx(ctx, tx, ref, kept); err != nil {
			return 0, err
		}
	}
	return album, tx.Commit()
}

// AlbumExtras is what an album keeps besides its songs, with the albums merged into it: its gallery's
// pictures, its CUE sheets and rip logs, its cover. Deleting the album with its songs lets go of them.
type AlbumExtras struct {
	Pictures int `json:"pictures"` // files, one missing or kept twice too
	Sidecars int `json:"sidecars"`
	Covers   int `json:"covers"`
	// Token names them as they are now ("" for none): deleting the album as it was shown takes no
	// file added since (review #318).
	Token string `json:"token"`

	pictures, sidecars, albums, covers []int64
}

// AlbumExtras is what each of the albums keeps besides its songs, for the page that asks whether to
// delete them.
func (s *Store) AlbumExtras(ctx context.Context, ids []int64) (map[int64]AlbumExtras, error) {
	out := map[int64]AlbumExtras{}
	for _, id := range ids {
		f, err := albumExtras(ctx, s.db, id)
		if err != nil {
			return nil, err
		}
		out[id] = f
	}
	return out, nil
}

// albumExtras reads what an album keeps besides its songs.
func albumExtras(ctx context.Context, q querier, albumID int64) (AlbumExtras, error) {
	var f AlbumExtras
	rows, err := q.QueryContext(ctx, mergedFrom+` SELECT 1, id FROM album_images WHERE album_id IN (SELECT id FROM family) AND hidden = 0
		UNION ALL SELECT 2, id FROM sidecars WHERE album_id IN (SELECT id FROM family)
		UNION ALL SELECT 3, id FROM albums WHERE id IN (SELECT id FROM family) AND cover_id IS NOT NULL
		UNION ALL SELECT DISTINCT 4, cover_id FROM albums WHERE id IN (SELECT id FROM family) AND cover_id IS NOT NULL
		ORDER BY 1, 2`, albumID)
	if err != nil {
		return f, err
	}
	defer rows.Close()
	h, any := sha256.New(), false
	for rows.Next() {
		var kind, id int64
		if err := rows.Scan(&kind, &id); err != nil {
			return f, err
		}
		to := []*[]int64{&f.pictures, &f.sidecars, &f.albums, &f.covers}[kind-1]
		*to = append(*to, id)
		if kind != 3 {
			fmt.Fprintf(h, "%d:%d,", kind, id)
			any = true
		}
	}
	f.Pictures, f.Sidecars, f.Covers = len(f.pictures), len(f.sidecars), len(f.covers)
	if any {
		f.Token = hex.EncodeToString(h.Sum(nil))[:16]
	}
	return f, rows.Err()
}

// LetAlbumFilesGo lets go of what an album deleted with its songs kept besides them, with the albums
// merged into it (review #247): x, as the deletion read it (RemoveAlbum: nothing added since
// goes, review #318). Its gallery's pictures and sidecars are dropped, and its cover too where no
// other album has it; imported again, it has them again. Pictures the user took out of the
// gallery before stay known as such (hidden), so importing them again does not bring them back. A
// managed store's file nothing else uses goes to its trash; a source's stays where it is.
func (s *Store) LetAlbumFilesGo(ctx context.Context, x AlbumExtras) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	list := func(ids []int64) string {
		b, _ := json.Marshal(append([]int64{}, ids...))
		return string(b)
	}
	args := []any{list(x.pictures), list(x.sidecars), list(x.covers), list(x.albums), db.Now()}
	const in = ` IN (SELECT value FROM json_each(`
	var refs []string
	rows, err := tx.QueryContext(ctx, `SELECT file_ref FROM album_images WHERE id`+in+`?1)) AND hidden = 0
		UNION SELECT file_ref FROM sidecars WHERE id`+in+`?2))
		UNION SELECT file_ref FROM covers WHERE id`+in+`?3)) AND coalesce(file_ref, '') != ''`, args[:3]...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			rows.Close()
			return err
		}
		refs = append(refs, ref)
	}
	rows.Close()
	kept := map[string]storage.Kept{}
	for _, ref := range refs {
		if kept[ref], err = keptTx(ctx, tx, ref); err != nil {
			return err
		}
	}
	for _, q := range []string{
		`DELETE FROM album_images WHERE id` + in + `?1)) AND hidden = 0`,
		`DELETE FROM sidecars WHERE id` + in + `?2))`,
		`UPDATE albums SET cover_id = NULL, updated_at = ?5 WHERE id` + in + `?4)) AND cover_id` + in + `?3))`,
		`DELETE FROM covers WHERE id` + in + `?3)) AND NOT EXISTS (SELECT 1 FROM albums WHERE cover_id = covers.id)`,
	} {
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return err
		}
	}
	for _, ref := range refs {
		if err := trashUnusedTx(ctx, tx, ref, kept[ref]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// trashUnusedTx owes a managed store's file (kept: what it was) to its trash, in tx, when nothing in
// the library uses it any more: a song, a cover, a sidecar, a picture in a gallery. A source's file
// is never touched.
func trashUnusedTx(ctx context.Context, tx *sql.Tx, ref string, kept storage.Kept) error {
	if store, ok := refStore(ref); ok {
		var mode string
		switch err := tx.QueryRowContext(ctx, `SELECT mode FROM stores WHERE id = ?`, store).Scan(&mode); {
		case errors.Is(err, sql.ErrNoRows):
			return nil // removed with its store
		case err != nil:
			return err
		case mode != "managed":
			return nil
		}
	}
	if used, err := refUsedTx(ctx, tx, ref); err != nil || used {
		return err
	}
	return oweTx(ctx, tx, ref, kept, 0)
}

// refUsedTx says whether the library uses the file at ref: a song, a cover, a sidecar, a picture in
// a gallery.
func refUsedTx(ctx context.Context, q querier, ref string) (bool, error) {
	var used int
	err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM assets WHERE file_ref = ?1)
		OR EXISTS (SELECT 1 FROM covers WHERE file_ref = ?1) OR EXISTS (SELECT 1 FROM sidecars WHERE file_ref = ?1)
		OR EXISTS (SELECT 1 FROM album_images WHERE file_ref = ?1 AND hidden = 0)`, ref).Scan(&used)
	return used == 1, err
}

// ShowImage puts a picture out of its gallery (taken out, or its source's file gone) back, its file
// just kept at ref (uploaded again) by a Put that began at since (keepableTx): the copy it found there may have gone to the
// trash meanwhile (review #241).
func (s *Store) ShowImage(ctx context.Context, id int64, ref string, since int64) error {
	return s.keep(ctx, ref, since, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE album_images SET hidden = 0, missing = 0, file_ref = ? WHERE id = ?`, ref, id)
		return err
	})
}

// ImageCover is the cover a picture of a gallery (a JPEG or PNG) makes: one with its content kept
// already, or the picture itself where it is.
func (s *Store) ImageCover(ctx context.Context, m *AlbumImage) (int64, error) {
	id, ref, err := s.CoverBySHA(ctx, m.SHA256)
	if err != nil || (id != 0 && ref != "") {
		return id, err
	}
	return s.AddCover(ctx, m.SHA256, m.MIME, m.Ref)
}
