package library

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Variants: a song that is another's instrumental, or a shortened one (TV size), as its title or
// version note says. Many albums of anime songs end with them; shuffling can leave them out. Or its
// a cappella (the voice alone): a song of music, shuffled as any, but not sung for the vocals (Leo,
// 2026-12-12: rap a cappellas sound like talk to the model, and are not what the sung are for).
const (
	VariantInstrumental = "instrumental"
	VariantShort        = "short"
	VariantAcappella    = "acappella"
)

const instrumentalWords = `\binst(?:rumental)?\b|\boff[\s_.-]*vo(?:cal|\.|\b)|\bwithout[\s_-]*vocals?\b|` +
	`\bkaraoke\b|\bbacking[\s_-]*tracks?\b|\bminus[\s_-]*one\b|カラオケ|オフ[・\s]*ボ[ーｰ]カル|インスト|伴奏|純音樂|纯音乐`

var (
	instrumental = regexp.MustCompile(`(?i)` + instrumentalWords)
	acappella    = regexp.MustCompile(`(?i)\ba[\s_.-]*c+ap+el+a\b|アカペラ`) // not 無伴奏: a cello's too
	// an instrumental's note in a title: in brackets, after a dash or a tilde, or just the words
	// (with a "version" after them)
	noteGroup = regexp.MustCompile(`[(\[{【〔〈《「『]([^)\]}】〕〉》」』]*)[)\]}】〕〉》」』]`)
	noteTail  = regexp.MustCompile(`\s*[-~〜―—–]+\s*([^-~〜―—–]+?)\s*[-~〜―—–]*\s*$`)
	noteWords = regexp.MustCompile(`(?i)(?:` + instrumentalWords + `)(?:[\s_.-]*(?:ver(?:sion)?\b\.?|バージョン))?`)
	// notes that leave a song the same song (its clean or remixed take, who it features, its
	// length), unless they say it is arranged otherwise; a TV version is left (in hip hop, often the
	// instrumental with only the hook sung)
	sameSong = regexp.MustCompile(`(?i)^\s*(?:feat\.?|ft\.?|featuring|with)\s|\b(?:clean|street|explicit|dirty|original|radio|album|single|` +
		`re-?mix(?:ed)?|mix|edit|re-?master(?:ed)?|bonus|a\s*cap+el+a|full|long|(?:tv|movie|game|short)[\s_-]*size)\b|(?:tv|ショート)?サイズ`)
	arranged = regexp.MustCompile(`(?i)piano|acoustic|orchestra|string|guitar|music\s*box|オルゴール|arrange|アレンジ|ピアノ|\btv[\s_.-]*(?:ver|track)`)
	featTail = regexp.MustCompile(`(?i)\s+(?:feat\.?|ft\.?|featuring)\s.*$`)
	short    = regexp.MustCompile(`(?i)\btv[\s_.-]*(?:size|ver(?:sion)?\b|edit\b|mix\b|length\b)|tv[\s・]*サイズ|` +
		`\bshort[\s_.-]*(?:ver(?:sion)?\b|size\b|edit\b)|ショート[\s・]*(?:ver|バージョン|サイズ)|\b(?:movie|game|anime)[\s_.-]*size\b`)
)

// Variant is what a song is by its title and version note: VariantInstrumental, VariantAcappella,
// VariantShort or "".
func Variant(title, version string) string {
	s := norm.NFKC.String(title + "\n" + version)
	switch {
	case instrumental.MatchString(s):
		return VariantInstrumental
	case acappella.MatchString(s):
		return VariantAcappella
	case short.MatchString(s):
		return VariantShort
	}
	return ""
}

// TitleKey is what a song's title is matched by against an instrumental of it on its album
// (vocals: a song the model is not sure of is sung then): its letters and digits, lowercase, without
// the notes that leave it the same song (a clean or remixed take, who it features); of an
// instrumental (variant), also without the note that says so.
func TitleKey(title, variant string) string {
	s := norm.NFKC.String(title)
	if variant == VariantInstrumental {
		s = dropInstrumental(s)
	}
	s = dropSameSong(s)
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// dropInstrumental takes the note saying a song is an instrumental out of its title: the brackets
// it is in, or what follows the dash or tilde before it, or else its words.
func dropInstrumental(s string) string {
	if !instrumental.MatchString(s) {
		return s // the version note says so
	}
	if out := noteGroup.ReplaceAllStringFunc(s, func(g string) string {
		if instrumental.MatchString(g) {
			return ""
		}
		return g
	}); out != s {
		return out
	}
	if m := noteTail.FindStringSubmatchIndex(s); m != nil && instrumental.MatchString(s[m[2]:m[3]]) {
		return s[:m[0]]
	}
	return noteWords.ReplaceAllString(s, "")
}

// dropSameSong takes the notes that leave a song the same song out of its title.
func dropSameSong(s string) string {
	same := func(note string) bool { return sameSong.MatchString(note) && !arranged.MatchString(note) }
	s = noteGroup.ReplaceAllStringFunc(s, func(g string) string {
		if same(noteGroup.FindStringSubmatch(g)[1]) {
			return " "
		}
		return g
	})
	if m := noteTail.FindStringSubmatchIndex(s); m != nil && same(s[m[2]:m[3]]) {
		s = s[:m[0]]
	}
	if m := featTail.FindStringIndex(s); m != nil {
		s = s[:m[0]]
	}
	return s
}

// setVariant brings a track's variant and title key up to date with its title and version note.
func setVariant(ctx context.Context, tx *sql.Tx, id int64) error {
	var title, version string
	if err := tx.QueryRowContext(ctx, `SELECT title, version FROM tracks WHERE id = ?`, id).Scan(&title, &version); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	v := Variant(title, version)
	_, err := tx.ExecContext(ctx, `UPDATE tracks SET variant = ?1, title_key = ?2 WHERE id = ?3 AND (variant != ?1 OR title_key != ?2)`,
		v, TitleKey(title, v), id)
	return err
}

// variantsVersion changes whenever Variant or TitleKey does; EnsureVariants then tells every song
// again.
const variantsVersion = "3"

// EnsureVariants tells every song's variant when Variant has changed since it last did (and the
// first time, for the songs from before variants).
func (s *Store) EnsureVariants(ctx context.Context) error {
	var v string
	s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'variants'`).Scan(&v)
	if v == variantsVersion {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id, title, version, variant, title_key FROM tracks`)
	if err != nil {
		return err
	}
	type told struct{ variant, key string }
	changed := map[int64]told{}
	for rows.Next() {
		var id int64
		var title, version, was, wasKey string
		if err := rows.Scan(&id, &title, &version, &was, &wasKey); err != nil {
			rows.Close()
			return err
		}
		v := Variant(title, version)
		if now := (told{v, TitleKey(title, v)}); now != (told{was, wasKey}) {
			changed[id] = now
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for id, v := range changed {
		if _, err := tx.ExecContext(ctx, `UPDATE tracks SET variant = ?, title_key = ? WHERE id = ?`, v.variant, v.key, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('variants', ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, variantsVersion); err != nil {
		return err
	}
	return tx.Commit()
}
