package api

import (
	"net/http"
	"strconv"

	"github.com/kksty/saker/internal/swarm"
)

func (s *Server) swarmFeed(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		http.NotFound(w, r)
		return
	}
	if !s.swarmEnabled(w) {
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	feed, err := swarm.BuildFeed(s.Store, s.ReviewsDisabled(), q.Get("cursor"), limit)
	if err != nil {
		retrievalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, feed)
}

func (s *Server) swarmQueue(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		http.NotFound(w, r)
		return
	}
	if !s.swarmEnabled(w) {
		return
	}
	q := r.URL.Query()
	queue := q.Get("queue")
	if queue != "claimable" && queue != "claimed" {
		writeErr(w, http.StatusBadRequest, "queue 必须是 claimable 或 claimed")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	page, err := swarm.BuildQueue(s.Store, queue, q.Get("cursor"), limit)
	if err != nil {
		retrievalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}
