package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/kksty/saker/internal/retrieval"
)

// compareClaimParam parses the optional assertion-version selector. An empty
// value means "the current assertion"; 0 is refused instead of being silently
// read as current, because a caller that names v0 wrote a version that cannot
// exist and must learn that instead of getting today's row.
func compareClaimParam(raw, name string) (uint64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || v == 0 {
		return 0, fmt.Errorf("%s 必须是从 1 开始的断言版本号；省略表示当前版本（得到 %q）", name, raw)
	}
	return v, nil
}

// factCompare is the read-only side-by-side view of two recorded assertions
// (docs/03 §7 batch 6). It is operator-side: like the fact history read it is
// absent from a harness session's API view, because the review records in it
// are the operator's independent receipts and a session never reads them.
//
// GET /api/facts/{id}/compare?with=<id>[&claim=<n>][&with_claim=<n>]
//
// claim/with_claim select one assertion version per side; omitted means the
// current version. Both sides must exist as fact rows (withdrawal does not
// remove a row). Everything in the response is read from one ledger snapshot
// plus the row journal; the handler writes nothing.
func (s *Server) factCompare(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	with := strings.TrimSpace(q.Get("with"))
	if with == "" {
		writeErr(w, http.StatusBadRequest, "缺少 with=：对照读法需要另一条事实的 ID")
		return
	}
	leftClaim, err := compareClaimParam(q.Get("claim"), "claim")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	rightClaim, err := compareClaimParam(q.Get("with_claim"), "with_claim")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := retrieval.Compare(s.Store, retrieval.CompareQuery{
		LeftID:     r.PathValue("id"),
		RightID:    with,
		LeftClaim:  leftClaim,
		RightClaim: rightClaim,
		CaseRoot:   s.CaseRoot,
	})
	if errors.Is(err, retrieval.ErrCompareFactNotFound) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		retrievalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// factRevisions is the operator-side revision view for one fact: every
// assertion version oldest-to-newest plus the notes/records that name it.
// Like compare and history it is absent from harness sessions (the review
// receipts and old content are operator material).
//
// GET /api/facts/{id}/revisions
func (s *Server) factRevisions(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		http.NotFound(w, r)
		return
	}
	out, err := retrieval.Revisions(s.Store, r.PathValue("id"), s.CaseRoot, 0)
	if errors.Is(err, retrieval.ErrCompareFactNotFound) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		retrievalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
