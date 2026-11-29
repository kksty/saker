package api

// B (stigmergy) application behaviour: feature flag, autonomous registration,
// exclusive claim, release that keeps provenance, versioned intent notices and
// the ledger detail's review/evidence labels. They use the same temporary
// project and in-process participant identity as the existing agent tests.

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func enableSwarm(t *testing.T, f *agentFixture) {
	t.Helper()
	if err := f.p.SetSwarm(true); err != nil {
		t.Fatal(err)
	}
}

func swarmFact(t *testing.T, f *agentFixture, fact model.Fact) model.Fact {
	t.Helper()
	if fact.IntentID == "" {
		fact.IntentID = f.src.ID
	}
	if fact.Kind == "" {
		fact.Kind = "note"
	}
	if fact.Title == "" {
		fact.Title = "来源线索"
	}
	created, err := f.p.Store.AddFact(fact)
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func decodeSwarmIntent(t *testing.T, raw []byte) model.Intent {
	t.Helper()
	var resp struct {
		Intent model.Intent `json:"intent"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return resp.Intent
}

func TestSwarmSurfaceIsAbsentUntilTheProjectOptsIn(t *testing.T) {
	f := newAgentFixture(t)
	rec := f.call(t, f.srcID, http.MethodGet, "/api/swarm/intents", nil)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "swarm_disabled") {
		t.Fatalf("default-off list = %d %s", rec.Code, rec.Body.String())
	}
	rec = call(t, f.srv, http.MethodGet, "/api/swarm/intents", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("console list on an A-mode project = %d %s", rec.Code, rec.Body.String())
	}
	enableSwarm(t, f)
	if rec := f.call(t, f.srcID, http.MethodGet, "/api/swarm/intents", nil); rec.Code != http.StatusOK {
		t.Fatalf("enabled list = %d %s", rec.Code, rec.Body.String())
	}
}

func TestSwarmRegistrationRecordsSourceAcceptanceConstraintsAndClaim(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	source := swarmFact(t, f, model.Fact{Title: "已观察到的入口线索"})
	rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents", map[string]any{
		"title":       "验证入口",
		"description": "沿线索做下一步",
		"eval":        "能复现访问并留下原始响应",
		"constraints": "沿用项目内置约束；不扩大目标范围",
		"sources":     []map[string]string{{"kind": "fact", "id": source.ID, "note": "线索来自上一轮"}},
		"claim":       true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("register = %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Intent model.Intent `json:"intent"`
		Detail string       `json:"detail"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	in := created.Intent
	if in.Status != model.StatusClaimed || in.ClaimedBy != f.srcID.ParticipantID || in.CreatedBy != f.srcID.ParticipantID {
		t.Fatalf("registered row = %+v", in)
	}
	if len(in.Sources) != 1 || in.Sources[0].ID != source.ID {
		t.Fatalf("sources = %+v", in.Sources)
	}
	if !swarmContains(in.ContextFactIDs, source.ID) {
		t.Fatalf("source fact is not readable as context: %+v", in.ContextFactIDs)
	}
	if created.Detail != "/api/swarm/intents/"+in.ID {
		t.Fatalf("detail link = %q", created.Detail)
	}
	// The detail projection resolves the source and shows current state.
	rec = f.call(t, f.srcID, http.MethodGet, "/api/swarm/intents/"+in.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail = %d %s", rec.Code, rec.Body.String())
	}
	var detail struct {
		Acceptance    string `json:"acceptance"`
		Constraints   string `json:"constraints"`
		ClaimedBy     string `json:"claimed_by"`
		RecordVersion uint64 `json:"record_version"`
		Sources       []struct {
			ID          string `json:"id"`
			ReviewLabel string `json:"review_label"`
			Missing     bool   `json:"missing"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Acceptance == "" || detail.Constraints == "" || detail.ClaimedBy != f.srcID.ParticipantID {
		t.Fatalf("detail contract fields = %+v", detail)
	}
	if detail.RecordVersion == 0 {
		t.Fatal("detail has no intent record version")
	}
	if len(detail.Sources) != 1 || detail.Sources[0].ID != source.ID || detail.Sources[0].Missing {
		t.Fatalf("resolved sources = %+v", detail.Sources)
	}
	if detail.Sources[0].ReviewLabel != "线索（note 不复核）" {
		t.Fatalf("note source label = %q", detail.Sources[0].ReviewLabel)
	}
}

func TestSwarmRegistrationRefusesMissingOrInventedContractFields(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	base := func() map[string]any {
		return map[string]any{
			"title":       "下一步",
			"description": "d",
			"eval":        "完成标准",
			"constraints": "项目约束",
			"sources":     []map[string]string{{"kind": "fact", "id": "f_missing"}},
		}
	}
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents", base()); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "source_missing") {
		t.Fatalf("invented source = %d %s", rec.Code, rec.Body.String())
	}
	body := base()
	body["sources"] = []map[string]string{}
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing source = %d %s", rec.Code, rec.Body.String())
	}
	body = base()
	source := swarmFact(t, f, model.Fact{Title: "真实来源"})
	body["sources"] = []map[string]string{{"kind": "fact", "id": source.ID}}
	body["eval"] = ""
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing acceptance = %d %s", rec.Code, rec.Body.String())
	}
	body["eval"] = "完成标准"
	body["constraints"] = ""
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing constraints = %d %s", rec.Code, rec.Body.String())
	}
}

func TestSwarmConcurrentClaimHasOneWinnerAndOneRun(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	// Paused on purpose: this case is about the claim transaction, and a running
	// B project would materialise the winner into a run before the assertion.
	if rec := call(t, f.srv, http.MethodPost, "/api/project/pause", nil); rec.Code != http.StatusOK {
		t.Fatalf("pause = %d %s", rec.Code, rec.Body.String())
	}
	target := mustIntentForSwarm(t, f, "待认领意图")
	var wg sync.WaitGroup
	codes := make([]int, 0, 2)
	var mu sync.Mutex
	for _, id := range []collab.Identity{f.srcID, f.tgtID} {
		wg.Add(1)
		go func(id collab.Identity) {
			defer wg.Done()
			rec := f.call(t, id, http.MethodPost, "/api/swarm/intents/"+target.ID+"/claim", nil)
			mu.Lock()
			codes = append(codes, rec.Code)
			mu.Unlock()
		}(id)
	}
	wg.Wait()
	if len(codes) != 2 || !((codes[0] == http.StatusOK && codes[1] == http.StatusConflict) || (codes[1] == http.StatusOK && codes[0] == http.StatusConflict)) {
		t.Fatalf("claim codes = %v, want exactly one 200 and one 409", codes)
	}
	claimed, _ := f.p.Store.GetIntent(target.ID)
	if claimed.Status != model.StatusClaimed || claimed.ClaimedBy == "" {
		t.Fatalf("claimed row = %+v", claimed)
	}
	if claimed.Attempts != 1 {
		t.Fatalf("claim should advance the generation once, attempts = %d", claimed.Attempts)
	}
	if runs := f.p.Store.Runs(); len(runs) != 0 {
		t.Fatalf("a claim must not start a run while dispatch is paused: %+v", runs)
	}
	if rec := call(t, f.srv, http.MethodPost, "/api/project/resume", nil); rec.Code != http.StatusOK {
		t.Fatalf("resume = %d %s", rec.Code, rec.Body.String())
	}
	waitSwarm(t, "恢复后认领没有变成运行", func() bool { return len(f.p.Store.Runs()) == 1 })
	if got := f.p.Store.Runs()[0]; got.Generation != claimed.Attempts {
		t.Fatalf("the run generation = %d, want the claim's %d", got.Generation, claimed.Attempts)
	}
}

func TestSwarmReleaseKeepsSourcesAndProducedFacts(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	// Paused so the claim stays a reservation the release can act on.
	f.srv.SetPaused(true)
	source := swarmFact(t, f, model.Fact{Title: "来源"})
	rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents", map[string]any{
		"title": "下一步", "description": "d", "eval": "验收", "constraints": "约束",
		"sources": []map[string]string{{"kind": "fact", "id": source.ID}}, "claim": true,
	})
	in := decodeSwarmIntent(t, rec.Body.Bytes())
	output := swarmFact(t, f, model.Fact{IntentID: in.ID, Kind: "vuln", Title: "已产出的结论"})
	rec = f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents/"+in.ID+"/release", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("release = %d %s", rec.Code, rec.Body.String())
	}
	released := decodeSwarmIntent(t, rec.Body.Bytes())
	if released.Status != model.StatusPending || released.ClaimedBy != "" {
		t.Fatalf("released row = %+v", released)
	}
	if len(released.Sources) != 1 || released.Sources[0].ID != source.ID {
		t.Fatalf("sources were lost on release: %+v", released.Sources)
	}
	got, ok := f.p.Store.FactByID(output.ID)
	if !ok || got.IntentID != in.ID {
		t.Fatalf("produced fact was lost on release: %+v ok=%v", got, ok)
	}
	// A non-claimant cannot release a claim it does not hold.
	rec = f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents/"+in.ID+"/release", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("release by a non-claimant = %d %s", rec.Code, rec.Body.String())
	}
}

func TestSwarmNoticeCarriesIntentRecordVersionAndCoalesces(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	// Paused so the claim stays a claim and the notice is about the ledger row,
	// not about a run start.
	f.srv.SetPaused(true)
	target := mustIntentForSwarm(t, f, "被订阅的下一步")
	// Subscribing is a write on the caller's own direction.
	rec := f.call(t, f.tgtID, http.MethodPost, "/api/swarm/intents/"+f.target.ID+"/subscribe", map[string]any{
		"intent_ids": []string{target.ID},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("subscribe = %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents/"+target.ID+"/claim", nil); rec.Code != http.StatusOK {
		t.Fatalf("claim = %d %s", rec.Code, rec.Body.String())
	}
	pending := f.p.Store.PendingFor(f.tgtID.ParticipantID)
	notices := noticesOfKind(pending, model.NoticeKindIntent)
	if len(notices) != 1 {
		t.Fatalf("claim notice = %+v", notices)
	}
	rec = f.call(t, f.tgtID, http.MethodGet, "/api/swarm/intents/"+target.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail = %d %s", rec.Code, rec.Body.String())
	}
	var detail struct {
		RecordVersion uint64 `json:"record_version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if notices[0].NoticeVersion != detail.RecordVersion {
		t.Fatalf("notice version = %d, detail version = %d", notices[0].NoticeVersion, detail.RecordVersion)
	}
	if !strings.Contains(notices[0].Text, "认领") || strings.Contains(notices[0].Text, "总结") {
		t.Fatalf("notice text = %q", notices[0].Text)
	}
	// Release coalesces into the same queued pointer; no second row appears.
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents/"+target.ID+"/release", nil); rec.Code != http.StatusOK {
		t.Fatalf("release = %d %s", rec.Code, rec.Body.String())
	}
	notices = noticesOfKind(f.p.Store.PendingFor(f.tgtID.ParticipantID), model.NoticeKindIntent)
	if len(notices) != 1 || notices[0].Coalesced != 1 || !strings.Contains(notices[0].Text, "释放") {
		t.Fatalf("coalesced notices = %+v", notices)
	}
	// The prompt carries the pointer block; claiming it and ACKing records the
	// receipt separately from delivery.
	section := f.srv.startupInbox(f.tgtID.ParticipantID, "r_tgt", "", "")
	if !strings.Contains(section, "账本关系变化") || !strings.Contains(section, target.ID) {
		t.Fatalf("inbox section = %q", section)
	}
	notices = noticesOfKind(f.p.Store.PendingFor(f.tgtID.ParticipantID), model.NoticeKindIntent)
	if len(notices) != 0 {
		t.Fatalf("notice should be claimed by the prompt: %+v", notices)
	}
	rows := f.p.Store.MessagesFor(f.tgtID.ParticipantID, 0, 200)
	messageID := ""
	for _, m := range rows {
		if m.Kind == model.NoticeKindIntent {
			messageID = m.ID
			if m.Status != model.MessageAccepted {
				t.Fatalf("prompt delivery status = %s", m.Status)
			}
		}
	}
	if messageID == "" {
		t.Fatal("no intent notice row found")
	}
	rec = f.call(t, f.tgtID, http.MethodPost, "/api/messages/"+messageID+"/ack", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("ack = %d %s", rec.Code, rec.Body.String())
	}
	acked, _ := f.p.Store.MessageByID(messageID)
	if acked.Status != model.MessageConfirmed || acked.AckedAt == nil {
		t.Fatalf("acked notice = %+v", acked)
	}
}

func TestSwarmLedgerDetailShowsReviewClosedLabelAndEvidenceState(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	f.srv.SetReviewsDisabled(true)
	source := swarmFact(t, f, model.Fact{Title: "来源"})
	rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents", map[string]any{
		"title": "带产出的下一步", "description": "d", "eval": "验收", "constraints": "约束",
		"sources": []map[string]string{{"kind": "fact", "id": source.ID}},
	})
	in := decodeSwarmIntent(t, rec.Body.Bytes())
	ev, err := f.p.Store.AddEvidence(model.Evidence{
		IntentID: in.ID, Name: "proof.txt", URI: in.ID + "/proof.txt",
		Digest: strings.Repeat("a", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	output := swarmFact(t, f, model.Fact{
		IntentID: in.ID, Kind: "vuln", Title: "未复核结论", Status: "unverified",
		EvidenceIDs: []string{ev.ID},
	})
	rec = f.call(t, f.srcID, http.MethodGet, "/api/swarm/intents/"+in.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail = %d %s", rec.Code, rec.Body.String())
	}
	var detail struct {
		ReviewsDisabled bool `json:"reviews_disabled"`
		Outputs         []struct {
			ID          string `json:"id"`
			ReviewLabel string `json:"review_label"`
			Status      string `json:"status"`
		} `json:"outputs"`
		Evidence []struct {
			ID             string `json:"id"`
			Status         string `json:"status"`
			Label          string `json:"label"`
			DigestRecorded bool   `json:"digest_recorded"`
		} `json:"evidence"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if !detail.ReviewsDisabled {
		t.Fatal("detail does not report the closed review switch")
	}
	if len(detail.Outputs) != 1 || detail.Outputs[0].ID != output.ID {
		t.Fatalf("outputs = %+v", detail.Outputs)
	}
	if detail.Outputs[0].ReviewLabel != "未核验（复核关闭）" {
		t.Fatalf("closed-review label = %q", detail.Outputs[0].ReviewLabel)
	}
	foundEvidence := false
	for _, row := range detail.Evidence {
		if row.ID != ev.ID {
			continue
		}
		foundEvidence = true
		if row.Status != "preserved" || !row.DigestRecorded || row.Label != "已保全（摘要已记录）" {
			t.Fatalf("evidence row = %+v", row)
		}
	}
	if !foundEvidence {
		t.Fatalf("detail did not resolve the output's evidence: %+v", detail.Evidence)
	}
}

func mustIntentForSwarm(t *testing.T, f *agentFixture, title string) model.Intent {
	t.Helper()
	in, err := f.p.Store.CreateIntent(model.Intent{Title: title, Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func noticesOfKind(messages []model.Message, kind string) []model.Message {
	out := []model.Message{}
	for _, m := range messages {
		if m.Kind == kind {
			out = append(out, m)
		}
	}
	return out
}

func swarmContains(list []string, want string) bool {
	for _, value := range list {
		if value == want {
			return true
		}
	}
	return false
}
