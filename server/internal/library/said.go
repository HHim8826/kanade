package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/HHim8826/kanade/server/internal/db"
)

// Said is a sentence of the edit log as a code and what it is about (names and counts as they were
// then), which the client says in the user's language (D17). A code's meaning and the names of its
// parameters stay as they are for good: what is kept says them.
type Said struct {
	Code   string         `json:"code"`
	Params map[string]any `json:"params,omitempty"`
	text   string         // the sentence in Traditional Chinese, where the table below does not make it
}

// Say is code with its parameters, name and value in turn.
func Say(code string, params ...any) Said {
	s := Said{Code: code}
	if len(params) > 0 {
		s.Params = make(map[string]any, len(params)/2)
	}
	for i := 0; i+1 < len(params); i += 2 {
		s.Params[params[i].(string)] = params[i+1]
	}
	return s
}

// summaries say each code in Traditional Chinese, stored beside it (edit_groups.summary): for the
// versions before the codes, and for clients that do not know one. The client's are the same texts
// (js/views/edits.js; scripts/check-web.mjs compares them).
var summaries = map[string]string{
	"track.edit":       "編輯歌曲「{title}」",
	"track.restore":    "恢復歌曲「{title}」的原標籤",
	"track.delete":     "永久刪除歌曲「{title}」",
	"track.uses":       "修改「{title}」的作品用途",
	"tracks.edit":      "修改 {n} 首歌的資訊",
	"tracks.place":     "將 {n} 首歌放進「{title}」",
	"album.edit":       "編輯專輯「{title}」",
	"album.cover":      "更換「{title}」的封面",
	"album.sections":   "編輯「{title}」的區段名稱",
	"album.restore":    "恢復「{title}」的原標籤",
	"album.merge":      "將「{from}」合併到「{into}」",
	"album.split":      "從「{from}」拆分出「{title}」（{n} 首）",
	"album.take":       "從「{title}」移除 {n} 首",
	"album.remove":     "移除專輯「{title}」",
	"album.identify":   "套用 MusicBrainz 資料到「{title}」",
	"album.vgmdb":      "套用 VGMdb 資料到「{title}」",
	"album.work":       "將「{title}」關聯到作品「{work}」",
	"album.work_to":    "「{title}」的作品從「{old}」改為「{work}」",
	"album.work_off":   "解除「{title}」與作品「{work}」的關聯",
	"album.entry":      "將「{title}」綁定 Bangumi 條目「{work}」",
	"album.entry_off":  "解除「{title}」的 Bangumi 條目",
	"albums.edit":      "修改 {n} 張專輯的資訊",
	"albums.remove":    "移除 {n} 張專輯",
	"albums.merge":     "將 {n} 張專輯合併到「{title}」（{songs} 首）",
	"albums.work":      "將 {n} 張專輯關聯到作品「{work}」",
	"albums.folder":    "依資料夾整理專輯「{title}」（{songs} 首）",
	"albums.folders":   "依資料夾整理 {n} 張專輯（{songs} 首）",
	"albums.collect":   "將下載整理成合集「{title}」（{songs} 首）",
	"albums.new_class": "將 {n} 張專輯加入新分類「{name}」",
	"albums.class":     "將 {n} 張專輯加入「{name}」",
	"albums.unclass":   "將 {n} 張專輯移出「{name}」",
	"albums.classes":   "調整 {n} 張專輯的分類",
	"class.delete":     "刪除分類「{name}」",
	"artist.rename":    "歌手改名：{old} → {name}",
	"artist.merge":     "合併歌手：{old} → {name}",
	"artist.split":     "拆分「{name}」",
	"artists.split":    "拆分歌手名稱",
	"aliases.edit":     "編輯「{name}」的別名",
	"store.remove":     "移除儲存位置「{name}」（{songs} 首）",
	"undo":             "撤回：{what}",
}

// String is the sentence in Traditional Chinese.
func (s Said) String() string {
	if s.text != "" {
		return s.text
	}
	pairs := make([]string, 0, 2*len(s.Params))
	for k, v := range s.Params {
		pairs = append(pairs, "{"+k+"}", fmt.Sprint(v))
	}
	return strings.NewReplacer(pairs...).Replace(summaries[s.Code])
}

// undoOf is the summary of undoing an edit: of what it said, or for one from before the codes, of
// its sentence as it is.
func undoOf(summary, code string, params sql.NullString) Said {
	s := Say("undo", "what", summary)
	s.text = s.String()
	if code != "" {
		was := map[string]any{"code": code}
		if params.Valid {
			was["params"] = json.RawMessage(params.String)
		}
		s.Params["what"] = was
	}
	return s
}

// addGroup begins an edit in the log. One yet to be named (Said{}) is named by nameGroup.
func addGroup(ctx context.Context, tx *sql.Tx, source string, s Said) (int64, error) {
	r, err := tx.ExecContext(ctx, `INSERT INTO edit_groups (source, summary, code, params, created_at) VALUES (?, ?, ?, ?, ?)`,
		source, s.String(), s.Code, s.params(), db.Now())
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

func nameGroup(ctx context.Context, tx *sql.Tx, id int64, s Said) error {
	_, err := tx.ExecContext(ctx, `UPDATE edit_groups SET summary = ?, code = ?, params = ? WHERE id = ?`, s.String(), s.Code, s.params(), id)
	return err
}

func (s Said) params() any {
	if len(s.Params) == 0 {
		return nil
	}
	b, _ := json.Marshal(s.Params)
	return string(b)
}
