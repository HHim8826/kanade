package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/reason"
)

// Vocals: whether a song has a singing voice, for shuffling and smart playlists. A song is, in this
// order: what the user said of it; instrumental, or an a cappella, when its title or version note
// says so (Variant); as the models scored the file it plays: talk (a drama or a talk not marked as one) when enough of
// it sounds like talk; else by its voice score (from 0 to 1): sung from the upper threshold up,
// instrumental below the lower one; between them, where the model is not sure, sung when an album of
// it has an instrumental of it (the same title, TitleKey) or it has lyrics; if set (Album), as most
// of the songs of its albums told apart; else not sure. Or not known (not analyzed yet).
const (
	VocalsYes     = "yes"   // sung
	VocalsNo      = "no"    // instrumental
	VocalsMaybe   = "maybe" // the model is not sure
	VocalsTalk    = "talk"  // talking, not singing: a drama or a talk among the music
	VocalsUnknown = ""      // not analyzed
	// VocalsAcappella is an a cappella: the voice alone, of music, not sung for shuffling (Leo,
	// 2026-12-12); rap a cappellas sound like talk to the model, so it goes by the title (Variant).
	VocalsAcappella = "acappella"
)

// Why a song is what it is (TrackVocals.By).
const (
	VocalsByUser   = "user"   // the user said so
	VocalsByTitle  = "title"  // its title or version note says it is an instrumental, or an a cappella
	VocalsByModel  = "model"  // the model's scores, by the thresholds
	VocalsByTwin   = "twin"   // the model is not sure; an album of it has its instrumental
	VocalsByLyrics = "lyrics" // the model is not sure; it has lyrics
	VocalsByAlbum  = "album"  // the model is not sure; most songs of its albums are this
)

// VocalThresholds are the scores from which a song counts as sung (Hi) and below which as
// instrumental (Lo), and the share of it sounding like talk from which it is talk (Talk); and
// whether a song the model is not sure of goes with most of its album (Album). A file EarlierModel
// scored (the voice model before), until scored again, goes by Earlier's cuts instead of Lo and Hi.
type VocalThresholds struct {
	Lo           float64   `json:"lo"`
	Hi           float64   `json:"hi"`
	Talk         float64   `json:"talk"`
	Album        bool      `json:"album"`
	EarlierModel string    `json:"-"`
	Earlier      VocalCuts `json:"-"`
}

// VocalCuts are a model's thresholds of a voice score.
type VocalCuts struct{ Lo, Hi float64 }

// DefaultVocalThresholds are for YAMNet's 90th percentile: one cut, so no song is left not sure
// by the model; on the 842 songs compared (the title, lyrics or an instrumental told them) none of
// the two errors was more often than with Discogs-EffNet's mean between 0.3 and 0.6
// (EarlierVocalCuts), which left 196 not sure. A wider band is for the settings.
var DefaultVocalThresholds = VocalThresholds{Lo: 0.92, Hi: 0.92, Talk: 0.1}

// EarlierVocalCuts were the thresholds of the model before (Discogs-EffNet's mean).
var EarlierVocalCuts = VocalCuts{Lo: 0.3, Hi: 0.6}

func (c VocalCuts) Valid() bool { return c.Lo >= 0 && c.Hi <= 1 && c.Lo <= c.Hi }

func (t VocalThresholds) Valid() bool {
	return VocalCuts{t.Lo, t.Hi}.Valid() && t.Talk > 0 && t.Talk <= 1
}

var vocalThresholds atomic.Pointer[VocalThresholds]

// SetVocalThresholds sets the thresholds the library's queries use (the settings').
func SetVocalThresholds(t VocalThresholds) { vocalThresholds.Store(&t) }

func currentThresholds() VocalThresholds {
	if t := vocalThresholds.Load(); t != nil {
		return *t
	}
	return DefaultVocalThresholds
}

// fileSQL is the file song u plays: its first verified one, as trackFrom picks.
func fileSQL(u string) string {
	return `(SELECT ta.asset_id FROM track_assets ta JOIN assets x ON x.id = ta.asset_id
	WHERE ta.track_id = ` + u + `.id AND x.state = 'verified' ORDER BY ta.asset_id LIMIT 1)`
}

// trackFileSQL is the file song t plays.
var trackFileSQL = fileSQL("t")

// AlbumMajority is how many songs of a song's albums must be told apart, and which share of them
// alike, for a song the model is not sure of to go with them (VocalThresholds.Album).
const (
	albumMajorityFrom  = 4
	albumMajorityShare = 0.8
)

// vocalsSQL is what song t is (VocalsYes...), with the arguments it takes; with by, also why, as
// "class:reason" (VocalsByUser...).
//
// What a song not sure of goes by is worked out once a query, for every song at once, not again for
// each song (review #298): the songs with an instrumental of them on an album (twins), and those of
// a single album whose other songs are mostly sung or mostly instrumental (votes). A song of several
// albums goes by the songs of all of them, each once, asked for it alone (few are). Asked for some
// songs only (of: one, an album's, those chosen), only their albums are worked out (review #308).
func vocalsSQL(by bool, of ...int64) (string, []any) {
	t := currentThresholds()
	is := func(class, reason string) string {
		if by {
			return "'" + class + ":" + reason + "'"
		}
		return "'" + class + "'"
	}
	user, unknown := "t.vocals", "''"
	if by {
		user, unknown = "t.vocals || ':"+VocalsByUser+"'", "':'"
	}
	// cut is the threshold file f's voice score goes by, and cuts the arguments of a talk threshold
	// and two cuts: a file the voice model before scored (until all are scored again) goes by its own.
	cut := func(string) string { return "?" }
	cuts := func() []any { return []any{t.Talk, t.Hi, t.Lo} }
	if t.EarlierModel != "" {
		cut = func(f string) string { return `(CASE WHEN ` + f + `.model = ? THEN ? ELSE ? END)` }
		cuts = func() []any {
			return []any{t.Talk, t.EarlierModel, t.Earlier.Hi, t.Hi, t.EarlierModel, t.Earlier.Lo, t.Lo}
		}
	}
	args := cuts()
	// told is what song u is by the user or the model's scores alone: yes, no, talk or NULL.
	told := `CASE WHEN u.vocals != '' THEN u.vocals ELSE (SELECT CASE WHEN w.talk >= ? THEN 'talk'
		WHEN w.voice >= ` + cut("w") + ` THEN 'yes' WHEN w.voice < ` + cut("w") + ` THEN 'no' END
		FROM vocals w WHERE w.asset_id = ` + fileSQL("u") + ` AND w.voice IS NOT NULL) END`
	notSure := is(VocalsMaybe, VocalsByModel)
	songs, albums := "", "" // all of them
	if len(of) > 0 {
		songs = ` AND track_id IN (` + idList(of) + `)`
		albums = ` AND e.album_id IN (SELECT album_id FROM album_entries WHERE track_id IN (` + idList(of) + `))`
	}
	if t.Album {
		from := strconv.Itoa(albumMajorityFrom)
		share := strconv.FormatFloat(albumMajorityShare, 'f', -1, 64)
		// The songs of a single album, and what most of its other songs are: songs of music but
		// instrumentals by their titles, each once, told apart. The song itself is not among them:
		// it is not sure (else this is not asked).
		votes := func(class string) string {
			return `t.id IN (SELECT o.track_id FROM (SELECT track_id, min(album_id) AS album_id FROM album_entries WHERE 1` + songs + `
				GROUP BY track_id HAVING count(DISTINCT album_id) = 1) o
				JOIN (SELECT album_id, sum(c = 'yes') AS yes, sum(c = 'no') AS no FROM (SELECT DISTINCT e.album_id, u.id, ` + told + ` AS c
						FROM album_entries e JOIN tracks u ON u.id = e.track_id WHERE u.kind = 'music' AND u.variant NOT IN ('instrumental', 'acappella')` + albums + `)
					WHERE c IN ('yes', 'no') GROUP BY album_id) v ON v.album_id = o.album_id
				WHERE v.yes + v.no >= ` + from + ` AND v.` + class + ` >= ` + share + ` * (v.yes + v.no))`
		}
		// a song of several albums: the songs of them all but itself, each once
		several := `(SELECT CASE WHEN count(*) >= ` + from + ` THEN CASE
				WHEN sum(c = 'yes') >= ` + share + ` * count(*) THEN 'yes'
				WHEN sum(c = 'no') >= ` + share + ` * count(*) THEN 'no' END END
			FROM (SELECT DISTINCT u.id, ` + told + ` AS c
				FROM album_entries e JOIN album_entries f ON f.album_id = e.album_id AND f.track_id != e.track_id
				JOIN tracks u ON u.id = f.track_id
				WHERE e.track_id = t.id AND u.kind = 'music' AND u.variant NOT IN ('instrumental', 'acappella'))
			WHERE c IN ('yes', 'no'))`
		album := `CASE WHEN ` + votes("yes") + ` THEN 'yes' WHEN ` + votes("no") + ` THEN 'no'
			WHEN (SELECT count(DISTINCT album_id) FROM album_entries WHERE track_id = t.id) > 1 THEN ` + several + ` END`
		if by {
			album = `(` + album + `) || ':` + VocalsByAlbum + `'`
		}
		notSure = `coalesce(` + album + `, ` + notSure + `)`
		for range 3 { // told in votes twice, in several once
			args = append(args, cuts()...)
		}
	}
	// The songs with an instrumental of them (the same title) on an album, from the instrumentals; of
	// some songs, from those songs.
	twins := `t.id IN (SELECT e.track_id FROM tracks u CROSS JOIN album_entries f CROSS JOIN album_entries e
		CROSS JOIN tracks x WHERE u.variant = 'instrumental' AND u.title_key != '' AND f.track_id = u.id
		AND e.album_id = f.album_id AND e.track_id != u.id AND x.id = e.track_id AND x.title_key = u.title_key)`
	if len(of) > 0 {
		twins = `t.id IN (SELECT e.track_id FROM album_entries e CROSS JOIN tracks x CROSS JOIN album_entries f CROSS JOIN tracks u
			WHERE e.track_id IN (` + idList(of) + `) AND x.id = e.track_id AND x.title_key != '' AND f.album_id = e.album_id
			AND f.track_id != e.track_id AND u.id = f.track_id AND u.variant = 'instrumental' AND u.title_key = x.title_key)`
	}
	q := `(CASE WHEN t.vocals != '' THEN ` + user + ` WHEN t.variant = 'instrumental' THEN ` + is(VocalsNo, VocalsByTitle) + `
	WHEN t.variant = 'acappella' THEN ` + is(VocalsAcappella, VocalsByTitle) + `
	ELSE coalesce((SELECT CASE WHEN v.talk >= ? THEN ` + is(VocalsTalk, VocalsByModel) + `
		WHEN v.voice >= ` + cut("v") + ` THEN ` + is(VocalsYes, VocalsByModel) + ` WHEN v.voice < ` + cut("v") + ` THEN ` + is(VocalsNo, VocalsByModel) + `
		WHEN t.title_key != '' AND ` + twins + ` THEN ` + is(VocalsYes, VocalsByTwin) + `
		WHEN EXISTS (SELECT 1 FROM lyrics l WHERE l.track_id = t.id) THEN ` + is(VocalsYes, VocalsByLyrics) + `
		ELSE ` + notSure + ` END
		FROM vocals v WHERE v.asset_id = ` + trackFileSQL + ` AND v.voice IS NOT NULL), ` + unknown + `) END)`
	return q, args
}

// ValidVocals reports whether v names a class (VocalsYes, VocalsNo, VocalsMaybe, VocalsTalk,
// VocalsAcappella, VocalsUnknown).
func ValidVocals(v string) bool {
	return v == VocalsYes || v == VocalsNo || v == VocalsMaybe || v == VocalsTalk || v == VocalsAcappella || v == VocalsUnknown
}

// settable reports whether v is what a user can say a song is (or "", leaving it to the title and
// the model).
func settable(v string) bool {
	return v == VocalsYes || v == VocalsNo || v == VocalsTalk || v == VocalsAcappella || v == ""
}

// VocalScore is what the models made of a file: its probability of a voice (YAMNet's 90th
// percentile over its patches; the mean, by the model before), the share of its patches more likely
// with one, its mean probability of talk and the share of its patches sounding like talk.
type VocalScore struct {
	Voice, Share, Speech, Talk float64
}

// SetVocals records a file's score from the model.
func (s *Store) SetVocals(ctx context.Context, assetID int64, sc VocalScore, model string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO vocals (asset_id, voice, share, speech, talk, model, error, analyzed_at)
		VALUES (?, ?, ?, ?, ?, ?, '', ?)
		ON CONFLICT (asset_id) DO UPDATE SET voice = excluded.voice, share = excluded.share, speech = excluded.speech,
		talk = excluded.talk, model = excluded.model, error = '', analyzed_at = excluded.analyzed_at`,
		assetID, sc.Voice, sc.Share, sc.Speech, sc.Talk, model, db.Now())
	return err
}

// VocalsFailed records why a file could not be analyzed, keeping a score it had, and the model that
// made it: the score goes by that model's thresholds, and the file is tried again.
func (s *Store) VocalsFailed(ctx context.Context, assetID int64, reason, model string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO vocals (asset_id, voice, share, model, error, analyzed_at) VALUES (?, NULL, NULL, ?, ?, ?)
		ON CONFLICT (asset_id) DO UPDATE SET model = CASE WHEN vocals.voice IS NULL THEN excluded.model ELSE vocals.model END,
		error = excluded.error, analyzed_at = excluded.analyzed_at`,
		assetID, model, reason, db.Now())
	return err
}

// VocalsKnown reports whether a file was analyzed by model (or could not be).
func (s *Store) VocalsKnown(ctx context.Context, assetID int64, model string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM vocals WHERE asset_id = ? AND model = ?`, assetID, model).Scan(&n)
	return n > 0, err
}

// ToAnalyze is a file still to be analyzed.
type ToAnalyze struct {
	Unmeasured
	DurationMS int64
}

// unanalyzedSQL picks the files songs of music play that a model (the argument) has not analyzed,
// or with failed, could not either: what a scan analyzes (Unanalyzed) and counts as left
// (VocalCounts.Pending).
func unanalyzedSQL(failed bool) string {
	cond := `(v.asset_id IS NULL OR v.model != ?)`
	if failed {
		cond = `(v.asset_id IS NULL OR v.model != ? OR v.voice IS NULL)`
	}
	return `FROM assets a LEFT JOIN vocals v ON v.asset_id = a.id
		WHERE a.state = 'verified' AND a.file_ref IS NOT NULL AND ` + cond + `
		AND EXISTS (SELECT 1 FROM track_assets ta JOIN tracks t ON t.id = ta.track_id WHERE ta.asset_id = a.id AND t.kind = 'music')`
}

// Unanalyzed lists the files songs of music play that model has not analyzed (with failed, also
// those it could not), at most limit, after the asset after.
func (s *Store) Unanalyzed(ctx context.Context, after int64, limit int, failed bool, model string) ([]ToAnalyze, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, a.file_ref, a.sha256, a.format, a.size, a.duration_ms `+unanalyzedSQL(failed)+`
		AND a.id > ? ORDER BY a.id LIMIT ?`, model, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ToAnalyze
	for rows.Next() {
		var u ToAnalyze
		if err := rows.Scan(&u.AssetID, &u.Ref, &u.SHA256, &u.Format, &u.Size, &u.DurationMS); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// VocalCounts is how the songs of music are told apart now.
type VocalCounts struct {
	Yes       int `json:"yes"`
	No        int `json:"no"`
	Maybe     int `json:"maybe"`
	Talk      int `json:"talk"` // sounding like talk though marked as music
	Acappella int `json:"acappella"`
	Unknown   int `json:"unknown"`
	Set       int `json:"set"`    // by the user
	Failed    int `json:"failed"` // files the model could not analyze
	// Pending is the files a scan analyzes (Unanalyzed): of songs not analyzed, and of songs the model
	// before analyzed, which go by its scores until then (review #310).
	Pending int `json:"pending"`
}

func (s *Store) VocalCounts(ctx context.Context, model string) (VocalCounts, error) {
	var c VocalCounts
	class, args := vocalsSQL(false)
	rows, err := s.db.QueryContext(ctx, `SELECT `+class+`, count(*), sum(t.vocals != '') FROM tracks t
		WHERE t.kind = 'music' AND EXISTS (SELECT 1 FROM track_assets ta JOIN assets a ON a.id = ta.asset_id
			WHERE ta.track_id = t.id AND a.state = 'verified') GROUP BY 1`, args...)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var class string
		var n, set int
		if err := rows.Scan(&class, &n, &set); err != nil {
			return c, err
		}
		c.Set += set
		switch class {
		case VocalsYes:
			c.Yes += n
		case VocalsNo:
			c.No += n
		case VocalsMaybe:
			c.Maybe += n
		case VocalsTalk:
			c.Talk += n
		case VocalsAcappella:
			c.Acappella += n
		default:
			c.Unknown += n
		}
	}
	if err := rows.Err(); err != nil {
		return c, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM vocals WHERE voice IS NULL AND model = ?`, model).Scan(&c.Failed); err != nil {
		return c, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT count(*) `+unanalyzedSQL(false), model).Scan(&c.Pending)
	return c, err
}

// TrackVocals is what is known of a song's voice.
type TrackVocals struct {
	Class   string   `json:"class"`           // VocalsYes...: as it counts now
	By      string   `json:"by"`              // why (VocalsByUser...); "" when not known
	Set     string   `json:"set"`             // what the user said: '', yes, no, talk or acappella
	Variant string   `json:"variant"`         // instrumental | short | acappella, from the title
	Voice   *float64 `json:"voice,omitempty"` // the model's score of the file it plays
	Share   *float64 `json:"share,omitempty"`
	Speech  *float64 `json:"speech,omitempty"`
	Talk    *float64 `json:"talk,omitempty"`    // the share of it sounding like talk
	Error   string   `json:"error,omitempty"`   // why the model could not tell
	Earlier bool     `json:"earlier,omitempty"` // the voice score is the voice model before's (not analyzed again yet)
	Kind    string   `json:"kind"`
}

// MarshalJSON puts what Error is known as beside it (D17).
func (v TrackVocals) MarshalJSON() ([]byte, error) {
	type plain TrackVocals
	return json.Marshal(struct {
		plain
		reason.Is
	}{plain(v), reason.For(v.Error)})
}

func (s *Store) TrackVocals(ctx context.Context, trackID int64) (*TrackVocals, error) {
	var v TrackVocals
	var voice, share, speech, talk sql.NullFloat64
	var errText, model sql.NullString
	class, args := vocalsSQL(true, trackID)
	var told string
	err := s.db.QueryRowContext(ctx, `SELECT `+class+`, t.vocals, t.variant, t.kind, v.voice, v.share, v.speech, v.talk, v.error, v.model
		FROM tracks t LEFT JOIN vocals v ON v.asset_id = `+trackFileSQL+` WHERE t.id = ?`, append(args, trackID)...).
		Scan(&told, &v.Set, &v.Variant, &v.Kind, &voice, &share, &speech, &talk, &errText, &model)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v.Class, v.By, _ = strings.Cut(told, ":")
	if voice.Valid {
		v.Voice, v.Share = &voice.Float64, &share.Float64
		m := currentThresholds().EarlierModel
		v.Earlier = m != "" && model.String == m
		if speech.Valid && talk.Valid {
			v.Speech, v.Talk = &speech.Float64, &talk.Float64
		}
	}
	v.Error = errText.String
	return &v, nil
}

// SetTrackVocals says a song is sung (VocalsYes), instrumental (VocalsNo), talk (VocalsTalk) or an
// a cappella (VocalsAcappella), or leaves it to the title and the model again (”). False when there
// is no such song.
func (s *Store) SetTrackVocals(ctx context.Context, trackID int64, v string) (bool, error) {
	if !settable(v) {
		return false, invalid("vocals is yes, no, talk, acappella or empty")
	}
	res, err := s.db.ExecContext(ctx, `UPDATE tracks SET vocals = ? WHERE id = ?`, v, trackID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// maxVocalsBatch is the most songs said sung or instrumental at once (an album, or those chosen).
const maxVocalsBatch = 5000

// TracksVocalCounts is how songs ids of music are told apart now (an album's, or those chosen).
func (s *Store) TracksVocalCounts(ctx context.Context, ids []int64) (VocalCounts, error) {
	var c VocalCounts
	if len(ids) == 0 || len(ids) > maxVocalsBatch {
		return c, invalid("from 1 to %d songs", maxVocalsBatch)
	}
	class, args := vocalsSQL(false, ids...)
	rows, err := s.db.QueryContext(ctx, `SELECT `+class+`, count(*), sum(t.vocals != '') FROM tracks t
		WHERE t.kind = 'music' AND t.id IN (`+idList(ids)+`) GROUP BY 1`, args...)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var class string
		var n, set int
		if err := rows.Scan(&class, &n, &set); err != nil {
			return c, err
		}
		c.Set += set
		switch class {
		case VocalsYes:
			c.Yes += n
		case VocalsNo:
			c.No += n
		case VocalsMaybe:
			c.Maybe += n
		case VocalsTalk:
			c.Talk += n
		case VocalsAcappella:
			c.Acappella += n
		default:
			c.Unknown += n
		}
	}
	return c, rows.Err()
}

// SetTracksVocals says songs ids of music are sung, instrumental, talk or a cappellas, or leaves
// them to their titles and the model again (as SetTrackVocals); with onlyNotSure, only those the model is not
// sure of now. It reports how many it changed.
func (s *Store) SetTracksVocals(ctx context.Context, ids []int64, v string, onlyNotSure bool) (int, error) {
	if !settable(v) {
		return 0, invalid("vocals is yes, no, talk, acappella or empty")
	}
	if len(ids) == 0 || len(ids) > maxVocalsBatch {
		return 0, invalid("from 1 to %d songs", maxVocalsBatch)
	}
	list := `(` + idList(ids) + `)`
	args := []any{v}
	q := `UPDATE tracks SET vocals = ? WHERE kind = 'music' AND id IN ` + list
	if onlyNotSure {
		class, cargs := vocalsSQL(false, ids...)
		q += ` AND id IN (SELECT t.id FROM tracks t WHERE t.id IN ` + list + ` AND ` + class + ` = 'maybe')`
		args = append(args, cargs...)
	}
	res, err := s.db.ExecContext(ctx, q+` AND vocals != ?`, append(args, v)...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
