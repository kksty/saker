package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

type fakeSay struct {
	mu    sync.Mutex
	calls []fakeSayCall
	err   error
}

type fakeSayCall struct {
	intent  string
	session string
	text    string
}

func (f *fakeSay) fn(_ context.Context, in model.Intent, sess aopexec.SessionInfo, text string, interrupt bool, _ DeliveryMeta) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fakeSayCall{intent: in.ID, session: sess.Session, text: text})
	if f.err != nil {
		return "", f.err
	}
	return "ioa_" + in.ID, nil
}

func (f *fakeSay) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeSay) last() fakeSayCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return fakeSayCall{}
	}
	return f.calls[len(f.calls)-1]
}

type agentFixture struct {
	srv    *Server
	p      *project.Project
	say    *fakeSay
	src    model.Intent
	target model.Intent
	srcID  collab.Identity
	tgtID  collab.Identity
	posts  []PostMessageRequest
}

func (f *agentFixture) lastPost(t *testing.T) PostMessageRequest {
	t.Helper()
	if len(f.posts) == 0 {
		t.Fatal("no IOA write was made")
	}
	return f.posts[len(f.posts)-1]
}

func newAgentFixture(t *testing.T) *agentFixture {
	t.Helper()
	s, p := newBindingServer(t)
	s.Collab = collab.NewRegistry(time.Hour)
	say := &fakeSay{}
	s.Say = say.fn
	fix := &agentFixture{srv: s, p: p, say: say}
	s.PostMessage = func(_ context.Context, req PostMessageRequest) (string, error) {
		fix.posts = append(fix.posts, req)
		return "ioa-" + req.EventID, nil
	}
	src, err := p.Store.CreateIntent(model.Intent{Title: "来源意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	target, err := p.Store.CreateIntent(model.Intent{Title: "目标意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(target.ID, func(i *model.Intent) { i.Attempts = 1 }); err != nil {
		t.Fatal(err)
	}
	target, _ = p.Store.GetIntent(target.ID)
	srcID, err := s.Collab.Issue(collab.Identity{
		ProjectID: p.ID, ParticipantID: collab.ParticipantID(src.ID),
		IntentID: src.ID, RunID: "r_src", Generation: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	tgtID, err := s.Collab.Issue(collab.Identity{
		ProjectID: p.ID, ParticipantID: collab.ParticipantID(target.ID),
		IntentID: target.ID, RunID: "r_tgt", Generation: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	fix.src, fix.target, fix.srcID, fix.tgtID = src, target, srcID, tgtID
	return fix
}

func (f *agentFixture) makeLive(t *testing.T) model.Run {
	t.Helper()
	run, err := f.p.Store.AddRun(model.Run{IntentID: f.target.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Store.UpdateIntent(f.target.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.p.CaseDir, f.target.ID, ".saker")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := `{"url":"http://127.0.0.1:18766","agent":"local","session":"s_target"}`
	if err := os.WriteFile(filepath.Join(dir, "aop-session.json"), []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.BindSession(filepath.Dir(dir), run.ID, "s_target"); err != nil {
		t.Fatal(err)
	}
	return run
}

func (f *agentFixture) call(t *testing.T, id collab.Identity, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req = req.WithContext(WithIdentity(req.Context(), id))
	rec := httptest.NewRecorder()
	f.srv.AgentHandler().ServeHTTP(rec, req)
	return rec
}

func sendBody(to, key, text string) map[string]any {
	return map[string]any{
		"to": to, "kind": "question", "text": text,
		"idempotency_key": key,
	}
}

func TestAgentSendWritesOneIOARecord(t *testing.T) {
	f := newAgentFixture(t)
	f.makeLive(t)
	rec := f.call(t, f.srcID, http.MethodPost, "/api/messages", sendBody(collab.ParticipantID(f.target.ID), "k1", "你测的端口是多少？"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("send: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Message  model.Message `json:"message"`
		Created  bool          `json:"created"`
		Delivery string        `json:"delivery"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Created || resp.Delivery != model.MessageAccepted || resp.Message.Status != model.MessageAccepted ||
		resp.Message.DeliveryID == "" {
		t.Fatalf("resp = %+v", resp)
	}
	post := f.lastPost(t)
	if post.ToParticipantID != collab.ParticipantID(f.target.ID) ||
		post.From != f.srcID.ParticipantID || post.Kind != "question" || post.Text != "你测的端口是多少？" ||
		post.EventID == "" {
		t.Fatalf("IOA write = %+v", post)
	}
	if f.say.count() != 0 {
		t.Fatalf("send-time write also used the live Say seam: %d", f.say.count())
	}
	if len(f.p.Store.Messages(10)) != 0 {
		t.Fatal("peer message wrote a ledger row")
	}
}

func TestAgentSendRetryIsIdempotentAndDifferentTextConflicts(t *testing.T) {
	f := newAgentFixture(t)
	f.makeLive(t)
	body := sendBody(collab.ParticipantID(f.target.ID), "same", "hello")
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/messages", body); rec.Code != http.StatusAccepted {
		t.Fatalf("first: %d %s", rec.Code, rec.Body.String())
	}
	first := f.lastPost(t)
	f.srv.NativeMessageLookup = func(id string) (NativeMessage, bool) {
		if id != first.EventID {
			return NativeMessage{}, false
		}
		return NativeMessage{IOAMessageID: "ioa-" + first.EventID, EventID: first.EventID,
			From: first.From, To: first.ToParticipantID, Kind: first.Kind, Text: first.Text}, true
	}
	rec := f.call(t, f.srcID, http.MethodPost, "/api/messages", body)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"created":false`) {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body.String())
	}
	if len(f.posts) != 1 {
		t.Fatalf("retry wrote IOA again: %d writes", len(f.posts))
	}
	other := sendBody(collab.ParticipantID(f.target.ID), "same", "different")
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/messages", other); rec.Code != http.StatusConflict {
		t.Fatalf("conflict: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAgentSendToAnIdleTargetIsASavedIOARecord(t *testing.T) {
	f := newAgentFixture(t)
	rec := f.call(t, f.srcID, http.MethodPost, "/api/messages", sendBody(collab.ParticipantID(f.target.ID), "k", "晚点看"))
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"delivery":"accepted"`) {
		t.Fatalf("send: %d %s", rec.Code, rec.Body.String())
	}
	if f.say.count() != 0 {
		t.Fatal("idle target was delivered into a session")
	}
	post := f.lastPost(t)
	if post.ToParticipantID != collab.ParticipantID(f.target.ID) {
		t.Fatalf("IOA target = %q", post.ToParticipantID)
	}
}

func TestCommanderCanAnswerAnOperatorQuestionUsingTheIDShownInTheInbox(t *testing.T) {
	f := newAgentFixture(t)
	question := NativeMessage{
		IOAMessageID: "ioa-question", EventID: "evt-question", From: collab.OperatorID,
		To: collab.CommanderID, Text: "现在进展如何？", Status: "saved",
	}
	f.srv.NativeInbox = func(participant, after string) ([]NativeMessage, error) {
		if participant != question.To || after != "" {
			t.Fatalf("unexpected inbox %q after %q", participant, after)
		}
		return []NativeMessage{question}, nil
	}
	f.srv.NativeMessageLookup = func(id string) (NativeMessage, bool) {
		return question, id == question.EventID
	}
	inbox := f.srv.buildNativeInbox(collab.CommanderID)
	if !strings.Contains(inbox.Section, "from=operator message_id=evt-question") {
		t.Fatalf("missing operator question identity: %s", inbox.Section)
	}
	mux := http.NewServeMux()
	f.srv.Register(mux)
	req := httptest.NewRequest(http.MethodPost, "/api/messages", strings.NewReader(
		`{"to":"operator","text":"还在核对记录。","in_reply_to":"evt-question"}`))
	id := collab.Identity{ProjectID: f.p.ID, ParticipantID: collab.CommanderID}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req.WithContext(WithIdentity(req.Context(), id)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("answer: %d %s", rec.Code, rec.Body.String())
	}
	post := f.lastPost(t)
	if post.ToParticipantID != collab.OperatorID || post.From != collab.CommanderID ||
		post.ReplyTo != question.IOAMessageID || post.InReplyTo != question.EventID {
		t.Fatalf("operator answer lost the recipient or reference: %+v", post)
	}
}

func TestAgentSendMayReplyToANativeMessageByItsPromptIdentity(t *testing.T) {
	f := newAgentFixture(t)
	f.srv.NativeMessageLookup = func(id string) (NativeMessage, bool) {
		if id != "evt-native" && id != "ioa-native-1" {
			return NativeMessage{}, false
		}
		return NativeMessage{
			IOAMessageID: "ioa-native-1", EventID: "evt-native",
			From: collab.ParticipantID(f.target.ID), To: f.srcID.ParticipantID,
			Kind: "question", Text: "原问题",
		}, true
	}
	body := sendBody(collab.ParticipantID(f.target.ID), "reply-native", "回答")
	body["in_reply_to"] = "evt-native"
	rec := f.call(t, f.srcID, http.MethodPost, "/api/messages", body)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("reply to a native message: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Message model.Message `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Message.InReplyTo != "evt-native" {
		t.Fatalf("shown in_reply_to = %q, want the application id", resp.Message.InReplyTo)
	}
	post := f.lastPost(t)
	if post.ReplyTo != "ioa-native-1" || post.InReplyTo != "evt-native" {
		t.Fatalf("IOA reply identity = %+v, want transport edge and application id", post)
	}

	f.srv.NativeMessageLookup = func(string) (NativeMessage, bool) {
		return NativeMessage{IOAMessageID: "ioa-third", EventID: "evt-third", From: "pt_third", To: f.srcID.ParticipantID}, true
	}
	other := sendBody(collab.ParticipantID(f.target.ID), "reply-third", "引用第三方")
	other["in_reply_to"] = "evt-third"
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/messages", other); rec.Code != http.StatusBadRequest {
		t.Fatalf("third-party native quote accepted: %d %s", rec.Code, rec.Body.String())
	}
	f.srv.NativeMessageLookup = func(string) (NativeMessage, bool) { return NativeMessage{}, false }
	unknown := sendBody(collab.ParticipantID(f.target.ID), "reply-unknown", "引用未知")
	unknown["in_reply_to"] = "evt-missing"
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/messages", unknown); rec.Code != http.StatusBadRequest {
		t.Fatalf("unresolvable quote accepted: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAgentSendRefusesFinishedTargetAndStaleGeneration(t *testing.T) {
	f := newAgentFixture(t)
	if _, err := f.p.Store.UpdateIntent(f.target.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	rec := f.call(t, f.srcID, http.MethodPost, "/api/messages", sendBody(collab.ParticipantID(f.target.ID), "k", "复活一下"))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "已完成") {
		t.Fatalf("terminated: %d %s", rec.Code, rec.Body.String())
	}

	f2 := newAgentFixture(t)
	body := sendBody(collab.ParticipantID(f2.target.ID), "k", "旧代")
	body["to_generation"] = 9
	rec = f2.call(t, f2.srcID, http.MethodPost, "/api/messages", body)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "换代") {
		t.Fatalf("stale gen: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAgentSendValidatesFactsRepliesAndTarget(t *testing.T) {
	f := newAgentFixture(t)
	body := sendBody(collab.ParticipantID(f.target.ID), "k", "x")
	body["fact_refs"] = []string{"f_missing"}
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/messages", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("fact ref: %d %s", rec.Code, rec.Body.String())
	}
	body = sendBody(collab.ParticipantID(f.target.ID), "k2", "x")
	body["in_reply_to"] = "m_missing"
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/messages", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("reply ref: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/messages", sendBody(collab.ParticipantID(f.src.ID), "k3", "self")); rec.Code != http.StatusBadRequest {
		t.Fatalf("self: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/messages", sendBody("pt_in_missing", "k5", "x")); rec.Code != http.StatusNotFound {
		t.Fatalf("missing target: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAgentParticipantsAndSelf(t *testing.T) {
	f := newAgentFixture(t)
	f.makeLive(t)
	rec := f.call(t, f.srcID, http.MethodGet, "/api/participants", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("participants: %d %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{f.srcID.ParticipantID, f.tgtID.ParticipantID, collab.CommanderID, `"contactable":true`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("participants missing %q: %s", want, rec.Body.String())
		}
	}
	rec = f.call(t, f.srcID, http.MethodGet, "/api/participants/self", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), f.src.ID) {
		t.Fatalf("self: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), f.srcID.Token) {
		t.Fatal("self view leaked the token")
	}
}

func TestParticipantsNameTheDeliverableAddresses(t *testing.T) {
	f := newAgentFixture(t)
	skill := readSkillAsset(t, "collaborate")
	view := reflect.TypeOf(participantView{})
	for _, field := range []string{"Address", "Session"} {
		structField, _ := view.FieldByName(field)
		name := strings.Split(structField.Tag.Get("json"), ",")[0]
		if !strings.Contains(skill, "`"+name+"`") {
			t.Fatalf("collaborate skill does not name the roster field %q", name)
		}
	}
	type row struct {
		ID         string `json:"id"`
		Address    string `json:"address"`
		Session    string `json:"session"`
		RunID      string `json:"run_id"`
		Authorized *bool  `json:"authorized"`
	}
	roster := func(t *testing.T) map[string]row {
		t.Helper()
		rec := f.call(t, f.srcID, http.MethodGet, "/api/participants", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("participants: %d %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Participants []row `json:"participants"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		out := map[string]row{}
		for _, r := range body.Participants {
			out[r.ID] = r
		}
		return out
	}
	target, own := collab.ParticipantID(f.target.ID), collab.ParticipantID(f.src.ID)

	rows := roster(t)
	for id, want := range map[string]string{collab.CommanderID: collab.CommanderID, string(target): string(target), string(own): string(own)} {
		if got := rows[id].Address; got != want {
			t.Fatalf("%s address = %q, want %q", id, got, want)
		}
	}
	if rows[string(target)].Session != "" || rows[collab.CommanderID].Session != "" {
		t.Fatalf("a participant with no running turn offered a session: %+v", rows)
	}

	run := f.makeLive(t)
	rows = roster(t)
	if rows[string(target)].Session != "s_target" {
		t.Fatalf("running target session = %q, want the marker's session", rows[string(target)].Session)
	}
	if rows[string(target)].Address != string(target) || rows[string(target)].RunID != run.ID {
		t.Fatalf("address or run_id moved with the run: %+v", rows[string(target)])
	}
	if rows[string(own)].Session != "" {
		t.Fatalf("the caller is not running and still offered a session: %+v", rows[string(own)])
	}

	if _, err := f.p.Store.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
		t.Fatal(err)
	}
	if rows = roster(t); rows[string(target)].Session != "" {
		t.Fatalf("a finished run still offered its session: %+v", rows[string(target)])
	}

	f.srv.Project = f.p
	if _, err := f.p.SetPeerPolicy(project.PeerPolicy{Mode: project.PeerPolicyAllowlist}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Store.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunRunning }); err != nil {
		t.Fatal(err)
	}
	rows = roster(t)
	if rows[string(target)].Authorized == nil || *rows[string(target)].Authorized {
		t.Fatalf("target authorized = %v, want false under the allowlist", rows[string(target)].Authorized)
	}
	if rows[string(target)].Session != "" || rows[string(target)].Address != string(target) {
		t.Fatalf("unauthorized row: session %q address %q, want only the address", rows[string(target)].Session, rows[string(target)].Address)
	}

	cmd, err := f.p.Store.AddRun(model.Run{Purpose: "commander", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if err := aopexec.BindSession(f.srv.CommanderDir(), cmd.ID, "s_commander"); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.WriteSession(f.srv.CommanderDir(), aopexec.SessionInfo{Session: "s_commander"}); err != nil {
		t.Fatal(err)
	}
	rows = roster(t)
	if rows[collab.CommanderID].Session != "s_commander" || rows[collab.CommanderID].Address != collab.CommanderID {
		t.Fatalf("live commander row = %+v, want its session and the commander address", rows[collab.CommanderID])
	}
	if rows[collab.CommanderID].Authorized == nil || !*rows[collab.CommanderID].Authorized {
		t.Fatalf("commander authorized = %v, want true: it is the operator's channel", rows[collab.CommanderID].Authorized)
	}
}

func TestLiveRunSessionDoesNotAdvertiseAStaleMarker(t *testing.T) {
	dir := t.TempDir()
	if err := aopexec.WriteSession(dir, aopexec.SessionInfo{URL: "http://host:18766", Agent: "local", Session: "sess-old"}); err != nil {
		t.Fatal(err)
	}
	run := model.Run{ID: "r_new", Status: model.RunRunning, StartedAt: time.Now().Add(time.Hour)}
	if got := sessionForLiveRun(dir, run); got != "" {
		t.Fatalf("stale marker was advertised as the live run session: %q", got)
	}
	if err := aopexec.BindSession(dir, run.ID, "sess-new"); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.WriteSession(dir, aopexec.SessionInfo{URL: "http://host:18766", Agent: "local", Session: "sess-new"}); err != nil {
		t.Fatal(err)
	}
	if got := sessionForLiveRun(dir, run); got != "sess-new" {
		t.Fatalf("bound session = %q, want sess-new", got)
	}
}

func TestParticipantsRosterCarriesCurrentRunTier(t *testing.T) {
	f := newAgentFixture(t)
	run := f.makeLive(t)
	if _, err := f.p.Store.UpdateRun(run.ID, func(r *model.Run) {
		r.ResolvedProfile = "cheap"
		r.Tier = "worker"
	}); err != nil {
		t.Fatal(err)
	}
	roster := func(rec *httptest.ResponseRecorder) map[string]participantView {
		t.Helper()
		var resp struct {
			Participants []participantView `json:"participants"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		byID := map[string]participantView{}
		for _, v := range resp.Participants {
			byID[v.ID] = v
		}
		return byID
	}

	agent := f.call(t, f.srcID, http.MethodGet, "/api/participants", nil)
	if agent.Code != http.StatusOK {
		t.Fatalf("agent participants: %d %s", agent.Code, agent.Body.String())
	}
	console := call(t, f.srv, http.MethodGet, "/api/participants", nil)
	if console.Code != http.StatusOK {
		t.Fatalf("console participants: %d %s", console.Code, console.Body.String())
	}
	for name, byID := range map[string]map[string]participantView{"agent": roster(agent), "console": roster(console)} {
		if got := byID[f.tgtID.ParticipantID].Tier; got != "worker" {
			t.Fatalf("%s roster tier of the live direction = %q, want worker", name, got)
		}
		if got := byID[f.srcID.ParticipantID].Tier; got != "" {
			t.Fatalf("%s roster invented a tier for a direction with no run: %q", name, got)
		}
	}
}

func TestAgentFactsSummaryAndDetail(t *testing.T) {
	f := newAgentFixture(t)
	ev, err := f.p.Store.AddEvidence(model.Evidence{IntentID: f.src.ID, URI: f.src.ID + "/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := f.p.Store.AddFact(model.Fact{
		IntentID: f.src.ID, Kind: "vuln", Title: "测试结论", Summary: "摘要",
		Doc: "完整正文", DeclaredConfidence: "observed", Origin: "declared",
		ClaimForm: model.ClaimFormGeneralization,
		Severity:  "high", SeverityBasis: "scanner: template #42", SourceRef: "report:r_1#finding-1",
		EvidenceIDs: []string{ev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := f.call(t, f.srcID, http.MethodGet, "/api/facts?intent="+f.src.ID, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), fact.ID) || !strings.Contains(rec.Body.String(), "测试结论") {
		t.Fatalf("facts: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"claim_form":"`+model.ClaimFormGeneralization+`"`) {
		t.Fatalf("fact list lost the declared claim_form: %s", rec.Body.String())
	}
	for _, want := range []string{
		`"severity":"high"`, `"severity_basis":"scanner: template #42"`, `"source_ref":"report:r_1#finding-1"`,
		`"confidence_state":"declared"`, `"proof_state":"not_recorded"`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("fact list lost %s: %s", want, rec.Body.String())
		}
	}
	if strings.Contains(rec.Body.String(), "完整正文") {
		t.Fatal("list leaked the fact body")
	}
	rec = f.call(t, f.srcID, http.MethodGet, "/api/facts/"+fact.ID, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), fact.ID) || !strings.Contains(rec.Body.String(), "完整正文") {
		t.Fatalf("detail: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"severity_basis":"scanner: template #42"`) {
		t.Fatalf("detail lost severity_basis: %s", rec.Body.String())
	}
	rec = f.call(t, f.srcID, http.MethodGet, "/api/facts?q="+url.QueryEscape("完整正文"), nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), fact.ID) {
		t.Fatalf("search did not match unverified fact: %d %s", rec.Code, rec.Body.String())
	}
	rec = f.call(t, f.srcID, http.MethodGet, "/api/facts/"+fact.ID+"/history", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("history: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := f.p.Store.ReviewFact(model.Review{FactID: fact.ID, Verdict: "pass", VerifierRun: "fixture"}); err != nil {
		t.Fatal(err)
	}
	rec = f.call(t, f.srcID, http.MethodGet, "/api/facts/"+fact.ID, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "完整正文") {
		t.Fatalf("verified detail: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAgentRequiresIdentity(t *testing.T) {
	f := newAgentFixture(t)
	req := httptest.NewRequest(http.MethodGet, "/api/participants", nil)
	rec := httptest.NewRecorder()
	f.srv.AgentHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no identity: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDirectionParticipantCannotMessageTheOperator(t *testing.T) {
	f := newAgentFixture(t)

	rec := f.call(t, f.srcID, http.MethodPost, "/api/messages",
		sendBody(collab.OperatorID, "to-op-1", "操作员，帮我确认一下这个账号"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("executor -> operator = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "请发给指挥官") {
		t.Fatalf("refusal does not route the run to the commander: %s", rec.Body.String())
	}
	if msgs := f.p.Store.Messages(0); len(msgs) != 0 {
		t.Fatalf("a refused send still stored %d message(s): %+v", len(msgs), msgs)
	}

	rec = f.call(t, f.srcID, http.MethodPost, "/api/messages",
		map[string]any{"to": collab.CommanderID, "kind": "question", "text": "操作员，帮我确认一下这个账号", "idempotency_key": "to-cmd-1"})
	if rec.Code != http.StatusAccepted && rec.Code != http.StatusOK {
		t.Fatalf("executor -> commander = %d %s, want accepted", rec.Code, rec.Body.String())
	}
}
