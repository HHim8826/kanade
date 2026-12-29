// Package importer turns local audio files into library entries:
// probe → hash → dedupe → upload to Drive → verify → publish.
package importer

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/ffmpeg"
	"github.com/HHim8826/kanade/server/internal/gdrive"
	"github.com/HHim8826/kanade/server/internal/library"
	"github.com/HHim8826/kanade/server/internal/media"
	"github.com/HHim8826/kanade/server/internal/staging"
	"github.com/HHim8826/kanade/server/internal/storage"
)

// Item states.
const (
	StatePending   = "pending"
	StateUploading = "uploading"
	StatePublished = "published"
	StateDuplicate = "duplicate" // the library already had exactly this
	StateSkipped   = "skipped"   // not audio, or a format D2 does not play yet
	StateFailed    = "failed"
)

// Drive is the part of gdrive.Client the importer needs; tests substitute a fake.
type Drive interface {
	Folder(ctx context.Context, path string) (string, error)
	Upload(ctx context.Context, u gdrive.Upload) (gdrive.File, error)
}

// Destinations are the places imports can keep files (#99): Google Drive and the managed stores.
// *storage.Set is one.
type Destinations interface {
	// Destination is the place with ID id (storage.DriveID or a store's), or the default for "".
	Destination(ctx context.Context, id string) (storage.Dest, error)
}

// driveDest keeps files in Drive, for an importer without Destinations.
type driveDest struct{ d Drive }

func (driveDest) ID() string   { return storage.DriveID }
func (driveDest) Name() string { return "Google Drive" }

func (d driveDest) Put(ctx context.Context, f storage.PutFile) (string, error) {
	folder, err := d.d.Folder(ctx, f.Dir)
	if err != nil {
		return "", err
	}
	file, err := d.d.Upload(ctx, gdrive.Upload{Path: f.Path, Name: f.Name, ParentID: folder, MIME: f.MIME,
		Size: f.Size, SHA256: f.SHA256, Sessions: f.Sessions, Progress: f.Progress})
	return file.ID, err
}

type Importer struct {
	db      *sql.DB
	lib     *library.Store
	drive   Drive
	staging string
	log     *slog.Logger
	wake    chan struct{}

	mu           sync.Mutex
	progress     map[int64][2]int64       // item ID -> bytes sent, total
	covers       map[coverKey]int64       // a batch's folders -> their cover ID
	folderAlbums map[coverKey]int64       // a batch's folders -> the album imported from there (its pictures go with it)
	driveDirs    map[string][]gdrive.File // inbox folder -> its files, for the current batch
	inboxScan    chan struct{}            // held by the scan of the inbox
	inboxWaiting atomic.Int64             // new inbox files the last scan left for later
	settle       atomic.Int64             // SetInboxSettle's wait (ns); 0: the default; -1: none
	albumArtists map[string]string        // batch|album folder|album -> decided album artist
	scanning     map[int64]bool           // sources being scanned
	removing     map[int64]bool           // sources being removed: their files are not imported
	stopItem     map[int64]func()         // source -> stops the file of it being imported
	analyzing    int64                    // the batch being analyzed
	stopAnalysis func()                   // stops that
	passed       map[int64]time.Time      // batches that wait for staging space -> when to look again (Run's own)
	// finishing counts batches marked done whose clearing up (batchDone) has not ended: counted
	// before the batch looks done, so whoever sees it done can wait for what it leaves to go.
	finishing atomic.Int64

	// OnBatchDone runs when a batch has no pending items left, is canceled, or has its unsaved files
	// discarded; unsaved counts the items whose source must be kept (KeepsSource). Client uploads
	// use it to clear their staging folder.
	OnBatchDone func(ctx context.Context, kind, source string, unsaved int)
	// Refetch asks the download that handed over files (local paths) of batchID to fetch them again
	// after they were lost, and to retry the batch once it has them: Retry uses it for files that
	// are gone (review #57). An error says why it cannot.
	Refetch func(ctx context.Context, batchID int64, paths []string) error
	// Measure, when set, measures a song's loudness from its local file as it is imported (review
	// #136); it records a failure itself and never fails the import.
	Measure func(ctx context.Context, assetID int64, path string)
	// Pictured, when set, is told of a gallery picture just kept, its original a local file at src
	// for the call's length: what the gallery shows of it is made while it is at hand (review #248).
	// It never fails the import.
	Pictured func(ctx context.Context, m library.AlbumImage, src string)
	// Budget is the staging budget shared with downloads and uploads (plan §6); data about to be
	// written to the work folder (unpacked archives, FFmpeg output, inbox fetches) is held on it
	// first. nil means no limit.
	Budget *staging.Budget
	// FFmpeg converts and splits (P2-4); nil when the server has none.
	FFmpeg *ffmpeg.Tool
	// SpaceWait is how long FFmpeg output waits for staging space that others hold before the file
	// fails (review #46); 0 fails at once.
	SpaceWait time.Duration
	// Stores decides where imported files are kept (#99); nil: Google Drive.
	Stores Destinations
}

// put keeps a file where imports go: where an upload of the asset started, when one did (it goes
// on there), or the default place. assetID 0 is a file of no asset (a cover, a sidecar).
func (im *Importer) put(ctx context.Context, assetID int64, f storage.PutFile) (string, error) {
	dest, err := im.destination(ctx, assetID)
	if err != nil {
		return "", err
	}
	if f.Sessions == nil {
		f.Sessions = &sessionStore{db: im.db, assetID: assetID, store: dest.ID()}
	}
	return dest.Put(ctx, f)
}

// keep puts f where imports go, and has publish take it up (one of the library's Keep*, told when
// the Put began): a copy found there that went to the trash meanwhile is put there again, once
// (reviews #241, #243).
func (im *Importer) keep(ctx context.Context, assetID int64, f storage.PutFile, publish func(ref string, since int64) error) error {
	for again := false; ; again = true {
		since := db.Now()
		ref, err := im.put(ctx, assetID, f)
		if err != nil {
			return &putError{err}
		}
		err = publish(ref, since)
		if errors.Is(err, library.ErrStoreGone) { // removed meanwhile: the file fails, to be tried again elsewhere
			return fmt.Errorf("the storage location it was kept in was removed meanwhile: %w", storage.ErrNoStore)
		}
		if !errors.Is(err, library.ErrInTrash) || again {
			return err
		}
		library.PastTrash()
	}
}

// putError is a file that could not be kept where imports go.
type putError struct{ err error }

func (e *putError) Error() string { return "upload: " + e.err.Error() }
func (e *putError) Unwrap() error { return e.err }

func (im *Importer) destination(ctx context.Context, assetID int64) (storage.Dest, error) {
	if im.Stores == nil {
		return driveDest{im.drive}, nil
	}
	var started string
	if assetID != 0 {
		im.db.QueryRowContext(ctx, `SELECT store FROM upload_sessions WHERE asset_id = ?`, assetID).Scan(&started)
	}
	if started != "" {
		dest, err := im.Stores.Destination(ctx, started)
		if !errors.Is(err, storage.ErrNoStore) && !errors.Is(err, storage.ErrReadOnly) {
			return dest, err
		}
		// The place it started in is gone: it starts again where imports go now.
		im.db.ExecContext(ctx, `DELETE FROM upload_sessions WHERE asset_id = ?`, assetID)
	}
	return im.Stores.Destination(ctx, "")
}

func New(d *sql.DB, lib *library.Store, drive Drive, stagingDir string, log *slog.Logger) *Importer {
	return &Importer{db: d, lib: lib, drive: drive, staging: stagingDir, log: log,
		wake: make(chan struct{}, 1), progress: map[int64][2]int64{}, covers: map[coverKey]int64{}, folderAlbums: map[coverKey]int64{}, albumArtists: map[string]string{},
		driveDirs: map[string][]gdrive.File{}, scanning: map[int64]bool{}, passed: map[int64]time.Time{}, inboxScan: make(chan struct{}, 1),
		removing: map[int64]bool{}, stopItem: map[int64]func(){}}
}

var audioExt = map[string]bool{
	".flac": true, ".mp3": true, ".m4a": true, ".mp4": true, ".aac": true, ".ogg": true, ".oga": true, ".opus": true,
	".wav": true, ".aif": true, ".aiff": true, ".ape": true, ".tak": true, ".wv": true, ".tta": true,
	".dsf": true, ".dff": true, ".wma": true,
}

// CreateBatch queues every audio file, CUE or LOG sidecar, picture and ZIP archive under dir
// (recursively) and wakes the worker. With preview the batch waits for the user after analysis.
func (im *Importer) CreateBatch(ctx context.Context, kind, source, dir string, preview bool) (int64, int, error) {
	return im.CreateBatchDir(ctx, kind, source, dir, preview, nil)
}

// CreateBatchDir is CreateBatch with link run in the same transaction (CreateBatchLinked).
func (im *Importer) CreateBatchDir(ctx context.Context, kind, source, dir string, preview bool,
	link func(tx *sql.Tx, batchID int64) error) (int64, int, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return 0, 0, err
	}
	var files []string
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return im.CreateBatchLinked(ctx, kind, source, dir, files, preview, link)
}

// BatchOf is the last batch made of a source of a kind, and its files as CreateBatch counts them;
// sql.ErrNoRows when there is none.
func (im *Importer) BatchOf(ctx context.Context, kind, source string) (id int64, files int, err error) {
	err = im.db.QueryRowContext(ctx, `SELECT b.id, (SELECT count(*) FROM import_items i WHERE i.batch_id = b.id AND i.role IN (?, ?))
		FROM import_batches b WHERE b.kind = ? AND b.source = ? ORDER BY b.id DESC LIMIT 1`, RoleAudio, RoleZip, kind, source).Scan(&id, &files)
	return id, files, err
}

// ErrNothingToImport is a batch with no audio file or archive among its files.
var ErrNothingToImport = errors.New("no audio files found")

// CreateBatchFiles queues the audio files, sidecars, pictures and archives among paths (for example the files
// chosen in a torrent). root is the folder that relative paths and folder structure are taken from.
// The count returned is of audio files and archives.
func (im *Importer) CreateBatchFiles(ctx context.Context, kind, source, root string, paths []string, preview bool) (int64, int, error) {
	return im.CreateBatchLinked(ctx, kind, source, root, paths, preview, nil)
}

// CreateBatchLinked is CreateBatchFiles with link run in the same transaction, so that whoever
// hands the files over records the batch together with it, or neither happens (review #43).
func (im *Importer) CreateBatchLinked(ctx context.Context, kind, source, root string, paths []string, preview bool,
	link func(tx *sql.Tx, batchID int64) error) (int64, int, error) {
	type file struct{ path, role string }
	var files []file
	count := 0
	for _, p := range paths {
		ext := strings.ToLower(filepath.Ext(p))
		role := ""
		switch {
		case audioExt[ext]:
			role = RoleAudio
		case sidecarExt[ext]:
			role = RoleSidecar
		case bookletExt[ext]:
			role = RoleImage
		case ext == ".zip":
			role = RoleZip
		default:
			continue
		}
		if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
			continue
		}
		files = append(files, file{p, role})
		if role == RoleAudio || role == RoleZip {
			count++
		}
	}
	if count == 0 {
		// A later round of a download that brings only scans or sheets: they go with the album an
		// earlier round made.
		if kind != "download" || len(files) == 0 || !im.importedFrom(ctx, kind, root) {
			return 0, 0, ErrNothingToImport
		}
	}
	tx, err := im.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	now := db.Now()
	r, err := tx.ExecContext(ctx, `INSERT INTO import_batches (kind, source, state, preview, root, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		kind, source, BatchAnalyzing, preview, root, now)
	if err != nil {
		return 0, 0, err
	}
	batchID, _ := r.LastInsertId()
	for _, f := range files {
		rel, err := filepath.Rel(root, f.path)
		if err != nil {
			rel = filepath.Base(f.path)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO import_items (batch_id, local_path, rel_path, state, role, updated_at)
			VALUES (?, ?, ?, 'pending', ?, ?)`, batchID, f.path, filepath.ToSlash(rel), f.role, now); err != nil {
			return 0, 0, err
		}
	}
	if link != nil {
		if err := link(tx, batchID); err != nil {
			return 0, 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	im.Wake()
	return batchID, count, nil
}

// importedFrom reports whether an earlier batch took audio from the same place.
func (im *Importer) importedFrom(ctx context.Context, kind, root string) bool {
	var n int
	im.db.QueryRowContext(ctx, `SELECT count(*) FROM import_batches b WHERE b.kind = ? AND b.root = ? AND b.root != ''
		AND EXISTS (SELECT 1 FROM import_items i WHERE i.batch_id = b.id AND i.role = ?)`, kind, root, RoleAudio).Scan(&n)
	return n > 0
}

func (im *Importer) Wake() {
	select {
	case im.wake <- struct{}{}:
	default:
	}
}

// RetryResult says what a retry did with a batch's failed files.
type RetryResult struct {
	Requeued int `json:"requeued"` // queued to be imported again
	Saved    int `json:"saved"`    // gone, but another import put the same file in the library
	Fetching int `json:"fetching"` // gone; the download it came from fetches it again, then retries
	Lost     int `json:"lost"`     // gone for good here: the file says why
}

// Retry puts a batch's failed items back in the queue (review #18). The batch goes through
// analysis again, so a file that failed there is fetched, unpacked, converted or cut as it should
// be (a CUE sheet that was fixed is read again); files that already have a plan keep it, preview
// edits included, and new songs get groups of their own. Sidecars that found no album are tried
// again with the rest. An upload that failed resumes where it stopped; a cloud source's file is
// fetched from it again.
//
// A failed file whose source is gone is not queued only to fail again (review #57): when the
// library still has the same file from another import (a later round of a download brought an
// earlier round's CUE sheet again), it is marked a duplicate; when it came from a download, Refetch
// has the download fetch it again, and the download retries the batch once it has it; otherwise it
// stays failed and says how to get it back. A file made here (converted, cut from a disc image,
// unpacked from an archive) is made again from what it was made from, and when that is gone too,
// that is what the download fetches again (review #65).
func (im *Importer) Retry(ctx context.Context, batchID int64) (RetryResult, error) {
	var res RetryResult
	var kind string
	err := im.db.QueryRowContext(ctx, `SELECT kind FROM import_batches WHERE id = ? AND state = ?`, batchID, BatchDone).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return res, nil
	}
	if err != nil {
		return res, err
	}
	rows, err := im.db.QueryContext(ctx, `SELECT id, role, local_path, source_path, source_kind, source_sha256, source_size,
		source_piece, source_cut, drive_id, ref, temp, error FROM import_items WHERE batch_id = ? AND state = 'failed'`, batchID)
	if err != nil {
		return res, err
	}
	// A file is gone when it is not there, or was not when the import failed: whatever is there now
	// was not checked (aria2 may have written a fragment of it for a later round's pieces).
	var lost []lostFile
	var refetch []int64
	for rows.Next() {
		var f lostFile
		var driveID, ref, why string
		var temp bool
		if err := rows.Scan(&f.id, &f.role, &f.path, &f.origin, &f.made, &f.sha, &f.size, &f.piece.Number, &f.piece.Cut,
			&driveID, &ref, &temp, &why); err != nil {
			rows.Close()
			return res, err
		}
		if driveID != "" {
			continue // an inbox file is fetched from Drive again
		}
		if ref != "" && (f.path == "" || temp) {
			refetch = append(refetch, f.id) // a cloud source's file is fetched from it again
			continue
		}
		if exists(f.path) && !strings.Contains(why, syscall.ENOENT.Error()) && !strings.HasPrefix(why, msgFetching) &&
			!strings.HasPrefix(why, msgGone) {
			continue
		}
		if f.made == "" {
			f.origin = f.path
		}
		lost = append(lost, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return res, err
	}
	var missing, remake []lostFile
	for _, f := range lost {
		if f.made != "" && exists(f.origin) {
			remake = append(remake, f)
			continue
		}
		// Unpacked here from an archive (itself, or what it was made from): the archive.
		if id := im.zipOf(batchID, f.origin); id != 0 {
			var zip string
			err := im.db.QueryRowContext(ctx, `SELECT local_path FROM import_items WHERE id = ? AND batch_id = ? AND role = ?`,
				id, batchID, RoleZip).Scan(&zip)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return res, err
			}
			if err == nil {
				f.zip, f.origin = id, zip
				if exists(zip) {
					remake = append(remake, f)
					continue
				}
			}
		}
		missing = append(missing, f)
	}
	now := db.Now()
	for _, id := range refetch {
		if _, err := im.db.ExecContext(ctx, `UPDATE import_items SET local_path = '', temp = 0, updated_at = ? WHERE id = ?`, now, id); err != nil {
			return res, err
		}
	}
	for _, f := range remake {
		if err := im.remake(ctx, batchID, f); err != nil {
			return res, err
		}
	}
	var gone []lostFile
	for _, f := range missing {
		saved, err := im.savedElsewhere(ctx, f)
		if err != nil {
			return res, err
		}
		if !saved {
			gone = append(gone, f)
			continue
		}
		if _, err := im.db.ExecContext(ctx, `UPDATE import_items SET state = ?, error = '', updated_at = ? WHERE id = ?`,
			StateDuplicate, now, f.id); err != nil {
			return res, err
		}
		res.Saved++
	}
	held := []any{now, batchID, BatchDone}
	if len(gone) > 0 {
		var paths []string
		for _, f := range gone {
			if !slices.Contains(paths, f.origin) {
				paths = append(paths, f.origin)
			}
		}
		why := errors.New("nothing keeps a copy of it")
		if kind == "download" && im.Refetch != nil {
			why = im.Refetch(ctx, batchID, paths)
		}
		msg := msgFetching
		if why != nil {
			msg = msgGone + " (" + why.Error() + "): import it again, or discard it"
			res.Lost = len(gone)
		} else {
			res.Fetching = len(gone)
		}
		for _, f := range gone {
			if _, err := im.db.ExecContext(ctx, `UPDATE import_items SET error = ?, updated_at = ? WHERE id = ?`, msg, now, f.id); err != nil {
				return res, err
			}
			held = append(held, f.id)
		}
	}
	tx, err := im.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, `UPDATE import_items SET state = 'pending', error = '', updated_at = ?
		WHERE batch_id = ? AND state = 'failed' AND batch_id IN (SELECT id FROM import_batches WHERE state = ?)
		AND id NOT IN (0`+strings.Repeat(", ?", len(held)-3)+`)`, held...)
	if err != nil {
		return res, err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return res, err
	}
	if n == 0 {
		if res.Saved > 0 {
			im.batchDone(ctx, batchID) // fewer unsaved files: their sources may go now
		}
		return res, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE import_items SET state = 'pending', error = '', updated_at = ?
		WHERE batch_id = ? AND role IN (?, ?) AND state = ?`, now, batchID, RoleSidecar, RoleImage, StateSkipped); err != nil {
		return res, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE import_batches SET state = ?, finished_at = NULL,
		options = json_set(coalesce(nullif(options, ''), '{}'), '$.rerun', json('true')) WHERE id = ?`, BatchAnalyzing, batchID); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	im.Wake()
	res.Requeued = int(n)
	return res, nil
}

// lostFile is a failed item whose file is gone.
type lostFile struct {
	id         int64
	role, path string
	made       string // converted, split, or "" (a file as it was found)
	// origin is what it is made again from: for a converted or cut file the original or disc image;
	// for a file unpacked here from an archive (or made from one that was), the archive (zip, its
	// item); else the file itself.
	origin string
	zip    int64
	sha    string // of what it was converted or cut from
	size   int64
	piece  library.SourcePiece
}

// zipOf is the archive item a file unpacked into the batch's work folder came from: they are
// unpacked into work/<batch>/<archive item>/.
func (im *Importer) zipOf(batchID int64, p string) int64 {
	rel, err := filepath.Rel(im.workDir(batchID), p)
	if err != nil || !filepath.IsLocal(rel) {
		return 0
	}
	first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	id, _ := strconv.ParseInt(first, 10, 64)
	return id
}

// remake has a lost file made again by the batch's next analysis, from what it was made from
// (review #65): a converted file goes back to its original, to be converted again; the disc image of
// a cut song is cut again, and the archive of an unpacked file unpacked again, where analysis gives
// the files it makes back to the items they were (keeping their plans).
func (im *Importer) remake(ctx context.Context, batchID int64, f lostFile) error {
	var err error
	now := db.Now()
	switch {
	case f.zip != 0:
		_, err = im.db.ExecContext(ctx, `UPDATE import_items SET state = 'pending', error = '', updated_at = ?
			WHERE id = ? AND batch_id = ? AND state = ?`, now, f.zip, batchID, StateExpanded)
	case f.made == SourceConverted:
		_, err = im.db.ExecContext(ctx, `UPDATE import_items SET local_path = source_path, source_path = '', source_kind = '',
			source_sha256 = '', source_size = 0, temp = ?, info = NULL, updated_at = ? WHERE id = ?`,
			im.inWork(batchID, f.origin), now, f.id)
	case f.made == SourceSplit:
		_, err = im.db.ExecContext(ctx, `UPDATE import_items SET state = 'pending', error = '', updated_at = ?
			WHERE batch_id = ? AND local_path = ? AND source_kind = '' AND state = ?`, now, batchID, f.origin, StateSplit)
	}
	return err
}

func (im *Importer) inWork(batchID int64, p string) bool {
	rel, err := filepath.Rel(im.workDir(batchID), p)
	return err == nil && filepath.IsLocal(rel)
}

// savedElsewhere reports whether the library has a lost file from another import and still has
// it, not merely had it (review #67): a song made from a source has that piece of it in the library,
// on a verified asset a song uses; a file imported as it is was imported by another item whose
// asset (verified, used by a song) or, for a CUE sheet or log, album copy is still there.
func (im *Importer) savedElsewhere(ctx context.Context, f lostFile) (bool, error) {
	var n int
	var err error
	switch {
	case f.made != "":
		if f.sha == "" {
			return false, nil
		}
		return im.lib.SourceComplete(ctx, f.sha, f.size, []library.SourcePiece{f.piece})
	case f.zip != 0:
		return false, nil // unpacked here: another import has it under another path
	case f.role == RoleSidecar:
		err = im.db.QueryRowContext(ctx, `SELECT count(*) FROM import_items i WHERE i.local_path = ? AND i.id != ?
			AND i.state IN ('published', 'duplicate') AND i.sha256 != ''
			AND EXISTS (SELECT 1 FROM sidecars s WHERE s.sha256 = i.sha256 AND s.album_id IS NOT NULL)`, f.path, f.id).Scan(&n)
	case f.role == RoleImage:
		err = im.db.QueryRowContext(ctx, `SELECT count(*) FROM import_items i WHERE i.local_path = ? AND i.id != ?
			AND i.state IN ('published', 'duplicate') AND i.sha256 != ''
			AND EXISTS (SELECT 1 FROM album_images m WHERE m.sha256 = i.sha256 AND m.album_id IS NOT NULL)`, f.path, f.id).Scan(&n)
	default:
		err = im.db.QueryRowContext(ctx, `SELECT count(*) FROM import_items i JOIN assets a ON a.id = i.asset_id
			WHERE i.local_path = ? AND i.id != ? AND i.state IN ('published', 'duplicate') AND a.state = ?
			AND EXISTS (SELECT 1 FROM track_assets ta WHERE ta.asset_id = a.id)`, f.path, f.id, library.AssetVerified).Scan(&n)
	}
	return n > 0, err
}

// RetryFetched retries a batch after its download fetched the files (local paths) it had lost
// again, checked against the torrent: they are imported as they are now, and what was made from
// them is made again.
func (im *Importer) RetryFetched(ctx context.Context, batchID int64, paths []string) (RetryResult, error) {
	var state string
	if err := im.db.QueryRowContext(ctx, `SELECT state FROM import_batches WHERE id = ?`, batchID).Scan(&state); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return RetryResult{}, err
	}
	if state != "" && state != BatchDone && state != BatchCanceled { // Retry would leave them: the hand-over is tried again
		return RetryResult{}, errors.New("the import is still busy")
	}
	now := db.Now()
	for _, p := range paths {
		var zip int64
		im.db.QueryRowContext(ctx, `SELECT id FROM import_items WHERE batch_id = ? AND role = ? AND local_path = ?`, batchID, RoleZip, p).Scan(&zip)
		dir := filepath.Join(im.workDir(batchID), strconv.FormatInt(zip, 10)) + string(filepath.Separator)
		if _, err := im.db.ExecContext(ctx, `UPDATE import_items SET error = 'fetched again', updated_at = ?
			WHERE batch_id = ? AND state = 'failed' AND (local_path = ?3 OR source_path = ?3
				OR (?4 > 0 AND (substr(local_path, 1, length(?5)) = ?5 OR substr(source_path, 1, length(?5)) = ?5)))`,
			now, batchID, p, zip, dir); err != nil {
			return RetryResult{}, err
		}
	}
	return im.Retry(ctx, batchID)
}

// What a retry says of a file that is gone (and knows it by when the item is retried again).
const (
	msgFetching = "the file was gone: its download is fetching it again, then it is imported"
	msgGone     = "the file is gone and cannot be had again here"
)

// strings reads a query's one text column.
func (im *Importer) strings(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := im.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return p != "" && err == nil
}

// Run analyzes new batches and processes the items of running ones, one at a time, until ctx ends
// (plan §6: one upload at a time).
func (im *Importer) Run(ctx context.Context) {
	// Items interrupted mid-upload resume from their saved session.
	im.db.ExecContext(ctx, `UPDATE import_items SET state = 'pending' WHERE state = 'uploading'`)
	im.tidyUp(ctx)
	for {
		if id := im.nextAnalysis(ctx); id != 0 {
			if err := im.analyzeBatch(ctx, id); err != nil {
				if ctx.Err() != nil {
					return
				}
				im.log.Error("import analysis", "batch", id, "err", err)
				select {
				case <-ctx.Done():
					return
				case <-time.After(30 * time.Second):
				}
			}
			continue
		}
		it, err := im.next(ctx)
		if err != nil && ctx.Err() == nil {
			im.log.Error("import queue", "err", err)
		}
		if it == nil {
			im.finishIdle(ctx)
			select {
			case <-ctx.Done():
				return
			case <-im.wake:
			case <-time.After(30 * time.Second):
			}
			continue
		}
		im.handle(ctx, it)
	}
}

// finishIdle ends the running batches with nothing left to do that were not ended when their last
// file was: the write failed, or the process stopped in between.
func (im *Importer) finishIdle(ctx context.Context) {
	for _, id := range im.batchIDs(ctx, `SELECT id FROM import_batches b WHERE state = ? AND NOT EXISTS (SELECT 1 FROM import_items i
		WHERE i.batch_id = b.id AND i.state IN ('pending', 'uploading') AND NOT (i.later = 1 OR i.role != ?))`, BatchRunning, RoleAudio) {
		im.finishIfIdle(ctx, id)
	}
}

// tidyUp finishes, at start, what a stop cut short: the clearing up of batches that ended, whose work
// folder or uploaded files are still here.
func (im *Importer) tidyUp(ctx context.Context) {
	im.finishIdle(ctx)
	for _, id := range im.batchIDs(ctx, `SELECT id FROM import_batches WHERE state IN (?, ?) ORDER BY id DESC`, BatchDone, BatchCanceled) {
		if exists(im.workDir(id)) {
			im.clearWork(ctx, id)
		}
	}
	// Their files, that is: not those sent since under the same name, nor what a later batch has of them.
	const uploaded = `SELECT id FROM import_batches b WHERE kind = 'upload' AND state = ? AND EXISTS (SELECT 1 FROM uploads u WHERE u.grp = b.source)
		AND NOT EXISTS (SELECT 1 FROM uploads u WHERE u.grp = b.source AND u.state != 'imported')
		AND NOT EXISTS (SELECT 1 FROM import_batches o WHERE o.kind = 'upload' AND o.source = b.source AND o.id > b.id)`
	for _, id := range im.batchIDs(ctx, uploaded, BatchDone) {
		im.batchDone(ctx, id)
	}
	for _, id := range im.batchIDs(ctx, uploaded, BatchCanceled) {
		var source string
		if im.OnBatchDone != nil && im.db.QueryRowContext(ctx, `SELECT source FROM import_batches WHERE id = ?`, id).Scan(&source) == nil {
			im.OnBatchDone(ctx, "upload", source, 0)
		}
	}
}

func (im *Importer) batchIDs(ctx context.Context, query string, args ...any) (ids []int64) {
	rows, err := im.db.QueryContext(ctx, query, args...)
	if err != nil {
		if ctx.Err() == nil {
			im.log.Warn("list import batches", "err", err)
		}
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

type item struct {
	id, batchID           int64
	path, rel, kind, role string
	plan                  *Plan // nil for items queued before P2-3
	temp                  bool
	// Made by FFmpeg from another file (P2-4).
	sourcePath, sourceKind, sourceSHA string
	sourceSize                        int64
	sourcePiece                       int    // the CUE track number of a cut song
	sourceCut                         string // and the sample range it was cut from
	// In the Drive inbox (P2-6, D6); sha is Drive's own checksum.
	driveID, driveParent, sha string
	driveSize                 int64
	// In a source (#99): imported where it is, path being the file there or a copy fetched to staging
	// (from a cloud source, as fetch says: path is "" until it is fetched).
	ref, fetch string
}

// next is the oldest waiting item of a running batch; a batch's sidecars and pictures wait for its
// audio, so they can join the album it made. Files still to be converted or cut (later) wait for the
// next analysis, and those with them.
func (im *Importer) next(ctx context.Context) (*item, error) {
	for _, batch := range im.batchIDs(ctx, `SELECT id FROM import_batches WHERE state = ? ORDER BY id`, BatchRunning) {
		if again, ok := im.passed[batch]; ok {
			if time.Now().Before(again) { // but for its songs in staging already: imported, they leave it room
				if it, err := im.nextOf(ctx, batch, nextHere); it != nil || err != nil {
					return it, err
				}
				continue
			}
			delete(im.passed, batch)
		}
		for _, which := range []string{nextAudio, nextOther} {
			if it, err := im.nextOf(ctx, batch, which); it != nil || err != nil {
				return it, err
			}
		}
	}
	return nil, nil
}

// What next takes, in the order of IDs: read along an index (import_items_batch, import_items_later),
// as it is asked for each song of a batch that may have tens of thousands.
const (
	nextFrom  = ` FROM import_items i JOIN import_batches b ON b.id = i.batch_id WHERE i.batch_id = ? AND i.state = 'pending' AND i.later = 0 AND i.role`
	nextAudio = nextFrom + ` = '` + RoleAudio + `' ORDER BY i.id LIMIT 1`
	nextHere  = nextFrom + ` = '` + RoleAudio + `' AND i.temp = 1 AND i.local_path != '' ORDER BY i.id LIMIT 1`
	nextOther = nextFrom + ` IN ('` + RoleSidecar + `', '` + RoleImage + `') AND NOT EXISTS (SELECT 1 FROM import_items l
		WHERE l.batch_id = i.batch_id AND l.state = 'pending' AND l.later = 1) ORDER BY i.id LIMIT 1`
)

func (im *Importer) nextOf(ctx context.Context, batch int64, which string) (*item, error) {
	var it item
	var plan string
	err := im.db.QueryRowContext(ctx, `SELECT i.id, i.batch_id, i.local_path, i.rel_path, b.kind, i.role, coalesce(i.plan, ''), i.temp,
		i.source_path, i.source_kind, i.source_sha256, i.source_size, i.source_piece, i.source_cut, i.drive_id, i.drive_parent, i.sha256, i.drive_size, i.ref, i.fetch`+which, batch).
		Scan(&it.id, &it.batchID, &it.path, &it.rel, &it.kind, &it.role, &plan, &it.temp,
			&it.sourcePath, &it.sourceKind, &it.sourceSHA, &it.sourceSize, &it.sourcePiece, &it.sourceCut, &it.driveID, &it.driveParent, &it.sha, &it.driveSize, &it.ref, &it.fetch)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if plan != "" {
		it.plan = &Plan{}
		if err := json.Unmarshal([]byte(plan), it.plan); err != nil {
			it.plan = nil
		}
	}
	return &it, nil
}

type outcome struct {
	state, msg              string
	info                    *media.Info
	sha                     string
	assetID, trackID, entry int64
}

// waitsForRoom is a cloud source's song there is no staging space for while others hold it: a download's
// round, for hours at times, which may wait for the import of its own files. The song stays queued, and
// its batch is passed over for a while (roomAgain): failing, all of a large batch would within seconds.
type waitsForRoom struct{ err error }

func (e *waitsForRoom) Error() string { return "waiting for staging space: " + e.err.Error() }
func (e *waitsForRoom) Unwrap() error { return e.err }

const roomAgain = 15 * time.Second

// roomComes says whether waiting can get a cloud source's song need bytes of staging: once others let go
// of theirs, or songs in staging already are imported, its batch's or those of others that wait (next
// takes them meanwhile). What else a batch that waits keeps there, it keeps to its end, and what one that
// ended keeps, until the user sees to it.
func (im *Importer) roomComes(ctx context.Context, it *item, need int64) bool {
	if !im.mayFit(need) {
		return false
	}
	waiting := []int64{it.batchID}
	for batch := range im.passed {
		if batch != it.batchID {
			waiting = append(waiting, batch)
		}
	}
	kept := need + im.endedStaging(ctx)
	for _, batch := range waiting {
		if here, err := im.nextOf(ctx, batch, nextHere); err == nil && here != nil {
			return true
		}
		kept += im.ownStaging(ctx, batch, "", 0)
	}
	return im.mayFit(kept)
}

// withBeside is the staging a cloud source's song takes with what is still to be fetched beside it.
func (im *Importer) withBeside(it *item) int64 {
	var fi fetchInfo
	json.Unmarshal([]byte(it.fetch), &fi)
	need := it.driveSize
	for _, x := range fi.With {
		if st, err := os.Stat(im.workPath(it.batchID, x.Path)); err != nil || st.Size() != x.Size {
			need += x.Size
		}
	}
	return need
}

func (im *Importer) handle(ctx context.Context, it *item) {
	ictx, done, removed := im.itemContext(ctx, it)
	defer done()
	var out outcome
	var err error
	if !removed {
		out, err = im.process(ictx, it)
	}
	if ctx.Err() != nil {
		return // shutting down: the item stays resumable
	}
	var waits *waitsForRoom
	if !removed && ictx.Err() == nil && errors.As(err, &waits) {
		im.db.ExecContext(ctx, `UPDATE import_items SET error = ?, updated_at = ? WHERE id = ?`, waits.Error(), db.Now(), it.id)
		im.passed[it.batchID] = time.Now().Add(roomAgain)
		return
	}
	if removed || ictx.Err() != nil || errors.Is(err, library.ErrStoreGone) { // its source was removed (RemoveSource)
		out, err = outcome{state: StateExcluded, msg: library.ErrStoreGone.Error()}, nil
	}
	if err != nil {
		out.state, out.msg = StateFailed, err.Error()
		im.log.Warn("import failed", "item", it.id, "path", it.rel, "err", err)
	}
	var infoJSON any
	if out.info != nil {
		b, _ := json.Marshal(out.info)
		infoJSON = string(b)
	}
	nullable := func(v int64) any {
		if v == 0 {
			return nil
		}
		return v
	}
	// Nothing is cleaned up until the result is recorded (review #2): if it cannot be, the source
	// stays and the item is done again after a restart (the library side is idempotent).
	var err2 error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 && !sleepCtx(ctx, time.Duration(attempt)*time.Second) {
			return
		}
		if _, err2 = im.db.ExecContext(ctx, `UPDATE import_items SET state = ?, error = ?, info = coalesce(?, info), sha256 = ?,
			asset_id = ?, track_id = ?, entry_id = ?, updated_at = ? WHERE id = ?`,
			out.state, out.msg, infoJSON, out.sha, nullable(out.assetID), nullable(out.trackID), nullable(out.entry), db.Now(), it.id); err2 == nil {
			break
		}
	}
	im.mu.Lock()
	delete(im.progress, it.id)
	im.mu.Unlock()
	if err2 != nil {
		im.log.Error("record import result; the source is kept", "item", it.id, "err", err2)
		return
	}
	if it.ref != "" {
		im.noteSource(ctx, it, out)
	}
	if it.ref != "" || saved(out.state) { // one converted here has no ref any more: not saved, it is tried again from its copy, with these
		im.letBesideGo(ctx, it)
	}
	if saved(out.state) { // only what is safely in the library; everything else stays for a retry or a decision (review #1)
		switch {
		case it.temp:
			im.removeUnder(im.workDir(it.batchID), it.path) // extracted from an archive, or made by FFmpeg
		case it.kind == "upload":
			im.removeStaged(it.path) // client uploads are copies
		}
		im.letSourceGo(ctx, it)
	}
	im.finishIfIdle(ctx, it.batchID)
}

// letSourceGo deletes the copy a saved song was converted or cut from, uploaded or unpacked here, once
// nothing of the batch still needs it: a batch of many need not hold them all to its end.
func (im *Importer) letSourceGo(ctx context.Context, it *item) {
	if it.sourcePath == "" || !im.inWork(it.batchID, it.sourcePath) && it.kind != "upload" {
		return
	}
	var needed int
	if err := im.db.QueryRowContext(ctx, `SELECT count(*) FROM import_items i WHERE i.batch_id = ? AND (i.source_path = ?2 OR i.local_path = ?2)
		AND `+KeepsSource("i"), it.batchID, it.sourcePath).Scan(&needed); err != nil || needed > 0 {
		return
	}
	im.removeStaged(it.sourcePath)
}

// saved is an item state whose file is in the library, verified in Drive.
func saved(state string) bool { return state == StatePublished || state == StateDuplicate }

// hold reserves need bytes of staging for data about to be written to the work folder; release
// once it is there (where WorkCommitted counts it) or gone.
func (im *Importer) hold(ctx context.Context, need int64) (release func(), err error) {
	if im.Budget == nil {
		return func() {}, nil
	}
	return im.Budget.Hold(ctx, need)
}

// errLater is a file that waits for the batch's songs made before it: imported, they leave it room.
var errLater = errors.New("waiting for the songs before it to be imported")

func noRoom(err error) bool {
	return errors.Is(err, staging.ErrOverBudget) || errors.Is(err, staging.ErrReserve)
}

// ownStaging is what the batch itself has in staging: its work folder, the files uploaded for it, and
// src, of size bytes, the file it is working on. The rest may be let go of by others; this is not.
func (im *Importer) ownStaging(ctx context.Context, batchID int64, src string, size int64) int64 {
	own := dirSize(im.workDir(batchID))
	var kind, root string
	im.db.QueryRowContext(ctx, `SELECT kind, root FROM import_batches WHERE id = ?`, batchID).Scan(&kind, &root)
	within := func(dir string) bool {
		rel, err := filepath.Rel(dir, src)
		return dir != "" && err == nil && filepath.IsLocal(rel)
	}
	uploaded := kind == "upload" && root != ""
	if uploaded {
		own += dirSize(root)
	}
	if !im.inWork(batchID, src) && !(uploaded && within(root)) && within(im.Budget.Dir) {
		own += size
	}
	return own
}

// endedStaging is what imports that ended keep in staging for their files not saved, until the user tries
// them again or discards them.
func (im *Importer) endedStaging(ctx context.Context) (n int64) {
	rows, err := im.db.QueryContext(ctx, `SELECT DISTINCT i.batch_id, coalesce(nullif(i.source_path, ''), i.local_path)
		FROM import_items i JOIN import_batches b ON b.id = i.batch_id WHERE b.state = ? AND `+KeepsSource("i"), BatchDone)
	if err != nil {
		return 0
	}
	files := map[int64][]string{}
	for rows.Next() {
		var batch int64
		var path string
		if rows.Scan(&batch, &path) == nil {
			files[batch] = append(files[batch], path)
		}
	}
	rows.Close()
	for batch, paths := range files {
		n += im.ownStaging(ctx, batch, "", 0)
		for _, p := range paths { // a download's
			if st, err := os.Stat(p); err == nil && p != "" {
				n += im.ownStaging(ctx, batch, p, st.Size()) - im.ownStaging(ctx, batch, "", 0)
			}
		}
	}
	return n
}

// ready reports whether the batch has songs whose import would free staging space (songs), and may
// import them before the rest of it is made (first): not one that waits for the user's word on all of
// it.
func (im *Importer) ready(ctx context.Context, batchID, but int64) (songs, first bool, kind string) {
	im.db.QueryRowContext(ctx, `SELECT b.kind, b.preview = 0 OR coalesce(json_extract(nullif(b.options, ''), '$.rerun'), 0),
		EXISTS (SELECT 1 FROM import_items i WHERE i.batch_id = b.id AND i.role = ? AND i.state = 'pending' AND i.id != ?
			AND (i.temp = 1 OR b.kind = 'upload') AND (i.source_kind != '' OR json_extract(i.info, '$.playable')))
		FROM import_batches b WHERE b.id = ?`, RoleAudio, but, batchID).Scan(&kind, &first, &songs)
	return songs, first, kind
}

// holdOutput holds staging for FFmpeg output made from src, of size bytes. Output larger than
// the whole budget may be made alone, when staging holds little besides what is the batch's own and
// the disk has room. When the batch's songs made so far take the space, they are to be imported first
// (errLater); an upload the user is to review whole is made whole, being no larger than the budget
// itself. When others hold the space, it waits for them up to SpaceWait, saying so on the item, rather
// than failing at once (review #46).
func (im *Importer) holdOutput(ctx context.Context, batchID, itemID, need int64, src string, size int64) (release func(), err error) {
	if im.Budget == nil {
		return func() {}, nil
	}
	songs, first, kind := im.ready(ctx, batchID, itemID)
	whole := !first && kind == "upload"
	var own int64
	if !songs || whole {
		own = im.ownStaging(ctx, batchID, src, size)
	}
	deadline := time.Now().Add(im.SpaceWait)
	waiting := false
	defer func() {
		if waiting {
			im.db.ExecContext(context.WithoutCancel(ctx), `UPDATE import_items SET error = '' WHERE id = ? AND error LIKE 'waiting for staging space%'`, itemID)
		}
	}()
	for {
		release, err = im.Budget.HoldRequest(ctx, staging.Request{Need: need, Alone: true, Own: own})
		switch {
		case err == nil || !noRoom(err):
			return release, err
		case songs && first:
			return nil, errLater
		case songs && !whole: // held until the user has reviewed all of it: waiting frees nothing
			return nil, fmt.Errorf("%w; import the other songs first, then try this one again", err)
		case !time.Now().Before(deadline):
			return nil, err
		}
		if !waiting {
			waiting = true
			im.db.ExecContext(ctx, `UPDATE import_items SET error = ?, updated_at = ? WHERE id = ?`,
				"waiting for staging space: "+err.Error(), db.Now(), itemID)
		}
		if !sleepCtx(ctx, 5*time.Second) {
			return nil, ctx.Err()
		}
	}
}

// StateDiscarded is an unsaved file the user chose to let go of, so its source can be cleaned up.
const StateDiscarded = "discarded"

// KeepsSource is the SQL condition (on import_items aliased as alias) for items whose source must
// be kept: not finished, failed, or audio (and archives) that never made it into the library, until
// the user discards them (review #1). Files the user excluded in the preview do not count.
func KeepsSource(alias string) string {
	return fmt.Sprintf(`(%[1]s.state IN ('pending', 'uploading', 'failed') OR (%[1]s.role IN ('audio', 'zip') AND %[1]s.state = 'skipped'))`, alias)
}

// Unsaved counts a batch's items whose source must be kept.
func (im *Importer) Unsaved(ctx context.Context, batchID int64) (int, error) {
	var n int
	err := im.db.QueryRowContext(ctx, `SELECT count(*) FROM import_items i WHERE i.batch_id = ? AND `+KeepsSource("i"), batchID).Scan(&n)
	return n, err
}

// Discard lets go of a finished batch's unsaved files (failed, or skipped audio): they are marked
// discarded and the batch's sources are cleaned up as if they had been imported.
func (im *Importer) Discard(ctx context.Context, batchID int64) (int, error) {
	r, err := im.db.ExecContext(ctx, `UPDATE import_items SET state = ?, updated_at = ? WHERE batch_id = ?
		AND state IN ('failed', 'skipped') AND role IN ('audio', 'zip')
		AND batch_id IN (SELECT id FROM import_batches WHERE state = ?)`, StateDiscarded, db.Now(), batchID, BatchDone)
	if err != nil {
		return 0, err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return 0, err
	}
	// Failed sidecars and pictures go with them.
	r, err = im.db.ExecContext(ctx, `UPDATE import_items SET state = ?, updated_at = ? WHERE batch_id = ? AND state = 'failed'
		AND batch_id IN (SELECT id FROM import_batches WHERE state = ?)`, StateDiscarded, db.Now(), batchID, BatchDone)
	if err != nil {
		return int(n), err
	}
	if others, _ := r.RowsAffected(); n+others > 0 {
		im.batchDone(ctx, batchID)
	}
	return int(n), nil
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// batchDone runs once a batch has nothing left to do: its work folder (unpacked archives, FFmpeg
// output) is deleted when every file is saved or let go of, and OnBatchDone lets client uploads
// clear their staging folder.
func (im *Importer) batchDone(ctx context.Context, batchID int64) {
	var kind, source string
	if err := im.db.QueryRowContext(ctx, `SELECT kind, source FROM import_batches WHERE id = ?`, batchID).Scan(&kind, &source); err != nil {
		im.log.Warn("finished batch", "batch", batchID, "err", err)
		return
	}
	unsaved, err := im.Unsaved(ctx, batchID)
	if err != nil {
		im.log.Warn("finished batch", "batch", batchID, "err", err)
		return
	}
	im.clearWork(ctx, batchID)
	im.mu.Lock()
	clear(im.driveDirs) // the next inbox batch lists folders afresh
	im.mu.Unlock()
	im.forgetCovers(batchID)
	if kind == "source" {
		if err := settleSource(ctx, im.db, batchID, false); err != nil { // the next scan does (settleLeft)
			im.log.Warn("settle a source's files", "batch", batchID, "err", err)
		}
	}
	if kind == "inbox" {
		if err := im.tidyInbox(ctx, batchID); err != nil {
			im.log.Warn("tidy inbox", "batch", batchID, "err", err)
		}
	}
	if im.OnBatchDone != nil {
		im.OnBatchDone(ctx, kind, source, unsaved)
	}
}

// clearWork deletes an ended batch's work folder unless an unsaved file lives there (unpacked from an
// archive, made by FFmpeg, or fetched from the inbox) or was made from one that does.
func (im *Importer) clearWork(ctx context.Context, batchID int64) {
	work := im.workDir(batchID)
	var inWork int
	if err := im.db.QueryRowContext(ctx, `SELECT count(*) FROM import_items i WHERE i.batch_id = ?1 AND `+KeepsSource("i")+`
		AND (substr(i.local_path, 1, length(?2)) = ?2 OR substr(i.source_path, 1, length(?2)) = ?2)`,
		batchID, work+string(filepath.Separator)).Scan(&inWork); err != nil {
		im.log.Warn("finished batch", "batch", batchID, "err", err)
	} else if inWork == 0 {
		os.RemoveAll(work)
	}
}

func (im *Importer) setState(ctx context.Context, id int64, state string) {
	im.db.ExecContext(ctx, `UPDATE import_items SET state = ?, updated_at = ? WHERE id = ?`, state, db.Now(), id)
}

func (im *Importer) process(ctx context.Context, it *item) (outcome, error) {
	if it.role == RoleImage {
		return im.processImage(ctx, it) // a picture is read where it is (#134)
	}
	if it.ref != "" && it.path == "" { // in a cloud source: fetched now
		p, err := im.fetchRef(ctx, it.batchID, it.id, it.ref, it.rel, it.driveSize, it.fetch, true)
		if err != nil && noRoom(err) {
			if im.roomComes(ctx, it, im.withBeside(it)) {
				return outcome{}, &waitsForRoom{err}
			}
			p, err = im.fetchRef(ctx, it.batchID, it.id, it.ref, it.rel, it.driveSize, it.fetch, false) // without what is beside it, then
			if err != nil && noRoom(err) && im.roomComes(ctx, it, it.driveSize) {
				return outcome{}, &waitsForRoom{err}
			}
		}
		if err != nil {
			return outcome{}, fmt.Errorf("cannot fetch it: %w", err)
		}
		it.path, it.temp = p, true
	}
	if it.role == RoleSidecar {
		return im.processSidecar(ctx, it)
	}
	if it.driveID != "" && it.path == "" {
		return im.processDrive(ctx, it) // in the Drive inbox: imported where it is
	}
	var out outcome
	f, err := os.Open(it.path)
	if err != nil {
		return out, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return out, err
	}
	info, err := media.Probe(f, st.Size())
	if errors.Is(err, media.ErrUnknownFormat) {
		out.state, out.msg = StateSkipped, "not a recognized audio file"
		return out, nil
	}
	if err != nil {
		return out, fmt.Errorf("cannot read audio: %w", err)
	}
	out.info = info
	if !info.Playable {
		out.state = StateSkipped
		out.msg = unplayable(info) // a convertible file reaches here only from a batch queued before P2-4
		return out, nil
	}

	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(f, 0, st.Size())); err != nil {
		return out, err
	}
	out.sha = hex.EncodeToString(h.Sum(nil))
	if it.ref != "" && !it.temp { // read where it is in a source: it must not have changed meanwhile
		if err := unchangedLocal(it.path, st); err != nil {
			return out, err
		}
	}

	asset, err := im.lib.AssetByHash(ctx, out.sha, st.Size())
	if err != nil {
		return out, err
	}
	if asset == nil {
		if asset, err = im.lib.CreateAsset(ctx, library.Asset{SHA256: out.sha, Size: st.Size(), Format: info.Format, Codec: info.Codec,
			SampleRate: info.SampleRate, BitDepth: info.BitDepth, Channels: info.Channels, DurationMS: info.DurationMS,
			Bitrate: info.Bitrate, AudioMD5: info.AudioMD5}); err != nil {
			return out, err
		}
	}
	out.assetID = asset.ID
	var in library.EntryInput
	if it.plan != nil {
		in = it.plan.input()
		// The preview does not change who wrote a song: the file says (D13), for a plan made before too.
		in.Composer, in.Lyricist, in.Arranger = info.Tags.Composer, info.Tags.Lyricist, info.Tags.Arranger
		in.AlbumID = im.groupAlbum(ctx, it.batchID, it.plan.Group)
		if in.AlbumID == 0 {
			in.AlbumID = im.sourceAlbum(ctx, it)
		}
	} else { // queued before plans existed
		in = entryInput(it.rel, info)
		if info.Tags.AlbumArtist == "" && in.Album != "" {
			in.AlbumArtist = im.albumArtistFor(ctx, it, in.Album)
		}
	}

	if it.ref != "" { // in a source (#99): the library reads the file where it is
		if err := im.lib.PlaceAsset(ctx, asset.ID, it.ref); err != nil {
			return out, err
		}
	} else if asset.State != library.AssetVerified {
		im.setState(ctx, it.id, StateUploading)
		if err := im.keep(ctx, asset.ID, storage.PutFile{
			Path: it.path, Dir: libraryDir(in), Name: unsafeChars.Replace(filepath.Base(it.path)), MIME: mimeOf(info),
			Size: st.Size(), SHA256: out.sha,
			Progress: func(sent, total int64) {
				im.mu.Lock()
				im.progress[it.id] = [2]int64{sent, total}
				im.mu.Unlock()
			},
		}, func(ref string, since int64) error { return im.lib.KeepAsset(ctx, asset.ID, ref, since) }); err != nil {
			return out, err
		}
	}
	// Covers and lyrics lie next to the original, not next to a converted or cut copy.
	beside := it.path
	if it.sourcePath != "" {
		beside = it.sourcePath
	}
	switch {
	case in.Album == "":
	case it.driveParent != "": // fetched from the Drive inbox: its folder is there
		in.CoverID = im.driveCover(ctx, it, info)
	default:
		in.CoverID = im.coverFor(ctx, it.batchID, beside, info, im.sourceFile(it))
	}
	res, err := im.lib.Publish(ctx, asset.ID, in)
	if err != nil {
		return out, err
	}
	im.rememberSourceAlbum(ctx, it, res.EntryID)
	im.sourceCategory(ctx, it.batchID, res.EntryID)
	if it.plan != nil && it.plan.Section != "" && res.EntryID != 0 { // a collection's section (review #82)
		var album int64
		if im.db.QueryRowContext(ctx, `SELECT album_id FROM album_entries WHERE id = ?`, res.EntryID).Scan(&album) == nil {
			if err := im.lib.NameSectionIfNone(ctx, album, it.plan.Disc, it.plan.Section); err != nil {
				im.log.Warn("name the section", "item", it.id, "err", err)
			}
		}
	}
	out.trackID, out.entry = res.TrackID, res.EntryID
	im.sourceOf(ctx, it, asset.ID)
	switch {
	case it.driveParent != "" && it.sourceKind != SourceSplit:
		im.driveLyrics(ctx, it, res.TrackID, info)
	case it.sourceKind == SourceSplit:
		im.importLyrics(ctx, it.path, res.TrackID, info) // a song cut from an image has no .lrc of its own
	default:
		im.importLyrics(ctx, beside, res.TrackID, info)
	}
	if im.Measure != nil { // while the file is here, once the song is in the library (one measured already is left as it is)
		im.Measure(ctx, asset.ID, it.path)
	}
	out.state = StatePublished
	if !res.Created {
		out.state = StateDuplicate
	}
	return out, nil
}

// importLyrics keeps the file's own lyrics, and a same-named .lrc next to it (decision D2 §5).
// The .lrc goes second so it wins, unless it is plain text and the embedded lyrics are timed.
func (im *Importer) importLyrics(ctx context.Context, path string, trackID int64, info *media.Info) {
	if info.Tags.Lyrics != "" {
		im.lib.SetLyrics(ctx, trackID, library.LyricsEmbedded, info.Tags.Lyrics)
	}
	base := strings.TrimSuffix(path, filepath.Ext(path))
	for _, ext := range []string{".lrc", ".LRC", ".Lrc"} {
		st, err := os.Stat(base + ext)
		if err != nil || st.Size() > maxLrcFile {
			continue
		}
		if b, err := os.ReadFile(base + ext); err == nil {
			text, _ := media.DecodeText(b)
			if _, err := im.lib.SetLyrics(ctx, trackID, library.LyricsLRC, text); err != nil {
				im.log.Warn("store lyrics", "track", trackID, "err", err)
			}
		}
		return
	}
}

var (
	discDir     = regexp.MustCompile(`(?i)^(?:disc|disk|cd)\s*0*(\d{1,2})$`)
	leadingNum  = regexp.MustCompile(`^(\d{1,3})(?:[\s._\-]+|$)`)
	trailingNum = regexp.MustCompile(`^[A-Za-z]{1,12}[\s._\-]*0*(\d{1,3})$`) // "DUE01", "tri14", "Track 05"
	unsafeChars = strings.NewReplacer("/", "／", "\\", "＼", "\x00", "")
)

// Folder names as album names: downloads put the release date in front and format notes behind
// ("[2024.09.30] Album [FLAC 96kHz／24bit]"); some folders name nothing in particular.
var (
	folderDate   = regexp.MustCompile(`^\s*[\[(（【]\s*\d{2,4}[.\-/年]\d{1,2}(?:[.\-/月]\d{1,2}日?)?\s*[\])）】]\s*`)
	folderFormat = regexp.MustCompile(`(?i)\s*[\[(（【][^\[\]()（）【】]*(?:flac|mp3|aac|m4a|alac|wav|ape|ogg|opus|kbps|\d\s*k\b|khz|\d\s*bit|hi-?res|\bweb\b|vbr|cbr|cd-?rip)[^\[\]()（）【】]*[\])）】]\s*$`)
	folderVague  = map[string]bool{"music": true, "musics": true, "mp3": true, "flac": true, "audio": true, "songs": true,
		"download": true, "downloads": true, "new folder": true, "untitled folder": true, "新しいフォルダー": true,
		"新しいフォルダ": true, "新建文件夹": true, "音楽": true, "音乐": true, "歌曲": true}
)

// FolderAlbum is the album an album folder (relative to the batch, Disc 1/ already taken off) names
// for files whose tags name none (plan §4: tags, then folders, then file names): its last part
// without the release date and format notes. The top of the batch and vague names give "".
func FolderAlbum(root string) string {
	if root == "." || root == "" || root == "/" {
		return ""
	}
	name := folderDate.ReplaceAllString(path.Base(filepath.ToSlash(root)), "")
	for {
		trimmed := folderFormat.ReplaceAllString(name, "")
		if trimmed == name {
			break
		}
		name = trimmed
	}
	name = strings.TrimSpace(name)
	if folderVague[strings.ToLower(name)] {
		return ""
	}
	return name
}

// entryInput applies the evidence order of plan §4: tags first, then the folder structure,
// then the file name. Nothing is invented: no album tag means a standalone track.
func entryInput(rel string, info *media.Info) library.EntryInput {
	t := info.Tags
	base := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
	in := library.EntryInput{
		Title: t.Title, Artist: t.Artist, Album: t.Album, AlbumArtist: t.AlbumArtist,
		Date: t.Date, DiscNo: t.DiscNo, TrackNo: t.TrackNo, Composer: t.Composer, Lyricist: t.Lyricist, Arranger: t.Arranger,
	}
	if in.Title == "" {
		in.Title = strings.TrimSpace(leadingNum.ReplaceAllString(base, ""))
		if in.Title == "" {
			in.Title = base
		}
	}
	if in.TrackNo == 0 {
		if m := leadingNum.FindStringSubmatch(base); m != nil {
			in.TrackNo, _ = strconv.Atoi(m[1])
		} else if m := trailingNum.FindStringSubmatch(base); m != nil {
			in.TrackNo, _ = strconv.Atoi(m[1])
		}
	}
	if in.DiscNo == 0 {
		if m := discDir.FindStringSubmatch(filepath.Base(filepath.Dir(rel))); m != nil {
			in.DiscNo, _ = strconv.Atoi(m[1])
		}
	}
	if in.Artist == "" {
		in.Artist = in.AlbumArtist
	}
	if in.AlbumArtist == "" {
		in.AlbumArtist = in.Artist
	}
	says := func(re *regexp.Regexp, s string) bool { return re.MatchString(radioEdit.ReplaceAllString(s, "")) }
	if spokenGenre.MatchString(t.Genre) || says(spokenPath, filepath.Dir(rel)) || says(spokenPath, t.Album) || says(spokenFile, base) {
		in.Kind = "spoken"
	}
	return in
}

// Drama CDs and radio are 44 % of the surveyed library; they resume where they stopped and stay
// out of random music picks. Folders and album tags name the release (a drama CD, a radio show's
// CD); a file's own name is its title, and a song may be called "Radio …" or be a radio version:
// there only a drama counts (migration 0054 put back the songs filed spoken by a radio in it).
var (
	spokenGenre = regexp.MustCompile(`(?i)^(spoken( word)?|drama|radio|audio ?drama|audiobook)$|朗読|ドラマ(?:[^チ]|$)`)
	spokenPath  = regexp.MustCompile(`(?i)drama ?cd|\bradio\b|djcd|ドラマ(?:[^チ]|$)|ラジオ`) // whole word: not Radiohead; not ドラマチック
	spokenFile  = regexp.MustCompile(`(?i)\bdrama\b|djcd|ドラマ(?:[^チ]|$)`)
	// A song's radio version or edit, taken out before: "(Radio Version)", "Radio Edit", "(… Radio)".
	radioEdit = regexp.MustCompile(`(?i)\bradio[ -]?(?:version|ver\b|edit|mix|cut)|[(\[][^()\[\]]*\bradio[)\]]`)
)

// libraryDir is where a file lands in Drive or a managed store: library/<album artist>/<album>. It
// is only a convenience for browsing there; the database stays the source of truth.
func libraryDir(in library.EntryInput) string {
	clean := func(s, fallback string) string {
		s = strings.TrimSpace(unsafeChars.Replace(s))
		if r := []rune(s); len(r) > 120 {
			s = string(r[:120])
		}
		if s == "" || s == "." || s == ".." {
			return fallback
		}
		return s
	}
	return "library/" + clean(in.AlbumArtist, "Unknown Artist") + "/" + clean(in.Album, "Singles")
}

func mimeOf(info *media.Info) string {
	switch info.Format {
	case "flac":
		return "audio/flac"
	case "mp3":
		return "audio/mpeg"
	case "m4a":
		return "audio/mp4"
	case "ogg", "opus":
		return "audio/ogg"
	}
	return "application/octet-stream"
}

// sessionStore keeps an asset's resumable-upload session in upload_sessions, with the place it
// goes to.
type sessionStore struct {
	db      *sql.DB
	assetID int64
	store   string
}

func (s *sessionStore) LoadSession(ctx context.Context) (string, error) {
	var uri string
	err := s.db.QueryRowContext(ctx, `SELECT session FROM upload_sessions WHERE asset_id = ?`, s.assetID).Scan(&uri)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return uri, err
}

func (s *sessionStore) SaveSession(ctx context.Context, uri string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO upload_sessions (asset_id, session, store, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (asset_id) DO UPDATE SET session = excluded.session, store = excluded.store, created_at = excluded.created_at`,
		s.assetID, uri, s.store, db.Now())
	return err
}

func (s *sessionStore) DeleteSession(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM upload_sessions WHERE asset_id = ?`, s.assetID)
	return err
}

// albumRoot treats Disc 1/, CD2/ ... as part of the album folder above them.
func albumRoot(dir string) string {
	if discDir.MatchString(filepath.Base(dir)) {
		return filepath.Dir(dir)
	}
	return dir
}

// albumArtistFor decides the album artist for a file that has none, from the other files of the
// same album in the same album folder: an explicit album artist on any of them wins; one shared
// performer is used as is; several performers make it "Various Artists". Without this an OST, or a
// single whose instrumentals credit the composer, splits into one album per performer.
func (im *Importer) albumArtistFor(ctx context.Context, it *item, album string) string {
	root := albumRoot(filepath.Dir(it.path))
	key := fmt.Sprintf("%d|%s|%s", it.batchID, root, album)
	im.mu.Lock()
	v, ok := im.albumArtists[key]
	im.mu.Unlock()
	if ok {
		return v
	}
	rows, err := im.db.QueryContext(ctx, `SELECT local_path FROM import_items WHERE batch_id = ?`, it.batchID)
	if err != nil {
		return ""
	}
	var paths []string
	for rows.Next() {
		var p string
		if rows.Scan(&p) == nil && albumRoot(filepath.Dir(p)) == root {
			paths = append(paths, p)
		}
	}
	rows.Close()

	explicit := map[string]int{}
	artists := map[string]bool{}
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		st, err := f.Stat()
		var info *media.Info
		if err == nil {
			info, err = media.Probe(f, st.Size())
		}
		f.Close()
		if err != nil || info.Tags.Album != album {
			continue
		}
		if a := info.Tags.AlbumArtist; a != "" {
			explicit[a]++
		} else if a := info.Tags.Artist; a != "" {
			artists[a] = true
		}
	}
	decided := ""
	switch {
	case len(explicit) > 0:
		best := 0
		for a, n := range explicit {
			if n > best || (n == best && a < decided) {
				decided, best = a, n
			}
		}
	case len(artists) == 1:
		for a := range artists {
			decided = a
		}
	case len(artists) > 1:
		decided = "Various Artists"
	}
	im.mu.Lock()
	im.albumArtists[key] = decided
	im.mu.Unlock()
	return decided
}

// removeStaged deletes an imported upload and any folders it leaves empty, up to the staging root.
func (im *Importer) removeStaged(p string) { im.removeUnder(im.staging, p) }

// removeUnder deletes a file and the folders it leaves empty, up to root.
func (im *Importer) removeUnder(root, p string) {
	if err := os.Remove(p); err != nil {
		return
	}
	root = filepath.Clean(root)
	for dir := filepath.Dir(p); strings.HasPrefix(dir, root+string(filepath.Separator)); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil { // not empty
			return
		}
	}
}

// Original reads a track back from its first import record: the saved tags, interpreted the way
// that import did (P2-2 "restore original tags"). It returns nil when the track has no record.
// The album artist is whatever the tags said; an album artist decided from sibling files is kept
// in the album's origin instead.
func (im *Importer) Original(ctx context.Context, trackID int64) (*library.EntryInput, error) {
	var rel, raw, opts string
	err := im.db.QueryRowContext(ctx, `SELECT i.rel_path, i.info, b.options FROM import_items i JOIN import_batches b ON b.id = i.batch_id
		WHERE i.track_id = ? AND i.info IS NOT NULL ORDER BY i.id LIMIT 1`, trackID).Scan(&rel, &raw, &opts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var info media.Info
	if err := json.Unmarshal([]byte(raw), &info); err != nil {
		return nil, fmt.Errorf("import record of track %d: %w", trackID, err)
	}
	var o batchOptions
	if json.Unmarshal([]byte(opts), &o) == nil && o.Encoding != "" {
		info.Redecode(o.Encoding) // the encoding the preview chose is part of how the tags were read
	}
	if t := info.Tags; t.Composer == "" && t.Lyricist == "" && t.Arranger == "" {
		info.FillCredits() // read before the tags kept them (D13)
	}
	in := entryInput(rel, &info)
	return &in, nil
}

// ErrNotCover is an image that cannot be a cover: not a JPEG or PNG, or larger than 16 MB.
var ErrNotCover = errors.New("the cover must be a JPEG or PNG image of at most 16 MB")

// StoreCover keeps an image (JPEG or PNG) as a cover, uploading it once per content.
func (im *Importer) StoreCover(ctx context.Context, data []byte) (int64, error) {
	if len(data) > maxCoverFile {
		return 0, ErrNotCover
	}
	id, err := im.storeCover(ctx, data)
	if err != nil {
		return 0, fmt.Errorf("storing the cover in Drive: %w", err)
	}
	if id == 0 {
		return 0, ErrNotCover
	}
	return id, nil
}
