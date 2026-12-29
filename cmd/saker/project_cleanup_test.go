package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/node"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/vulnlib"
)

func TestDeleteProjectPurgesVulnsIOAAndHostSessions(t *testing.T) {
	data := t.TempDir()
	mgr, err := project.OpenPooled(filepath.Join(data, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("disposable", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := mgr.Create("remaining", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close(); _ = other.Store.Close() })

	pa, err := p.Store.CreateIntent(model.Intent{Title: "发消息的"})
	if err != nil {
		t.Fatal(err)
	}
	pb, err := p.Store.CreateIntent(model.Intent{Title: "同伴"})
	if err != nil {
		t.Fatal(err)
	}
	oa, err := other.Store.CreateIntent(model.Intent{Title: "另一个项目"})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var deleted []string
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cyber.rpc.chat.SessionService/ListSessions":
			var request map[string]any
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode list request: %v", err)
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			if archived, _ := request["archived"].(bool); archived {
				_, _ = w.Write([]byte(`{"sessions":[]}`))
				return
			}
			_, _ = fmt.Fprintf(w, `{"sessions":[
				{"session":{"id":"sess-a","title":"saker: current"},"extensions":{"saker":{"work_dir":%q}}},
				{"session":{"id":"sess-historical","title":"saker: in_old"},"extensions":{"saker":{"work_dir":%q}}},
				{"session":{"id":"sess-other-old","title":"saker: in_other"},"extensions":{"saker":{"work_dir":%q}}},
				{"session":{"id":"sess-unowned","title":"unrelated"}}
			]}`,
				filepath.Join(p.Dir, "cases", pa.ID),
				filepath.Join(p.Dir, "cases", "in_old"),
				filepath.Join(other.Dir, "cases", oa.ID),
			)
		case "/cyber.rpc.chat.SessionService/DeleteSession":
			var request map[string]any
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode delete request: %v", err)
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			sessionID, _ := request["sessionId"].(string)
			mu.Lock()
			deleted = append(deleted, sessionID)
			mu.Unlock()
			_, _ = fmt.Fprintf(w, `{"requestId":%q,"accepted":{"id":%q,"state":"deleted"}}`,
				request["requestId"], sessionID)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(host.Close)

	for _, run := range []model.Run{
		{IntentID: pa.ID, Node: "local", SessionID: "sess-a", SessionURL: host.URL, SessionAgent: "local"},
		{IntentID: pb.ID, Node: "local", SessionID: "sess-b", SessionURL: host.URL, SessionAgent: "local"},
	} {
		if _, err := p.Store.AddRun(run); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := other.Store.AddRun(model.Run{
		IntentID: oa.ID, Node: "local", SessionID: "sess-other", SessionURL: host.URL, SessionAgent: "local",
	}); err != nil {
		t.Fatal(err)
	}

	reg, err := node.New([]node.Spec{{ID: "local", AOP: host.URL, Token: "tok"}}, "local")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := vulnlib.Open(filepath.Join(data, "vulns"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []vulnlib.Entry{
		{ProjectID: p.ID, SourceID: "f_p", Title: "待删除漏洞"},
		{ProjectID: other.ID, SourceID: "f_other", Title: "保留漏洞"},
	} {
		if _, err := lib.Upsert(entry); err != nil {
			t.Fatal(err)
		}
	}
	evidence := filepath.Join(data, "vulns", vulnlib.EvidenceDir, p.ID, "capture.txt")
	if err := os.MkdirAll(filepath.Dir(evidence), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(evidence, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}

	mainDir := filepath.Join(data, "ioa")
	writeIOARecordsForCleanup(t, mainDir,
		cleanupIOARecord(1, "m-p-a", "evt-p-a", "sess-a", "sess-b"),
		cleanupIOARecord(3, "m-p-historical", "evt-p-historical", "sess-historical", "sess-b"),
		cleanupIOARecord(2, "m-other", "evt-other", "sess-other", "sess-other"),
	)
	observer, err := ioa.NewObserver(ioa.New("http://127.0.0.1:1", "", ""), mainDir)
	if err != nil {
		t.Fatal(err)
	}
	archivedDir := filepath.Join(data, "ioa", "hosts", "archived")
	writeIOARecordsForCleanup(t, archivedDir,
		cleanupIOARecord(1, "m-p-archived", "evt-p-archived", "sess-a", "sess-b"),
		cleanupIOARecord(2, "m-other-archived", "evt-other-archived", "sess-other", "sess-other"),
	)

	h := &hub{
		cfg:        hubConfig{DataDir: data, Nodes: reg, IOA: observer},
		mgr:        mgr,
		vulns:      lib,
		kits:       map[string]*kit{},
		ioaSources: map[string]*ioa.Observer{},
	}
	rec := httptest.NewRecorder()
	h.deleteProject(rec, httptest.NewRequest(http.MethodDelete, "/api/projects/"+p.ID+"?confirm="+p.ID, nil), p.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	var response struct {
		VulnsRemoved      int      `json:"vulns_removed"`
		SessionsRemoved   int      `json:"sessions_removed"`
		IOARecordsRemoved int      `json:"ioa_records_removed"`
		Warnings          []string `json:"cleanup_warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.VulnsRemoved != 1 || response.SessionsRemoved != 3 || response.IOARecordsRemoved != 3 {
		t.Fatalf("cleanup response = %+v (%s)", response, rec.Body.String())
	}
	if len(response.Warnings) != 0 {
		t.Fatalf("cleanup warnings = %v", response.Warnings)
	}

	if got := lib.List("", "", 0); len(got) != 1 || got[0].ProjectID != other.ID {
		t.Fatalf("vuln entries after delete = %+v, want only the other project's entry", got)
	}
	if _, err := os.Stat(evidence); !os.IsNotExist(err) {
		t.Fatalf("deleted project vuln evidence still exists: %v", err)
	}
	mu.Lock()
	gotDeleted := append([]string(nil), deleted...)
	mu.Unlock()
	if len(gotDeleted) != 3 || gotDeleted[0] != "sess-a" || gotDeleted[1] != "sess-b" || gotDeleted[2] != "sess-historical" {
		t.Fatalf("host sessions deleted = %v, want sess-a, sess-b and the historical sess-historical", gotDeleted)
	}
	for _, dir := range []string{mainDir, archivedDir} {
		records, err := ioa.ReadRecords(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(records) != 1 || records[0].IOAMessageID != "m-other" && records[0].IOAMessageID != "m-other-archived" {
			t.Fatalf("IOA records after cleanup in %s = %+v, want only the other project's record", dir, records)
		}
	}
}

func TestDeleteProjectReportsHostCleanupFailureWithoutKeepingTheProject(t *testing.T) {
	data := t.TempDir()
	mgr, err := project.OpenPooled(filepath.Join(data, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("half-cleaned", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"code":"unavailable","message":"host is down"}`, http.StatusServiceUnavailable)
	}))
	t.Cleanup(host.Close)
	if _, err := p.Store.AddRun(model.Run{
		Node: "local", SessionID: "sess-orphan", SessionURL: host.URL, SessionAgent: "local",
	}); err != nil {
		t.Fatal(err)
	}
	reg, err := node.New([]node.Spec{{ID: "local", AOP: host.URL, Token: "tok"}}, "local")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := vulnlib.Open(filepath.Join(data, "vulns"))
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{cfg: hubConfig{DataDir: data, Nodes: reg}, mgr: mgr, vulns: lib, kits: map[string]*kit{}}

	rec := httptest.NewRecorder()
	h.deleteProject(rec, httptest.NewRequest(http.MethodDelete, "/api/projects/"+p.ID+"?confirm="+p.ID, nil), p.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	var response struct {
		Deleted  string   `json:"deleted"`
		Warnings []string `json:"cleanup_warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	namedSession := false
	for _, warning := range response.Warnings {
		if strings.Contains(warning, "sess-orphan") {
			namedSession = true
		}
	}
	if response.Deleted != p.ID || !namedSession || len(response.Warnings) != 2 {
		t.Fatalf("cleanup response = %+v, want one listing warning and one named session warning", response)
	}
	if mgr.Get(p.ID) != nil {
		t.Fatal("project stayed registered after its directory was deleted")
	}
}

func TestProjectCleanupDoesNotResolveHostRelativePathsAgainstLocalWorkingDirectory(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if pathWithinProject(root, "cases/in_1") {
		t.Fatal("relative host path was attributed to the local project")
	}
}

func TestProjectCleanupWorkDirMatchRejectsSiblingPrefixAndEscapes(t *testing.T) {
	root := filepath.Join(t.TempDir(), "projects", "p-2")
	if !pathWithinProject(root, root) || !pathWithinProject(root, filepath.Join(root, "cases", "in_1")) {
		t.Fatal("project root or its child was not matched")
	}
	for _, outside := range []string{
		filepath.Join(filepath.Dir(root), "p-20", "cases", "in_1"),
		filepath.Join(root, "..", "other"),
		"",
	} {
		if pathWithinProject(root, outside) {
			t.Fatalf("work dir %q was attributed to %s", outside, root)
		}
	}
}

func cleanupIOARecord(seq int64, ioaID, eventID, from, to string) ioa.Record {
	return ioa.Record{
		Seq: seq, IOAMessageID: ioaID, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: eventID,
			Source: ioa.Address{SessionID: from}, Target: ioa.Address{SessionID: to}},
		Content: map[string]any{"text": "fixture"},
	}
}

func writeIOARecordsForCleanup(t *testing.T, dir string, records ...ioa.Record) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var body []byte
	for _, rec := range records {
		line, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		body = append(body, line...)
		body = append(body, '\n')
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), body, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestProjectCleanupUsesOnlyCredentialsBoundToTheRecordedHost(t *testing.T) {
	reg, err := node.New([]node.Spec{
		{ID: "local", AOP: "http://localhost:1234", Token: "local-token"},
		{ID: "other", AOP: "http://localhost:4321", Token: "other-token"},
	}, "local")
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{cfg: hubConfig{Nodes: reg}}
	for _, tc := range []struct{ url, node, wantURL, wantToken string }{
		{"http://localhost:9876", "local", "", ""},
		{"", "missing", "", ""},
		{"", "local", "http://localhost:1234", "local-token"},
		{"http://localhost:4321/", "", "http://localhost:4321", "other-token"},
		{"http://localhost:4321", "local", "http://localhost:4321", "other-token"},
	} {
		url, token, ok := h.resolveProjectHostSession(tc.url, tc.node)
		if ok != (tc.wantURL != "") || url != tc.wantURL || token != tc.wantToken {
			t.Errorf("unexpected cleanup endpoint or credentials for %q on %q", tc.url, tc.node)
		}
	}
}
