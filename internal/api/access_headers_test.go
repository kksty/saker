package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/access"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func headersTestIdentities(t *testing.T, s *Server) []collab.Identity {
	t.Helper()
	ids := make([]collab.Identity, 2)
	for i := range ids {
		in, err := s.Store.CreateIntent(model.Intent{Title: fmt.Sprintf("凭据执行者 %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		claimed, run, err := s.Store.StartIntentRun(in.ID, "local", "", model.Run{})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = collab.Identity{
			IntentID: in.ID, RunID: run.ID, ParticipantID: collab.ParticipantID(in.ID), Generation: claimed.Attempts,
		}
	}
	return ids
}

func headersTestMaterial(headers []map[string]string) map[string]any {
	return map[string]any{"schema_version": 1, "headers": headers}
}

func createHeadersViaAPI(t *testing.T, s *Server, origin string, prefixes []string, sharing map[string]any, headers []map[string]string) access.Entry {
	t.Helper()
	rec := call(t, s, http.MethodPost, "/api/access", map[string]any{
		"name": "多 Header 凭据", "kind": "headers", "origin": origin,
		"path_prefixes": prefixes, "sharing": sharing,
		"material": headersTestMaterial(headers),
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create headers credential: %d %s", rec.Code, rec.Body.String())
	}
	var entry access.Entry
	if err := json.Unmarshal(rec.Body.Bytes(), &entry); err != nil {
		t.Fatal(err)
	}
	return entry
}

func useHeaders(t *testing.T, s *Server, id collab.Identity, entry access.Entry, target, purpose string) *httptest.ResponseRecorder {
	t.Helper()
	body := map[string]any{"target_url": target}
	if purpose != "" {
		body["purpose"] = purpose
	}
	rec := participantCall(t, s, id, http.MethodPost, "/api/access/"+entry.ID+"/use", body)
	return rec
}

func TestHeadersUseIsIndependentForSharedExecutorsWithAudit(t *testing.T) {
	s, _ := newBindingServer(t)
	ids := headersTestIdentities(t, s)
	headers := []map[string]string{
		{"name": "Authorization", "value": "Bearer bearer-secret-value"},
		{"name": "X-CSRF-Token", "value": "csrf-secret-value"},
		{"name": "Cookie", "value": "sid=cookie-sid-value; csrf=cookie-csrf-value"},
	}
	entry := createHeadersViaAPI(t, s, "https://app.example.test", []string{"/api/"}, map[string]any{"mode": "project"}, headers)
	if entry.MaterialSHA256 == "" || entry.HeaderCount != 3 {
		t.Fatalf("created entry lacks version/count: %+v", entry)
	}
	for _, id := range ids {
		rec := useHeaders(t, s, id, entry, "https://APP.example.test:443/api/orders?account=1", "核对订单")
		if rec.Code != http.StatusOK {
			t.Fatalf("executor use: %d %s", rec.Code, rec.Body.String())
		}
		var result accessUseResponse
		if err := json.Unmarshal([]byte(rec.Body.String()), &result); err != nil {
			t.Fatal(err)
		}
		if len(result.Headers) != 3 || result.Headers[0].Name != "Authorization" || result.Headers[0].Value != "Bearer bearer-secret-value" ||
			result.TargetPath != "/api/orders" || result.MaterialSHA256 != entry.MaterialSHA256 || result.UseID == "" {
			t.Fatalf("use response = %+v", result)
		}
		if strings.Contains(rec.Body.String(), "account=1") {
			t.Fatal("use response echoed the target query")
		}
	}
	audit, err := access.ReadAudit(s.CaseRoot)
	if err != nil {
		t.Fatal(err)
	}
	issued := 0
	actors := map[string]bool{}
	for _, row := range audit {
		if row.Event == "use_issued" {
			issued++
			actors[row.ParticipantID] = true
			if row.AccessID != entry.ID || row.MaterialSHA256 != entry.MaterialSHA256 || row.TargetPath != "/api/orders" {
				t.Fatalf("audit row lost binding: %+v", row)
			}
		}
	}
	if issued != 2 || !actors[ids[0].ParticipantID] || !actors[ids[1].ParticipantID] {
		t.Fatalf("cross-executor audit rows = %d actors=%v", issued, actors)
	}
	raw, err := os.ReadFile(access.AuditPath(s.CaseRoot))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"bearer-secret-value", "csrf-secret-value", "cookie-sid-value", "cookie-csrf-value"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("audit leaked %q: %s", secret, raw)
		}
	}
	consoleAudit := call(t, s, http.MethodGet, "/api/access?audit=1", nil)
	if consoleAudit.Code != http.StatusOK || !strings.Contains(consoleAudit.Body.String(), "use_issued") ||
		strings.Contains(consoleAudit.Body.String(), "bearer-secret-value") {
		t.Fatalf("operator audit view = %d %s", consoleAudit.Code, consoleAudit.Body.String())
	}
	listed := participantCall(t, s, ids[0], http.MethodGet, "/api/access", nil)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), entry.ID) ||
		strings.Contains(listed.Body.String(), "bearer-secret-value") || strings.Contains(listed.Body.String(), "csrf-secret-value") {
		t.Fatalf("agent metadata = %d %s", listed.Code, listed.Body.String())
	}

	direct := participantCall(t, s, ids[0], http.MethodGet, "/api/access/"+entry.ID+"/material", nil)
	if direct.Code != http.StatusForbidden || !strings.Contains(direct.Body.String(), "/use") || strings.Contains(direct.Body.String(), "bearer-secret-value") {
		t.Fatalf("agent direct material = %d %s", direct.Code, direct.Body.String())
	}
}

func TestHeadersUseEnforcesSharingTargetAndGeneration(t *testing.T) {
	s, _ := newBindingServer(t)
	ids := headersTestIdentities(t, s)
	headers := []map[string]string{{"name": "X-Api-Key", "value": "api-key-secret-value"}}
	entry := createHeadersViaAPI(t, s, "https://app.example.test", []string{"/api"}, map[string]any{
		"mode": "intents", "intents": []string{ids[0].IntentID},
	}, headers)

	if rec := useHeaders(t, s, ids[0], entry, "https://app.example.test/api/orders", ""); rec.Code != http.StatusOK {
		t.Fatalf("listed intent denied: %d %s", rec.Code, rec.Body.String())
	}
	denied := []struct {
		name   string
		id     collab.Identity
		target string
		want   int
	}{
		{name: "unlisted intent", id: ids[1], target: "https://app.example.test/api/orders", want: http.StatusForbidden},
		{name: "wrong origin", id: ids[0], target: "https://other.example.test/api/orders", want: http.StatusForbidden},
		{name: "wrong port", id: ids[0], target: "https://app.example.test:8443/api/orders", want: http.StatusForbidden},
		{name: "prefix boundary", id: ids[0], target: "https://app.example.test/apix", want: http.StatusForbidden},
		{name: "dot dot escape", id: ids[0], target: "https://app.example.test/api/../admin", want: http.StatusForbidden},
		{name: "encoded dot dot escape", id: ids[0], target: "https://app.example.test/api/%2e%2e/admin", want: http.StatusForbidden},
	}
	for _, test := range denied {
		t.Run(test.name, func(t *testing.T) {
			rec := useHeaders(t, s, test.id, entry, test.target, "")
			if rec.Code != test.want || strings.Contains(rec.Body.String(), "api-key-secret-value") {
				t.Fatalf("denied response = %d %s", rec.Code, rec.Body.String())
			}
		})
	}
	stale := ids[0]
	stale.Generation--
	if rec := useHeaders(t, s, stale, entry, "https://app.example.test/api/orders", ""); rec.Code != http.StatusConflict ||
		strings.Contains(rec.Body.String(), "api-key-secret-value") {
		t.Fatalf("stale generation response = %d %s", rec.Code, rec.Body.String())
	}

	operatorEntry := createHeadersViaAPI(t, s, "https://app.example.test", nil, map[string]any{"mode": "operator"}, headers)
	if rec := useHeaders(t, s, ids[0], operatorEntry, "https://app.example.test/any", ""); rec.Code != http.StatusForbidden ||
		strings.Contains(rec.Body.String(), "api-key-secret-value") {
		t.Fatalf("operator-only response = %d %s", rec.Code, rec.Body.String())
	}
	audit, err := access.ReadAudit(s.CaseRoot)
	if err != nil {
		t.Fatal(err)
	}
	deniedRows := 0
	for _, row := range audit {
		if row.Event == "use_denied" {
			deniedRows++
			if row.Reason == "" || strings.Contains(row.Reason, "api-key-secret-value") {
				t.Fatalf("bad denial audit row: %+v", row)
			}
		}
	}
	if deniedRows < len(denied)+2 {
		t.Fatalf("denied use attempts were not audited: %d", deniedRows)
	}
}

func TestHeadersUseRejectsTamperedMaterialAndAuditFailurePreventsDelivery(t *testing.T) {
	s, _ := newBindingServer(t)
	ids := headersTestIdentities(t, s)
	entry := createHeadersViaAPI(t, s, "https://app.example.test", nil, map[string]any{"mode": "project"},
		[]map[string]string{{"name": "X-Api-Key", "value": "original-secret-value"}})
	materialPath := filepath.Join(s.CaseRoot, ".access", entry.ID, "material.json")
	tampered := `{"schema_version":1,"headers":[{"name":"X-Api-Key","value":"tampered-secret-value"}]}`
	if err := os.WriteFile(materialPath, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := useHeaders(t, s, ids[0], entry, "https://app.example.test/any", ""); rec.Code != http.StatusConflict ||
		strings.Contains(rec.Body.String(), "tampered-secret-value") || strings.Contains(rec.Body.String(), "original-secret-value") {
		t.Fatalf("tampered material response = %d %s", rec.Code, rec.Body.String())
	}

	entry2 := createHeadersViaAPI(t, s, "https://app.example.test", nil, map[string]any{"mode": "project"},
		[]map[string]string{{"name": "X-Api-Key", "value": "audit-failure-secret-value"}})
	if err := os.Remove(access.AuditPath(s.CaseRoot)); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.MkdirAll(access.AuditPath(s.CaseRoot), 0o700); err != nil {
		t.Fatal(err)
	}
	if rec := useHeaders(t, s, ids[0], entry2, "https://app.example.test/any", ""); rec.Code != http.StatusInternalServerError ||
		strings.Contains(rec.Body.String(), "audit-failure-secret-value") {
		t.Fatalf("audit failure response = %d %s", rec.Code, rec.Body.String())
	}
}

func TestHeadersMaterialIsNotCopiedToRunnerButLegacyRequestStillIs(t *testing.T) {
	s, _ := newBindingServer(t)
	ids := headersTestIdentities(t, s)
	entry := createHeadersViaAPI(t, s, "https://app.example.test", []string{"/api"}, map[string]any{
		"mode": "intents", "intents": []string{ids[0].IntentID},
	}, []map[string]string{{"name": "X-CSRF-Token", "value": "prompt-secret-value"}})
	legacy, err := access.Create(s.CaseRoot, access.Input{
		Kind: "request", Origin: "https://legacy.example.test",
		Material: json.RawMessage(`{"method":"GET","url":"https://legacy.example.test/me","headers":{"X-Custom":"legacy-secret-value"}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(s.CaseRoot, "in_1")
	section, err := s.accessSection(work)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(section, "prompt-secret-value") || strings.Contains(section, "legacy-secret-value") {
		t.Fatalf("brief leaked a secret: %s", section)
	}
	for _, want := range []string{entry.ID, "多 Header 凭据", "指定意图", "/use", legacy.ID} {
		if !strings.Contains(section, want) {
			t.Fatalf("brief lacks %q: %s", want, section)
		}
	}
	if _, err := os.Stat(filepath.Join(work, ".saker", "access", entry.ID+".json")); !os.IsNotExist(err) {
		t.Fatalf("headers material was copied to runner: %v", err)
	}
	legacyCopy, err := os.ReadFile(filepath.Join(work, ".saker", "access", legacy.ID+".json"))
	if err != nil || !strings.Contains(string(legacyCopy), "legacy-secret-value") {
		t.Fatalf("legacy request copy changed: %s %v", legacyCopy, err)
	}
	index, err := os.ReadFile(filepath.Join(work, ".saker", "access", "index.json"))
	if err != nil || strings.Contains(string(index), "prompt-secret-value") || !strings.Contains(string(index), entry.ID) {
		t.Fatalf("index = %s %v", index, err)
	}
}

func TestHeadersSecretsEnterExistingRedaction(t *testing.T) {
	s, _ := newBindingServer(t)
	ids := headersTestIdentities(t, s)
	entry := createHeadersViaAPI(t, s, "https://app.example.test", nil, map[string]any{"mode": "project"}, []map[string]string{
		{"name": "X-CSRF-Token", "value": "csrf-secret-value"},
		{"name": "Authorization", "value": "Bearer bearer-secret-value"},
		{"name": "Cookie", "value": "sid=cookie-sid-value; csrf=cookie-csrf-value"},
		{"name": "X-Custom-Auth", "value": "Token custom-auth-token"},
	})
	text := "X-CSRF-Token: csrf-secret-value; Authorization: Bearer bearer-secret-value; Cookie: sid=cookie-sid-value; csrf=cookie-csrf-value; X-Custom-Auth: Token custom-auth-token"
	redacted := s.redactSecrets(text)
	for _, secret := range []string{"csrf-secret-value", "bearer-secret-value", "cookie-sid-value", "cookie-csrf-value", "custom-auth-token"} {
		if strings.Contains(redacted, secret) {
			t.Fatalf("redactor kept %q: %s", secret, redacted)
		}
	}
	rec := useHeaders(t, s, ids[0], entry, "https://app.example.test/any", "调试 X-CSRF-Token: csrf-secret-value")
	if rec.Code != http.StatusOK {
		t.Fatalf("use with secret-bearing purpose: %d %s", rec.Code, rec.Body.String())
	}
	raw, err := os.ReadFile(access.AuditPath(s.CaseRoot))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "csrf-secret-value") {
		t.Fatalf("purpose leaked a secret into audit: %s", raw)
	}
}

func TestBenignHeaderValuesDoNotRewriteCommonText(t *testing.T) {
	s, _ := newBindingServer(t)
	_, err := access.Create(s.CaseRoot, access.Input{
		Kind: access.HeadersKind, Origin: "https://app.example.test",
		Sharing: &access.SharingPolicy{Mode: access.SharingProject},
		Material: json.RawMessage(`{"schema_version":1,"headers":[
			{"name":"Content-Type","value":"application/json"},
			{"name":"Accept","value":"application/json"},
			{"name":"User-Agent","value":"Mozilla/5.0 (Windows NT 10.0; Win64; x64)"},
			{"name":"X-Api-Key","value":"api-key-secret-value"},
			{"name":"Authorization","value":"Bearer bearer-secret-value"},
			{"name":"Cookie","value":"sid=cookie-sid-value; csrf=cookie-csrf-value"},
			{"name":"X-CSRF-Token","value":"csrf-secret-value"},
			{"name":"X-Key","value":"custom-key-secret-value"}
		]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	text := "Content-Type: application/json; Accept: application/json; User-Agent: Mozilla/5.0 (Windows NT 10.0; Win64; x64); X-Api-Key: api-key-secret-value; Authorization: Bearer bearer-secret-value; Cookie: sid=cookie-sid-value; csrf=cookie-csrf-value; X-CSRF-Token: csrf-secret-value; X-Key: custom-key-secret-value"
	redacted := s.redactSecrets(text)
	for _, keep := range []string{
		"Content-Type: application/json",
		"Accept: application/json",
		"User-Agent: Mozilla/5.0 (Windows NT 10.0; Win64; x64)",
	} {
		if !strings.Contains(redacted, keep) {
			t.Fatalf("benign header text %q was rewritten: %s", keep, redacted)
		}
	}
	for _, secret := range []string{"api-key-secret-value", "bearer-secret-value", "cookie-sid-value", "cookie-csrf-value", "csrf-secret-value", "custom-key-secret-value"} {
		if strings.Contains(redacted, secret) {
			t.Fatalf("sensitive header value %q was not redacted: %s", secret, redacted)
		}
	}
}

func TestHeadersDeleteAndRotationRejectOldEntry(t *testing.T) {
	s, _ := newBindingServer(t)
	ids := headersTestIdentities(t, s)
	old := createHeadersViaAPI(t, s, "https://app.example.test", []string{"/api"}, map[string]any{"mode": "project"},
		[]map[string]string{{"name": "X-Api-Key", "value": "old-secret-value"}})
	if rec := useHeaders(t, s, ids[0], old, "https://app.example.test/api/orders", ""); rec.Code != http.StatusOK {
		t.Fatalf("old entry before revoke: %d %s", rec.Code, rec.Body.String())
	}
	rec := call(t, s, http.MethodDelete, "/api/access/"+old.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete old entry: %d %s", rec.Code, rec.Body.String())
	}
	if rec := useHeaders(t, s, ids[0], old, "https://app.example.test/api/orders", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("revoked entry still usable: %d %s", rec.Code, rec.Body.String())
	}
	rotated := createHeadersViaAPI(t, s, "https://app.example.test", []string{"/api"}, map[string]any{"mode": "project"},
		[]map[string]string{{"name": "X-Api-Key", "value": "new-secret-value"}})
	rec = useHeaders(t, s, ids[0], rotated, "https://app.example.test/api/orders", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "new-secret-value") || strings.Contains(rec.Body.String(), "old-secret-value") {
		t.Fatalf("rotated entry use: %d %s", rec.Code, rec.Body.String())
	}
}

func TestOperatorHeadersCreationRequiresRealIntentsAndSharing(t *testing.T) {
	s, _ := newBindingServer(t)
	ids := headersTestIdentities(t, s)
	missing := call(t, s, http.MethodPost, "/api/access", map[string]any{
		"kind": "headers", "origin": "https://app.example.test",
		"sharing":  map[string]any{"mode": "intents", "intents": []string{"in_missing"}},
		"material": headersTestMaterial([]map[string]string{{"name": "X-Api-Key", "value": "secret-value"}}),
	})
	if missing.Code != http.StatusBadRequest {
		t.Fatalf("missing intent sharing = %d %s", missing.Code, missing.Body.String())
	}
	noSharing := call(t, s, http.MethodPost, "/api/access", map[string]any{
		"kind": "headers", "origin": "https://app.example.test",
		"material": headersTestMaterial([]map[string]string{{"name": "X-Api-Key", "value": "secret-value"}}),
	})
	if noSharing.Code != http.StatusBadRequest {
		t.Fatalf("missing sharing = %d %s", noSharing.Code, noSharing.Body.String())
	}
	entry := createHeadersViaAPI(t, s, "https://app.example.test", nil, map[string]any{
		"mode": "intents", "intents": []string{ids[0].IntentID},
	}, []map[string]string{{"name": "X-Api-Key", "value": "secret-value"}})
	if entry.Sharing == nil || entry.Sharing.Mode != "intents" || len(entry.Sharing.Intents) != 1 {
		t.Fatalf("sharing was not persisted: %+v", entry)
	}
	rows, err := access.List(s.CaseRoot)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rejected creates left entries: %+v %v", rows, err)
	}
}

func TestCommanderAgentSurfaceCannotReadHeadersMaterialOrConsoleAudit(t *testing.T) {
	s, _ := newBindingServer(t)
	ids := headersTestIdentities(t, s)
	entry := createHeadersViaAPI(t, s, "https://app.example.test", nil, map[string]any{"mode": "operator"},
		[]map[string]string{{"name": "X-Api-Key", "value": "commander-must-not-read"}})
	browser, err := access.Create(s.CaseRoot, access.Input{Name: "共享浏览器", Kind: "browser", CDPURL: "http://127.0.0.1:9222"})
	if err != nil {
		t.Fatal(err)
	}
	commanderCall := func(method, path string) *httptest.ResponseRecorder {
		t.Helper()
		mux := http.NewServeMux()
		s.Register(mux)
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-Saker-Actor", collab.CommanderID)
		req = req.WithContext(WithAgentSurface(req.Context()))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	material := commanderCall(http.MethodGet, "/api/access/"+entry.ID+"/material")
	if material.Code != http.StatusForbidden || !strings.Contains(material.Body.String(), "/use") ||
		strings.Contains(material.Body.String(), "commander-must-not-read") {
		t.Fatalf("commander headers material = %d %s", material.Code, material.Body.String())
	}

	listed := commanderCall(http.MethodGet, "/api/access?audit=1")
	if listed.Code != http.StatusOK || strings.Contains(listed.Body.String(), "commander-must-not-read") {
		t.Fatalf("commander access list = %d %s", listed.Code, listed.Body.String())
	}
	var page map[string]json.RawMessage
	if err := json.Unmarshal(listed.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if _, ok := page["audit"]; ok || strings.Contains(listed.Body.String(), "browser_control") {
		t.Fatalf("commander received operator console fields: %s", listed.Body.String())
	}
	if !strings.Contains(listed.Body.String(), browser.Session) {
		t.Fatalf("commander lost the existing browser binding listing: %s", listed.Body.String())
	}

	executorMaterial := participantCall(t, s, ids[0], http.MethodGet, "/api/access/"+entry.ID+"/material", nil)
	if executorMaterial.Code != http.StatusForbidden || strings.Contains(executorMaterial.Body.String(), "commander-must-not-read") {
		t.Fatalf("executor headers material = %d %s", executorMaterial.Code, executorMaterial.Body.String())
	}

	operatorMaterial := call(t, s, http.MethodGet, "/api/access/"+entry.ID+"/material", nil)
	if operatorMaterial.Code != http.StatusOK || !strings.Contains(operatorMaterial.Body.String(), "commander-must-not-read") {
		t.Fatalf("operator headers material = %d %s", operatorMaterial.Code, operatorMaterial.Body.String())
	}
	operatorList := call(t, s, http.MethodGet, "/api/access?audit=1", nil)
	if operatorList.Code != http.StatusOK || !strings.Contains(operatorList.Body.String(), "browser_control") ||
		!strings.Contains(operatorList.Body.String(), `"audit"`) {
		t.Fatalf("operator console list = %d %s", operatorList.Code, operatorList.Body.String())
	}
}
