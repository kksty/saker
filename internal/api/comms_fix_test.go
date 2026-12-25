package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func writeStaleMarker(t *testing.T, workDir string, at time.Time) {
	t.Helper()
	path := filepath.Join(workDir, ".saker")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(path, "aop-session.json")
	if err := os.WriteFile(marker, []byte(`{"url":"http://host:18766","agent":"local","session":"sess-old"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(marker, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestPersistSessionPointerRejectsOldMarkerForRunWithEmptyBinding(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "会话归属"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local", Status: model.RunRunning, StartedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(s.CaseRoot, in.ID)
	writeStaleMarker(t, work, run.StartedAt.Add(-time.Hour))
	if err := aopexec.BindSession(work, run.ID, ""); err != nil {
		t.Fatal(err)
	}
	s.persistSessionPointer(run.ID, work)
	got, _ := p.Store.GetRun(run.ID)
	if got.SessionID != "" {
		t.Fatalf("persistSessionPointer wrote old session %q into run %s", got.SessionID, run.ID)
	}
}

func TestSessionForLiveRunDoesNotBypassEmptyBinding(t *testing.T) {
	dir := t.TempDir()
	if err := aopexec.WriteSession(dir, aopexec.SessionInfo{URL: "http://host:18766", Agent: "local", Session: "sess-old"}); err != nil {
		t.Fatal(err)
	}
	run := model.Run{ID: "r_new", Status: model.RunRunning, StartedAt: time.Now().Add(-time.Minute)}
	if got := sessionForLiveRun(dir, run); got != "sess-old" {
		t.Fatalf("legacy no-binding fallback = %q, want sess-old", got)
	}
	if err := aopexec.BindSession(dir, run.ID, ""); err != nil {
		t.Fatal(err)
	}
	if got := sessionForLiveRun(dir, run); got != "" {
		t.Fatalf("empty binding for the live run advertised old session %q", got)
	}
}

func TestSessionFallbacksDisappearOnceBindingExists(t *testing.T) {
	dir := t.TempDir()
	if err := aopexec.WriteSession(dir, aopexec.SessionInfo{URL: "http://host:18766", Agent: "local", Session: "sess-old"}); err != nil {
		t.Fatal(err)
	}
	run := model.Run{ID: "r_new", Status: model.RunRunning, StartedAt: time.Now().Add(-time.Hour)}
	if _, ok := aopexec.ReadSessionFreshSince(dir, run.StartedAt); !ok {
		t.Fatal("fresh marker in a workspace without a binding should stay usable")
	}
	if err := aopexec.BindSession(dir, run.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := aopexec.ReadSessionFreshSince(dir, run.StartedAt); ok {
		t.Fatal("FreshSince bypassed an existing empty binding")
	}
	if _, ok := aopexec.ReadSessionForRunLegacy(dir, run.ID, run.SessionID, run.StartedAt); ok {
		t.Fatal("legacy helper bypassed an existing empty binding")
	}
}

func TestCleanupNoticeUsesOnlyTheRunsBoundSession(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "清理归属"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := p.Store.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(s.CaseRoot, in.ID)
	writeStaleMarker(t, work, run.StartedAt.Add(-time.Hour))
	if err := aopexec.BindSession(work, run.ID, "sess-other"); err != nil {
		t.Fatal(err)
	}
	sent := false
	s.SayEvent = func(context.Context, model.Intent, aopexec.SessionInfo, string, bool, string, DeliveryMeta) (string, error) {
		sent = true
		return "accepted", nil
	}
	if _, err := s.deliverCleanupNotice(context.Background(), run.ID, in.ID, work, time.Minute); err != nil {
		t.Fatal(err)
	}
	if sent {
		t.Fatal("cleanup notice was delivered to a session that is not bound to the run")
	}
}

func TestPeerIdempotentRetryReplaysAfterTargetFinished(t *testing.T) {
	f := newAgentFixture(t)
	f.makeLive(t)
	to := "pt_" + f.target.ID
	body := sendBody(to, "peer-finish-1", "同一条消息")
	first := f.call(t, f.srcID, http.MethodPost, "/api/messages", body)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first = %d %s", first.Code, first.Body.String())
	}
	if _, err := f.p.Store.UpdateIntent(f.target.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	again := f.call(t, f.srcID, http.MethodPost, "/api/messages", body)
	if again.Code != http.StatusOK || !strings.Contains(again.Body.String(), `"created":false`) {
		t.Fatalf("same-key retry after target finished = %d %s, want 200 created=false replay", again.Code, again.Body.String())
	}
	if got := len(f.posts); got != 1 {
		t.Fatalf("retry wrote %d IOA records, want 1", got)
	}
}

func TestSayIdempotentRetryReplaysAfterRunFinished(t *testing.T) {
	s, _, in := newSteerServer(t)
	writeSayMarker(t, filepath.Join(s.CaseRoot, in.ID))
	posts := installPostRecorder(s)
	body := map[string]any{"text": "同一条带 key 的插话", "idempotency_key": "say-ended-1"}
	first := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/say", body)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first = %d %s", first.Code, first.Body.String())
	}
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	again := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/say", body)
	if again.Code != http.StatusAccepted {
		t.Fatalf("same-key retry after run finished = %d %s, want the original accepted replay", again.Code, again.Body.String())
	}
	if got := len(posts.all()); got != 1 {
		t.Fatalf("retry wrote %d IOA records, want 1", got)
	}
	if !strings.Contains(again.Body.String(), posts.all()[0].EventID) {
		t.Fatalf("replay answer %s does not name the original message %q", again.Body.String(), posts.all()[0].EventID)
	}
}

func TestIntentDirectiveIdempotentRetryReplaysAfterTargetFinished(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	in, err := p.Store.CreateIntent(model.Intent{Title: "定向"})
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"text": "只在这条意图上试", "target": "intent", "intent_id": in.ID, "idempotency_key": "dir-finished-1"}
	first := call(t, s, http.MethodPost, "/api/directives", body)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first = %d %s", first.Code, first.Body.String())
	}
	if got := len(posts.all()); got != 2 {
		t.Fatalf("first wrote %d IOA records, want direction + escalation", got)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	again := call(t, s, http.MethodPost, "/api/directives", body)
	if again.Code != http.StatusAccepted {
		t.Fatalf("same-key retry after target finished = %d %s, want 202 replay", again.Code, again.Body.String())
	}
	var out directiveResult
	if err := json.Unmarshal(again.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Created || out.Message == nil {
		t.Fatalf("replayed directive = %+v, want created=false with original message", out)
	}
	if got := len(posts.all()); got != 2 {
		t.Fatalf("retry wrote %d IOA records, want 2", got)
	}
}

func TestKeyedSayReplaySurvivesReferencedFactUpdate(t *testing.T) {
	s, _, in := newSteerServer(t)
	writeSayMarker(t, filepath.Join(s.CaseRoot, in.ID))
	posts := installPostRecorder(s)
	fact, err := s.Store.AddFact(model.Fact{Kind: "host", Title: "旧标题", Summary: "旧摘要", EntityRef: "host:a"})
	if err != nil {
		t.Fatal(err)
	}
	body := func() map[string]any {
		return map[string]any{
			"text": "同一条带引用的操作员消息", "idempotency_key": "say-ref-1",
			"ref_fact_ids": []string{fact.ID},
		}
	}
	first := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/say", body())
	if first.Code != http.StatusAccepted {
		t.Fatalf("first say = %d %s", first.Code, first.Body.String())
	}
	if _, err := s.Store.UpdateFact(fact.ID, func(f *model.Fact) { f.Title = "新标题" }); err != nil {
		t.Fatal(err)
	}
	second := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/say", body())
	if second.Code != http.StatusAccepted {
		t.Fatalf("same-key retry after referenced fact update = %d %s, want original replay", second.Code, second.Body.String())
	}
	if got := len(posts.all()); got != 1 {
		t.Fatalf("retry wrote %d IOA records, want 1", got)
	}
	if !strings.Contains(second.Body.String(), posts.all()[0].EventID) {
		t.Fatalf("replay answer %s does not name the original message %q", second.Body.String(), posts.all()[0].EventID)
	}
}

func TestDirectiveReplayReportsCreatedFalse(t *testing.T) {
	s, _ := newBindingServer(t)
	posts := installPostRecorder(s)
	body := map[string]any{"text": "一次性提示", "target": "commander", "idempotency_key": "created-1"}
	first := call(t, s, http.MethodPost, "/api/directives", body)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first = %d %s", first.Code, first.Body.String())
	}
	var one directiveResult
	if err := json.Unmarshal(first.Body.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	if !one.Created {
		t.Fatalf("first directive = %+v, want created=true", one)
	}
	again := call(t, s, http.MethodPost, "/api/directives", body)
	var two directiveResult
	if err := json.Unmarshal(again.Body.Bytes(), &two); err != nil {
		t.Fatal(err)
	}
	if again.Code != http.StatusAccepted || two.Created {
		t.Fatalf("replayed directive = %d %+v, want 202 created=false", again.Code, two)
	}
	if got := len(posts.all()); got != 1 {
		t.Fatalf("replayed directive wrote %d IOA records, want 1", got)
	}
}

func TestBroadcastDirectiveReplayReportsCreatedFalse(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	if _, err := p.Store.CreateIntent(model.Intent{Title: "广播目标"}); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"text": "群发提示", "target": "executors", "idempotency_key": "broadcast-created-1"}
	callBroadcast := func() (int, []map[string]any) {
		rec := call(t, s, http.MethodPost, "/api/directives", body)
		var out struct {
			Recipients []map[string]any `json:"recipients"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return rec.Code, out.Recipients
	}
	code, first := callBroadcast()
	if code != http.StatusAccepted || len(first) != 1 || first[0]["created"] != true {
		t.Fatalf("first broadcast = %d %+v", code, first)
	}
	code, again := callBroadcast()
	if code != http.StatusAccepted || len(again) != 1 || again[0]["created"] != false {
		t.Fatalf("replayed broadcast = %d %+v, want created=false", code, again)
	}
	if got := len(posts.all()); got != 1 {
		t.Fatalf("replayed broadcast wrote %d IOA records, want 1", got)
	}
}

func TestPeerIdempotentReplayDoesNotDuplicateCollabJournal(t *testing.T) {
	f := newAgentFixture(t)
	f.makeLive(t)
	openTestJournal(t, f.srv, "r_src")
	defer f.srv.closeJournal("r_src")
	body := sendBody(collab.CommanderID, "journal-once-1", "只记一次")
	first := f.call(t, f.srcID, http.MethodPost, "/api/messages", body)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first = %d %s", first.Code, first.Body.String())
	}
	again := f.call(t, f.srcID, http.MethodPost, "/api/messages", body)
	if again.Code != http.StatusOK || !strings.Contains(again.Body.String(), `"created":false`) {
		t.Fatalf("replay = %d %s, want 200 created=false", again.Code, again.Body.String())
	}
	count := 0
	for _, line := range readJournalFileLines(t, f.srv.DataDir, "r_src") {
		if line["kind"] == "collab_message" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("collab_message journal rows = %d, want 1", count)
	}
}

func TestLedgerNoticeKindsAreMechanical(t *testing.T) {
	for _, m := range []NativeMessage{
		{From: model.NoticeSenderID, Kind: "notice", Text: "平台提示（不需要回复）"},
		{From: model.NoticeSenderID, Kind: model.NoticeKindFact, Text: "共享发现变化"},
		{From: model.NoticeSenderID, ContentType: "notice", Text: "平台提示"},
	} {
		if !nativeMessageIsNotice(m) {
			t.Errorf("ledger notice kind=%q content_type=%q was classified as conversation", m.Kind, m.ContentType)
		}
	}
	if nativeMessageIsNotice(NativeMessage{From: "pt_in_peer", Kind: "notice", Text: "伪装的"}) {
		t.Fatal("a peer-authored notice was classified as mechanical")
	}
}

func TestLedgerNudgeRendersInMechanicalBlock(t *testing.T) {
	s, _ := newBindingServer(t)
	participant := "pt_in_probe"
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{
		participant: {
			{IOAMessageID: "n1", EventID: "en1", From: model.NoticeSenderID, Kind: "notice", Text: "平台提示（不改变本轮指派，不需要回复）", Status: "saved"},
		},
	})
	built := s.buildNativeInbox(participant)
	if built.MessagesShown != 0 || built.NoticesShown != 1 {
		t.Fatalf("ledger nudge counts: messages=%d notices=%d", built.MessagesShown, built.NoticesShown)
	}
	if strings.Contains(built.Section, "[IOA 消息] from=ledger") || strings.Contains(built.Section, "未读消息（IOA）") {
		t.Fatalf("ledger nudge rendered as conversation:\n%s", built.Section)
	}
	if !strings.Contains(built.Section, "共享发现变化（机械通知）") {
		t.Fatalf("ledger nudge missing from mechanical block:\n%s", built.Section)
	}
}

func TestReplyByDeliveryIDNormalizesToApplicationID(t *testing.T) {
	f := newAgentFixture(t)
	f.srv.NativeMessageLookup = func(id string) (NativeMessage, bool) {
		if id != "ioa-native-1" && id != "evt-native" {
			return NativeMessage{}, false
		}
		return NativeMessage{
			IOAMessageID: "ioa-native-1", EventID: "evt-native",
			From: collab.ParticipantID(f.target.ID), To: f.srcID.ParticipantID,
			Kind: "question", Text: "原问题",
		}, true
	}
	body := sendBody("pt_"+f.target.ID, "reply-alias-1", "回答")
	body["in_reply_to"] = "ioa-native-1"
	rec := f.call(t, f.srcID, http.MethodPost, "/api/messages", body)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("reply by delivery id = %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Message model.Message `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Message.InReplyTo != "evt-native" {
		t.Fatalf("shown in_reply_to = %q, want application id evt-native", resp.Message.InReplyTo)
	}
	post := f.lastPost(t)
	if post.InReplyTo != "evt-native" || post.ReplyTo != "ioa-native-1" {
		t.Fatalf("IOA reply identity = %+v, want application id + delivery edge", post)
	}
	retryBody := sendBody("pt_"+f.target.ID, "reply-alias-1", "回答")
	retryBody["in_reply_to"] = "ioa-native-1"
	again := f.call(t, f.srcID, http.MethodPost, "/api/messages", retryBody)
	if again.Code != http.StatusOK || !strings.Contains(again.Body.String(), `"created":false`) {
		t.Fatalf("same message after canonicalization = %d %s, want 200 replay", again.Code, again.Body.String())
	}
	if got := len(f.posts); got != 1 {
		t.Fatalf("alias replay wrote %d IOA records, want 1", got)
	}
}

func TestOutboundSameKeyConcurrentPostsOnce(t *testing.T) {
	s, _ := newBindingServer(t)
	var mu sync.Mutex
	posts := 0
	started := make(chan struct{})
	release := make(chan struct{})
	s.PostMessage = func(_ context.Context, req PostMessageRequest) (string, error) {
		mu.Lock()
		posts++
		if posts == 1 {
			close(started)
		}
		mu.Unlock()
		<-release
		return "ioa-" + req.EventID, nil
	}
	out := outgoingMessage{To: "pt_in_x", From: collab.OperatorID, Kind: "say", Text: "并发", EventID: "m_concurrent_fixed", RequestText: "并发"}
	gate := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]bool, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-gate
			_, created, err := s.sendOutgoingWithStatus(context.Background(), out)
			results[i], errs[i] = created, err
		}(i)
	}
	close(gate)
	<-started
	time.Sleep(80 * time.Millisecond)
	close(release)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d: %v", i, err)
		}
	}
	if posts != 1 {
		t.Fatalf("concurrent same-key posts = %d, want 1", posts)
	}
	if results[0] == results[1] {
		t.Fatalf("created flags = %v, want exactly one true", results)
	}
}

func TestOutboundReplaySurvivesObserverLag(t *testing.T) {
	s, _ := newBindingServer(t)
	var mu sync.Mutex
	posts := 0
	s.PostMessage = func(_ context.Context, req PostMessageRequest) (string, error) {
		mu.Lock()
		posts++
		mu.Unlock()
		return "ioa-" + req.EventID, nil
	}
	s.NativeMessageLookup = func(string) (NativeMessage, bool) { return NativeMessage{}, false }
	out := outgoingMessage{To: "pt_in_x", From: collab.OperatorID, Kind: "say", Text: "lag", EventID: "m_lag_fixed"}
	first, created, err := s.sendOutgoingWithStatus(context.Background(), out)
	if err != nil || !created {
		t.Fatalf("first = %+v created=%v err=%v", first, created, err)
	}
	again, created, err := s.sendOutgoingWithStatus(context.Background(), out)
	if err != nil {
		t.Fatal(err)
	}
	if created || again.ID != first.ID || again.DeliveryID != first.DeliveryID {
		t.Fatalf("replay under observer lag = %+v created=%v, want first delivery", again, created)
	}
	if posts != 1 {
		t.Fatalf("observer-lag replay posted %d times, want 1", posts)
	}
}

func TestOutboundReplaySurvivesRestart(t *testing.T) {
	s, p := newBindingServer(t)
	posts := 0
	s.PostMessage = func(_ context.Context, req PostMessageRequest) (string, error) {
		posts++
		return "ioa-" + req.EventID, nil
	}
	out := outgoingMessage{To: "pt_in_x", From: collab.OperatorID, Kind: "say", Text: "restart", EventID: "m_restart_fixed"}
	first, created, err := s.sendOutgoingWithStatus(context.Background(), out)
	if err != nil || !created {
		t.Fatalf("first = %+v created=%v err=%v", first, created, err)
	}
	s2 := New(p.Store, nodeExec{}, p.Dir, p.CaseDir)
	s2.Project = p
	posts2 := 0
	s2.PostMessage = func(_ context.Context, req PostMessageRequest) (string, error) {
		posts2++
		return "ioa-2-" + req.EventID, nil
	}
	s2.NativeMessageLookup = func(string) (NativeMessage, bool) { return NativeMessage{}, false }
	again, created, err := s2.sendOutgoingWithStatus(context.Background(), out)
	if err != nil {
		t.Fatal(err)
	}
	if created || again.ID != first.ID || again.DeliveryID != first.DeliveryID {
		t.Fatalf("replay after restart = %+v created=%v, want first delivery", again, created)
	}
	if posts != 1 || posts2 != 0 {
		t.Fatalf("posts before=%d after restart=%d, want 1 and 0", posts, posts2)
	}
}

func TestOutboundPendingDeliveryBlocksDuplicatePost(t *testing.T) {
	s, p := newBindingServer(t)
	out := outgoingMessage{To: "pt_in_x", From: collab.OperatorID, Kind: "say", Text: "pending", EventID: "m_pending_fixed"}
	cache := outboundCacheForServer(s)
	cache.putPending(out, time.Now().UTC())

	s2 := New(p.Store, nodeExec{}, p.Dir, p.CaseDir)
	s2.Project = p
	posts := 0
	s2.PostMessage = func(_ context.Context, req PostMessageRequest) (string, error) {
		posts++
		return "ioa-" + req.EventID, nil
	}
	if _, _, err := s2.sendOutgoingWithStatus(context.Background(), out); err != ErrMessageDeliveryUncertain {
		t.Fatalf("fresh pending outcome err = %v, want ErrMessageDeliveryUncertain", err)
	}
	if posts != 0 {
		t.Fatalf("fresh pending posted %d times, want 0", posts)
	}
	s2.NativeMessageLookup = func(id string) (NativeMessage, bool) {
		if id != out.EventID {
			return NativeMessage{}, false
		}
		return NativeMessage{IOAMessageID: "ioa-late", EventID: id, From: out.From, To: out.To, Kind: out.Kind, Text: out.Text}, true
	}
	again, created, err := s2.sendOutgoingWithStatus(context.Background(), out)
	if err != nil {
		t.Fatal(err)
	}
	if created || again.DeliveryID != "ioa-late" || posts != 0 {
		t.Fatalf("pending promotion = %+v created=%v posts=%d, want delivered replay without POST", again, created, posts)
	}
}

func TestStalePendingDeliveryAllowsRetry(t *testing.T) {
	s, _ := newBindingServer(t)
	out := outgoingMessage{To: "pt_in_x", From: collab.OperatorID, Kind: "say", Text: "stale-pending", EventID: "m_stale_pending"}
	cache := outboundCacheForServer(s)
	cache.putPending(out, time.Now().UTC().Add(-time.Hour))
	posts := 0
	s.PostMessage = func(_ context.Context, req PostMessageRequest) (string, error) {
		posts++
		return "ioa-" + req.EventID, nil
	}
	_, created, err := s.sendOutgoingWithStatus(context.Background(), out)
	if err != nil {
		t.Fatal(err)
	}
	if !created || posts != 1 {
		t.Fatalf("stale pending retry created=%v posts=%d, want one POST", created, posts)
	}
}
