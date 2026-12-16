package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// declSessionCall issues one participant-face request as the declaration
// fixture's own run identity.
func declSessionCall(t *testing.T, f *declarationFixture, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req = req.WithContext(WithIdentity(req.Context(), f.id))
	rec := httptest.NewRecorder()
	f.server.AgentHandler().ServeHTTP(rec, req)
	return rec
}

// promptFactBlock returns the rendered row that starts with "### <id> · " and
// stops at the next fact row or section heading.
func promptFactBlock(prompt, factID string) string {
	marker := "### " + factID + " · "
	at := strings.Index(prompt, marker)
	if at < 0 {
		return ""
	}
	rest := prompt[at:]
	if next := strings.Index(rest[len(marker):], "\n### "); next >= 0 {
		rest = rest[:len(marker)+next]
	}
	if next := strings.Index(rest, "\n## "); next >= 0 {
		rest = rest[:next]
	}
	return rest
}

// P0-1: a declared citation that cannot become evidence — a file that was
// already missing, or a URL with no bytes — is stored in Fact.Refs, not in
// EvidenceIDs and not in the retained declared-path set (PendingEvidence). The
// read surfaces must show that gap without inventing evidence or new persisted
// fields. This drives the real structured-declaration path (DeclareStructured)
// for missing-only, mixed real+missing, URL-only and a fully preserved control,
// then checks the prompt, operator+session readiness, the HTTP fact list/detail
// and the coverage receipt.
func TestDeclaredStructuredMissingAndRefCitationsReadTruthfully(t *testing.T) {
	f := newDeclarationFixture(t)
	rawDir := filepath.Join(f.work, "raw")
	if err := os.MkdirAll(rawDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ok.txt", "good.txt"} {
		if err := os.WriteFile(filepath.Join(rawDir, name), []byte("real proof bytes for "+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	missing := f.declare(t, map[string]any{
		"declaration_id": "decl-missing", "title": "缺失材料的结论",
		"summary": "文件不在 case 目录", "evidence": []string{"raw/missing.txt"},
	})
	mixed := f.declare(t, map[string]any{
		"declaration_id": "decl-mixed", "title": "部分缺失的结论",
		"summary": "两份声明，其中一份不可读", "evidence": []string{"raw/ok.txt", "raw/missing.txt"},
	})
	urlOnly := f.declare(t, map[string]any{
		"declaration_id": "decl-url", "title": "只有外部链接的结论",
		"summary": "只留外部链接", "evidence": []any{map[string]any{"url": "https://target.example/admin"}},
	})
	good := f.declare(t, map[string]any{
		"declaration_id": "decl-good", "title": "原件齐全的结论",
		"summary": "文件可读", "evidence": []string{"raw/good.txt"},
	})
	missingID, _ := missing["fact_id"].(string)
	mixedID, _ := mixed["fact_id"].(string)
	urlOnlyID, _ := urlOnly["fact_id"].(string)
	goodID, _ := good["fact_id"].(string)
	for _, id := range []string{missingID, mixedID, urlOnlyID, goodID} {
		if id == "" {
			t.Fatalf("declaration returned no fact id: %+v", []map[string]any{missing, mixed, urlOnly, good})
		}
	}
	// The declaration response still reports the failed citation as a warning;
	// the read surfaces are where the citation itself must become visible.
	if w, _ := missing["warnings"].([]any); len(w) == 0 {
		t.Fatalf("missing-file declaration reported no warning: %+v", missing)
	}

	// Ledger truth: refs hold the no-byte citations; no evidence row and no
	// pending declaration is invented for them, and nothing new is persisted.
	ledgerFact := func(id string) model.Fact {
		t.Helper()
		fact, ok := f.server.Store.FactByID(id)
		if !ok {
			t.Fatalf("fact %s missing", id)
		}
		return fact
	}
	missingFact := ledgerFact(missingID)
	if len(missingFact.EvidenceIDs) != 0 || len(missingFact.PendingEvidence) != 0 ||
		len(missingFact.Refs) != 1 || missingFact.Refs[0] != (model.Ref{Scheme: model.RefFile, Locator: "raw/missing.txt"}) {
		t.Fatalf("missing-file fact = ids:%v pending:%v refs:%+v", missingFact.EvidenceIDs, missingFact.PendingEvidence, missingFact.Refs)
	}
	mixedFact := ledgerFact(mixedID)
	if len(mixedFact.EvidenceIDs) != 1 || len(mixedFact.PendingEvidence) != 0 ||
		len(mixedFact.Refs) != 1 || mixedFact.Refs[0] != (model.Ref{Scheme: model.RefFile, Locator: "raw/missing.txt"}) {
		t.Fatalf("mixed fact = ids:%v pending:%v refs:%+v", mixedFact.EvidenceIDs, mixedFact.PendingEvidence, mixedFact.Refs)
	}
	urlFact := ledgerFact(urlOnlyID)
	if len(urlFact.EvidenceIDs) != 0 || len(urlFact.PendingEvidence) != 0 ||
		len(urlFact.Refs) != 1 || urlFact.Refs[0] != (model.Ref{Scheme: model.RefURL, Locator: "https://target.example/admin"}) {
		t.Fatalf("url-only fact = ids:%v pending:%v refs:%+v", urlFact.EvidenceIDs, urlFact.PendingEvidence, urlFact.Refs)
	}
	goodFact := ledgerFact(goodID)
	if len(goodFact.EvidenceIDs) != 1 || len(goodFact.PendingEvidence) != 0 || len(goodFact.Refs) != 0 {
		t.Fatalf("good fact = ids:%v pending:%v refs:%+v", goodFact.EvidenceIDs, goodFact.PendingEvidence, goodFact.Refs)
	}

	// Mount the four facts and read the task book.
	in, err := f.server.Store.CreateIntent(model.Intent{
		Title:       "读取缺失引用",
		FromFactIDs: []string{missingID, mixedID, urlOnlyID, goodID},
	})
	if err != nil {
		t.Fatal(err)
	}
	db := f.server.Store.Snapshot()
	prompt := BuildPrompt(db, in, "", "", "", 0, false)
	block := func(id string) string {
		t.Helper()
		out := promptFactBlock(prompt, id)
		if out == "" {
			t.Fatalf("prompt has no row for %s:\n%s", id, prompt)
		}
		return out
	}
	for name, tc := range map[string]struct {
		id   string
		want []string
		bad  []string
	}{
		"missing-only": {
			id: missingID,
			want: []string{
				"证据：已登记 0 条",
				"引用：另有 1 项引用无已登记原件（不计入已登记证据）：file:raw/missing.txt",
			},
			bad: []string{"未声明证据", "证据：无（"},
		},
		"mixed": {
			id: mixedID,
			want: []string{
				"证据：已登记 1 条",
				"引用：另有 1 项引用无已登记原件（不计入已登记证据）：file:raw/missing.txt",
			},
			bad: []string{"未声明证据", "未完整保全"},
		},
		"url-only": {
			id: urlOnlyID,
			want: []string{
				"证据：已登记 0 条",
				"引用：另有 1 项引用无已登记原件（不计入已登记证据）：url:https://target.example/admin",
			},
			bad: []string{"未声明证据"},
		},
		"good": {
			id:   goodID,
			want: []string{"证据：已登记 1 条"},
			bad:  []string{"引用：", "未声明证据", "未完整保全"},
		},
	} {
		got := block(tc.id)
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Fatalf("prompt %s row missing %q:\n%s", name, want, got)
			}
		}
		for _, bad := range tc.bad {
			if strings.Contains(got, bad) {
				t.Fatalf("prompt %s row carries misleading %q:\n%s", name, bad, got)
			}
		}
	}
	if strings.Contains(prompt, "未声明证据") {
		t.Fatalf("prompt calls a declared-with-refs fact 未声明证据:\n%s", prompt)
	}

	// Readiness: refs on recorded rows only, operator and session alike, and the
	// declared path set still never travels there.
	wantRefs := map[string][]model.Ref{
		missingID: {{Scheme: model.RefFile, Locator: "raw/missing.txt"}},
		mixedID:   {{Scheme: model.RefFile, Locator: "raw/missing.txt"}},
		urlOnlyID: {{Scheme: model.RefURL, Locator: "https://target.example/admin"}},
	}
	checkReadiness := func(name string, rows map[string]map[string]any) {
		t.Helper()
		for id, want := range wantRefs {
			if got := rowRefList(t, rows[id]); !refsEqual(got, want) {
				t.Fatalf("%s readiness %s refs = %+v, want %+v", name, id, got, want)
			}
		}
		if _, present := rows[goodID]["refs"]; present {
			t.Fatalf("%s readiness emitted refs for a fact without refs: %v", name, rows[goodID])
		}
	}
	direct := sReadinessRows(t, f.server.readiness(db, in, false))
	checkReadiness("projection", direct)
	opReady := call(t, f.server, http.MethodGet, "/api/intents/"+in.ID+"/readiness", nil)
	if opReady.Code != http.StatusOK {
		t.Fatalf("operator readiness = %d %s", opReady.Code, opReady.Body.String())
	}
	checkReadiness("operator", readinessRows(t, opReady.Body.Bytes()))
	sessReady := declSessionCall(t, f, http.MethodGet, "/api/intents/"+in.ID+"/readiness", nil)
	if sessReady.Code != http.StatusOK {
		t.Fatalf("session readiness = %d %s", sessReady.Code, sessReady.Body.String())
	}
	checkReadiness("session", readinessRows(t, sessReady.Body.Bytes()))
	for _, leaked := range []string{"raw/declared", "pending_evidence"} {
		if strings.Contains(opReady.Body.String(), leaked) {
			t.Fatalf("readiness leaked %q: %s", leaked, opReady.Body.String())
		}
	}

	// HTTP fact list/detail: refs already ride on the wire and must stay
	// truthful for both the participant view (factView) and the operator view
	// (factJSON), with no pending_evidence and no invented declared readout.
	sessList := declSessionCall(t, f, http.MethodGet, "/api/facts?intent="+f.intent.ID, nil)
	if sessList.Code != http.StatusOK {
		t.Fatalf("session fact list = %d %s", sessList.Code, sessList.Body.String())
	}
	sessFacts := factRows(t, jsonObject(t, sessList.Body.Bytes()))
	for id, want := range wantRefs {
		row, ok := sessFacts[id]
		if !ok {
			t.Fatalf("session fact list missing %s", id)
		}
		if got := rowRefList(t, row); !refsEqual(got, want) {
			t.Fatalf("session list %s refs = %+v, want %+v", id, got, want)
		}
	}
	if got := sessFacts[missingID]["evidence"]; got != float64(0) {
		t.Fatalf("session list missing-only evidence = %v", got)
	}
	if got := sessFacts[mixedID]["evidence"]; got != float64(1) {
		t.Fatalf("session list mixed evidence = %v", got)
	}
	if _, present := sessFacts[goodID]["refs"]; present {
		t.Fatalf("session list good row emitted refs: %v", sessFacts[goodID])
	}

	opList := call(t, f.server, http.MethodGet, "/api/facts?intent="+f.intent.ID, nil)
	if opList.Code != http.StatusOK {
		t.Fatalf("operator fact list = %d %s", opList.Code, opList.Body.String())
	}
	opFacts := factRows(t, jsonObject(t, opList.Body.Bytes()))
	for id, want := range wantRefs {
		row, ok := opFacts[id]
		if !ok {
			t.Fatalf("operator fact list missing %s", id)
		}
		if got := rowRefList(t, row); !refsEqual(got, want) {
			t.Fatalf("operator list %s refs = %+v, want %+v", id, got, want)
		}
		if _, present := row["declared_evidence"]; present {
			t.Fatalf("operator list %s invented declared evidence: %v", id, row)
		}
	}

	for _, tc := range []struct{ name, id string }{
		{"missing", missingID},
		{"mixed", mixedID},
		{"url", urlOnlyID},
	} {
		path := "/api/facts/" + tc.id
		opRec := call(t, f.server, http.MethodGet, path, nil)
		if opRec.Code != http.StatusOK {
			t.Fatalf("operator detail %s = %d %s", tc.name, opRec.Code, opRec.Body.String())
		}
		opRow, _ := jsonObject(t, opRec.Body.Bytes())["fact"].(map[string]any)
		if opRow == nil {
			t.Fatalf("operator detail %s has no fact object: %s", tc.name, opRec.Body.String())
		}
		if got := rowRefList(t, opRow); !refsEqual(got, wantRefs[tc.id]) {
			t.Fatalf("operator detail %s refs = %+v, want %+v", tc.name, got, wantRefs[tc.id])
		}
		if _, present := opRow["declared_evidence"]; present {
			t.Fatalf("operator detail %s invented declared evidence: %v", tc.name, opRow)
		}
		sessRec := declSessionCall(t, f, http.MethodGet, path, nil)
		if sessRec.Code != http.StatusOK {
			t.Fatalf("session detail %s = %d %s", tc.name, sessRec.Code, sessRec.Body.String())
		}
		sessRow, _ := jsonObject(t, sessRec.Body.Bytes())["fact"].(map[string]any)
		if sessRow == nil {
			t.Fatalf("session detail %s has no fact object: %s", tc.name, sessRec.Body.String())
		}
		if got := rowRefList(t, sessRow); !refsEqual(got, wantRefs[tc.id]) {
			t.Fatalf("session detail %s refs = %+v, want %+v", tc.name, got, wantRefs[tc.id])
		}
	}

	// Coverage: refs keep the mixed and refs-only facts partial; only the
	// fact whose declared citation is a verifiable registered original is full.
	goal, err := f.server.Store.AddGoal(model.Goal{Statement: "覆盖这些结论"})
	if err != nil {
		t.Fatal(err)
	}
	receipt := f.server.coverageReceipt(goal.ID, []string{missingID, mixedID, urlOnlyID, goodID})
	if len(receipt.Full) != 1 || receipt.Full[0].Fact != goodID {
		t.Fatalf("receipt full bucket = %+v, want only the fully preserved fact", receipt.Full)
	}
	partial := map[string]string{}
	for _, it := range receipt.Partial {
		partial[it.Fact] = it.Reason
	}
	if got := partial[mixedID]; got != refsAlsoPartialReason {
		t.Fatalf("receipt mixed reason = %q, want %q", got, refsAlsoPartialReason)
	}
	for _, id := range []string{missingID, urlOnlyID} {
		if got := partial[id]; got != "只有引用，没有可核对的原件" {
			t.Fatalf("receipt %s reason = %q, want the refs-only wording", id, got)
		}
	}

	// A withdrawn fact with refs: the prompt and both readiness views must not
	// newly expose its citations, and the session detail is the withheld
	// placeholder with no refs. Missing mounts expose no refs either.
	withdrawnOut := f.declare(t, map[string]any{
		"declaration_id": "decl-withdrawn", "title": "撤回的缺失结论",
		"summary": "之后会被撤回", "evidence": []string{"raw/withdrawn-missing.txt"},
	})
	withdrawnID, _ := withdrawnOut["fact_id"].(string)
	wrec := declSessionCall(t, f, http.MethodPost, "/api/facts/"+withdrawnID+"/withdraw", map[string]any{"reason": "测试撤回：不再作为依据"})
	if wrec.Code != http.StatusOK {
		t.Fatalf("withdraw = %d %s", wrec.Code, wrec.Body.String())
	}
	in2, err := f.server.Store.CreateIntent(model.Intent{
		Title:       "撤回与缺失挂载",
		FromFactIDs: []string{withdrawnID, "f_missing"},
	})
	if err != nil {
		t.Fatal(err)
	}
	db2 := f.server.Store.Snapshot()
	prompt2 := BuildPrompt(db2, in2, "", "", "", 0, false)
	if strings.Contains(prompt2, "withdrawn-missing.txt") || strings.Contains(prompt2, "引用：") {
		t.Fatalf("prompt exposed refs for a withdrawn row:\n%s", prompt2)
	}
	withdrawnBlock := promptFactBlock(prompt2, withdrawnID)
	// The withdrawn caveat is emitted before the "### id" row, so check the
	// prompt as a whole; the row itself must carry none of the old content.
	if !strings.Contains(prompt2, "【已撤回") {
		t.Fatalf("prompt lost the withdrawn marker for %s:\n%s", withdrawnID, withdrawnBlock)
	}
	for name, rows := range map[string]map[string]map[string]any{
		"operator": readinessRows(t, func() []byte {
			rec := call(t, f.server, http.MethodGet, "/api/intents/"+in2.ID+"/readiness", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("operator readiness in2 = %d %s", rec.Code, rec.Body.String())
			}
			return rec.Body.Bytes()
		}()),
		"session": readinessRows(t, func() []byte {
			rec := declSessionCall(t, f, http.MethodGet, "/api/intents/"+in2.ID+"/readiness", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("session readiness in2 = %d %s", rec.Code, rec.Body.String())
			}
			return rec.Body.Bytes()
		}()),
	} {
		for _, id := range []string{withdrawnID, "f_missing"} {
			if _, present := rows[id]["refs"]; present {
				t.Fatalf("%s readiness newly exposed refs on %s row: %v", name, rows[id]["status"], rows[id])
			}
		}
	}
	withdrawnDetail := declSessionCall(t, f, http.MethodGet, "/api/facts/"+withdrawnID, nil)
	if withdrawnDetail.Code != http.StatusOK {
		t.Fatalf("session withdrawn detail = %d %s", withdrawnDetail.Code, withdrawnDetail.Body.String())
	}
	if strings.Contains(withdrawnDetail.Body.String(), "withdrawn-missing.txt") ||
		strings.Contains(withdrawnDetail.Body.String(), `"refs"`) {
		t.Fatalf("session withdrawn detail leaked refs: %s", withdrawnDetail.Body.String())
	}
	if !strings.Contains(withdrawnDetail.Body.String(), `"withheld"`) {
		t.Fatalf("session withdrawn detail is not the withheld placeholder: %s", withdrawnDetail.Body.String())
	}
}

// sReadinessRows projects a readiness result into the same JSON-shaped map the
// HTTP checks use, so the direct and HTTP views are compared identically.
func sReadinessRows(t *testing.T, got intentReadiness) map[string]map[string]any {
	t.Helper()
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	return readinessRows(t, raw)
}

// factRows indexes the "facts" array of a list response by fact id.
func factRows(t *testing.T, page map[string]any) map[string]map[string]any {
	t.Helper()
	list, _ := page["facts"].([]any)
	out := make(map[string]map[string]any, len(list))
	for _, item := range list {
		row, _ := item.(map[string]any)
		id, _ := row["id"].(string)
		if id != "" {
			out[id] = row
		}
	}
	return out
}
