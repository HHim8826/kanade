package api

import (
	"context"
	"errors"
	"github.com/HHim8826/kanade/server/internal/drivesync"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/HHim8826/kanade/server/internal/gdrive"
	"github.com/HHim8826/kanade/server/internal/library"
	"github.com/HHim8826/kanade/server/internal/storage"
)

func (s *Server) driveInfo(w http.ResponseWriter, r *http.Request) {
	st, err := s.drive.Status(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	out := map[string]any{"status": st}
	if st.Connected {
		// Reading the account can fail (the authorization expired, Google is unreachable): the
		// status still comes back, so the page can offer connecting again (review #64).
		about, err := s.drive.About(r.Context())
		var root string
		if err == nil {
			root, err = s.drive.Root(r.Context())
		}
		if err != nil {
			out["account_error"] = err.Error()
			out["reconnect"] = errors.Is(err, gdrive.ErrAuthExpired)
		} else {
			out["account"] = about
			out["root_folder_id"] = root
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// driveSetClient stores the OAuth client JSON downloaded from Google Cloud.
func (s *Server) driveSetClient(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.drive.SetClientConfig(r.Context(), raw); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) driveAuth(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LoginHint string `json:"login_hint"`
	}
	if r.ContentLength > 0 {
		if err := readJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	u, err := s.drive.AuthURL(r.Context(), req.LoginHint)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.keepLang(r, u)
	writeJSON(w, http.StatusOK, map[string]string{"url": u})
}

func (s *Server) driveAuthPaste(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	st, err := s.drive.CompletePasted(r.Context(), req.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// oauthCallback is public: Google redirects the administrator's browser here.
// It only succeeds with a state that an authenticated /drive/auth call created.
func (s *Server) oauthCallback(w http.ResponseWriter, r *http.Request) {
	lang := s.signInLang(r)
	st, err := s.drive.Complete(r.Context(), r.URL.Query())
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, gdrive.ErrBadState) {
			code = http.StatusForbidden
		}
		s.log.Warn("oauth callback rejected", "err", err)
		s.signInPage(w, lang, code, err)
		return
	}
	t := signInSaid[lang]
	lines := []string{strings.ReplaceAll(t.Drive, "{site}", s.site.Name())}
	if st.TestingMode {
		lines = append(lines, t.Testing)
	}
	s.signInPage(w, lang, http.StatusOK, nil, lines...)
}

// ---- reconciling with Drive and the inbox (P2-6) ----

func (s *Server) driveSync(w http.ResponseWriter, r *http.Request) {
	if s.sync == nil {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	writeJSON(w, http.StatusOK, s.sync.Status())
}

// driveReconcile starts a full check of every library file against Drive; it runs in the
// background and its result shows in the sync status.
func (s *Server) driveReconcile(w http.ResponseWriter, r *http.Request) {
	if s.sync == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("drive sync is not running"))
		return
	}
	if s.sync.Status().FullRunning {
		writeError(w, http.StatusConflict, drivesync.ErrRunning)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
		defer cancel()
		if _, err := s.sync.Full(ctx); err != nil {
			s.log.Warn("drive full reconcile", "err", err)
		}
	}()
	w.WriteHeader(http.StatusAccepted)
}

// driveInbox looks in the inbox folder now instead of waiting for the next round.
func (s *Server) driveInbox(w http.ResponseWriter, r *http.Request) {
	n, err := s.importer.ScanInbox(r.Context())
	if err != nil {
		upstreamError(w, err, 0)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"files": n, "waiting": s.importer.InboxWaiting()})
}

func (s *Server) missing(w http.ResponseWriter, r *http.Request) {
	list, err := s.lib.Missing(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	type item struct {
		library.MissingItem
		Place *storage.Place `json:"place,omitempty"` // where its file was (#99)
	}
	out := make([]item, len(list))
	places := map[string]*storage.Place{}
	for i, m := range list {
		at := ""
		if storage.IsDrive(m.Ref) {
			at = storage.DriveID
		} else if kind, id, _, ok := storage.Parse(m.Ref); ok {
			at = kind + ":" + strconv.FormatInt(id, 10)
		}
		p, ok := places[at]
		if !ok {
			p = s.files.Place(r.Context(), m.Ref)
			places[at] = p
		}
		out[i] = item{m, p}
	}
	writeJSON(w, http.StatusOK, out)
}
