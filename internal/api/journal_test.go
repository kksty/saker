package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

func readJournalFileLines(t *testing.T, dir, runID string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "runs", runID+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for i, ln := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(ln), &obj); err != nil {
			t.Fatalf("line %d is not a JSON object (%v): %q\ndata:\n%s", i, err, ln, data)
		}
		out = append(out, obj)
	}
	return out
}

func openTestJournal(t *testing.T, s *Server, runID string) {
	t.Helper()
	dir := filepath.Join(s.DataDir, "runs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.openJournal(runID, filepath.Join(dir, runID+".jsonl")); err != nil {
		t.Fatal(err)
	}
}

func TestJournalSerializesConcurrentWriters(t *testing.T) {
	s, _ := newBindingServer(t)
	const runID = "r_concurrent"
	openTestJournal(t, s, runID)
	defer s.closeJournal(runID)

	const writers = 50
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			if err := s.appendRunEvent(runID, executor.Event{
				Kind: executor.KindToolCall, Tool: "bash", Text: fmt.Sprintf("event-%d", i),
			}); err != nil {
				t.Errorf("appendRunEvent %d: %v", i, err)
			}
		}(i)
		go func(i int) {
			defer wg.Done()
			msg := model.Message{
				ID: fmt.Sprintf("m_%d", i), FromParticipantID: "pt_in_a",
				ToParticipantID: "pt_in_b", Text: "并发投递",
			}
			s.appendCollabEvent(runID, msg, "in", model.MessageAccepted)
		}(i)
	}
	wg.Wait()

	lines := readJournalFileLines(t, s.DataDir, runID)
	if len(lines) != 2*writers {
		t.Fatalf("journal has %d lines, want %d", len(lines), 2*writers)
	}
	kinds := map[string]int{}
	for _, obj := range lines {
		if kind, _ := obj["kind"].(string); kind != "" {
			kinds[kind]++
		}
	}
	if kinds["collab_message"] != writers || kinds[executor.KindToolCall] != writers {
		t.Fatalf("kinds = %v", kinds)
	}
}

func TestCollabMessageIsVisibleInRunEvents(t *testing.T) {
	f := newAgentFixture(t)
	run := f.makeLive(t)
	openTestJournal(t, f.srv, run.ID)
	defer f.srv.closeJournal(run.ID)
	openTestJournal(t, f.srv, f.srcID.RunID)
	defer f.srv.closeJournal(f.srcID.RunID)

	rec := f.call(t, f.srcID, http.MethodPost, "/api/messages",
		sendBody(f.tgtID.ParticipantID, "k-journal", "这一句会进事件流"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("send: %d %s", rec.Code, rec.Body.String())
	}
	var sent struct {
		Message model.Message `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sent); err != nil {
		t.Fatal(err)
	}

	outgoing := readJournalFileLines(t, f.srv.DataDir, f.srcID.RunID)
	if len(outgoing) != 1 || outgoing[0]["kind"] != "collab_message" ||
		outgoing[0]["direction"] != "out" || outgoing[0]["message_id"] != sent.Message.ID {
		t.Fatalf("sender journal = %v", outgoing)
	}

	rec = call(t, f.srv, http.MethodGet, "/api/runs/"+f.srcID.RunID+"/events?limit=20", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"kind":"collab_message"`) {
		t.Fatalf("runEvents: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"message_id":"`+sent.Message.ID+`"`) {
		t.Fatalf("runEvents missing message id: %s", rec.Body.String())
	}
}

func TestCollabEventClipsMessageText(t *testing.T) {
	s, _ := newBindingServer(t)
	const runID = "r_clip"
	openTestJournal(t, s, runID)
	defer s.closeJournal(runID)

	long := strings.Repeat("密", 1000)
	s.appendCollabEvent(runID, model.Message{
		ID: "m_long", FromParticipantID: "pt_in_a", ToParticipantID: "pt_in_b", Text: long,
	}, "in", model.MessageAccepted)

	lines := readJournalFileLines(t, s.DataDir, runID)
	if len(lines) != 1 {
		t.Fatalf("lines = %d", len(lines))
	}
	text, _ := lines[0]["text"].(string)
	if runes := []rune(text); len(runes) > 401 {
		t.Fatalf("clipped text is %d runes, want <= 401", len(runes))
	}
	if _, ok := lines[0]["token"]; ok {
		t.Fatal("journal event carries a token field")
	}
}

func TestMessageToFinishedRunIsNotJournaled(t *testing.T) {
	f := newAgentFixture(t)
	run := f.makeLive(t)
	openTestJournal(t, f.srv, run.ID)
	f.srv.closeJournal(run.ID)

	rec := f.call(t, f.srcID, http.MethodPost, "/api/messages",
		sendBody(f.tgtID.ParticipantID, "k-late", "关掉之后才到"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("send: %d %s", rec.Code, rec.Body.String())
	}
	if lines := readJournalFileLines(t, f.srv.DataDir, run.ID); len(lines) != 0 {
		t.Fatalf("settled run journal grew: %v", lines)
	}
}

func TestInjectionRecordedInRunEvents(t *testing.T) {
	f := newAgentFixture(t)
	f.srv.Exec = &recordExec{}
	if err := f.p.SetNodeBinding([]string{"local"}, "local"); err != nil {
		t.Fatal(err)
	}
	f.srv.LocalNode = "local"

	f.srv.NativeInbox = func(participant, after string) ([]NativeMessage, error) {
		if participant != f.tgtID.ParticipantID {
			return nil, nil
		}
		return []NativeMessage{{
			IOAMessageID: "m-native-1", EventID: "evt-native-1", From: "pt_peer",
			To: participant, Text: "派发时带上的那句话", Status: "saved",
		}}, nil
	}
	runID, err := f.srv.StartRun(f.target.ID)
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	waitRun(t, f.p, runID)

	lines := readJournalFileLines(t, f.srv.DataDir, runID)
	var injected map[string]any
	executorEvents := 0
	for _, obj := range lines {
		switch obj["kind"] {
		case "injected":
			injected = obj
		case executor.KindSession, executor.KindTurnEnd:
			executorEvents++
		}
	}
	if injected == nil {
		t.Fatalf("no injected event in run journal: %v", lines)
	}
	if injected["source"] != "message" || injected["prompt_section"] != "native_inbox" ||
		injected["run_id"] != runID {
		t.Fatalf("injected event = %v", injected)
	}
	if bytes, _ := injected["bytes"].(float64); bytes <= 0 {
		t.Fatalf("injected bytes = %v, want > 0", injected["bytes"])
	}
	if executorEvents == 0 {
		t.Fatalf("journal lost the harness events: %v", lines)
	}
}
