package api

// The shared mailbox (feed and queue) is mounted on both faces. The console
// reads it to review the ledger, and an executor reads the same projection from
// its own session: a publication with no matched recipient is still the work a
// later participant can discover, so these handlers do not narrow by identity.
// Reading is a pure projection — no message, cursor or run is written here.

import (
	"net/http"
	"strconv"

	"github.com/kksty/saker/internal/swarm"
)

func (s *Server) swarmFeed(w http.ResponseWriter, r *http.Request) {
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
