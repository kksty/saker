package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/kksty/saker/internal/kb"
)

func (s *Server) worldKB(w http.ResponseWriter, r *http.Request) {
	if s.KB == nil {
		writeErr(w, 503, "知识库未配置")
		return
	}
	q := r.URL.Query()
	if id := strings.TrimSpace(q.Get("id")); id != "" {
		opened, err := s.KB.Lookup(id)
		if err != nil {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, 200, opened)
		return
	}
	limit, offset, err := kb.ParsePage(q.Get("limit"), q.Get("offset"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tags := kb.ParseTags(append(append([]string(nil), q["tags"]...), q["tag"]...))
	page, err := s.KB.SearchBriefsPage(q.Get("q"), tags, limit, offset)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, 200, page)
}

func (s *Server) nominateWorldKB(w http.ResponseWriter, r *http.Request) {
	id, ok := identityOf(r)
	if !ok {
		writeErr(w, 401, "缺少协作身份")
		return
	}
	s.saveWorldNomination(w, r, fmt.Sprintf("project:%s participant:%s run:%s", id.ProjectID, id.ParticipantID, id.RunID))
}

func (s *Server) saveWorldNomination(w http.ResponseWriter, r *http.Request, origin string) {
	if s.KB == nil {
		writeErr(w, 503, "知识库未配置")
		return
	}
	var c kb.Candidate
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&c); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	c.ID, c.Version = "", 0
	c.Origin = origin
	row, err := s.KB.SaveCandidate(c)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, kb.ErrConflict) {
			status = http.StatusConflict
		}
		writeErr(w, status, err.Error())
		return
	}
	writeJSON(w, 201, row)
}

func (s *Server) nominateProjectWorldKB(w http.ResponseWriter, r *http.Request) {
	projectID := ""
	if s.Project != nil {
		projectID = s.Project.ID
	}
	s.saveWorldNomination(w, r, fmt.Sprintf("project:%s actor:%s", projectID, actorOf(r)))
}
