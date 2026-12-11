package library

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"

	"github.com/HHim8826/kanade/server/internal/db"
)

// Vocals: whether a song has a singing voice, for shuffling and smart playlists. A song is, in this
// order: what the user said of it; instrumental when its title or version note says so (Variant);
// as the models scored the file it plays: talk (a drama or a talk not marked as one) when enough of
// it sounds like talk; else by its voice score (from 0 to 1): sung from the upper threshold up,
// instrumental below the lower one, not sure between; or not known (not analyzed yet).
const (
	VocalsYes     = "yes"   // sung
	VocalsNo      = "no"    // instrumental
	VocalsMaybe   = "maybe" // the model is not sure
	VocalsTalk    = "talk"  // talking, not singing: a drama or a talk among the music
	VocalsUnknown = ""      // not analyzed
)

// VocalThresholds are the scores from which a song counts as sung (Hi) and below which as
// instrumental (Lo), and the share of it sounding like talk from which it is talk (Talk).
type VocalThresholds struct {
	Lo   float64 `json:"lo"`
	Hi   float64 `json:"hi"`
	Talk float64 `json:"talk"`
}

var DefaultVocalThresholds = VocalThresholds{Lo: 0.3, Hi: 0.6, Talk: 0.1}

func (t VocalThresholds) Valid() bool {
	return t.Lo >= 0 && t.Hi <= 1 && t.Lo <= t.Hi && t.Talk > 0 && t.Talk <= 1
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

// trackFileSQL is the file a song t plays: its first verified one, as trackFrom picks.
const trackFileSQL = `(SELECT ta.asset_id FROM track_assets ta JOIN assets x ON x.id = ta.asset_id
	WHERE ta.track_id = t.id AND x.state = 'verified' ORDER BY ta.asset_id LIMIT 1)`

// vocalsSQL is what song t is (VocalsYes...), taking the thresholds' Talk, Hi and Lo as arguments
// (vocalArgs).
const vocalsSQL = `(CASE WHEN t.vocals != '' THEN t.vocals WHEN t.variant = 'instrumental' THEN 'no'
	ELSE coalesce((SELECT CASE WHEN v.talk >= ? THEN 'talk' WHEN v.voice >= ? THEN 'yes' WHEN v.voice < ? THEN 'no' ELSE 'maybe' END
		FROM vocals v WHERE v.asset_id = ` + trackFileSQL + ` AND v.voice IS NOT NULL), '') END)`

func vocalArgs() []any {
	t := currentThresholds()
	return []any{t.Talk, t.Hi, t.Lo}
}

// ValidVocals reports whether v names a class (VocalsYes, VocalsNo, VocalsMaybe, VocalsTalk,
// VocalsUnknown).
func ValidVocals(v string) bool {
	return v == VocalsYes || v == VocalsNo || v == VocalsMaybe || v == VocalsTalk || v == VocalsUnknown
}

// VocalScore is what the models made of a file: its mean probability of a voice, the share of its
// patches more likely with one, its mean probability of talk and the share of its patches sounding
// like talk.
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

// VocalsFailed records why a file could not be analyzed, keeping a score it had.
func (s *Store) VocalsFailed(ctx context.Context, assetID int64, reason, model string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO vocals (asset_id, voice, share, model, error, analyzed_at) VALUES (?, NULL, NULL, ?, ?, ?)
		ON CONFLICT (asset_id) DO UPDATE SET model = excluded.model, error = excluded.error, analyzed_at = excluded.analyzed_at`,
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

// Unanalyzed lists the files songs of music play that model has not analyzed (with failed, also
// those it could not), at most limit, after the asset after.
func (s *Store) Unanalyzed(ctx context.Context, after int64, limit int, failed bool, model string) ([]ToAnalyze, error) {
	cond := `(v.asset_id IS NULL OR v.model != ?)`
	if failed {
		cond = `(v.asset_id IS NULL OR v.model != ? OR v.voice IS NULL)`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, a.file_ref, a.sha256, a.format, a.size, a.duration_ms FROM assets a
		LEFT JOIN vocals v ON v.asset_id = a.id
		WHERE a.state = 'verified' AND a.file_ref IS NOT NULL AND a.id > ? AND `+cond+`
		AND EXISTS (SELECT 1 FROM track_assets ta JOIN tracks t ON t.id = ta.track_id WHERE ta.asset_id = a.id AND t.kind = 'music')
		ORDER BY a.id LIMIT ?`, after, model, limit)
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
	Yes     int `json:"yes"`
	No      int `json:"no"`
	Maybe   int `json:"maybe"`
	Talk    int `json:"talk"` // sounding like talk though marked as music
	Unknown int `json:"unknown"`
	Set     int `json:"set"`    // by the user
	Failed  int `json:"failed"` // files the model could not analyze
}

func (s *Store) VocalCounts(ctx context.Context, model string) (VocalCounts, error) {
	var c VocalCounts
	rows, err := s.db.QueryContext(ctx, `SELECT `+vocalsSQL+`, count(*), sum(t.vocals != '') FROM tracks t
		WHERE t.kind = 'music' AND EXISTS (SELECT 1 FROM track_assets ta JOIN assets a ON a.id = ta.asset_id
			WHERE ta.track_id = t.id AND a.state = 'verified') GROUP BY 1`, vocalArgs()...)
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
		default:
			c.Unknown += n
		}
	}
	if err := rows.Err(); err != nil {
		return c, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM vocals WHERE voice IS NULL AND model = ?`, model).Scan(&c.Failed)
	return c, err
}

// TrackVocals is what is known of a song's voice.
type TrackVocals struct {
	Class   string   `json:"class"`           // VocalsYes...: as it counts now
	Set     string   `json:"set"`             // what the user said: '', yes, no or talk
	Variant string   `json:"variant"`         // instrumental | short, from the title
	Voice   *float64 `json:"voice,omitempty"` // the model's score of the file it plays
	Share   *float64 `json:"share,omitempty"`
	Speech  *float64 `json:"speech,omitempty"`
	Talk    *float64 `json:"talk,omitempty"`  // the share of it sounding like talk
	Error   string   `json:"error,omitempty"` // why the model could not tell
	Kind    string   `json:"kind"`
}

func (s *Store) TrackVocals(ctx context.Context, trackID int64) (*TrackVocals, error) {
	var v TrackVocals
	var voice, share, speech, talk sql.NullFloat64
	var errText sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT `+vocalsSQL+`, t.vocals, t.variant, t.kind, v.voice, v.share, v.speech, v.talk, v.error
		FROM tracks t LEFT JOIN vocals v ON v.asset_id = `+trackFileSQL+` WHERE t.id = ?`, append(vocalArgs(), trackID)...).
		Scan(&v.Class, &v.Set, &v.Variant, &v.Kind, &voice, &share, &speech, &talk, &errText)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if voice.Valid {
		v.Voice, v.Share = &voice.Float64, &share.Float64
		if speech.Valid && talk.Valid {
			v.Speech, v.Talk = &speech.Float64, &talk.Float64
		}
	}
	v.Error = errText.String
	return &v, nil
}

// SetTrackVocals says a song is sung (VocalsYes), instrumental (VocalsNo) or talk (VocalsTalk), or
// leaves it to the title and the model again (”). False when there is no such song.
func (s *Store) SetTrackVocals(ctx context.Context, trackID int64, v string) (bool, error) {
	if v != VocalsYes && v != VocalsNo && v != VocalsTalk && v != "" {
		return false, invalid("vocals is yes, no, talk or empty")
	}
	res, err := s.db.ExecContext(ctx, `UPDATE tracks SET vocals = ? WHERE id = ?`, v, trackID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
