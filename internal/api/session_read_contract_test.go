package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
)

// commanderSurfaceRequest is how the gate hands the commander's project-face
// call to a handler: the agent-surface marker and no participant identity (the
// gate attaches that only to the note, goal-definition and message writes).
func commanderSurfaceRequest(method, path string) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	return req.WithContext(WithAgentSurface(req.Context()))
}

// TestSessionFactReadCarriesEvidenceRowsButNoReviews pins what a harness
// session gets from the single-fact read. Failure it guards: the session
// branch answered empty evidence and review arrays, while both skills told the
// model to follow a fact to its original evidence through this call — the ids
// arrived, the rows (uri, digest, size, conditions) never did. Boundary: a
// review is the operator's independent record and stays out, and an evidence
// row owned by a report/verification run is hidden like every other support-run
// product. The operator's read keeps all rows and the review.
func TestSessionFactReadCarriesEvidenceRowsButNoReviews(t *testing.T) {
	f := newAgentFixture(t)
	// A row in the preserved store must carry its digest; the object itself is
	// never opened by a read.
	proofDigest, reviewDigest := strings.Repeat("a", 64), strings.Repeat("b", 64)
	proof, err := f.p.Store.AddEvidence(model.Evidence{
		IntentID: f.src.ID, URI: ".evidence/objects/" + proofDigest, Digest: proofDigest, Name: "proof.txt",
	})
	if err != nil {
		t.Fatal(err)
	}
	review, err := f.p.Store.AddRun(model.Run{IntentID: f.src.ID, Node: "local", Purpose: "verifier"})
	if err != nil {
		t.Fatal(err)
	}
	reviewProof, err := f.p.Store.AddEvidence(model.Evidence{
		RunID: review.ID, IntentID: f.src.ID, URI: ".evidence/objects/" + reviewDigest, Digest: reviewDigest, Name: "review.txt",
	})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := f.p.Store.AddFact(model.Fact{
		IntentID: f.src.ID, Kind: "vuln", Title: "带原件的结论", Doc: "正文",
		EvidenceIDs: []string{proof.ID, reviewProof.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Store.ReviewFact(model.Review{FactID: fact.ID, Verdict: "pass", VerifierRun: "fixture"}); err != nil {
		t.Fatal(err)
	}

	read := func(name string, rec *httptest.ResponseRecorder) (evidence []model.Evidence, reviews []model.Review) {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
		var one struct {
			Evidence []model.Evidence `json:"evidence"`
			Reviews  []model.Review   `json:"reviews"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &one); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return one.Evidence, one.Reviews
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"executor":   f.call(t, f.srcID, http.MethodGet, "/api/facts/"+fact.ID, nil),
		"commander":  serveMux(t, f.srv, commanderSurfaceRequest(http.MethodGet, "/api/facts/"+fact.ID)),
		"peers read": f.call(t, f.tgtID, http.MethodGet, "/api/facts/"+fact.ID, nil),
	} {
		evidence, reviews := read(name, rec)
		if len(evidence) != 1 || evidence[0].ID != proof.ID || evidence[0].URI == "" {
			t.Fatalf("%s: evidence rows = %+v, want only the engagement run's row", name, evidence)
		}
		if len(reviews) != 0 {
			t.Fatalf("%s: session read carried review records: %+v", name, reviews)
		}
	}
	evidence, reviews := read("operator", call(t, f.srv, http.MethodGet, "/api/facts/"+fact.ID, nil))
	if len(evidence) != 2 {
		t.Fatalf("operator evidence rows = %+v, want both", evidence)
	}
	if len(reviews) != 1 {
		t.Fatalf("operator reviews = %+v, want the record", reviews)
	}
}

// TestCommanderOpensAnOriginalFromItsSessionDirectory pins the path the
// commander skill names for an evidence row: the uri is relative to the
// project's cases root, and the commander's session directory is a sibling of
// cases, so from there the original opens as ../cases/<uri>. Failure it
// guards: the skill told the commander to judge a conclusion by its original
// and left it to resolve a cases-relative uri against its own session
// directory, where no such file exists. Boundary: only the layout inside the
// project directory is pinned — that the session's file tools reach it at all
// is the host's side (the scan node is rooted at the instance directory, above
// the project).
func TestCommanderOpensAnOriginalFromItsSessionDirectory(t *testing.T) {
	f := newAgentFixture(t)
	caseDir := filepath.Join(f.srv.CaseRoot, f.src.ID)
	if err := os.MkdirAll(caseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := filepath.Join(caseDir, "resp.txt")
	body := []byte("HTTP/1.1 200 OK\r\n\r\noriginal response")
	if err := os.WriteFile(raw, body, 0o644); err != nil {
		t.Fatal(err)
	}
	preserved, err := evidence.Preserve(f.srv.CaseRoot, raw)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := f.p.Store.AddEvidence(model.Evidence{
		IntentID: f.src.ID, URI: preserved.URI, Digest: preserved.Digest, Size: preserved.Size, Name: "resp.txt",
	})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := f.p.Store.AddFact(model.Fact{
		IntentID: f.src.ID, Kind: "vuln", Title: "带原件的结论", Doc: "正文", EvidenceIDs: []string{proof.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := serveMux(t, f.srv, commanderSurfaceRequest(http.MethodGet, "/api/facts/"+fact.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("commander read: %d %s", rec.Code, rec.Body.String())
	}
	var one struct {
		Evidence []model.Evidence `json:"evidence"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	if len(one.Evidence) != 1 {
		t.Fatalf("evidence rows = %+v, want the preserved original", one.Evidence)
	}
	uri := one.Evidence[0].URI
	if uri != ".evidence/objects/"+preserved.Digest {
		t.Fatalf("row uri = %q, want the cases-relative object address", uri)
	}
	// The hop the skill documents, taken from the commander's session directory.
	opened := filepath.Join(f.srv.CommanderDir(), filepath.FromSlash("../cases/"+uri))
	got, err := os.ReadFile(opened)
	if err != nil {
		t.Fatalf("the documented path does not open the original: %v", err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("opened bytes differ from the admitted original: %q", got)
	}
}

// The single-fact HTTP read's top-level `version` is the current record/row
// revision, and it moves on a title-only edit while the assertion's
// claim_version stays put. The CLI's facts --ids `record_version` is read from
// this field; neither is the snapshot epoch/seq.
func TestFactDetailTopLevelVersionFollowsRecordVersion(t *testing.T) {
	s, p := newBindingServer(t)
	f, err := p.Store.AddFact(model.Fact{Kind: "note", Title: "before title"})
	if err != nil {
		t.Fatal(err)
	}
	_, before, ok := p.Store.FactVersion(f.ID)
	if !ok || before == 0 {
		t.Fatalf("fixture record version = %d, ok=%v", before, ok)
	}
	if _, err := p.Store.UpdateFact(f.ID, func(cur *model.Fact) { cur.Title = "after title" }); err != nil {
		t.Fatal(err)
	}
	_, after, _ := p.Store.FactVersion(f.ID)
	if after <= before {
		t.Fatalf("title-only edit did not move record version: %d -> %d", before, after)
	}
	rec := call(t, s, http.MethodGet, "/api/facts/"+f.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("fact detail = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Version uint64 `json:"version"`
		Fact    struct {
			Title        string `json:"title"`
			ClaimVersion uint64 `json:"claim_version"`
		} `json:"fact"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Version != after {
		t.Fatalf("top-level version = %d, want record version %d", out.Version, after)
	}
	if out.Fact.ClaimVersion != 1 {
		t.Fatalf("title-only edit moved claim_version: %d", out.Fact.ClaimVersion)
	}
	if out.Fact.Title != "after title" {
		t.Fatalf("title = %q", out.Fact.Title)
	}
}

// probeEmbedder is the smallest embedder that lets one index page build.
type probeEmbedder struct{}

func (probeEmbedder) Key() string  { return "probe-model" }
func (probeEmbedder) Name() string { return "probe" }
func (probeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, retrieval.EmbeddingUsage, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = []float32{0, 1}
	}
	return out, retrieval.EmbeddingUsage{Tokens: len(texts), Requests: 1}, nil
}

// TestCommanderBuildsTheIndexWhileADirectionIsRefused pins who may trigger
// the semantic index. Failure it guards: indexFacts answered 404 to every
// harness session, while the session write allowlist named
// POST /api/retrieval/index for the commander and a semantic search that
// outran its index answered 409 with that very URL. Boundary: a direction's
// identity is still refused, and the participant face carries no such route —
// indexing is the coordinator's call, not a direction's.
func TestCommanderBuildsTheIndexWhileADirectionIsRefused(t *testing.T) {
	f := newAgentFixture(t)
	f.srv.Embedder = probeEmbedder{}
	if _, err := f.p.Store.AddFact(model.Fact{IntentID: f.src.ID, Kind: "note", Title: "待索引的事实"}); err != nil {
		t.Fatal(err)
	}

	rec := serveMux(t, f.srv, commanderSurfaceRequest(http.MethodPost, "/api/retrieval/index"))
	if rec.Code != http.StatusOK {
		t.Fatalf("commander index: %d %s", rec.Code, rec.Body.String())
	}
	var page retrieval.IndexPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Indexed != 1 || page.Usage.Tokens != 1 {
		t.Fatalf("index page = %+v, want the one fact embedded", page)
	}

	// A direction's identity never gets past the handler, whichever face it
	// arrives on; the participant face has stopped registering the route.
	direction := commanderSurfaceRequest(http.MethodPost, "/api/retrieval/index")
	direction = direction.WithContext(WithIdentity(direction.Context(), f.srcID))
	if rec = serveMux(t, f.srv, direction); rec.Code != http.StatusNotFound {
		t.Fatalf("direction on the project face: %d %s", rec.Code, rec.Body.String())
	}
	if rec = f.call(t, f.srcID, http.MethodPost, "/api/retrieval/index", map[string]any{}); rec.Code != http.StatusNotFound {
		t.Fatalf("direction on the participant face: %d %s", rec.Code, rec.Body.String())
	}
}
