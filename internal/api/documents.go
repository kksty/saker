package api

import (
	"encoding/json"
	"errors"
	"log"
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
	task, _ := s.projectDocuments()
	if d, ok := s.Store.Document(store.DocumentTask); ok {
		out[store.DocumentTask] = documentView{Text: d.Text, Revision: d.Revision, UpdatedAt: d.UpdatedAt, UpdatedBy: d.UpdatedBy}
	} else {
		out[store.DocumentTask] = documentView{Text: task}
	}
	out[store.DocumentConstraints] = fallback(store.DocumentConstraints, s.Constraints())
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
	if kind != store.DocumentTask && kind != store.DocumentConstraints {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未知文档：" + kind, "code": "document_unknown"})
		return
	}
	var req struct {
		Text     *string `json:"text"`
		Revision *uint64 `json:"revision"`
	}
	if !decodeOptionalJSON(w, http.MaxBytesReader(w, r.Body, 256<<10), &req) {
		return
	}
	if req.Text == nil || req.Revision == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "document_invalid", "error": "请提交正文 text 和修订号 revision"})
		return
	}
	text, revision := *req.Text, *req.Revision
	if kind == store.DocumentTask && strings.TrimSpace(text) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "document_invalid", "error": "任务文档不能为空"})
		return
	}
	var doc model.Document
	var err error
	by := documentAuthor(r)
	hadOpenGoal := false
	if kind == store.DocumentTask {
		_, _, hadOpenGoal = s.Store.CurrentGoal()
		doc, err = s.Store.SaveTaskDocument(revision, text, by)
	} else {
		doc, err = s.Store.SaveDocument(revision, kind, text, by)
	}
	if errors.Is(err, store.ErrDocumentConflict) {
		current := s.documentsView()[kind]
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "文档已被改过：刷新看当前版再改",
			"code":    "document_conflict",
			"current": map[string]any{"revision": current.Revision, "updated_at": current.UpdatedAt},
		})
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if doc.Revision != revision {
		s.recordAction("document_save", kind, doc.Text)
		if kind == store.DocumentTask && !hadOpenGoal {
			if _, _, ok := s.Store.CurrentGoal(); ok {
				s.resumeCompletionStandbyAfterTaskEdit()
			}
		}
		s.wakeAfterOperatorWrite(r, "document")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"revision": doc.Revision, "updated_at": doc.UpdatedAt,
		"changed": doc.Revision != revision,
	})
}

// resumeCompletionStandbyAfterTaskEdit is the explicit recovery path for an
// operator who adds a new task after every previous goal was met. Manual,
// commander, not-started and provider-fault pauses are left untouched.
func (s *Server) resumeCompletionStandbyAfterTaskEdit() {
	if s == nil || s.Project == nil {
		return
	}
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	state := s.projectStateLocked()
	if !state.Paused || state.Kind != pauseKindCompletionStandby {
		return
	}
	if err := s.setProjectPaused(false); err != nil {
		log.Printf("任务文档已新增目标，但无法清除完成待命：%v", err)
		return
	}
	s.resumeProjectRuntimeLocked()
	if s.Decider != nil {
		s.Decider.Wake("document")
	}
	go s.pump()
}
