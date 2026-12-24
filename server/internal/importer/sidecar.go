package importer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/HHim8826/kanade/server/internal/storage"
)

const maxSidecar = 16 << 20

// processSidecar keeps a CUE sheet or rip log in Drive under sidecars/, attached to the album
// imported from the same folder (decision D2 §5). It runs after the batch's audio.
func (im *Importer) processSidecar(ctx context.Context, it *item) (outcome, error) {
	var out outcome
	f, err := os.Open(it.path)
	if err != nil {
		return out, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return out, err
	}
	if st.Size() > maxSidecar {
		f.Close()
		out.state, out.msg = StateSkipped, "larger than 16 MB: not a CUE sheet or rip log"
		return out, nil
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	f.Close()
	if err != nil {
		return out, err
	}
	out.sha = hex.EncodeToString(h.Sum(nil))

	albumID, _, err := im.collectionAlbum(ctx, it.batchID)
	if err == nil && albumID == 0 {
		albumID, err = im.folderAlbum(ctx, it.batchID, albumRoot(path.Dir(it.rel)))
	}
	if err == nil && albumID != 0 {
		albumID, _, err = im.lib.AlbumNow(ctx, albumID)
	}
	if err != nil {
		return out, err
	}
	if albumID == 0 {
		out.state, out.msg = StateSkipped, "no album was imported from this folder"
		return out, nil
	}
	if c, err := im.lib.FindSidecar(ctx, albumID, out.sha, st.Size()); err != nil || c != nil {
		out.state = StateDuplicate
		return out, err
	}
	album, err := im.lib.Album(ctx, albumID)
	if err != nil {
		return out, err
	}
	if album == nil {
		return out, errors.New("the album is gone")
	}
	dir := HomeDir("sidecar", album.AlbumArtist, album.Title, "")
	name := filepath.Base(it.path)
	kind := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	var ref string
	switch df, ok := im.df(); {
	case it.ref != "": // in a source (#99): kept where it is
		ref = it.ref
	case ok && it.driveID != "": // from the Drive inbox: move it, do not upload a copy
		parent, err := im.drive.Folder(ctx, dir)
		if err != nil {
			return out, err
		}
		if err := df.Move(ctx, it.driveID, parent, []string{it.driveParent}); err != nil {
			return out, err
		}
		ref = it.driveID
	default:
		if err := im.keep(ctx, 0, storage.PutFile{Path: it.path, Dir: dir, Name: name, MIME: "text/plain",
			Size: st.Size(), SHA256: out.sha, Sessions: &memSessions{}}, func(ref string, since int64) error {
			_, err := im.lib.KeepSidecar(ctx, albumID, name, kind, out.sha, st.Size(), ref, since)
			return err
		}); err != nil {
			return out, err
		}
		out.state = StatePublished
		return out, nil
	}
	if _, err := im.lib.AddSidecar(ctx, albumID, name, kind, out.sha, st.Size(), ref); err != nil {
		return out, err
	}
	out.state = StatePublished
	return out, nil
}
