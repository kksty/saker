package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
)

func (s *Server) focusPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	intent := strings.TrimSpace(q.Get("intent"))
	if id, ok := identityOf(r); ok {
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

func (s *Server) registerFocusRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/focus", s.focusPage)
}
