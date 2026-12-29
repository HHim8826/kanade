package importer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/ffmpeg"
	"github.com/HHim8826/kanade/server/internal/library"
	"github.com/HHim8826/kanade/server/internal/media"
	"github.com/HHim8826/kanade/server/internal/names"
)

// Conversion and CUE splitting (P2-4, decision D2 §2–3). Both happen during analysis, so the
// preview already shows the resulting songs; their output goes to staging/work and counts against
// the staging budget. Every result is checked: the decoded audio must be bit-identical (PCM MD5).

const (
	StateSplit      = "split" // a disc image cut into songs by its CUE sheet
	SourceConverted = "converted"
	SourceSplit     = "split"
)

// convertible are the lossless formats turned into FLAC; ALAC is m4a with codec alac. DSD and
// lossy formats other than the playable ones are skipped (D2 §2).
var convertible = map[string]bool{"wav": true, "aiff": true, "ape": true, "tak": true, "wavpack": true, "tta": true}

func needsConversion(info *media.Info) bool {
	return !info.Playable && (convertible[info.Format] || (info.Format == "m4a" && info.Codec == "alac"))
}

func hashFile(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func (im *Importer) itemFailed(ctx context.Context, id int64, state, msg string) {
	im.db.ExecContext(ctx, `UPDATE import_items SET state = ?, error = ?, updated_at = ? WHERE id = ?`, state, msg, db.Now(), id)
}

type audioItem struct {
	id                   int64
	path, rel            string
	info                 media.Info
	driveID, driveParent string // in the Drive inbox, not fetched yet when path is ""
	driveSize            int64
	ref, fetch           string // in a cloud source, not fetched yet when path is ""
}

// local fetches an inbox or cloud source's file when it has to be local (FFmpeg works on files).
func (im *Importer) local(ctx context.Context, batchID int64, a *audioItem) error {
	if a.path != "" || (a.driveID == "" && a.ref == "") {
		return nil
	}
	var p string
	var err error
	if a.driveID != "" {
		p, err = im.fetchDrive(ctx, batchID, a.id, a.driveID, a.rel, a.driveSize)
	} else {
		songs, first, _ := im.ready(ctx, batchID, a.id) // with its pictures, after the songs before it (errLater), rather than without
		p, err = im.fetchRef(ctx, batchID, a.id, a.ref, a.rel, a.driveSize, a.fetch, songs && first)
	}
	if err != nil {
		return err
	}
	a.path = p
	return nil
}

// pendingAudio lists the batch's audio still to import, with what was read of it.
func (im *Importer) pendingAudio(ctx context.Context, batchID int64) ([]audioItem, error) {
	rows, err := im.db.QueryContext(ctx, `SELECT id, local_path, rel_path, coalesce(info, ''), drive_id, drive_parent, drive_size, ref, fetch
		FROM import_items WHERE batch_id = ? AND role = ? AND state = 'pending' AND source_kind = ''`, batchID, RoleAudio)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []audioItem
	for rows.Next() {
		var a audioItem
		var raw string
		if err := rows.Scan(&a.id, &a.path, &a.rel, &raw, &a.driveID, &a.driveParent, &a.driveSize, &a.ref, &a.fetch); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(raw), &a.info)
		out = append(out, a)
	}
	return out, rows.Err()
}

// images lists the batch's audio a sheet may be of, in the order of their paths: what is still to
// import, and what was cut before (cut).
func (im *Importer) images(ctx context.Context, batchID int64) (audio []audioItem, cut map[int64]bool, err error) {
	if audio, err = im.pendingAudio(ctx, batchID); err != nil {
		return nil, nil, err
	}
	rows, err := im.db.QueryContext(ctx, `SELECT id, local_path, rel_path FROM import_items WHERE batch_id = ? AND role = ? AND state = ?
		AND source_kind = ''`, batchID, RoleAudio, StateSplit)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	cut = map[int64]bool{}
	for rows.Next() {
		var a audioItem
		if err := rows.Scan(&a.id, &a.path, &a.rel); err != nil {
			return nil, nil, err
		}
		audio, cut[a.id] = append(audio, a), true
	}
	return audio, cut, rows.Err()
}

// splitCues cuts each disc image that a CUE sheet of the batch describes into songs, once: another
// sheet of it (in another encoding, say) is of it too, not of what is left in the folder. A sheet
// already imported is read again only for an image cut before whose songs are to be made again (review
// #65). It returns the images there is no room to cut yet (errLater).
func (im *Importer) splitCues(ctx context.Context, batchID int64) (later []int64, err error) {
	rows, err := im.db.QueryContext(ctx, `SELECT local_path, rel_path, state = 'pending' FROM import_items WHERE batch_id = ? AND role = ?
		AND state NOT IN (?, ?) AND lower(rel_path) LIKE '%.cue' ORDER BY rel_path`, batchID, RoleSidecar, StateExcluded, StateDiscarded)
	if err != nil {
		return nil, err
	}
	type cueItem struct {
		path, rel string
		pending   bool
	}
	var cues []cueItem
	for rows.Next() {
		var c cueItem
		if err := rows.Scan(&c.path, &c.rel, &c.pending); err != nil {
			rows.Close()
			return nil, err
		}
		cues = append(cues, c)
	}
	rows.Close()
	cutBefore, err := im.strings(ctx, `SELECT DISTINCT source_path FROM import_items WHERE batch_id = ? AND source_kind = ?`, batchID, SourceSplit)
	if err != nil {
		return nil, err
	}
	audio, cut, err := im.images(ctx, batchID)
	if err != nil {
		return nil, err
	}
	for _, c := range cues {
		data, err := os.ReadFile(c.path)
		if err != nil || len(data) > 1<<20 {
			continue
		}
		text, _ := media.DecodeText(data)
		sheet := parseCue(text)
		for _, f := range sheet.Files {
			if len(f.Tracks) < 2 {
				continue // a file per song: nothing to cut
			}
			img := resolveCueFile(path.Dir(c.rel), f.Name, audio, len(sheet.Files) == 1)
			if img == nil || cut[img.id] || !c.pending && !slices.Contains(cutBefore, img.path) {
				continue
			}
			cut[img.id] = true
			err := errLater
			if len(later) == 0 {
				err = im.splitImage(ctx, batchID, img, sheet, f)
			}
			if err == errLater {
				later = append(later, img.id)
			} else if err != nil {
				return nil, err
			}
		}
	}
	return later, nil
}

// resolveCueFile finds the audio a CUE FILE line means: the named file; else the same name with
// another extension (EAC writes .wav for what was saved as .flac); else, for a sheet with one FILE,
// the only audio in its folder. A name too long for a file was cut when it was unpacked, uploaded or
// downloaded, and is looked for as that too.
func resolveCueFile(dir, name string, audio []audioItem, single bool) *audioItem {
	name = strings.ReplaceAll(name, `\`, "/")
	wants, stems := map[string]bool{}, map[string]bool{}
	for _, n := range []string{name, names.DistinctPath(name), names.DistinctPathIn(name, names.Downloaded)} {
		want := path.Join(dir, n)
		wants[want], stems[strings.TrimSuffix(want, path.Ext(want))] = true, true
	}
	var sameStem, inDir []*audioItem
	for i := range audio {
		a := &audio[i]
		if wants[a.rel] {
			return a
		}
		if stems[strings.TrimSuffix(a.rel, path.Ext(a.rel))] {
			sameStem = append(sameStem, a)
		}
		if path.Dir(a.rel) == dir {
			inDir = append(inDir, a)
		}
	}
	if len(sameStem) == 1 {
		return sameStem[0]
	}
	if single && len(inDir) == 1 {
		return inDir[0]
	}
	return nil
}

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < 32 {
			return '_'
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80])
	}
	return s
}

// splitImage cuts one image by its CUE sheet. The songs carry the sheet's names as tags and become
// items of their own; the image is marked split. A failure leaves the image failed, with the reason.
func (im *Importer) splitImage(ctx context.Context, batchID int64, img *audioItem, sheet *cueSheet, f cueFile) error {
	fail := func(msg string) error {
		im.itemFailed(ctx, img.id, StateFailed, msg)
		// Songs of it to be made again cannot be (review #65).
		im.db.ExecContext(ctx, `UPDATE import_items SET state = ?, error = ?, updated_at = ? WHERE batch_id = ? AND source_kind = ?
			AND source_path = ? AND state = 'pending'`, StateFailed, "its disc image could not be cut: "+msg, db.Now(), batchID, SourceSplit, img.path)
		return nil
	}
	if im.FFmpeg == nil {
		return fail("splitting by the CUE sheet needs FFmpeg, which the server does not have")
	}
	if err := im.local(ctx, batchID, img); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if im.afterOthers(ctx, batchID, img.id, err) {
			return errLater
		}
		return fail("cannot fetch the disc image from Drive: " + err.Error())
	}
	s, err := im.FFmpeg.Probe(ctx, img.path)
	if err != nil {
		return fail("cannot read the disc image: " + err.Error())
	}
	if s.Float {
		return fail(ffmpeg.ErrFloat.Error())
	}
	pieces := f.pieces(s.SampleRate)
	if pieces == nil || (s.Samples > 0 && pieces[len(pieces)-1].Start >= s.Samples) || s.SampleRate%75 != 0 {
		return fail("the CUE sheet's track times do not fit the disc image")
	}
	sha, size, err := hashFile(img.path)
	if err != nil {
		return fail(err.Error())
	}
	// Each song is known by its track number and its cut: a sheet corrected to cut elsewhere is cut
	// again (review #19).
	outputs := make([]library.SourcePiece, len(pieces))
	for i, p := range pieces {
		end := p.End
		if end == 0 {
			end = s.Samples
		}
		outputs[i] = library.SourcePiece{Number: p.Number, Cut: fmt.Sprintf("%d-%d", p.Start, end)}
	}
	if done, err := im.lib.SourceComplete(ctx, sha, size, outputs); err != nil {
		return err
	} else if done { // every song of it is in the library; otherwise cut again, and songs the library has are duplicates
		im.itemFailed(ctx, img.id, StateDuplicate, "every song of this disc image is in the library already")
		return nil
	}
	// Staging is held for what the songs can take at most (raw PCM, plus each song's tags and copy
	// of the cover), not the compressed image's size, and FFmpeg stops each file at its share.
	var need int64
	limits := make([]int64, len(pieces))
	for i, p := range pieces {
		end := p.End
		if end == 0 {
			end = s.Samples
		}
		limits[i] = ffmpeg.MaxFLAC(s, max(end-p.Start, 1), size)
		need += limits[i]
	}
	release, err := im.holdOutput(ctx, batchID, img.id, need, img.path, size)
	if err == errLater {
		return err
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fail("not enough staging space to split it: " + err.Error())
	}
	defer release()
	dir := filepath.Join(im.workDir(batchID), "split", strconv.FormatInt(img.id, 10))
	os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	album := sheet.Title
	if album == "" {
		album = img.info.Tags.Album
	}
	if album == "" {
		album = strings.TrimSuffix(path.Base(img.rel), path.Ext(img.rel))
	}
	albumArtist := sheet.Performer
	if albumArtist == "" {
		albumArtist = img.info.Tags.AlbumArtist
	}
	date := sheet.Date
	if date == "" {
		date = img.info.Tags.Date
	}
	disc := sheet.Disc
	if disc == 0 {
		disc = img.info.Tags.DiscNo
	}
	cuts := make([]ffmpeg.Cut, len(pieces))
	var dsts []string
	for i, p := range pieces {
		title := p.Title
		if title == "" {
			title = fmt.Sprintf("Track %02d", p.Number)
		}
		artist := p.Performer
		if artist == "" {
			artist = albumArtist
		}
		dst := filepath.Join(dir, fmt.Sprintf("%02d %s.flac", p.Number, safeName(title)))
		tags := map[string]string{"title": title, "artist": artist, "album": album, "album_artist": albumArtist,
			"date": date, "genre": sheet.Genre, "track": strconv.Itoa(p.Number)}
		if disc > 0 {
			tags["disc"] = strconv.Itoa(disc)
		}
		cuts[i] = ffmpeg.Cut{Start: p.Start, End: p.End, Dst: dst, Tags: tags, Limit: limits[i]}
		dsts = append(dsts, dst)
	}
	if err := im.FFmpeg.Split(ctx, img.path, cuts, s); err != nil {
		os.RemoveAll(dir)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fail("splitting failed: " + err.Error())
	}
	// The songs put back together must be the image, sample for sample; a FLAC image's own checksum
	// must match too (a damaged download shows here).
	whole, err1 := im.FFmpeg.PCMMD5(ctx, s.Bits, img.path)
	joined, err2 := im.FFmpeg.PCMMD5(ctx, s.Bits, dsts...)
	switch {
	case ctx.Err() != nil:
		os.RemoveAll(dir)
		return ctx.Err()
	case err1 != nil || err2 != nil:
		os.RemoveAll(dir)
		return fail(fmt.Sprintf("cannot check the split: %v %v", err1, err2))
	case whole != joined:
		os.RemoveAll(dir)
		return fail("the split songs do not add up to the disc image; nothing was imported")
	case img.info.Format == "flac" && img.info.AudioMD5 != "" && strings.Trim(img.info.AudioMD5, "0") != "" && img.info.AudioMD5 != whole:
		os.RemoveAll(dir)
		return fail("the disc image does not match its own checksum: the file is damaged")
	}

	// Cut again (a retry, review #65): the songs go back to the items they were, keeping their plans;
	// those in the library already, or left out, are not imported again.
	type earlier struct {
		id    int64
		state string
	}
	before := map[library.SourcePiece]earlier{}
	rows, err := im.db.QueryContext(ctx, `SELECT id, state, source_piece, source_cut FROM import_items WHERE batch_id = ?
		AND source_kind = ? AND source_path = ?`, batchID, SourceSplit, img.path)
	if err != nil {
		return err
	}
	for rows.Next() {
		var e earlier
		var p library.SourcePiece
		if err := rows.Scan(&e.id, &e.state, &p.Number, &p.Cut); err != nil {
			rows.Close()
			return err
		}
		before[p] = e
	}
	rows.Close()
	tx, err := im.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := db.Now()
	kept := []any{StateDiscarded, "the corrected CUE sheet cuts it differently", now, batchID, SourceSplit, img.path}
	for i, d := range dsts {
		rel := path.Join(path.Dir(img.rel), filepath.Base(d))
		e, ok := before[outputs[i]]
		switch {
		case ok && (saved(e.state) || e.state == StateExcluded || e.state == StateDiscarded):
			os.Remove(d)
		case ok:
			if _, err := tx.ExecContext(ctx, `UPDATE import_items SET local_path = ?, rel_path = ?, state = 'pending', error = '',
				info = NULL, source_sha256 = ?, source_size = ?, updated_at = ? WHERE id = ?`, d, rel, sha, size, now, e.id); err != nil {
				return err
			}
			kept = append(kept, e.id)
		default:
			r, err := tx.ExecContext(ctx, `INSERT INTO import_items (batch_id, local_path, rel_path, state, role, temp,
				source_path, source_kind, source_sha256, source_size, source_piece, source_cut, drive_parent, fetch, updated_at)
				VALUES (?, ?, ?, 'pending', ?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				batchID, d, rel, RoleAudio, img.path, SourceSplit, sha, size, outputs[i].Number, outputs[i].Cut, img.driveParent, img.fetch, now)
			if err != nil {
				return err
			}
			id, _ := r.LastInsertId()
			kept = append(kept, id)
		}
	}
	// A song cut before by a sheet since corrected, waiting to be made again, is not one this sheet
	// cuts: it is let go of.
	if _, err := tx.ExecContext(ctx, `UPDATE import_items SET state = ?, error = ?, updated_at = ? WHERE batch_id = ? AND source_kind = ?
		AND source_path = ? AND state = 'pending' AND id NOT IN (0`+strings.Repeat(", ?", len(kept)-6)+`)`, kept...); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE import_items SET state = ?, error = ?, updated_at = ? WHERE id = ?`,
		StateSplit, fmt.Sprintf("split into %d songs by the CUE sheet", len(dsts)), now, img.id); err != nil {
		return err
	}
	return tx.Commit()
}

// convertAll turns the batch's convertible files into FLAC, but for those left for later: it returns
// them with those there is no room for yet (errLater), as all that come after the first of them, so
// that an album is made in as few parts as can be.
func (im *Importer) convertAll(ctx context.Context, batchID int64, later []int64) ([]int64, error) {
	audio, err := im.pendingAudio(ctx, batchID)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(audio, func(a, b audioItem) int { return strings.Compare(a.rel, b.rel) })
	for _, a := range audio {
		if !needsConversion(&a.info) || slices.Contains(later, a.id) {
			continue
		}
		err := errLater
		if len(later) == 0 {
			err = im.convert(ctx, batchID, a)
		}
		if err == errLater {
			later = append(later, a.id)
		} else if err != nil {
			return nil, err
		}
	}
	return later, nil
}

// afterOthers reports whether a file that could not be fetched for want of staging space has only to
// wait for the batch's songs made so far to be imported.
func (im *Importer) afterOthers(ctx context.Context, batchID, itemID int64, err error) bool {
	if !noRoom(err) {
		return false
	}
	songs, first, _ := im.ready(ctx, batchID, itemID)
	return songs && first
}

func (im *Importer) convert(ctx context.Context, batchID int64, a audioItem) error {
	fail := func(msg string) error {
		im.itemFailed(ctx, a.id, StateFailed, msg)
		return nil
	}
	if err := im.local(ctx, batchID, &a); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if im.afterOthers(ctx, batchID, a.id, err) {
			return errLater
		}
		return fail("cannot fetch it from Drive: " + err.Error())
	}
	s, err := im.FFmpeg.Probe(ctx, a.path)
	if err != nil {
		return fail("cannot read audio: " + err.Error())
	}
	if s.Float {
		im.itemFailed(ctx, a.id, StateSkipped, ffmpeg.ErrFloat.Error())
		return nil
	}
	sha, size, err := hashFile(a.path)
	if err != nil {
		return fail(err.Error())
	}
	if done, err := im.lib.SourceComplete(ctx, sha, size, []library.SourcePiece{{}}); err != nil {
		return err
	} else if done {
		im.itemFailed(ctx, a.id, StateDuplicate, "this file was converted and imported before")
		return nil
	}
	limit := ffmpeg.MaxFLAC(s, 0, size)
	release, err := im.holdOutput(ctx, batchID, a.id, limit, a.path, size)
	if err == errLater {
		return err
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fail("not enough staging space to convert it: " + err.Error())
	}
	defer release()
	dir := filepath.Join(im.workDir(batchID), "conv", strconv.FormatInt(a.id, 10))
	os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	dst := filepath.Join(dir, names.Fit(strings.TrimSuffix(filepath.Base(a.path), filepath.Ext(a.path))+".flac", 255))
	if err := im.FFmpeg.ToFLAC(ctx, a.path, dst, s, limit); err != nil {
		os.RemoveAll(dir)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fail("conversion failed: " + err.Error())
	}
	src, err1 := im.FFmpeg.PCMMD5(ctx, s.Bits, a.path)
	out, err2 := im.FFmpeg.PCMMD5(ctx, s.Bits, dst)
	if err1 != nil || err2 != nil || src != out {
		os.RemoveAll(dir)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err1 != nil || err2 != nil {
			return fail(fmt.Sprintf("cannot check the conversion: %v %v", err1, err2))
		}
		return fail("the FLAC does not decode to the same audio; the original is kept")
	}
	// The FLAC is read again by analysis; the original stays where it is.
	// A source's file converted is kept where imports go, not read from the source (ref).
	_, err = im.db.ExecContext(ctx, `UPDATE import_items SET local_path = ?, temp = 1, source_path = ?, source_kind = ?,
		source_sha256 = ?, source_size = ?, info = NULL, ref = '', updated_at = ? WHERE id = ?`,
		dst, a.path, SourceConverted, sha, size, db.Now(), a.id)
	return err
}

// sourceOf records, once a file made from a source is in the library, that the source is done.
func (im *Importer) sourceOf(ctx context.Context, it *item, assetID int64) {
	if it.sourceSHA == "" || assetID == 0 {
		return
	}
	if err := im.lib.AddSource(ctx, it.sourceSHA, it.sourceSize, assetID, it.sourceKind,
		library.SourcePiece{Number: it.sourcePiece, Cut: it.sourceCut}); err != nil {
		im.log.Warn("record import source", "item", it.id, "err", err)
	}
}

var errNoFFmpeg = errors.New("converting this format needs FFmpeg, which the server does not have")
