package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/kksty/saker/internal/retrieval"
)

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
