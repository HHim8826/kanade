package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/HHim8826/kanade/server/internal/uploads"
)

func (s *Server) uploadError(w http.ResponseWriter, u *uploads.Upload, err error) {
	switch {
	case errors.Is(err, uploads.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, uploads.ErrRefused):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, uploads.ErrDiffers):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "changed": true})
	case errors.Is(err, uploads.ErrBusy):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, uploads.ErrOverBudget):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, uploads.ErrLowDisk):
		writeError(w, http.StatusInsufficientStorage, err)
	case errors.Is(err, uploads.ErrOffset):
		// Tell the client where to resume.
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "received": u.Received})
	default:
		writeError(w, http.StatusBadRequest, err)
	}
}

// createUpload: {"group": "...", "path": "Album/Disc 1/01.flac", "size": 123, "sha256": "..."}.
// Repeating the call for the same group and path returns the existing upload, for resuming. When the
// size or SHA-256 says it is another file by now, the answer is 409 with "changed": true, and
// "replace": true sends it in place of the one before (review #348).
func (s *Server) createUpload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Group  string `json:"group"`
		Path   string `json:"path"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`

		Replace bool `json:"replace"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	create := s.uploads.Create
	if req.Replace {
		create = s.uploads.Replace
	}
	u, err := create(r.Context(), req.Group, req.Path, req.Size, req.SHA256)
	if err != nil {
		known := false
		for _, e := range []error{uploads.ErrRefused, uploads.ErrDiffers, uploads.ErrBusy, uploads.ErrOverBudget, uploads.ErrLowDisk} {
			known = known || errors.Is(err, e)
		}
		if !known {
			s.internal(w, r, err) // not the file's fault: the web client leaves out one that is refused (400)
			return
		}
		s.uploadError(w, u, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"upload": u, "chunk_size": uploads.ChunkSize})
}

// appendUpload: PUT /uploads/{id}?offset=N with the chunk as the raw body.
func (s *Server) appendUpload(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || r.ContentLength <= 0 {
		writeError(w, http.StatusBadRequest, errors.New("offset query parameter and Content-Length are required"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, uploads.ChunkSize)
	u, err := s.uploads.Append(r.Context(), id, offset, r.Body, r.ContentLength)
	if err != nil {
		s.uploadError(w, u, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) getUpload(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	u, err := s.uploads.Get(r.Context(), id)
	if err != nil {
		s.uploadError(w, u, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) completeUpload(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	u, err := s.uploads.Complete(r.Context(), id)
	if err != nil {
		s.uploadError(w, u, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

// importUploadGroup turns a fully uploaded group into an import batch. Asked again (the answer was
// lost, two tabs), it answers with the batch made the first time.
func (s *Server) importUploadGroup(w http.ResponseWriter, r *http.Request, group string, preview bool) {
	again := func(err error) {
		id, n, was := s.importer.BatchOf(r.Context(), "upload", group)
		switch {
		case was == nil:
			writeJSON(w, http.StatusOK, map[string]any{"id": id, "files": n})
		case errors.Is(was, sql.ErrNoRows):
			writeError(w, http.StatusConflict, err)
		default:
			s.internal(w, r, was)
		}
	}
	if _, err := s.uploads.ReadyForImport(r.Context(), group); errors.Is(err, uploads.ErrNothing) {
		again(err)
		return
	} else if err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	// Marked with the batch: a second request of it (a tab sending again) makes no second import.
	id, n, err := s.importer.CreateBatchDir(r.Context(), "upload", group, s.uploads.GroupDir(group), preview,
		func(tx *sql.Tx, _ int64) error { return s.uploads.MarkImported(r.Context(), tx, group) })
	if errors.Is(err, uploads.ErrImported) {
		again(err)
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "files": n})
}

// uploadGroups lists selections still being sent or waiting to be imported (review #6).
func (s *Server) uploadGroups(w http.ResponseWriter, r *http.Request) {
	list, err := s.uploads.Groups(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// cancelUploadGroup drops a selection that is not imported, freeing its staging space.
func (s *Server) cancelUploadGroup(w http.ResponseWriter, r *http.Request) {
	if err := s.uploads.CancelGroup(r.Context(), r.PathValue("group")); err != nil {
		s.uploadError(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
