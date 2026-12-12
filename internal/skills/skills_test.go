package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/contract"
)

func TestEnsureWritesEmbeddedSkills(t *testing.T) {
	dir := t.TempDir()
	paths, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, Report, "SKILL.md")
	found := false
	for _, p := range paths {
		if p == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("paths = %v, want %s", paths, want)
	}
	body, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"name: saker-report", "findings.json", "覆盖与盲区", "blind_spots", "总量未知"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("skill body missing %q", want)
		}
	}
}

func TestEnsureIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	first, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	info1, _ := os.Stat(first[0])
	second, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	info2, _ := os.Stat(second[0])
	if !info1.ModTime().Equal(info2.ModTime()) {
		t.Error("unchanged skill should not be rewritten")
	}
}

func TestResolveByNameAndPath(t *testing.T) {
	dir := t.TempDir()
	paths, err := Ensure(dir)
	if err != nil || len(paths) == 0 {
		t.Fatalf("ensure: %v", err)
	}
	report := filepath.Join(dir, Report, "SKILL.md")
	got, err := Resolve([]string{Report, "", report}, dir)
	if err != nil || len(got) != 1 {
		t.Fatalf("resolved = %v, %v; want 1 (duplicates dropped)", got, err)
	}
	if !strings.HasSuffix(got[0], filepath.Join(Report, "SKILL.md")) {
		t.Fatalf("resolved = %q", got[0])
	}
}

// Harness discovers `.cyber/skills` relative to its working directory; Install
// is how the commander skill lands there, so the session (not saker) expands
// /skill:commander (D78).
// The installed commander skill states the global-judgement contract and keeps
// the interface inventory: reading board/facts, registering and operating
// intents, goals and durable instructions, and writing the note. The dispatch
// playbook (paragraphs, machine counting, flag scenarios) is gone.
func TestCommanderSkillStatesGlobalJudgement(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{
		"name: commander",
		"职责是全局判断，不是指挥",
		"终点是否达成",
		"现场是否还在起点与内置约束之内",
		"操作员的持续指令和消息是否被遵守",
		"意图归执行者",
		"你保留和他们一样的意图操作权限",
		"没有执行者在跑而目标未达成时",
		"## 先看 board",
		"\"$SAKER_BIN\" board",
		"$SAKER_API/api/kb", "has_detail", "api/kb?id=",
		"GET /api/instructions", "POST /api/instructions/<id>/ack",
		"POST /api/intents", "POST /api/intents/in_x/run",
		"POST /api/intents/in_x/park", "POST /api/intents/in_x/settle",
		"POST /api/intents/in_x/continue",
		"`PUT /api/state`", "不是轮次日志", "整份重写", "只留对下一轮有价值",
		"operator_message_id", "POST /api/goals/<id>/update", "/met 仍由操作员",
		"目标完成引用的每条事实都要有自己的原始证据",
		"你不在现场", "写成可能性并带上依据的事实 id", "不写成定论",
		"读账本时鼓励用原生 `subagent`", "不用子会话代替执行者",
		"从会话目录读就是 `../cases/<uri>`",
		"首次不带正文", "`precondition_match=unknown`",
	} {
		if !strings.Contains(string(body), needle) {
			t.Errorf("commander skill missing %q", needle)
		}
	}
	for _, gone := range []string{
		"基于全局前沿判定",
		"执行者没有这些动作",
		"交回指挥官决定",
		"目标机器数不是意图数",
		"flag",
		"CTF",
		"拿分",
		"得分",
		"85%",
		"150 行",
		"SAKER_AGENT_TOKEN",
		"`GET /api/evidence`",
	} {
		if strings.Contains(string(body), gone) {
			t.Errorf("commander skill still carries the retired dispatch playbook %q", gone)
		}
	}
}

func TestCommanderSkillTracksCurrentHostAndEvidenceTiming(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{
		"宿主跑在 Windows 上",
		"运行中补的证据在意图收口时登记进账本",
	} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill still states the stale rule %q", banned)
		}
	}
	for _, want := range []string{
		"按系统提示的 `## Environment` 与 bash 工具描述判断",
		"证据在声明时即保全",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("commander skill missing the current rule %q", want)
		}
	}
}

// The executor's file tools only resolve paths inside the session workspace, so
// a skill selected by a control-plane path has to be staged under the case and
// referenced relatively. The directory copy keeps adjacent assets working.
func TestStageCopiesSkillIntoTheCaseAndReturnsRelativePaths(t *testing.T) {
	work := t.TempDir()
	src := filepath.Join(t.TempDir(), "demo")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "SKILL.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "notes.txt"), []byte("asset\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := Stage(work, []string{filepath.Join(src, "SKILL.md")})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != ".saker/skills/demo/SKILL.md" {
		t.Fatalf("stage = %v, want one relative SKILL.md", got)
	}
	if body, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(got[0]))); err != nil || string(body) != "# demo\n" {
		t.Fatalf("staged skill = %q, %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(work, ".saker", "skills", "demo", "notes.txt")); err != nil {
		t.Fatalf("adjacent asset was not copied: %v", err)
	}
}

// Commander is invoked by name from the control plane, but its body is not
// executor knowledge: `internal: true` hides it from the harness's skill list.
// Collaborate must stay visible so a solo executor can discover that
// peer/access APIs exist. The report outline is not installed at all; its body
// is injected into the report turn by internal/report.
func TestRoleOnlySkillsStayHiddenFromExecutors(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "internal: true") {
		t.Error("commander skill is visible to executors")
	}

	p, err = Install(Collaborate, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err = os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "internal: true") {
		t.Error("collaborate skill is hidden from the executors that need it")
	}
}

func TestBodyCarriesReportOutlineWithoutFrontmatter(t *testing.T) {
	body, err := Body(Report)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, "internal: true") || strings.Contains(body, "description:") {
		t.Errorf("report body still carries frontmatter:\n%s", body)
	}
	if !strings.Contains(body, "## 一、产物") {
		t.Errorf("report body lost its outline:\n%s", body)
	}
}

func TestResolveExplicitFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "custom.md")
	if err := os.WriteFile(p, []byte("---\nname: custom\ndescription: x\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Resolve([]string{p}, dir)
	if err != nil || len(got) != 1 {
		t.Fatalf("resolved = %v, %v", got, err)
	}
}

func TestExplicitSkillSelectionCannotSilentlyLoseMissingOrEmptyFiles(t *testing.T) {
	dir := t.TempDir()
	if _, err := Ensure(dir); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.md")
	if err := os.WriteFile(empty, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, selected := range []string{"missing", empty, dir} {
		if got, err := Resolve([]string{Report, selected}, dir); err == nil || got != nil {
			t.Fatalf("incomplete selection %q was accepted: %v, %v", selected, got, err)
		}
	}
}

// The intent-state contract (round 3b): a direction ends up parked or carrying
// stop fields — there is no held/claimed/failed intent state, cancel is one
// route (park, reason required), and the operator's stop fence answers
// stopped_by_operator. A skill line teaching the old route or code would send
// the commander against the API it actually faces.
func TestCommanderSkillTracksStopAndParkContract(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"`stopped_by_operator`",
		"带停止字段的 pending",
		"理由必写",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("commander skill missing %q", want)
		}
	}
	for _, banned := range []string{
		"held_by_operator",
		"/cancel",
		"done/failed/parked",
		"failed/pending",
	} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill still carries the removed cancel/hold contract: %q", banned)
		}
	}
}

// The board's pulse carries a run's subagent-session state (board.RunPulse.
// SessionActivity). A bare "active" next to last_tool=inbox_wait is the state
// the commander misread as "parked, waiting for peers" before telling the
// executor to stop waiting while its child was still running (r_ubdgfto,
// 2026-12-11): the skill says what each value means and that empty is "never
// delegated".
func TestCommanderSkillExplainsPulseSessionActivity(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"`session_activity=active`",
		"子会话还有回合在跑",
		"`unknown` 是派生了但没观察到子会话",
		"空表示没派生过",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("commander skill does not explain the pulse's session state, missing %q", want)
		}
	}
}

// Executors receive no mandatory skill: the handoff contract lives in the
// dispatch prompt so it cannot fail to load (D32). Two skills still ship: the
// commander reads commander via /skill: expansion (D78), and collaborate is
// discoverable content an executor reads only when it needs a peer or the live
// graph. Both travel with the binary like the report skill.
func TestShippedSkills(t *testing.T) {
	got := Names()
	want := []string{Collaborate, Commander, Report}
	if len(got) != len(want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("names = %v, want %v", got, want)
		}
	}
}

// The writer previously had to emit one row per fact, so the prompt must carry
// the grouped shape as well as the rule that every source is cited once.
func TestReportSkillCarriesMergedFindingContract(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Report, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"index.md", "findings.json", "受影响对象", "全部来源事实各引用一次",
		"fact_claim_version", "`merged`", "证据文件", "核验记录", "尚无核验记录",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("report skill missing %q", want)
		}
	}
	for _, banned := range []string{"confirmed", "candidate", "severity", "六节", "已复核", "待复核"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("report skill still carries the removed report contract: %q", banned)
		}
	}
}

// The collaboration skill must tell the executor where its identity is and that
// messages are not facts; otherwise the model would invent a sender or paste
// chat into facts.jsonl.
func TestCollaborateSkillCarriesIdentityAndBoundary(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Collaborate, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"name: collaborate", ".saker/identity.json", "idempotency_key", "不是事实", "generation", "worker-note.md", "第二份账本", "篇幅由你判断", "战场态势（只读）", "$BATTLE", "has_detail", "$API/kb?id=", "<meta charset=\"utf-8\">", "curl.exe", "bash 工具描述为准"} {
		if !strings.Contains(string(body), needle) {
			t.Errorf("collaborate skill missing %q", needle)
		}
	}
	// The declaration schema is defined once, in the task book's fact-writing
	// section; the skill defers to it and does not state whether a declaration
	// is required (operator, 2026-12-03).
	if !strings.Contains(string(body), "本轮任务书的「事实写入」") {
		t.Error("collaborate skill does not defer to the task book's fact-writing section")
	}
	for _, banned := range []string{"交接（必做）", "交接（可选）", "事实仍然按交接契约及时声明", "必须声明"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("collaborate skill still states the retired declaration requirement %q", banned)
		}
	}
	// Interface claims follow the handlers and the CLI: there is no `inbox` verb
	// and no participant ioa/events route (the inbox is the prompt block), the
	// evidence library and a fact's version history refuse every harness
	// session, and a direction cannot post to the operator through
	// /api/messages — whose citation field is fact_refs.
	for _, banned := range []string{
		`"$SAKER_BIN" inbox`, "ioa/events", "$BATTLE/evidence", "/history` 读取历史版本", "或给操作员发记录型提醒",
	} {
		if strings.Contains(string(body), banned) {
			t.Errorf("collaborate skill documents an interface that is not there %q", banned)
		}
	}
	for _, want := range []string{"`fact_refs`", "其 `pages` 列出各页", "不分页，也不接受 `--limit`"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("collaborate skill missing %q", want)
		}
	}
	// Splitting depth is the executor's judgement: a coherent batch may stay in
	// one run, independent branches may be registered as their own intents, and
	// the goal itself is not a next step to register. The skill must not
	// hardcode a step size in either direction.
	for _, want := range []string{
		"登记时挂上这一步建立在其上的事实",
		"粒度由你选",
		"平台没有固定粒度",
		"让每个分支在自己的上下文里展开",
		"不要拆成只做一次请求的碎片",
		"也不要把整条未知路径串成一条",
		"路径还没发现",
		"你可以直接起跑待派发意图",
		"`POST /api/intents/<id>/run`",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("collaborate skill missing split-judgement guidance %q", want)
		}
	}
	// Intents can be related (operator, 2026-12-11): when they are, the split
	// is required and agreed between the executors, not routed through the
	// commander; a message that is read gets a prompt
	// answer once the step in hand is done, so the answer does not cut into an
	// operation in flight, and what it says is left to the reader. The old
	// 「可以回一条」left replying to mood, and the retired「不派发」bullet
	// contradicted the dispatch the same section offers an executor for a
	// pending intent.
	for _, want := range []string{
		"同一台机器上有几个互不依赖的结果",
		"与别的意图相关联时——同在一台机器、共用账号或会话、一条的结果是另一条的前提——分工与合作是必须的",
		"不需要等指挥官批准",
		"发给你的消息要尽快回",
		"做完手头当下这一步就回，不为回话打断正在进行的操作，也不压到收工",
		// The other half of not interrupting: an ordinary message is read at the
		// peer's next turn, so the sender does not reach for --interrupt unless
		// the peer must change course now.
		"默认不打断对方",
		"运行中到达的消息不在这个块里",
		"回什么由你判断",
		"鼓励多沟通",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("collaborate skill missing same-machine / reply guidance %q", want)
		}
	}
	for _, gone := range []string{"看到发给你的消息可以回一条", "不停放、不派发", "读到就先回"} {
		if strings.Contains(string(body), gone) {
			t.Errorf("collaborate skill still carries the retired wording %q", gone)
		}
	}
	// Report/verification runs and the review queue are operator-side
	// post-processing: the executor skill must not name the harness evaluator.
	// The project's start/end text is not part of the executor's input at all —
	// its round is judged by this intent and its acceptance criterion alone, so
	// the skill must not promise it can read the goal document.
	if strings.Contains(string(body), "evaluator") {
		t.Error("collaborate skill must not expose the harness evaluator")
	}
	if !strings.Contains(string(body), "本轮目标就是本意图及其验收标准") {
		t.Error("collaborate skill must say the round's target is this intent and its acceptance criterion")
	}
	if strings.Contains(string(body), "执行者可读取") && strings.Contains(string(body), "终点") {
		t.Error("collaborate skill must not tell the executor the start/end documents are readable")
	}
	// Like the commander skill, the executor skill must not encode context
	// percentages: a run is not shown its own usage, so an "80%/85%" rule is
	// both unobservable and an invitation to invent thresholds. The control
	// plane owns recycling; the skill owns the note contract.
	for _, banned := range []string{"80%", "85%", "上下文会满"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("collaborate skill must not hardcode context limits: found %q", banned)
		}
	}
}

// Native ioa send is open to project sessions: the host and turn environments
// no longer set the harness switch that hides it. The skills must not keep the
// retired "closed" claim, and they carry the one Saker-side timing the harness
// tool description cannot know — a message to a peer that is not running waits
// in IOA and is read from that peer's next prompt.
func TestSkillsStateNativeIOASendDeliveryTiming(t *testing.T) {
	for _, skill := range []string{Commander, Collaborate} {
		body, err := Body(skill)
		if err != nil {
			t.Fatalf("body %s: %v", skill, err)
		}
		if strings.Contains(body, "`ioa send` 已关闭") {
			t.Errorf("%s skill still says native ioa send is closed", skill)
		}
		for _, want := range []string{"ioa send", "--ref-messages", "未读消息（IOA）"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s skill missing native IOA send fact %q", skill, want)
			}
		}
	}
}

// Directions are the executors' to run: a shared premise does not serialize
// them, and the cap (not a per-fact or per-host rule) decides when they run.
func TestCollaborateSkillLetsSharedPremisesRunInParallel(t *testing.T) {
	body, err := Body(Collaborate)
	if err != nil {
		t.Fatal(err)
	}
	want := contract.SharedPremiseParallel
	if !strings.Contains(body, want) {
		t.Fatal("collaborate skill does not state the shared-premise parallel rule")
	}
	for _, banned := range []string{"执行者不改已有意图的正文、不停放、不重开", "先让指挥官 retry/reopen", "并入已有意图、改写或停放由指挥官或操作员判断"} {
		if strings.Contains(body, banned) {
			t.Fatalf("collaborate skill still withholds intent operations from executors: %q", banned)
		}
	}
}

// The roster names the addresses a message can be sent to, and the skill sends
// the model there. The skill used to call run_id "the entry point" while
// offering no address of its own: on 2026-12-11 peers in p-v4f5ph addressed
// twenty messages to run ids and eight more to intent ids or node ids, none of
// which the harness routes. It states the two roster addresses, says the other
// ids are not addresses, and no longer points at run_id as one.
func TestCollaborateSkillNamesTheDeliverableAddresses(t *testing.T) {
	body, err := Body(Collaborate)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"目标地址只用 `/participants` 给出的两种",
		"`address`",
		"`session`",
		"`run_id`、`intent_id` 和消息里带的节点 id 都不是地址",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("collaborate skill missing the address rule %q", want)
		}
	}
	for _, banned := range []string{"run/session 地址", "`run_id` 是定位入口"} {
		if strings.Contains(body, banned) {
			t.Errorf("collaborate skill still presents run_id as an address: %q", banned)
		}
	}
}

// The intent operations the skill offers are the ones the participant face
// routes. That face has no cancel for an intent (park is the stop), and an
// executor never sees the project face. The operation list used to name an
// action with no interface (取消), and the pointer line ended by invoking a
// mechanism the executor cannot use (与项目面同一套处理函数): both read as
// something to look for and neither can be called. Boundary: 取消 stays
// legitimate elsewhere in the skill, where a run or a turn is cancelled by a
// pause, a lease or a handoff — never as an intent operation the executor
// performs — so only the operation list is held to this.
func TestCollaborateSkillOffersOnlyIntentOperationsTheParticipantFaceRoutes(t *testing.T) {
	body, err := Body(Collaborate)
	if err != nil {
		t.Fatal(err)
	}
	want := "改写、并入、停放、重试、重开、收口、续跑已有意图同样由执行者直接做"
	if !strings.Contains(body, want) {
		t.Errorf("collaborate skill's intent operation list is not %q", want)
	}
	for _, banned := range []string{"项目面"} {
		if strings.Contains(body, banned) {
			t.Errorf("collaborate skill points the executor at a face it cannot see: %q", banned)
		}
	}
}

// The registration row used to offer a no-premise intent as the exception
// (「确实没有可挂的事实时…无前提，本轮首触探测」) and said nothing about several
// intents sharing one premise. Mounting is no condition for registering or
// starting an intent, so the row states it as an option beside mounting and
// carries the shared-premise sentence — the same text as the executor brief,
// the commander round and the collaborate skill
// (api.TestSharedPremiseSentenceIsTheSameInBriefRoundAndSkills).
// Boundary: the interface usage around it — the route, the fields, the node
// placement — is not reworded, and is still held by
// TestCommanderSkillStatesGlobalJudgement.
func TestCommanderSkillOffersNoPremiseAsAnOption(t *testing.T) {
	body, err := Body(Commander)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"挂载不是登记或起跑的条件：这一步不建立在任何事实上时，不写 `from_fact_ids`，在 description 写明「无前提」和这一轮要做什么，并在 `interest_entity_refs` 写本轮目标实体（如 `host:10.0.0.5`）：无前提意图直接运行、在图上挂到项目节点",
		contract.SharedPremiseParallel,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("commander skill's registration row missing %q", want)
		}
	}
	for _, gone := range []string{"确实没有可挂的事实时", "首触探测"} {
		if strings.Contains(body, gone) {
			t.Errorf("commander skill still offers a no-premise intent as the exception: %q", gone)
		}
	}
}

// The skill used to describe the ledger as a long chain: this run's facts
// "become the mounting premise of later intents" and the chain "only connects"
// once they are recorded; a next intent opened with mounting this run's facts
// "so that the next step's output can connect", and the point of an independent
// result was that "the next segment can mount it". Read with the mounting rule
// it said a next intent needs something to mount. A commander parked a
// 43-minute intent with exactly that reason — no mountable premise was left —
// until the operator said a new intent can start over and run in parallel.
// Mounting is now an option: later intents read the ledger, mounting records
// what a step builds on, and it is no condition for registering or starting an
// intent.
//
// The last half of the no-premise sentence follows the implementation rather
// than the intuition that the intent's facts would be "attributed to an
// unknown target": a fact is labelled 未知目标 only when it records no entity_ref
// of its own, and against an empty target set a fact that has one is 其他目标.
// What cannot be placed is the intent — the board's coordination lists a
// running intent with no interest_entity_refs under running_without_entity, and
// the task book's「本目标已试」selects by that set, so it brings nothing.
func TestCollaborateSkillRegistersWithoutAChain(t *testing.T) {
	body, err := Body(Collaborate)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"之后的意图只读到账本里的内容；留在本会话里的不会带过去。",
		"登记时挂上这一步建立在其上的事实（`from_fact_ids`）。",
		"落点是这条意图的结果能独立成立。",
		"挂载不是登记或起跑的条件：这一步不建立在任何事实上时，不写 `from_fact_ids`，在 description 写明「无前提」和这一轮要做什么，并在 `interest_entity_refs` 写本轮目标实体（如 `host:10.0.0.5`）——不挂事实又不写目标实体时，这条意图在 board 的 `coordination` 里归不到任何实体上（在跑时列在 `running_without_entity`），任务书的「本目标已试」也带不出这个实体上已有的死路。",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("collaborate skill missing %q", want)
		}
	}
	for _, gone := range []string{"长链路", "下一段能挂上", "链路才接得上", "下一步的产出才能接上"} {
		if strings.Contains(body, gone) {
			t.Errorf("collaborate skill still describes the ledger as a chain: %q", gone)
		}
	}
}

// A dead end is a lead, not a verdict. The ledger never records "excluded", and
// docs/01 plus the collaborate skill both say a changed scene or payload may
// retry one; the commander skill called it an excluded branch, which told the
// commander to treat the direction as closed.
func TestCommanderSkillCallsADeadEndALead(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "已排除的分支") {
		t.Fatal("commander skill still calls a dead end an excluded branch")
	}
	if !strings.Contains(string(body), "`note` 死路是没走通的线索，不是结论") {
		t.Fatal("commander skill does not state the lead/verdict rule")
	}
}

// A harness session judges a fact by what it can read: the body, the evidence
// row and the readiness original-file check. The review records (/api/reviews)
// are hidden from every harness session, so the collaborate skill must not send
// an executor to a record it cannot open. The second half — executors do not
// modify facts or review records — stays as it is.
func TestCollaborateSkillNamesOnlyReadableInputs(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Collaborate, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if strings.Contains(text, "证据和核验记录自己判断") {
		t.Fatal("collaborate skill still tells an executor to read review records it cannot see")
	}
	for _, want := range []string{"证据和原件校验结果自己判断", "执行者不修改事实与核验记录"} {
		if !strings.Contains(text, want) {
			t.Fatalf("collaborate skill missing %q", want)
		}
	}
}

// Shared instances and connections are where one direction's write becomes
// another's "target behaviour". The skill teaches isolation first and gives one
// investigation order for a change that is not its own.
func TestCollaborateSkillIsolatesBeforeItInvestigates(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Collaborate, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{"先隔离，再共用", "Canary / Nonce", "side_effects", "invariants", "concurrent_intents"} {
		if !strings.Contains(text, want) {
			t.Fatalf("collaborate skill missing %q", want)
		}
	}
	isolation := strings.Index(text, "先隔离，再共用")
	steps := []int{
		strings.Index(text, "① 看这条事实的 `concurrent_intents`"),
		strings.Index(text, "② 查同期意图的原件"),
		strings.Index(text, "③ 还分不清就问同伴"),
		strings.Index(text, "④ 同伴也说不清"),
	}
	for i, at := range steps {
		if at < 0 {
			t.Fatalf("investigation step %d is missing", i+1)
		}
		if i > 0 && at < steps[i-1] {
			t.Fatalf("investigation steps are out of order at %d", i+1)
		}
	}
	if isolation < 0 || isolation > steps[0] {
		t.Fatal("isolation must come before the investigation order")
	}
}

// The commander's step list names the fourth judgement and keeps the
// coordination-only rule: a message, never taking over or parking.
func TestCommanderSkillNamesTheInterferenceStep(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if strings.Contains(text, "全局判断有三件") {
		t.Fatal("commander skill still says global judgement has three parts")
	}
	for _, want := range []string{
		"全局判断有四件",
		"判断并发意图之间有没有状态干扰或观察污染",
		"各条事实的「落账时同时在跑的其他意图」标注",
		"（`GET /api/facts/<id>` 的 `concurrent_intents`）",
		"不接管、不停放执行者的意图",
		"可改 title / description / side_effects / invariants / eval / eval_rounds",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("commander skill missing %q", want)
		}
	}
}
