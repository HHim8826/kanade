package api

import (
	"cmp"
	"context"
	"html"
	"net/http"
	"net/url"
	"strings"

	"github.com/HHim8826/kanade/server/internal/locale"
	"github.com/HHim8826/kanade/server/internal/reason"
)

// The page a sign-in to Google Drive or OneDrive ends on, in the browser it was made in: in the
// language the settings page was shown in when it began, which the client says with its requests;
// one that is not known any more (it expired), as the browser asks (D17).

type signInTexts struct {
	Done, Drive, Testing, OneDrive string
	NotDone, Failed                string
	Reasons                        map[string]string // by reason's codes
}

// signInSaid: {site} is the site's name, {store} the storage location's.
var signInSaid = map[string]signInTexts{
	"zh-Hant": {
		Done:     "授權完成",
		Drive:    "{site} 已連線 Google Drive，可以關閉這個頁面。",
		Testing:  "注意：應用程式仍在「測試中」，授權 7 天後會失效。",
		OneDrive: "{site} 已連線 OneDrive（{store}），可以關閉這個頁面，回到設定頁選擇資料夾。",
		NotDone:  "授權未完成",
		Failed:   "請回到設定頁再試一次。",
		Reasons: map[string]string{
			"drive_state":     "這次授權已過期或用過，請回到設定頁重新開始。",
			"drive_denied":    "你在 Google 按了取消，沒有授權。",
			"drive_scope":     "沒有授予 Google Drive 的權限，請回到設定頁重新授權，並在 Google 的頁面勾選這項權限。",
			"onedrive_state":  "這次登入已過期或用過，請回到設定頁重新開始。",
			"onedrive_denied": "你在 Microsoft 按了取消或拒絕，沒有授權。",
		},
	},
	"zh-Hans": {
		Done:     "授权完成",
		Drive:    "{site} 已连接 Google Drive，可以关闭这个页面。",
		Testing:  "注意：应用仍处于“测试中”，授权 7 天后会失效。",
		OneDrive: "{site} 已连接 OneDrive（{store}），可以关闭这个页面，回到设置页选择文件夹。",
		NotDone:  "授权未完成",
		Failed:   "请回到设置页再试一次。",
		Reasons: map[string]string{
			"drive_state":     "这次授权已过期或用过，请回到设置页重新开始。",
			"drive_denied":    "你在 Google 按了取消，没有授权。",
			"drive_scope":     "没有授予 Google Drive 的权限，请回到设置页重新授权，并在 Google 的页面勾选这项权限。",
			"onedrive_state":  "这次登录已过期或用过，请回到设置页重新开始。",
			"onedrive_denied": "你在 Microsoft 按了取消或拒绝，没有授权。",
		},
	},
	"en": {
		Done:     "Authorized",
		Drive:    "{site} is connected to Google Drive. You can close this page.",
		Testing:  "Note: the application is still in “Testing”, so this authorization ends after 7 days.",
		OneDrive: "{site} is connected to OneDrive ({store}). You can close this page and choose a folder in the settings.",
		NotDone:  "Not authorized",
		Failed:   "Go back to the settings and try again.",
		Reasons: map[string]string{
			"drive_state":     "This authorization expired or was used already. Go back to the settings and start again.",
			"drive_denied":    "You canceled at Google, so nothing was authorized.",
			"drive_scope":     "Access to Google Drive was not granted. Go back to the settings, authorize again, and check that permission on Google’s page.",
			"onedrive_state":  "This sign-in expired or was used already. Go back to the settings and start again.",
			"onedrive_denied": "You canceled or declined at Microsoft, so nothing was authorized.",
		},
	},
	"ja": {
		Done:     "認証が完了しました",
		Drive:    "{site} を Google Drive に接続しました。このページは閉じてかまいません。",
		Testing:  "注意：アプリが「テスト中」のため、この認証は 7 日後に無効になります。",
		OneDrive: "{site} を OneDrive（{store}）に接続しました。このページを閉じ、設定ページでフォルダーを選んでください。",
		NotDone:  "認証が完了していません",
		Failed:   "設定ページに戻って、もう一度お試しください。",
		Reasons: map[string]string{
			"drive_state":     "この認証は期限切れか使用済みです。設定ページに戻ってやり直してください。",
			"drive_denied":    "Google でキャンセルしたため、認証されませんでした。",
			"drive_scope":     "Google Drive へのアクセスが許可されませんでした。設定ページに戻って認証し直し、Google のページでこの権限にチェックを入れてください。",
			"onedrive_state":  "このログインは期限切れか使用済みです。設定ページに戻ってやり直してください。",
			"onedrive_denied": "Microsoft でキャンセルまたは拒否したため、認証されませんでした。",
		},
	},
}

// keepLang keeps the language a sign-in began in with its state, which authURL has.
func (s *Server) keepLang(r *http.Request, authURL string) {
	if u, err := url.Parse(authURL); err == nil {
		s.db.ExecContext(r.Context(), `UPDATE oauth_states SET locale = ? WHERE state = ?`, locale.Match(r.Header.Get("Accept-Language")), u.Query().Get("state"))
	}
}

// signInLang is the language to end a sign-in in; asked before it ends, which takes the state away.
func (s *Server) signInLang(r *http.Request) string {
	var kept string
	s.db.QueryRowContext(context.WithoutCancel(r.Context()), `SELECT locale FROM oauth_states WHERE state = ?`, r.URL.Query().Get("state")).Scan(&kept)
	if _, ok := signInSaid[kept]; ok {
		return kept
	}
	return cmp.Or(locale.Match(r.Header.Get("Accept-Language")), locale.Base)
}

// signInPage says how it went: lines, or why it did not.
func (s *Server) signInPage(w http.ResponseWriter, lang string, code int, err error, lines ...string) {
	t := signInSaid[lang]
	title := t.Done
	var body strings.Builder
	line := func(format, text string) { body.WriteString(strings.ReplaceAll(format, "%", html.EscapeString(text))) }
	if err != nil {
		title = t.NotDone
		said := ""
		if r := reason.Of(err.Error()); r != nil {
			said = t.Reasons[r.Code]
		}
		line("<p>%</p>", cmp.Or(said, t.Failed))
		if said == "" { // what is not known here is said as it is
			line(`<p lang="en" style="opacity:.7">%</p>`, err.Error())
		}
	}
	for _, l := range lines {
		line("<p>%</p>", l)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	esc := html.EscapeString(title)
	w.Write([]byte(`<!doctype html><html lang="` + lang + `"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>` + esc + `</title><style>:root{color-scheme:light dark}</style><body style="font:16px/1.6 system-ui,sans-serif;max-width:32rem;margin:3rem auto;padding:0 1rem">
<h1>` + esc + `</h1>` + body.String() + `</body></html>`))
}
