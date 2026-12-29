package library

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/HHim8826/kanade/server/internal/reason"
	"github.com/HHim8826/kanade/server/internal/storage"
)

// TrackInfo is all that is known of a song, for its info card: what it is and where it is filed,
// its files and how they came, how it counts for shuffling, and what was done with it.
type TrackInfo struct {
	*TrackDetail
	CreatedAt  int64        `json:"created_at"`
	UpdatedAt  int64        `json:"updated_at"`
	Files      []TrackFile  `json:"files"` // the one played first
	Works      []InfoWork   `json:"works"`
	Categories []InfoName   `json:"categories"` // of its albums
	Vocals     *TrackVocals `json:"vocals"`
	Lyrics     *InfoLyrics  `json:"lyrics,omitempty"`
	Favorite   bool         `json:"favorite"`
	Playlists  []InfoName   `json:"playlists"`
	Bookmarks  int          `json:"bookmarks"`
	Plays      int          `json:"plays"` // played through enough to count
	ListenedMS int64        `json:"listened_ms"`
	LastPlayed int64        `json:"last_played,omitempty"`
}

// TrackFile is one file of a song.
type TrackFile struct {
	AssetBrief
	SHA256   string        `json:"sha256"`
	State    string        `json:"state"`   // verified | missing | uploading
	Playing  bool          `json:"playing"` // the one played
	AddedAt  int64         `json:"added_at"`
	Path     string        `json:"path,omitempty"` // in a storage location: the path below its root
	Ref      string        `json:"-"`
	Loudness *InfoLoudness `json:"loudness,omitempty"`
	Origin   *InfoOrigin   `json:"origin,omitempty"`
}

// InfoLoudness is a file's measured loudness, or why it could not be measured.
type InfoLoudness struct {
	LUFS  *float64 `json:"lufs"`
	Peak  *float64 `json:"peak"`
	Error string   `json:"error,omitempty"`
}

// MarshalJSON puts what Error is known as beside it (D17).
func (v InfoLoudness) MarshalJSON() ([]byte, error) {
	type plain InfoLoudness
	return json.Marshal(struct {
		plain
		reason.Is
	}{plain(v), reason.For(v.Error)})
}

// InfoOrigin is the import a file came with: its kind (local, download, upload), the name of what
// was imported, when, and the file's path in it.
type InfoOrigin struct {
	Kind   string `json:"kind"`
	Source string `json:"source"`
	At     int64  `json:"at"`
	Path   string `json:"path"`
}

// InfoWork is a work the song or its album is linked with.
type InfoWork struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Use   string `json:"use,omitempty"` // the song's own link: op, ed...
	Album bool   `json:"album"`         // linked by its album
}

type InfoName struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type InfoLyrics struct {
	Source    string `json:"source"`
	Synced    bool   `json:"synced"`
	UpdatedAt int64  `json:"updated_at"`
}

// TrackInfo is song id's info card; nil when there is no such song.
func (s *Store) TrackInfo(ctx context.Context, id int64) (*TrackInfo, error) {
	d, err := s.Track(ctx, id)
	if err != nil || d == nil {
		return nil, err
	}
	in := &TrackInfo{TrackDetail: d, Files: []TrackFile{}, Works: []InfoWork{}, Categories: []InfoName{}, Playlists: []InfoName{}}
	if err := s.db.QueryRowContext(ctx, `SELECT created_at, updated_at FROM tracks WHERE id = ?`, id).Scan(&in.CreatedAt, &in.UpdatedAt); err != nil {
		return nil, err
	}
	if in.Files, err = s.trackFiles(ctx, id, d.Asset.ID); err != nil {
		return nil, err
	}
	if in.Vocals, err = s.TrackVocals(ctx, id); err != nil {
		return nil, err
	}
	if err := collect(ctx, s.db, &in.Works, func(r *sql.Rows) (InfoWork, error) {
		var w InfoWork
		return w, r.Scan(&w.ID, &w.Name, &w.Use, &w.Album)
	}, `SELECT w.id, coalesce(nullif(w.name_cn, ''), w.name), max(coalesce(tw.use, '')), min(tw.work_id IS NULL) FROM works w
		LEFT JOIN track_works tw ON tw.work_id = w.id AND tw.track_id = ?1
		WHERE tw.track_id IS NOT NULL OR w.id IN (SELECT aw.work_id FROM album_works aw JOIN album_entries e ON e.album_id = aw.album_id WHERE e.track_id = ?1)
		GROUP BY w.id ORDER BY 4, 2`, id); err != nil {
		return nil, err
	}
	if err := collect(ctx, s.db, &in.Categories, scanName, `SELECT DISTINCT c.id, c.name FROM categories c
		JOIN album_categories ac ON ac.category_id = c.id JOIN album_entries e ON e.album_id = ac.album_id
		WHERE e.track_id = ? ORDER BY c.name`, id); err != nil {
		return nil, err
	}
	if err := collect(ctx, s.db, &in.Playlists, scanName, `SELECT DISTINCT p.id, p.name FROM playlists p
		JOIN playlist_items i ON i.playlist_id = p.id WHERE i.track_id = ? ORDER BY p.name`, id); err != nil {
		return nil, err
	}
	var l InfoLyrics
	switch err := s.db.QueryRowContext(ctx, `SELECT source, synced, updated_at FROM lyrics WHERE track_id = ?`, id).Scan(&l.Source, &l.Synced, &l.UpdatedAt); {
	case err == nil:
		in.Lyrics = &l
	case err != sql.ErrNoRows:
		return nil, err
	}
	var last sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM favorite_tracks WHERE track_id = ?1),
		(SELECT count(*) FROM bookmarks WHERE track_id = ?1),
		(SELECT count(*) FROM plays WHERE track_id = ?1 AND counted = 1),
		(SELECT coalesce(sum(listened_ms), 0) FROM plays WHERE track_id = ?1),
		(SELECT max(started_at) FROM plays WHERE track_id = ?1)`, id).
		Scan(&in.Favorite, &in.Bookmarks, &in.Plays, &in.ListenedMS, &last); err != nil {
		return nil, err
	}
	in.LastPlayed = last.Int64
	return in, nil
}

// trackFiles is song id's files, the one played (playing) first, with their loudness and the import
// they came with.
func (s *Store) trackFiles(ctx context.Context, id, playing int64) ([]TrackFile, error) {
	files := []TrackFile{}
	if err := collect(ctx, s.db, &files, func(r *sql.Rows) (TrackFile, error) {
		var f TrackFile
		var lufs, peak sql.NullFloat64
		var lerr sql.NullString
		var ok bool
		var o InfoOrigin
		var okOrigin bool
		err := r.Scan(append(f.AssetBrief.dest(), &f.SHA256, &f.State, &f.AddedAt, &f.Ref, &ok, &lufs, &peak, &lerr,
			&okOrigin, &o.Kind, &o.Source, &o.At, &o.Path)...)
		if ok {
			f.Loudness = &InfoLoudness{Error: lerr.String}
			if lufs.Valid {
				f.Loudness.LUFS, f.Loudness.Peak = &lufs.Float64, &peak.Float64
			}
		}
		if okOrigin {
			f.Origin = &o
		}
		f.Playing = f.ID == playing
		return f, err
	}, `SELECT `+briefCols+`, a.sha256, a.state, a.created_at, coalesce(a.file_ref, ''),
			l.asset_id IS NOT NULL, l.lufs, l.peak, l.error,
			b.id IS NOT NULL, coalesce(b.kind, ''), coalesce(b.source, ''), coalesce(b.created_at, 0), coalesce(i.rel_path, '')
		FROM track_assets ta JOIN assets a ON a.id = ta.asset_id
		LEFT JOIN loudness l ON l.asset_id = a.id
		-- the import that put the file in the library: the last that published it, not one that
		-- found the library had it already (review #301)
		LEFT JOIN import_items i ON i.id = (SELECT max(x.id) FROM import_items x WHERE x.asset_id = a.id AND x.state = 'published')
		LEFT JOIN import_batches b ON b.id = i.batch_id
		WHERE ta.track_id = ? ORDER BY a.id != ?, a.id`, id, playing); err != nil {
		return nil, err
	}
	for i := range files {
		if _, store, key, ok := storage.Parse(files[i].Ref); ok {
			files[i].Path = key
			s.db.QueryRowContext(ctx, `SELECT path FROM source_files WHERE store_id = ? AND key = ?`, store, key).Scan(&files[i].Path)
		}
	}
	return files, nil
}

func scanName(r *sql.Rows) (InfoName, error) {
	var n InfoName
	return n, r.Scan(&n.ID, &n.Name)
}

// collect appends what scan makes of each row of query to list.
func collect[T any](ctx context.Context, db *sql.DB, list *[]T, scan func(*sql.Rows) (T, error), query string, args ...any) error {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return err
		}
		*list = append(*list, v)
	}
	return rows.Err()
}
