package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type documentView struct {
	Text      string    `json:"text"`
	Revision  uint64    `json:"revision"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	GoalID    string    `json:"goal_id,omitempty"`
}

type documentRevision struct {
	Revision  uint64    `json:"revision"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	Text      string    `json:"text"`
	Diff      string    `json:"diff,omitempty"`
}

func (s *Server) currentGoalDocument() (model.Goal, bool) {
	g, _, ok := s.Store.CurrentGoal()
	return g, ok
}

func (s *Server) documentsView() map[string]documentView {
	out := map[string]documentView{}
	fallback := func(kind, text string) documentView {
		if d, ok := s.Store.Document(kind); ok {
			return documentView{Text: d.Text, Revision: d.Revision, UpdatedAt: d.UpdatedAt, UpdatedBy: d.UpdatedBy}
		}
		return documentView{Text: text}
	}
	out[store.DocumentScope] = fallback(store.DocumentScope, s.scopeText())
	out[store.DocumentConstraints] = fallback(store.DocumentConstraints, s.Constraints())
	if g, revision, ok := s.Store.CurrentGoal(); ok {
		out[store.DocumentGoal] = documentView{Text: g.Statement, GoalID: g.ID, Revision: revision}
	}
	return out
}

func (s *Server) listDocuments(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"documents": s.documentsView()})
}

func (s *Server) documentHistory(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if !store.ValidDocumentKind(kind) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未知文档：" + kind, "code": "document_unknown"})
		return
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 || n > 200 {
			writeErr(w, http.StatusBadRequest, "limit 必须是 1–200")
			return
		}
		limit = n
	}
	revisions := []documentRevision{}
	if kind == store.DocumentGoal {
		var goalID string
		if g, ok := s.currentGoalDocument(); ok {
			goalID = g.ID
			for _, d := range s.Store.GoalDocumentHistory(g.ID) {
				revisions = append(revisions, documentRevision{Text: d.Text, Revision: d.Revision, UpdatedAt: d.UpdatedAt, UpdatedBy: d.UpdatedBy})
			}
		}
		sort.SliceStable(revisions, func(i, j int) bool { return revisions[i].Revision > revisions[j].Revision })
		if len(revisions) > limit {
			revisions = revisions[:limit]
		}
		writeJSON(w, http.StatusOK, map[string]any{"goal_id": goalID, "revisions": revisions})
		return
	}
	for _, c := range s.Store.History("document", kind) {
		var d model.Document
		if err := json.Unmarshal(c.Value, &d); err != nil {
			continue
		}
		revisions = append(revisions, documentRevision{Text: d.Text, Revision: d.Revision, UpdatedAt: d.UpdatedAt, UpdatedBy: d.UpdatedBy})
	}
	sort.SliceStable(revisions, func(i, j int) bool { return revisions[i].Revision > revisions[j].Revision })
	if len(revisions) > limit {
		revisions = revisions[:limit]
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisions": revisions})
}

func documentAuthor(r *http.Request) string {
	if id, ok := identityOf(r); ok {
		return strings.TrimSpace(id.RunID)
	}
	if actorOf(r) == collab.CommanderID {
		return ""
	}
	return collab.OperatorID
}

func (s *Server) saveDocument(w http.ResponseWriter, r *http.Request) {
	if _, participant := identityOf(r); participant || actorOf(r) != collab.OperatorID {
		http.NotFound(w, r)
		return
	}
	kind := r.PathValue("kind")
	if !store.ValidDocumentKind(kind) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未知文档：" + kind, "code": "document_unknown"})
		return
	}
	var req struct {
		Text     *string `json:"text"`
		Revision *uint64 `json:"revision"`
		GoalID   string  `json:"goal_id"`
	}
	if !decodeOptionalJSON(w, http.MaxBytesReader(w, r.Body, 256<<10), &req) {
		return
	}
	if req.Text == nil || req.Revision == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "document_invalid", "error": "请提交正文 text 和修订号 revision"})
		return
	}
	text, revision := *req.Text, *req.Revision
	if kind == store.DocumentGoal {
		if strings.TrimSpace(text) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"code": "document_invalid", "error": "目标文档不能为空"})
			return
		}
		_, ok := s.currentGoalDocument()
		if !ok {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "没有未收口的目标可写", "code": "document_no_open_goal"})
			return
		}
	}
	var doc model.Document
	var err error
	by := documentAuthor(r)
	if kind == store.DocumentGoal {
		doc, err = s.Store.SaveCurrentGoalStatement(revision, req.GoalID, text, by)
	} else {
		doc, err = s.Store.SaveDocument(revision, kind, text, by)
	}
	if errors.Is(err, store.ErrDocumentConflict) {
		current := s.documentsView()[kind]
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "文档已被改过：刷新看当前版再改",
			"code":    "document_conflict",
			"current": map[string]any{"revision": current.Revision, "updated_at": current.UpdatedAt, "goal_id": current.GoalID},
		})
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if doc.Revision != revision {
		s.recordAction("document_save", kind, doc.Text)
		s.wakeAfterOperatorWrite(r, "document")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"revision": doc.Revision, "updated_at": doc.UpdatedAt,
		"changed": doc.Revision != revision,
	})
}
