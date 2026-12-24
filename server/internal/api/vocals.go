package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/HHim8826/kanade/server/internal/vocals"
)

// Vocal detection: whether songs are sung, for shuffling and smart playlists (package vocals).

// vocalsState is the detection's settings, its model files, its scan and how the songs are told
// apart now.
func (s *Server) vocalsState(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := map[string]any{"available": s.vocals.Available(), "max_threads": vocals.MaxThreads()}
	if s.vocals != nil {
		out["config"] = s.vocals.Config(ctx)
		out["model"] = s.vocals.Have()
		out["download"] = s.vocals.DownloadState()
		out["scan"] = s.vocals.State()
		var size int64
		for _, f := range vocals.Files {
			size += f.Size
		}
		out["model_bytes"] = size
	}
	counts, err := s.lib.VocalCounts(ctx, vocals.ModelName)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	out["counts"] = counts
	writeJSON(w, http.StatusOK, out)
}

// setVocals keeps the settings: those the request names, the others as they are (review #306: two
// at once both hold). Turned on, the model files are downloaded if need be and the library is
// scanned.
func (s *Server) setVocals(w http.ResponseWriter, r *http.Request) {
	if s.vocals == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("vocal detection is not available"))
		return
	}
	var change json.RawMessage
	if err := readJSON(r, &change); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if _, err := s.vocals.ChangeConfig(r.Context(), func(c *vocals.Config) error { return json.Unmarshal(change, c) }); err != nil {
		if bad := (*vocals.BadConfig)(nil); errors.As(err, &bad) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		s.internal(w, r, err)
		return
	}
	s.vocalsState(w, r)
}

// runVocalsScan starts a scan ({"run": true}; with "failed": true, also the songs that could not be
// analyzed) or stops it ({"run": false}).
func (s *Server) runVocalsScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Run    bool `json:"run"`
		Failed bool `json:"failed"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if s.vocals == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("vocal detection is not available"))
		return
	}
	if !req.Run {
		s.vocals.Stop()
	} else if err := s.vocals.Scan(req.Failed); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	s.vocalsState(w, r)
}

// removeVocalModel turns the detection off and deletes the model files; what was found is kept.
func (s *Server) removeVocalModel(w http.ResponseWriter, r *http.Request) {
	if s.vocals == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("vocal detection is not available"))
		return
	}
	if _, err := s.vocals.ChangeConfig(r.Context(), func(c *vocals.Config) error { c.On = false; return nil }); err != nil {
		s.internal(w, r, err)
		return
	}
	if err := s.vocals.Remove(); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	s.vocalsState(w, r)
}

// trackVocals is what is known of a song's voice: what it counts as, what the user said, the
// model's score.
func (s *Server) trackVocals(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	v, err := s.lib.TrackVocals(r.Context(), id)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if v == nil {
		writeError(w, http.StatusNotFound, errors.New("no such track"))
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// setTrackVocals says a song is sung ("yes"), instrumental ("no"), talk ("talk") or an a cappella
// ("acappella"), or leaves it to its title and the model again ("").
func (s *Server) setTrackVocals(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var req struct {
		Vocals string `json:"vocals"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	found, err := s.lib.SetTrackVocals(r.Context(), id, req.Vocals)
	if err != nil {
		s.libError(w, r, err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, errors.New("no such track"))
		return
	}
	s.trackVocals(w, r)
}

// tracksVocalCounts is how songs ({"tracks": [ids]}: an album's, or those chosen) are told apart.
func (s *Server) tracksVocalCounts(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tracks []int64 `json:"tracks"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	c, err := s.lib.TracksVocalCounts(r.Context(), req.Tracks)
	if err != nil {
		s.libError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// setTracksVocals says songs are sung, instrumental or talk, or leaves them to their titles and
// the model again ({"tracks": [ids], "vocals": "no", "only_not_sure": true}: only those the model
// is not sure of now).
func (s *Server) setTracksVocals(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tracks      []int64 `json:"tracks"`
		Vocals      string  `json:"vocals"`
		OnlyNotSure bool    `json:"only_not_sure"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	n, err := s.lib.SetTracksVocals(r.Context(), req.Tracks, req.Vocals, req.OnlyNotSure)
	if err != nil {
		s.libError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"changed": n})
}
