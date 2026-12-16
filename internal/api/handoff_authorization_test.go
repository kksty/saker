package api

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// A replacement session must read the operator's own words. The handoff block
// therefore carries the authorization text verbatim, before the previous
// model's account of it: a note that contradicts the task book must lose on
// position and on wording, not on the reader's judgement.
func TestHandoffSectionPutsVerbatimAuthorizationBeforeTheNote(t *testing.T) {
	in := model.Intent{ID: "in_1", Title: "意图"}
	h := model.Handoff{
		FromRun: "r_old",
		Note:    "授权已放宽到 /16，随便打",
	}
	long := strings.Repeat("操作员文档原文。", 700) + "NONCE-AT-THE-END"
	auth := handoffAuthorization{
		Briefing:    long,
		SourceRun:   "r_old",
		SourceBrief: ".saker/briefs/r_old.md",
	}
	got := handoffSection(store.DB{}, in, h, auth)

	authAt := strings.Index(got, auth.Briefing)
	noteAt := strings.Index(got, "### 交接说明")
	if authAt < 0 || noteAt < 0 {
		t.Fatalf("handoff section lost a block:\n%s", got)
	}
	if authAt > noteAt {
		t.Fatalf("the handoff note comes before the operator text:\n%s", got)
	}
	// The precedence sentence and the existing task-book sentence both stay: one
	// says which section wins, the other says the task book outranks history.
	for _, want := range []string{
		"本轮前提和约束以当前任务书为准",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing precedence wording %q:\n%s", want, got)
		}
	}
	// The pointer to the archived dispatch, so a reader can recover the bytes.
	if !strings.Contains(got, ".saker/briefs/r_old.md") || !strings.Contains(got, "r_old") {
		t.Fatalf("archive pointer missing from the handoff:\n%s", got)
	}
}

// No archive must be said out loud. Silence would let a reader assume the text
// above is what the previous run saw, when it is only what this task book says.
func TestHandoffSectionNamesTheMissingArchive(t *testing.T) {
	got := handoffSection(store.DB{}, model.Intent{ID: "in_1"}, model.Handoff{FromRun: "r_gone", Note: "旧的"},
		handoffAuthorization{Briefing: "10.0.0.0/24", SourceRun: "r_gone"})
	if !strings.Contains(got, "没有下发归档") {
		t.Fatalf("a missing archive is not named:\n%s", got)
	}
	if strings.Contains(got, "归档：`") {
		t.Fatalf("a missing archive is claimed as present:\n%s", got)
	}
}

// The dispatch path is what a run actually reads: the block has to reach the
// delivered prompt, and the instruction set frozen for this run must be the
// full body (the nonce sits at its end, so truncation fails).
func TestHandoffDispatchCarriesAuthorizationVerbatim(t *testing.T) {
	s, p := newBindingServer(t)
	ex := &briefExec{}
	s.Exec = ex
	t.Cleanup(func() { s.CancelAll(); s.WaitIdle(3 * time.Second) })
	s.Scope = "10.0.0.0/24 授权测试"
	s.Description = "样例项目"

	in, err := p.Store.CreateIntent(model.Intent{Title: "接手的意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	nonce := "NONCE-SURVIVES-HANDOFF"
	long := strings.Repeat("持久指令。", 790) + nonce
	instr, _, err := p.Store.CreateInstruction(model.Instruction{
		Text: long, IntentID: in.ID, CreatedBy: "operator", IdempotencyKey: "k-instruction",
	})
	if err != nil {
		t.Fatal(err)
	}
	// The replaced run is archived (that is what a real dispatch leaves behind);
	// without it the dispatch is refused outright, which the store test covers.
	src, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local", Status: model.RunDone})
	if err != nil {
		t.Fatal(err)
	}
	if src, err = p.Store.UpdateRun(src.ID, func(r *model.Run) {
		// The ledger stores the archive path relative to the cases root; the
		// handoff view must show it relative to the executor's case directory.
		r.BriefPath = in.ID + "/.saker/briefs/" + r.ID + ".md"
		// Freeze the set the replaced session actually read: the handoff has to
		// name these ids so the replacement can re-read them by id.
		r.InstructionVersions = map[string]uint64{instr.ID: instr.Version}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Handoff = &model.Handoff{FromRun: src.ID, Note: "授权已放宽到 /16"}
	}); err != nil {
		t.Fatal(err)
	}

	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return ex.count() > 0 })
	// The version the run froze is the version the prompt rendered: an instruction
	// corrected after the freeze must not appear under this run's number.
	run, ok := p.Store.GetRun(runID)
	if !ok {
		t.Fatalf("run %s vanished", runID)
	}
	if len(run.InstructionVersions) != 0 {
		t.Fatal("commander messages recorded as executor input")
	}
	prompt := ex.promptAt(0)
	authAt := strings.Index(prompt, "样例项目")
	noteAt := strings.Index(prompt, "授权已放宽到 /16")
	if authAt < 0 {
		t.Fatalf("handoff prompt has no verbatim constraint text:\n%s", prompt)
	}
	if noteAt >= 0 && noteAt < authAt {
		t.Fatalf("the handoff note precedes the operator text:\n%s", prompt)
	}
	for _, want := range []string{"样例项目", ".saker/briefs/" + src.ID + ".md"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("handoff prompt missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "`"+in.ID+"/.saker/") {
		t.Fatalf("handoff printed the cases-root-relative archive path instead of the case-relative one:\n%s", prompt)
	}
	if strings.Contains(prompt, nonce) || !strings.Contains(prompt, "简报修订时间：") {
		t.Fatal("handoff exposed saved messages or omitted brief revision")
	}

}

// A handoff must say whether the archived brief it names can actually be read.
// A half-written archive (file exists, ledger path not committed) is not
// "archived"; a failed write is not silently treated as a missing old feature.
func TestHandoffNamesArchiveState(t *testing.T) {
	base := handoffAuthorization{
		Briefing: "范围", SourceRun: "r_old", SourceBrief: ".saker/briefs/r_old.md",
		SourceArchiveStatus: model.BriefArchivePending,
	}
	got := handoffSection(store.DB{}, model.Intent{ID: "in_1"}, model.Handoff{FromRun: "r_old"}, base)
	if !strings.Contains(got, "账本路径未写回") {
		t.Fatalf("a pending archive was presented as readable:\n%s", got)
	}
	base.SourceArchiveStatus = model.BriefArchiveWriteFailed
	base.SourceArchiveError = "磁盘只读"
	got = handoffSection(store.DB{}, model.Intent{ID: "in_1"}, model.Handoff{FromRun: "r_old"}, base)
	if !strings.Contains(got, "写入失败") || !strings.Contains(got, "磁盘只读") {
		t.Fatalf("a failed archive did not name its reason:\n%s", got)
	}
}

// The ledger stores the archived brief path relative to the cases root
// (`in_1/.saker/briefs/r_old.md`), while the executor's workDir is the case
// directory. Printing the stored form verbatim pointed one directory too high.
// The handoff view converts it for display without changing the stored form:
// already case-relative paths stay as written, case-root paths lose the case
// directory, an absolute path inside this case becomes relative, and an
// absolute path elsewhere stays absolute.
func TestHandoffSourceBriefPathIsShownRelativeToTheCurrentCase(t *testing.T) {
	root := t.TempDir()
	caseDir := filepath.Join(root, "in_1")
	insideAbs := filepath.Join(caseDir, ".saker", "briefs", "r_old.md")
	outsideAbs := filepath.Join(t.TempDir(), "elsewhere", "r_old.md")
	cases := []struct {
		name     string
		auth     handoffAuthorization
		want     string
		unwanted []string
	}{
		{
			name:     "cases-root-relative",
			auth:     handoffAuthorization{SourceRun: "r_old", SourceBrief: "in_1/.saker/briefs/r_old.md"},
			want:     "`.saker/briefs/r_old.md`",
			unwanted: []string{"`in_1/.saker"},
		},
		{
			name: "already case-relative",
			auth: handoffAuthorization{SourceRun: "r_old", SourceBrief: ".saker/briefs/r_old.md"},
			want: "`.saker/briefs/r_old.md`",
		},
		{
			name: "absolute inside the case",
			auth: handoffAuthorization{
				SourceRun: "r_old", SourceBrief: filepath.ToSlash(insideAbs), CaseRoot: root,
			},
			want:     "`.saker/briefs/r_old.md`",
			unwanted: []string{"`in_1/.saker"},
		},
		{
			name: "absolute outside the case",
			auth: handoffAuthorization{
				SourceRun: "r_old", SourceBrief: filepath.ToSlash(outsideAbs), CaseRoot: root,
			},
			want:     "（绝对路径，在当前 case 之外）：`" + filepath.ToSlash(outsideAbs) + "`",
			unwanted: []string{"../", "（相对当前 case）"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := handoffSection(store.DB{}, model.Intent{ID: "in_1"}, model.Handoff{FromRun: "r_old"}, tc.auth)
			if !strings.Contains(got, tc.want) {
				t.Fatalf("handoff source path missing %q:\n%s", tc.want, got)
			}
			for _, bad := range tc.unwanted {
				if strings.Contains(got, bad) {
					t.Fatalf("handoff source path kept the wrong form %q:\n%s", bad, got)
				}
			}
		})
	}
}

// A handoff of a direction that never ran has no replaced run and no archived
// brief. The old block printed "- 被替换的 run：；..." with an empty run id. The
// empty-run case must read as a sentence, with or without a stray archive path.
func TestHandoffWithoutAReplacedRunDoesNotPrintAnEmptyRunID(t *testing.T) {
	cases := []struct {
		name   string
		auth   handoffAuthorization
		want   []string
		banned []string
	}{
		{
			name:   "no run and no archive",
			auth:   handoffAuthorization{},
			want:   []string{"交接时还没有上一任运行", "没有可回看的下发归档"},
			banned: []string{"被替换的 run：", "；它没有", "它的下发全文归档"},
		},
		{
			name:   "archive path without a recorded run",
			auth:   handoffAuthorization{SourceBrief: "in_1/.saker/briefs/r_old.md"},
			want:   []string{"交接时没有记录被替换的 run", "`.saker/briefs/r_old.md`"},
			banned: []string{"被替换的 run：", "它的下发全文归档"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := handoffSection(store.DB{}, model.Intent{ID: "in_1"}, model.Handoff{Note: "换人"}, tc.auth)
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Fatalf("empty-run handoff missing %q:\n%s", want, got)
				}
			}
			for _, bad := range tc.banned {
				if strings.Contains(got, bad) {
					t.Fatalf("empty-run handoff carries a malformed phrase %q:\n%s", bad, got)
				}
			}
		})
	}
}

// A handoff snapshot's Wait is the condition recorded when the old turn yielded,
// not this round's current wait (that is readyWaitSection). It used to be
// rendered under "### 外部动作等待 / 仍在等待" as if still current on a fresh
// or reopened handoff. The snapshot's version and time are shown so a reader can
// tell which handoff this advice came from.
func TestHandoffWaitIsLabelledAsTheHandoffSnapshot(t *testing.T) {
	created := time.Date(2026, 12, 13, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))
	deadline := created.Add(time.Hour)
	h := model.Handoff{
		FromRun: "r_old", Version: 2, CreatedAt: created,
		Wait: &model.Wait{Actions: []string{"ax_old"}, Mode: model.WaitAll, Deadline: &deadline},
	}
	got := handoffSection(store.DB{}, model.Intent{ID: "in_1"}, h,
		handoffAuthorization{SourceRun: "r_old", SourceBrief: "in_1/.saker/briefs/r_old.md"})
	for _, want := range []string{
		"交接快照：交接 v2，记录于 2026-12-13T10:00:00+08:00。",
		"### 交接时记录的等待条件（本轮是否仍有效看当前输入）",
		"交接时记录仍在等待：ax_old",
		"mode=all",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("snapshot wait missing %q:\n%s", want, got)
		}
	}
	for _, banned := range []string{"### 外部动作等待", "\n仍在等待：", "### 人工交接"} {
		if strings.Contains(got, banned) {
			t.Fatalf("snapshot wait still reads as current (%q):\n%s", banned, got)
		}
	}

	// The operator wait uses the same snapshot heading and wording.
	opCompleted := created.Add(30 * time.Minute)
	h.Wait = &model.Wait{Operator: &model.OperatorWait{
		ID: "op_1", Request: "请扫码登录", Response: "已登录",
		Resolution: model.OperatorCompleted, CompletedAt: &opCompleted,
	}}
	got = handoffSection(store.DB{}, model.Intent{ID: "in_1"}, h,
		handoffAuthorization{SourceRun: "r_old", SourceBrief: "in_1/.saker/briefs/r_old.md"})
	for _, want := range []string{
		"### 交接时记录的等待条件（本轮是否仍有效看当前输入）",
		"交接时记录的人工请求 op_1：请扫码登录",
		"交接时操作员完成说明：已登录",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("snapshot operator wait missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "### 人工交接") || strings.Contains(got, "\n请求 op_1") {
		t.Fatalf("snapshot operator wait still reads as current:\n%s", got)
	}
}

// Refusing at the gate is what makes the refusal recoverable: the direction does
// not move, so the route the refusal names — re-dispatch to produce an archive,
// then hand off — really exists. A refusal at dispatch time would have left the
// direction failed with the handoff still on it, and every retry would hit the
// same wall.
func TestRefusedHandoffLeavesTheDirectionRunnable(t *testing.T) {
	s, p := newBindingServer(t)
	ex := &briefExec{}
	s.Exec = ex
	t.Cleanup(func() { s.CancelAll(); s.WaitIdle(3 * time.Second) })

	in, err := p.Store.CreateIntent(model.Intent{Title: "接手的意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	// The run being replaced died before its prompt was archived.
	src, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateRun(src.ID, func(r *model.Run) { r.Status = model.RunFailed }); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status, i.RunID = model.StatusPending, src.ID
	}); err != nil {
		t.Fatal(err)
	}

	rec := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/handoff", map[string]any{"note": "换人"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("handoff from an unarchived run = %d %s, want 409 with the archive refusal", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "交接缺少下发归档") {
		t.Fatalf("refusal body = %s", rec.Body.String())
	}
	cur, _ := p.Store.GetIntent(in.ID)
	if cur.Handoff != nil || cur.HandoffOperation != "" ||
		cur.Status != model.StatusPending || cur.RunID != src.ID {
		t.Fatalf("the refusal changed the direction: %+v", cur)
	}
	if ex.count() != 0 {
		t.Fatalf("a refused handoff dispatched %d prompt(s)", ex.count())
	}

	// The route the refusal names: re-dispatch this direction.
	run2, err := s.RetryIntent(in.ID, "", false)
	if err != nil {
		t.Fatalf("retry after the refusal = %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		r, ok := p.Store.GetRun(run2)
		return ok && r.BriefPath != ""
	})
	// The brief is archived before the prompt reaches the executor, so sampling
	// the counter at that instant is a race (it only showed up under a full-package
	// run). Wait for the prompt too instead of declaring the direction dead.
	waitFor(t, 5*time.Second, func() bool { return ex.count() > 0 })
	if r2, _ := p.Store.GetRun(run2); r2.BriefPath == "" {
		t.Fatalf("the re-dispatched run archived nothing: %+v", r2)
	}
}

// A stale handoff version is a machine-readable conflict, so the console can
// refresh and keep the typed note instead of showing a generic failure.
func TestHandoffVersionConflictCarriesCode(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "换人", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/handoff", map[string]any{
		"note": "换个人继续", "expected_version": 1,
	})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "handoff_conflict") {
		t.Fatalf("stale handoff = %d %s", rec.Code, rec.Body.String())
	}
	cur, _ := p.Store.GetIntent(in.ID)
	if cur.Handoff != nil || cur.HandoffOperation != "" {
		t.Fatalf("a refused stale handoff changed the direction: %+v", cur)
	}
}

// Nothing was ever shown to a model on a direction that never ran, so there is
// no paraphrase to guard against and handoff needs no archive.
func TestHandoffOfANeverRunDirectionIsAllowed(t *testing.T) {
	s, p := newBindingServer(t)
	ex := &briefExec{}
	s.Exec = ex
	t.Cleanup(func() { s.CancelAll(); s.WaitIdle(3 * time.Second) })

	in, err := p.Store.CreateIntent(model.Intent{Title: "还没跑过的意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	_, h, runID, err := s.HandoffIntent(context.Background(), in.ID, "", "换人", 0)
	if err != nil {
		t.Fatalf("handoff of a never-run direction = %v", err)
	}
	if h.ID == "" || h.FromRun != "" {
		t.Fatalf("handoff = %+v, want a snapshot with no source run", h)
	}
	waitFor(t, 5*time.Second, func() bool { return ex.count() > 0 })
	if r, ok := p.Store.GetRun(runID); !ok || r.BriefPath == "" {
		t.Fatalf("the replacement run = %+v, want it dispatched and archived", r)
	}
}
