package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/retrieval"
)

// factQuery is the read query a fact list/search carries. A fact has no
// verification state any more, so the only status filter left is the derived
// withdrawal bit: active or withdrawn (the selectors and their rule live in the
// retrieval contract). A console still asking for verified/unverified/rejected
// learns the value is gone instead of silently getting the unfiltered ledger.
func factQuery(r *http.Request) (retrieval.FactQuery, error) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	status := strings.TrimSpace(q.Get("status"))
	switch status {
	case "", retrieval.FactStatusActive, retrieval.FactStatusWithdrawn:
	default:
		return retrieval.FactQuery{}, fmt.Errorf("status 只能是 active 或 withdrawn：事实已没有核验状态")
	}
	order := strings.TrimSpace(q.Get("order"))
	switch order {
	case "", "newest":
	case "oldest":
	default:
		return retrieval.FactQuery{}, fmt.Errorf("order 只能是 oldest 或 newest（得到 %q）", order)
	}
	return retrieval.FactQuery{Session: harnessSession(r), Mode: q.Get("mode"), Q: q.Get("q"), Kind: q.Get("kind"), Intent: q.Get("intent"), Status: status, Tag: q.Get("tag"), Cursor: q.Get("cursor"), Limit: limit, Ascending: order == "oldest", Sort: q.Get("sort")}, nil
}

// factPageJSON is retrieval.FactPage with each row carrying the derived
// withdrawn bit. The ledger row has no state field, so the view adds the one bit
// a reader needs.
type factPageJSON struct {
	Search  *retrieval.SearchStatus          `json:"search,omitempty"`
	Matches map[string]retrieval.SearchMatch `json:"matches,omitempty"`
	Facts   []factJSON                       `json:"facts"`
	// Query echoes the effective filters and ordering. It is additive: older
	// readers ignore it, while a model can verify which q/kind/intent/status/
	// tag/sort/order/mode the server actually applied.
	Query *retrieval.AppliedQuery `json:"query,omitempty"`
	retrieval.PageInfo
}

func factPageView(page retrieval.FactPage) factPageJSON {
	return factPageJSON{
		Search:   page.Search,
		Matches:  page.Matches,
		Query:    page.Query,
		PageInfo: page.PageInfo,
		Facts:    factJSONList(page.Facts),
	}
}
func retrievalError(w http.ResponseWriter, e error) {
	var incomplete *retrieval.IndexIncomplete
	if errors.As(e, &incomplete) {
		writeJSON(w, 409, map[string]any{"error": e.Error(), "code": "semantic_index_incomplete", "indexed": incomplete.Indexed, "total": incomplete.Total, "index_url": "/api/retrieval/index"})
		return
	}
	code := http.StatusBadRequest
	if strings.Contains(e.Error(), "expired") || strings.Contains(e.Error(), "conflict") {
		code = http.StatusConflict
	}
	if strings.Contains(e.Error(), "unconfigured") {
		code = http.StatusNotImplemented
	}
	writeErr(w, code, e.Error())
}
func (s *Server) changes(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	since, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
	out, e := retrieval.Changes(s.Store, r.URL.Query().Get("cursor"), limit, since)
	if e != nil {
		retrievalError(w, e)
		return
	}
	writeJSON(w, 200, out)
}
func (s *Server) graphQuery(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	edgeLimit, _ := strconv.Atoi(q.Get("edge_limit"))
	boundaryLimit, _ := strconv.Atoi(q.Get("boundary_limit"))
	maxBytes, _ := strconv.Atoi(q.Get("max_bytes"))
	depth := 2
	if q.Has("depth") {
		depth, _ = strconv.Atoi(q.Get("depth"))
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	roots := []string{}
	if q.Get("root") != "" {
		roots = strings.Split(q.Get("root"), ",")
	}
	out, e := retrieval.Graph(s.Store, retrieval.GraphQuery{Session: harnessSession(r), Roots: roots, Direction: q.Get("direction"), Depth: depth, Order: q.Get("order"), Projection: q.Get("projection"), Cursor: q.Get("cursor"), Limit: limit, EdgeLimit: edgeLimit, BoundaryLimit: boundaryLimit, MaxBytes: maxBytes})
	if e != nil {
		retrievalError(w, e)
		return
	}
	if _, agent := identityOf(r); agent {
		out.Goals = nil
		for i := range out.Intents {
			in := &out.Intents[i]
			in.Doc = ""
			in.Notes = nil
			in.Interjections = nil
			in.Handoff = nil
			in.Eval = ""
		}
	}
	writeJSON(w, 200, out)
}

// contextReader names the working-context delivery a request may read or ACK.
// Only a harness session has one: an executor reads its own direction's page
// through its per-run identity, and the commander reads its page through the
// project mux, where its identity is deliberately not mounted on unscoped reads
// but the gate marks the session surface.
//
// A console/operator request is neither. Falling back to "commander" for it was
// not a harmless default: getting the context materialises the next delivery
// (WorkingContext saves one when none is pending), the heartbeat reads a due
// delivery as unacknowledged work and buys a full round, and that round could
// dispatch real work. Merely inspecting the context from the console must not
// wake the commander, so an unmarked caller gets no delivery at all (404).
func contextReader(r *http.Request) (string, bool) {
	if id, ok := identityOf(r); ok {
		switch {
		case id.IntentID != "":
			return "intent:" + id.IntentID, true
		case id.ParticipantID == collab.CommanderID:
			// Some commander writes carry the identity; the context route is not
			// tagged, but the same caller is still the commander's own page.
			return "commander", true
		default:
			// A purpose run without a direction owns no direction delivery.
			return "", false
		}
	}
	if IsAgentSurface(r.Context()) {
		return "commander", true
	}
	return "", false
}
func (s *Server) workingContext(w http.ResponseWriter, r *http.Request) {
	reader, ok := contextReader(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	out, e := retrieval.WorkingContext(s.Store, reader)
	if e != nil {
		retrievalError(w, e)
		return
	}
	writeJSON(w, 200, out)
}
func (s *Server) acknowledgeContext(w http.ResponseWriter, r *http.Request) {
	reader, ok := contextReader(r)
	if !ok {
		// ACK is the same session-only surface. An operator ACK would clear the
		// commander's pending delivery and advance its attention checkpoint,
		// silently swallowing the events that page carried.
		http.NotFound(w, r)
		return
	}
	var req struct {
		ID string `json:"delivery_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json: "+err.Error())
		return
	}
	if e := s.Store.AcknowledgeDelivery(reader, req.ID); e != nil {
		retrievalError(w, e)
		return
	}
	writeJSON(w, 200, map[string]any{"acknowledged": req.ID})
}
func (s *Server) factHistory(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		http.NotFound(w, r)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	out, err := retrieval.History(s.Store, "fact", r.PathValue("id"), r.URL.Query().Get("cursor"), limit)
	if err != nil {
		retrievalError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
func (s *Server) graphExport(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		http.NotFound(w, r)
		return
	}
	db, v := s.Store.ReadView()
	var projectID string
	filename := fmt.Sprintf("saker-graph-v%d.json", v.Seq)
	if s.Project != nil && s.Project.ID != "" {
		projectID = s.Project.ID
		filename = fmt.Sprintf("saker-%s-graph-v%d.json", projectID, v.Seq)
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{
		"schema_version": 1, "project_id": projectID, "snapshot_version": v,
		"facts": factJSONList(db.Facts), "intents": db.Intents, "goals": db.Goals,
		"edges": retrieval.GraphRelations(db), "evidence": db.Evidence, "reviews": db.Reviews,
	})
}

func (s *Server) experienceCandidates(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	projection := q.Get("projection")
	if err := validatePlaybookProjection(projection); err != nil {
		retrievalError(w, err)
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	out, err := retrieval.Experiences(s.Store, retrieval.ExperienceQuery{Q: q.Get("q"), Intent: q.Get("intent"), Cursor: q.Get("cursor"), Limit: limit})
	if err != nil {
		retrievalError(w, err)
		return
	}
	for i := range out.Candidates {
		out.Candidates[i].Playbook = projectPlaybook(projection, out.Candidates[i].Playbook)
	}
	writeJSON(w, 200, out)
}
