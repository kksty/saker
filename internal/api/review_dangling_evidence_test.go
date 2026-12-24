package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

const danglingEvidenceID = "e_doesnotexist000000000000000000"

func TestVerifyQueuesFactWithDanglingEvidenceAndOnlyRecordsAVerdict(t *testing.T) {
	ex := &batchExec{body: `{"verdict":"pass","notes":"重跑一致","proof":"p"}`}
	_, st, mux := newBatchServer(t, ex)
	f, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "引用了不存在的原件",
		Origin: model.OriginDeclared, EvidenceIDs: []string{danglingEvidenceID},
	})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := st.FactByID(f.ID)

	code, out := doPost(t, mux, "/api/facts/"+f.ID+"/verify")
	t.Logf("POST /api/facts/%s/verify -> %d %v", f.ID, code, out)
	if code != http.StatusAccepted {
		t.Fatalf("悬空引用复核 = %d %v，want 202（准入只看类别与是否撤回）", code, out)
	}
	waitFor(t, 5*time.Second, func() bool { return len(st.Reviews(f.ID)) == 1 })
	revs := st.Reviews(f.ID)
	if revs[0].Verdict != "pass" || revs[0].ClaimVersion != f.ClaimVersion {
		t.Fatalf("record = %+v，want pass at v%d", revs[0], f.ClaimVersion)
	}
	got, _ := st.FactByID(f.ID)
	if got.Withdrawn() || got.ClaimVersion != before.ClaimVersion || got.ClaimHash != before.ClaimHash {
		t.Fatalf("核验改了事实：%+v -> %+v", before, got)
	}
}

func TestBatchQueuesFactWithDanglingEvidence(t *testing.T) {
	ex := &batchExec{body: `{"verdict":"pass","notes":"重跑一致","proof":"p"}`}
	s, st, mux := newBatchServer(t, ex)
	f, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "批量里的悬空引用",
		Origin: model.OriginDeclared, EvidenceIDs: []string{danglingEvidenceID},
	})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := st.FactByID(f.ID)

	code, out := doPost(t, mux, "/api/facts/verify-pending")
	t.Logf("POST /api/facts/verify-pending -> %d %v", code, out)
	if code != http.StatusAccepted {
		t.Fatalf("批量 = %d %v，want 202", code, out)
	}
	if queued, _ := out["queued"].(float64); queued != 1 {
		t.Fatalf("批量排了 %v 条，want 1（vuln 且未撤回就该进批次）", out["queued"])
	}
	if skipped, _ := out["skipped"].(float64); skipped != 0 {
		t.Fatalf("skipped = %v，want 0（没有在跑的核验）", out["skipped"])
	}
	waitFor(t, 5*time.Second, func() bool {
		s.verifyBatchMu.Lock()
		defer s.verifyBatchMu.Unlock()
		return !s.verifyBatch
	})
	if revs := st.Reviews(f.ID); len(revs) != 1 {
		t.Fatalf("写了 %d 条判定，want 1", len(revs))
	}
	if got, _ := st.FactByID(f.ID); got.Withdrawn() || got.ClaimVersion != before.ClaimVersion {
		t.Fatalf("批量核验改了事实：%+v", got)
	}
}
