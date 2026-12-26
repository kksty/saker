package api

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/store"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGraphExportCarriesFullLedgerRelationships(t *testing.T) {
	dir := t.TempDir()
	st, err := store.OpenSQLite(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	producer, err := st.CreateIntent(model.Intent{Title: "producer"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := st.AddFact(model.Fact{IntentID: producer.ID, Kind: "note", Title: "fixture fact", Doc: "full body"})
	if err != nil {
		t.Fatal(err)
	}
	consumer, err := st.CreateIntent(model.Intent{
		Title: "consumer", FromFactIDs: []string{fact.ID}, ContextFactIDs: []string{fact.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, dir, dir)
	s.Project = &project.Project{Manifest: project.Manifest{ID: "fixture"}}
	rec := httptest.NewRecorder()
	s.graphExport(rec, httptest.NewRequest(http.MethodGet, "/api/graph/export?root=intent:"+consumer.ID+"&limit=1", nil))
	var exported struct {
		ProjectID       string            `json:"project_id"`
		SnapshotVersion store.ReadVersion `json:"snapshot_version"`
		Facts           []model.Fact      `json:"facts"`
		Intents         []model.Intent    `json:"intents"`
		Edges           []retrieval.Edge  `json:"edges"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &exported); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("export=%s err=%v", rec.Body.String(), err)
	}
	media, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
	wantName := fmt.Sprintf("saker-fixture-graph-v%d.json", exported.SnapshotVersion.Seq)
	if err != nil || media != "attachment" || params["filename"] != wantName || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("export headers=%v err=%v", rec.Header(), err)
	}
	if exported.ProjectID != "fixture" || exported.SnapshotVersion != st.Watermark() ||
		len(exported.Intents) != 2 || len(exported.Facts) != 1 || exported.Facts[0].Doc != "full body" {
		t.Fatalf("expected complete ledger, got %+v", exported)
	}
	edges := map[retrieval.Edge]bool{}
	for _, edge := range exported.Edges {
		edges[edge] = true
	}
	for _, want := range []retrieval.Edge{
		{Source: "intent:" + producer.ID, Target: "fact:" + fact.ID, Kind: "produces"},
		{Source: "fact:" + fact.ID, Target: "intent:" + consumer.ID, Kind: "premise"},
		{Source: "fact:" + fact.ID, Target: "intent:" + consumer.ID, Kind: "reference"},
	} {
		if !edges[want] {
			t.Errorf("missing exported relationship %+v", want)
		}
	}
}

func TestProjectReadsShareFilteringPagingAndHistory(t *testing.T) {
	dir := t.TempDir()
	st, err := store.OpenSQLite(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, _ := st.CreateIntent(model.Intent{Title: "a"})
	b, _ := st.CreateIntent(model.Intent{Title: "b"})
	f, _ := st.AddFact(model.Fact{IntentID: a.ID, Kind: "note", Title: "shared remote", Doc: "old body"})
	_, _ = st.AddFact(model.Fact{IntentID: b.ID, Kind: "note", Title: "shared remote"})
	s := New(st, nil, dir, dir)
	mux := http.NewServeMux()
	s.Register(mux)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "/api/facts?q=shared&kind=note&intent="+a.ID+"&limit=1", nil))
	var page retrieval.FactPage
	if err = json.Unmarshal(rr.Body.Bytes(), &page); err != nil || rr.Code != 200 || len(page.Facts) != 1 || page.Total != 1 || page.Facts[0].ID != f.ID {
		t.Fatalf("filter=%s %v", rr.Body.String(), err)
	}
	before := st.ContentHash()
	_, _ = st.UpdateFact(f.ID, func(f *model.Fact) { f.Doc = "new body" })
	if st.ContentHash() == before {
		t.Fatal("doc revision did not stale content")
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "/api/facts/"+f.ID+"/history", nil))
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "old body") || !strings.Contains(rr.Body.String(), "new body") {
		t.Fatalf("history=%s", rr.Body.String())
	}
}

func TestToolOutputCanReadTheMiddleBeyondPreview(t *testing.T) {
	dir := t.TempDir()
	st, _ := store.Open(filepath.Join(dir, "ledger.json"))
	run, _ := st.AddRun(model.Run{IntentID: "in_fixture"})
	s := New(st, nil, dir, dir)
	if err := os.MkdirAll(filepath.Join(dir, "runs"), 0700); err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("a", 1200) + "critical-middle-observation" + strings.Repeat("z", 900)
	raw, _ := json.Marshal(map[string]any{"tool_result": map[string]any{"output": []any{map[string]any{"text": map[string]any{"text": text}}}}})
	ev := executor.Event{Kind: executor.KindToolResult, CallID: "call_fixture", Text: "short preview", Raw: raw, V: executor.JournalSchemaVersion}
	body, _ := json.Marshal(ev)
	if err := os.WriteFile(filepath.Join(dir, "runs", run.ID+".jsonl"), append(body, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "/api/runs/"+run.ID+"/output?call_id=call_fixture&offset=1200&limit=27", nil))
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "critical-middle-observation") {
		t.Fatalf("output=%s", rr.Body.String())
	}
}

func TestCleanupUsesNativeInboxWithoutExtendingDeadline(t *testing.T) {
	dir := t.TempDir()
	st, _ := store.Open(filepath.Join(dir, "ledger.json"))
	in, _ := st.CreateIntent(model.Intent{Title: "fixture"})
	_, run, _ := st.StartIntentRun(in.ID, "local", "", model.Run{})
	work := filepath.Join(dir, in.ID)
	writeSayMarker(t, work)
	if err := aopexec.BindSession(work, run.ID, "sess-1"); err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, dir, dir)
	s.Timeout = 2 * time.Second
	sent := make(chan string, 1)
	s.SayEvent = func(ctx context.Context, in model.Intent, sess aopexec.SessionInfo, text string, interrupt bool, id string, _ DeliveryMeta) (string, error) {
		if !interrupt || id != "cleanup:"+run.ID {
			t.Error("wrong native delivery")
		}
		sent <- text
		return "accepted", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.Timeout)
	defer cancel()
	stop := s.startCleanupWindow(ctx, run.ID, in.ID, work)
	defer stop()
	select {
	case text := <-sent:
		if !strings.Contains(text, "按「事实写入」的写法提交") {
			t.Fatal("lost handoff contract")
		}
		if !strings.Contains(text, "已落盘的命令输出原件") || !strings.Contains(text, "按原件复核") {
			t.Fatalf("cleanup notice lost the persisted-output instruction: %q", text)
		}
	case <-ctx.Done():
		t.Fatal("cleanup was not delivered before hard deadline")
	}
	<-ctx.Done()
	if ctx.Err() != context.DeadlineExceeded {
		t.Fatal("deadline changed")
	}
}
