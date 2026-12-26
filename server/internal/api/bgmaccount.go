package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/HHim8826/kanade/server/internal/bangumi"
	"github.com/HHim8826/kanade/server/internal/db"
	"github.com/HHim8826/kanade/server/internal/library"
)

// An album's own entry in Bangumi (a music subject), and its owner's collection of it through their
// linked Bangumi account (review #94): status, rating, tags, comment, private. Only what the owner
// asks to change is written to Bangumi; playing or browsing changes nothing there.

func (s *Server) bgmError(w http.ResponseWriter, r *http.Request, err error) {
	var refused *bangumi.ErrRefused
	switch {
	case errors.As(err, &refused):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, bangumi.ErrInvalid):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, bangumi.ErrNotLinked):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "reason": "not_linked"})
	default:
		s.bangumiError(w, r, err)
	}
}

// bgmAccountInfo is the settings page's: the application and the link.
func (s *Server) bgmAccountInfo(w http.ResponseWriter, r *http.Request) {
	app := s.bgmAccounts.App(r.Context())
	link, err := s.bgmAccounts.Link(r.Context(), userID(r))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"app_id": app.ID, "has_secret": app.Secret != "", "redirect_uri": app.RedirectURI, "link": link})
}

func (s *Server) setBgmApp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     string `json:"app_id"`
		Secret string `json:"app_secret"` // empty: kept
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.bgmAccounts.SetApp(r.Context(), req.ID, req.Secret); err != nil {
		s.bgmError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) beginBgmLink(w http.ResponseWriter, r *http.Request) {
	u, err := s.bgmAccounts.Begin(r.Context(), userID(r))
	if err != nil {
		s.bgmError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": u})
}

// bgmCallback is where Bangumi sends the person back; the state says whose link it is (the login
// cookie does not come along).
func (s *Server) bgmCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	back := func(result string) { http.Redirect(w, r, "/app/#/settings?s=linked&bangumi="+result, http.StatusFound) }
	if q.Get("error") != "" || q.Get("code") == "" {
		back("denied")
		return
	}
	_, err := s.bgmAccounts.Finish(r.Context(), q.Get("state"), q.Get("code"))
	switch {
	case errors.Is(err, bangumi.ErrState):
		back("expired")
	case errors.Is(err, bangumi.ErrAuth):
		s.log.Warn("bangumi: link refused", "err", err)
		back("refused")
	case err != nil:
		s.log.Warn("bangumi: link failed", "err", err)
		back("failed")
	default:
		back("linked")
	}
}

func (s *Server) unlinkBgm(w http.ResponseWriter, r *http.Request) {
	if err := s.bgmAccounts.Unlink(r.Context(), userID(r)); err != nil {
		s.internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setAlbumSubject makes an album a Bangumi music subject ({source_id}: its number or link). With
// collect (1 to 5), the owner asked to collect it too, as that: done only when they have not
// collected it yet, so what they set in Bangumi stays (collected says how it went).
func (s *Server) setAlbumSubject(w http.ResponseWriter, r *http.Request) {
	album, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var req struct {
		SourceID string `json:"source_id"`
		Collect  int    `json:"collect"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.Collect < 0 || req.Collect > bangumi.Dropped {
		writeError(w, http.StatusBadRequest, errors.New("collect is from 1 to 5, or 0"))
		return
	}
	sid, ok := bangumi.Ref(req.SourceID)
	if !ok {
		writeError(w, http.StatusBadRequest, errors.New("source_id is a Bangumi subject's number or link"))
		return
	}
	var work int64
	sub, err := s.bgm.Subject(r.Context(), sid)
	switch {
	case err == nil:
		if sub.Type != bangumi.Music {
			writeError(w, http.StatusBadRequest, errors.New("this subject is not music: link an anime or a game as the album's work instead"))
			return
		}
		if work, err = s.lib.PutWork(r.Context(), workData(sub)); err != nil {
			s.libError(w, r, err)
			return
		}
	case errors.Is(err, bangumi.ErrUnavailable):
		wk, err2 := s.lib.WorkFor(r.Context(), library.SourceBangumi, strconv.FormatInt(sid, 10))
		if err2 != nil || wk == nil {
			s.bangumiError(w, r, err)
			return
		}
		work = wk.ID
	default:
		s.bangumiError(w, r, err)
		return
	}
	g, err := s.lib.SetAlbumSubject(r.Context(), album, work)
	if err != nil {
		s.libError(w, r, err)
		return
	}
	out := map[string]any{"group": g, "work_id": work}
	if req.Collect > 0 {
		out["collected"], out["status"] = s.collectOnBinding(r, sid, req.Collect)
	}
	writeJSON(w, http.StatusOK, out)
}

// collectOnBinding collects a subject as typ unless the owner has: "added", "kept" (with how it
// is collected), "not_linked" or "failed".
func (s *Server) collectOnBinding(r *http.Request, subject int64, typ int) (string, int) {
	sess, err := s.bgmAccounts.Session(r.Context(), userID(r))
	if errors.Is(err, bangumi.ErrNotLinked) {
		return "not_linked", 0
	}
	if err != nil {
		return "failed", 0
	}
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second) // the answer is waited for (Cloudflare: 100 s)
	defer cancel()
	col, _, err := s.bgmAccounts.Read(ctx, sess, subject)
	if errors.Is(err, bangumi.ErrAuth) {
		s.bgmAccounts.Failed(userID(r), sess)
		return "not_linked", 0
	}
	if err != nil {
		return "failed", 0
	}
	if col != nil {
		return "kept", col.Type
	}
	if col, err := s.bgmAccounts.Save(ctx, sess, subject, bangumi.CollectionChange{Type: &typ}); col == nil {
		s.log.Info("bangumi: collecting on binding", "err", err)
		return "failed", 0
	}
	return "added", typ
}

func (s *Server) clearAlbumSubject(w http.ResponseWriter, r *http.Request) {
	album, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	g, err := s.lib.SetAlbumSubject(r.Context(), album, 0)
	if err != nil {
		s.libError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"group": g})
}

// subjectOf is the Bangumi subject an album is, by number; 0 with a 404 written when none.
func (s *Server) subjectOf(w http.ResponseWriter, r *http.Request) (*library.Work, int64) {
	album, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return nil, 0
	}
	wk, err := s.lib.AlbumSubject(r.Context(), album)
	if err != nil {
		s.internal(w, r, err)
		return nil, 0
	}
	if wk == nil {
		writeError(w, http.StatusNotFound, errors.New("the album has no Bangumi subject"))
		return nil, 0
	}
	sid, _ := strconv.ParseInt(wk.SourceID, 10, 64)
	return wk, sid
}

// albumCollection is the album's subject and how its owner collected it, as Bangumi last told
// (known; read_at when that was), at once: stale says to ask again with ?fresh=1, which waits for
// Bangumi's answer, half a minute at times. With the tags to pick from, as known (bgmTags asks).
func (s *Server) albumCollection(w http.ResponseWriter, r *http.Request) {
	wk, sid := s.subjectOf(w, r)
	if wk == nil {
		return
	}
	ctx, user := r.Context(), userID(r)
	out := map[string]any{"subject": wk, "url": s.bgm.URL(sid), "linked": false, "known": false, "subject_tags": []string{}, "my_tags": []string{}}
	link, err := s.bgmAccounts.Link(ctx, user)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if link == nil || link.Error != "" {
		writeJSON(w, http.StatusOK, out)
		return
	}
	col, at := s.bgmAccounts.Known(ctx, user, sid)
	if r.URL.Query().Get("fresh") != "" {
		sess, err := s.bgmAccounts.Session(ctx, user)
		if err == nil {
			if col, at, err = s.bgmAccounts.Read(ctx, sess, sid); errors.Is(err, bangumi.ErrAuth) {
				s.bgmAccounts.Failed(user, sess)
				err = bangumi.ErrNotLinked
			}
		}
		if err != nil {
			s.bgmError(w, r, err)
			return
		}
	}
	out["linked"], out["username"], out["known"], out["read_at"] = true, link.Username, at > 0, at
	out["stale"] = time.Since(time.UnixMilli(at)) > bangumi.Recent
	out["collection"] = col
	out["subject_tags"], out["my_tags"] = s.bgmAccounts.KnownTags(ctx, user, sid)
	writeJSON(w, http.StatusOK, out)
}

// setAlbumCollection writes the owner's collection of the album's subject to Bangumi: {type (1 to
// 5), rate (0 to 10, 0 none), comment, private, tags}; what is left out stays as it is there.
func (s *Server) setAlbumCollection(w http.ResponseWriter, r *http.Request) {
	wk, sid := s.subjectOf(w, r)
	if wk == nil {
		return
	}
	var req struct {
		Type    int       `json:"type"`
		Rate    *int      `json:"rate"`
		Comment *string   `json:"comment"`
		Private *bool     `json:"private"`
		Tags    *[]string `json:"tags"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.Tags != nil {
		tags := []string{}
		for _, t := range *req.Tags {
			if t = strings.TrimSpace(t); t != "" && !contains(tags, t) {
				tags = append(tags, t)
			}
		}
		req.Tags = &tags
	}
	switch {
	case req.Type < bangumi.Wish || req.Type > bangumi.Dropped:
		writeError(w, http.StatusBadRequest, errors.New("type is from 1 to 5"))
		return
	case req.Rate != nil && (*req.Rate < 0 || *req.Rate > 10):
		writeError(w, http.StatusBadRequest, errors.New("rate is from 0 to 10"))
		return
	case req.Tags != nil && len(*req.Tags) > 10:
		writeError(w, http.StatusBadRequest, errors.New("at most 10 tags"))
		return
	case req.Comment != nil && utf8.RuneCountInString(*req.Comment) > 1000:
		writeError(w, http.StatusBadRequest, errors.New("the comment is too long"))
		return
	}
	if req.Tags != nil {
		for _, t := range *req.Tags {
			if strings.ContainsAny(t, " \t\n") || utf8.RuneCountInString(t) > 30 {
				writeError(w, http.StatusBadRequest, errors.New("a tag has no spaces and is at most 30 characters"))
				return
			}
		}
	}
	if req.Comment != nil {
		c := strings.TrimSpace(*req.Comment)
		req.Comment = &c
	}
	sess, err := s.bgmAccounts.Session(r.Context(), userID(r))
	if err != nil {
		s.bgmError(w, r, err)
		return
	}
	col, err := s.bgmAccounts.Save(r.Context(), sess, sid, bangumi.CollectionChange{Type: &req.Type, Rate: req.Rate, Comment: req.Comment,
		Private: req.Private, Tags: req.Tags})
	if errors.Is(err, bangumi.ErrAuth) {
		s.bgmAccounts.Failed(userID(r), sess)
		err = bangumi.ErrNotLinked
	}
	if err != nil && col == nil {
		s.bgmError(w, r, err)
		return
	}
	// Saved as asked: the answer is the collection as it is now, with no reading it again.
	if err != nil {
		s.log.Warn("bangumi: keeping what was saved", "err", err)
	}
	col.Subject = nil
	writeJSON(w, http.StatusOK, map[string]any{"collection": col, "read_at": db.Now()})
}

// tagsWait is how long asking for tags waits for them, before saying they are still pending.
const tagsWait = 25 * time.Second

// bgmTags are the owner's own tags in Bangumi and, with ?subject, those people put on that one
// ({tags, subject_tags, pending}): asked for when not known lately, and waited for a while. pending
// says some are still to come: ask again.
func (s *Server) bgmTags(w http.ResponseWriter, r *http.Request) {
	sess, err := s.bgmAccounts.Session(r.Context(), userID(r))
	if err != nil {
		s.bgmError(w, r, err)
		return
	}
	subject, _ := strconv.ParseInt(r.URL.Query().Get("subject"), 10, 64)
	ctx, cancel := context.WithTimeout(r.Context(), tagsWait)
	defer cancel()
	theirs := make(chan error, 1)
	subjects := []string{}
	go func() {
		var err error
		if subject > 0 {
			var t []string
			if t, err = s.bgmAccounts.SubjectTags(ctx, sess, subject); err == nil {
				subjects = t
			}
		}
		theirs <- err
	}()
	tags, pending := s.bgmAccounts.MyTags(ctx, sess)
	err = <-theirs
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags, "subject_tags": subjects,
		"pending": pending || errors.Is(err, context.DeadlineExceeded)})
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// bgmCollections is a page of the owner's music collections in Bangumi (?type: 1 to 5, else all;
// ?offset), each with the library's albums that are that subject: as last told, at once, when it is
// known (stale says to ask again with ?fresh=1, which waits for Bangumi's answer).
func (s *Server) bgmCollections(w http.ResponseWriter, r *http.Request) {
	typ, _ := strconv.Atoi(r.URL.Query().Get("type"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	offset = max(offset, 0)
	ctx, user := r.Context(), userID(r)
	link, err := s.bgmAccounts.Link(ctx, user)
	if err == nil && (link == nil || link.Error != "") {
		err = bangumi.ErrNotLinked
	}
	if err != nil {
		s.bgmError(w, r, err)
		return
	}
	const limit = 30
	var p *bangumi.CollectionPage
	var at int64
	if r.URL.Query().Get("fresh") == "" {
		p, at = s.bgmAccounts.KnownPage(ctx, user, typ, offset)
	}
	if p == nil {
		sess, err := s.bgmAccounts.Session(ctx, user)
		if err == nil {
			if p, at, err = s.bgmAccounts.ReadPage(ctx, sess, typ, limit, offset); errors.Is(err, bangumi.ErrAuth) {
				s.bgmAccounts.Failed(user, sess)
				err = bangumi.ErrNotLinked
			}
		}
		if err != nil {
			s.bgmError(w, r, err)
			return
		}
	}
	ids := make([]string, 0, len(p.Data))
	for _, c := range p.Data {
		ids = append(ids, strconv.FormatInt(c.SubjectID, 10))
	}
	albums, err := s.lib.AlbumsAsSubjects(r.Context(), ids)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	type item struct {
		bangumi.Collection
		Name   string                 `json:"name"`
		NameCN string                 `json:"name_cn,omitempty"`
		Date   string                 `json:"date,omitempty"`
		Score  float64                `json:"score,omitempty"`
		Image  bool                   `json:"image"`
		URL    string                 `json:"url"`
		Albums []library.AlbumSummary `json:"albums"`
	}
	out := []item{}
	for _, c := range p.Data {
		it := item{Collection: c, URL: s.bgm.URL(c.SubjectID), Albums: albums[strconv.FormatInt(c.SubjectID, 10)]}
		if c.Subject != nil {
			it.Name, it.NameCN, it.Date, it.Score, it.Image = c.Subject.Name, c.Subject.NameCN, c.Subject.Date, c.Subject.Score, c.Subject.Image() != ""
		}
		if it.Albums == nil {
			it.Albums = []library.AlbumSummary{}
		}
		it.Subject = nil
		out = append(out, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": p.Total, "offset": offset, "page_size": limit, "username": link.Username, "items": out,
		"read_at": at, "stale": time.Since(time.UnixMilli(at)) > bangumi.Recent})
}
