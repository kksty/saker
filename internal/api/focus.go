package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
)

// focusPage is the read side of the focus projection. It is a query view over
// the one ledger, not a second store: the participant surface sees only its own
// direction, the operator/commander surface may name any direction, and neither
// can write through it.
func (s *Server) focusPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	intent := strings.TrimSpace(q.Get("intent"))
	if id, ok := identityOf(r); ok {
		// A participant's identity is the run's frozen direction. Honouring an
		// intent in the query would let one direction read another's hot facts,
		// so a mismatch is a refusal, not a silent fallback. A commander calls
		// the project surface (no participant identity) and must name its
		// intent explicitly.
		if id.IntentID == "" {
			writeErr(w, 403, "本轮协作身份没有意图")
			return
		}
		if intent != "" && intent != id.IntentID {
			writeErr(w, 403, "只能读取自己意图的焦点")
			return
		}
		intent = id.IntentID
	}
	if intent == "" {
		writeErr(w, 400, "intent 参数必填：焦点按任务计算")
		return
	}
	if _, ok := s.Store.GetIntent(intent); !ok {
		writeErr(w, 404, "意图不存在")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	out, err := retrieval.Focus(s.Store, retrieval.FocusQuery{
		Intent: intent,
		Layer:  q.Get("layer"),
		Cursor: q.Get("cursor"),
		Limit:  limit,
	})
	if err != nil {
		retrievalError(w, err)
		return
	}
	if harnessSession(r) {
		// Withhold the assertion content of a row the live ledger says is gone or
		// withdrawn, or whose assertion changed since the projection was frozen.
		// The store, not the projection's state field, is the authority: a fact
		// has no verification state, only existence and withdrawal. Order
		// matters: a row that is both re-stated and withdrawn is reported as
		// withdrawn; a missing row that a later direction now sees as live is
		// reported as assertion_changed so the reader re-reads by id.
		for i := range out.Facts {
			item := &out.Facts[i]
			fact, _, ok := s.Store.FactVersion(item.ID)
			switch {
			case !ok:
				retrieval.WithholdFocusFact(item, model.WithheldMissing, retrieval.FocusWithheldNoteMissing)
			case fact.Unusable():
				retrieval.WithholdFocusFact(item, model.WithheldWithdrawn, retrieval.FocusWithheldNoteWithdrawn)
			case fact.ClaimVersion != item.ClaimVersion:
				retrieval.WithholdFocusFact(item, model.WithheldAssertionChanged, retrieval.FocusWithheldNoteAssertionChanged)
			}
		}
	}
	writeJSON(w, 200, out)
}

// redactFocusProse marks rows the projection already says do not stand: a
// withdrawn record should not be read as project knowledge, and a missing row
// has no text to show. It uses the same placeholder and cleanup as a session
// page, so the on-disk `.saker/focus` pages a restored or handed-off case reads
// say why a row has no content instead of looking like an empty fact. Ordering
// and routing metadata stay, and the row stays readable by id. A fact carries no
// verification state, so there is nothing else to redact for.
func redactFocusProse(facts []retrieval.FocusFact) {
	for i := range facts {
		switch {
		case facts[i].Missing:
			retrieval.WithholdFocusFact(&facts[i], model.WithheldMissing, retrieval.FocusWithheldNoteMissing)
		case facts[i].Withdrawn:
			retrieval.WithholdFocusFact(&facts[i], model.WithheldWithdrawn, retrieval.FocusWithheldNoteWithdrawn)
		}
	}
}

// registerFocusRoutes mounts the focus read endpoint on one HTTP surface. The
// caller adds it wherever the retrieval contract is already exposed: the
// operator/project mux (which the commander uses to call the control plane) and
// the participant mux (bound to the run identity). Registering the same route
// on both is intentional; the handlers differ only by the identity in the
// request context.
func (s *Server) registerFocusRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/focus", s.focusPage)
}
