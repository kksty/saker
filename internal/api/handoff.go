package api

// Session handoff: replace the current session with a new one through the shared gateway,
// carrying a compact snapshot instead of the old conversation.
//
// The old session's transcript stays in its run log. The new session gets the
// full brief plus this snapshot (facts/evidence/attempts/children/wait/message
// cursor and a short note). HandoffVersion is an optimistic concurrency check:
// two turns cannot both replace the same direction.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type handoffReq struct {
	// Profile is retired (the external gateway owns model routing). It is still
	// parsed so an old client gets an explicit 400.
	Profile string `json:"profile"`
	Note    string `json:"note"`
	// ExpectedVersion is the HandoffVersion the caller saw. The first handoff
	// uses 0.
	ExpectedVersion int `json:"expected_version"`
}

func (s *Server) handoffIntent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	in, ok := s.Store.GetIntent(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "意图不存在")
		return
	}
	if msg, blocked := s.operatorStopRefusal(r, id); blocked {
		writeJSON(w, http.StatusConflict, map[string]any{"error": msg, "code": "stopped_by_operator"})
		return
	}
	if c := s.caller(r); c.agent {
		if c.participant != collab.ParticipantID(id) {
			writeErr(w, http.StatusForbidden, "只能为自己的意图办理交接")
			return
		}
		if in.Status == model.StatusRunning && in.RunID != c.runID {
			writeErr(w, http.StatusConflict, "这个 turn 不是当前承接者")
			return
		}
	}
	var req handoffReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是 JSON")
		return
	}
	updated, handoff, runID, err := s.HandoffIntent(r.Context(), id, req.Profile, req.Note, req.ExpectedVersion)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrHandoffConflict):
			// The caller's version is stale (another session handed the direction
			// over). The console refreshes and keeps the typed note; the machine
			// code is what tells it this is a version conflict, not a refusal.
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "handoff_conflict"})
			return
		case errors.Is(err, store.ErrHandoffUnarchived):
			writeErr(w, http.StatusConflict, err.Error())
			return
		case strings.Contains(err.Error(), "已结束"):
			writeErr(w, http.StatusConflict, err.Error())
			return
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"intent": updated, "handoff": handoff, "run_id": runID,
	})
}

// releaseHandoffHold undoes the handoff operation a failed handoff took, and
// says so when the release itself fails.
//
// ReleaseHandoff is the only thing that clears HandoffOperation, and
// BeginHandoff refuses while it is set: a silent failure here leaves a
// direction that can neither be dispatched nor handed off again, with the
// caller's own error saying nothing about it. An ErrHandoffConflict is not that
// failure: it means a later decision (an operator park) already invalidated the
// token, so there is no hold left to release.
func (s *Server) releaseHandoffHold(id, why, owner string) {
	if err := s.Store.ReleaseHandoff(id, why, owner); err != nil && !errors.Is(err, store.ErrHandoffConflict) {
		log.Printf("handoff %s: 释放交接态失败（%s）：%v；该意图仍处于交接态，派发与再次交接都会被拒", id, why, err)
	}
}

// HandoffIntent stops the old turn (if any), writes a versioned snapshot and
// starts a new session with a fresh brief. The model connection is the
// instance-wide gateway, so the caller cannot choose a profile (toProfile is
// accepted only to reject it with one clear error).
//
// Ordering is part of the contract: the version CAS and the handoff operation
// are taken before any side effect, so a stale or racing request never cancels
// the live run. The in-memory reservation closes the window where pump could
// restart the direction while the old run is being stopped; the successful
// claim of the replacement run ends it (StartIntentRun clears
// HandoffOperation), and an aborted handoff releases it explicitly.
func (s *Server) HandoffIntent(ctx context.Context, id, toProfile, note string, expectedVersion int) (model.Intent, model.Handoff, string, error) {
	if strings.TrimSpace(toProfile) != "" {
		return model.Intent{}, model.Handoff{}, "", fmt.Errorf("交接不再选择模型，请移除 profile")
	}
	in, ok := s.Store.GetIntent(id)
	if !ok {
		return model.Intent{}, model.Handoff{}, "", fmt.Errorf("意图不存在")
	}
	switch in.Status {
	case model.StatusPending, model.StatusRunning, model.StatusWaiting:
	default:
		return model.Intent{}, model.Handoff{}, "", fmt.Errorf("意图已结束（%s）：先 retry/reopen，再交接", in.Status)
	}
	if in.Node != "" && in.Node != s.LocalNode {
		return model.Intent{}, model.Handoff{}, "", fmt.Errorf("意图在远端节点 %s：AOP 会话属于该节点的 Host，交接只能在本机进行", in.Node)
	}
	// Reserve before touching the ledger: from here to the claim commit (or the
	// rollback) the direction is not free work for the scheduler.
	release := s.reserveIntent(id)
	defer release()
	// CAS + handoff operation before touching the live run: a duplicate click
	// carrying an old expected_version must fail here, with no run cancelled
	// and no wait touched.
	held, err := s.Store.BeginHandoff(id, expectedVersion)
	if err != nil {
		return model.Intent{}, model.Handoff{}, "", err
	}
	in = held
	owner := held.HandoffOperation
	if in.Status == model.StatusRunning {
		if in.RunID != "" {
			if err := s.CancelRunWithCause(in.RunID, model.CancelCauseHandoff, "新执行者接班"); err != nil {
				log.Printf("handoff %s: 停止旧 run 失败：%v", id, err)
			}
		}
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			cur, ok := s.Store.GetIntent(id)
			if !ok {
				s.releaseHandoffHold(id, "意图在交接时消失", owner)
				return model.Intent{}, model.Handoff{}, "", fmt.Errorf("意图在交接时消失")
			}
			if cur.Status != model.StatusRunning {
				in = cur
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if in.Status == model.StatusRunning {
			s.releaseHandoffHold(id, "旧 run 未停下", owner)
			return model.Intent{}, model.Handoff{}, "", fmt.Errorf("旧 run 还没停下，稍后重试交接")
		}
	}
	snapshot := s.buildHandoff(in, note)
	saved, err := s.Store.SaveHandoff(id, expectedVersion, snapshot, owner)
	if err != nil {
		s.releaseHandoffHold(id, "交接版本冲突", owner)
		return model.Intent{}, model.Handoff{}, "", err
	}
	snapshot = *saved.Handoff
	runID, err := s.startRunOwned(id, "", "", false, false, owner)
	if err != nil {
		// The snapshot is durable; release the operation so the direction stays
		// a normal pending unit that can be run/retried (existing semantics).
		s.releaseHandoffHold(id, "新执行者启动失败", owner)
		return saved, snapshot, "", err
	}
	_, _ = s.Store.UpdateRun(runID, func(r *model.Run) {
		r.HandoffFrom = snapshot.FromRun
		r.HandoffVersion = saved.HandoffVersion
	})
	run, _ := s.Store.GetRun(runID)
	snapshot.ToGeneration = run.Generation
	// The child results that finished during the handoff window are now the new
	// run's to consume; let the scheduler settle/queue whatever changed.
	go s.pump()
	return saved, snapshot, runID, nil
}

func (s *Server) buildHandoff(in model.Intent, note string) model.Handoff {
	db := s.Store.Snapshot()
	h := model.Handoff{
		// FromProfile is read-only history from the retired profile layer; the
		// replacement session uses the external gateway like every other run.
		FromRun: in.RunID, FromProfile: in.Profile, FromGeneration: in.Attempts,
		ToGeneration: in.Attempts + 1,
		Note:         strings.TrimSpace(note),
	}
	if in.Wait != nil {
		w := *in.Wait
		w.Actions = append([]string(nil), in.Wait.Actions...)
		w.Results = append([]model.WaitResult(nil), in.Wait.Results...)
		h.Wait = &w
	}
	seen := map[string]bool{}
	evidence := map[string]string{}
	for _, ev := range db.Evidence {
		evidence[ev.ID] = ev.URI
	}
	for _, f := range db.Facts {
		// The index carries every recorded assertion of this direction that was
		// not withdrawn. There is no verification state to filter on: a later
		// reader re-reads the row and judges it against the evidence.
		if f.IntentID != in.ID || f.Unusable() {
			continue
		}
		if seen[f.ID] {
			continue
		}
		seen[f.ID] = true
		h.Facts = append(h.Facts, f.ID)
		for _, eid := range f.EvidenceIDs {
			if uri := evidence[eid]; uri != "" && !contains(h.Evidence, uri) {
				h.Evidence = append(h.Evidence, uri)
			}
		}
	}
	// The save scope is every cited fact: SaveHandoff freezes each id's record
	// and claim version in the same write, so an omitted id or version would not
	// exist anywhere. The first-screen limit belongs to the renderer
	// (handoffFactsShown), not here.
	// Newest first, and only runs that actually said something.
	runs := s.Store.Runs()
	for i := len(runs) - 1; i >= 0 && len(h.Attempts) < 5; i-- {
		r := runs[i]
		if r.IntentID != in.ID || r.CancelCause == model.CancelCauseHandoff {
			continue
		}
		reason := strings.TrimSpace(r.StopReason)
		if reason == "" {
			continue
		}
		h.Attempts = append(h.Attempts, fmt.Sprintf("%s/%s: %s", r.Status, r.Model, clipRunes(reason, 200)))
	}
	return h
}

func contains(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

// handoffAuthorization is the authorization text a replacement session must
// read verbatim.
//
// It is rendered by the dispatcher, not rebuilt here: a handoff section that
// derived the boundary from the handoff note would hand the next model the
// previous model's paraphrase, and nothing downstream could tell the two apart.
// The text therefore arrives exactly as the task book already carries it, and
// SourceBrief points at the archived dispatch of the run being replaced, so a
// reader can recover the original bytes instead of trusting this copy.
type handoffAuthorization struct {
	// Briefing is the authorization boundary plus project description, as the
	// task book renders it.
	Briefing string
	// BriefRevision is when the operator last rewrote the brief; zero means the
	// project predates the field (the caller falls back to creation time).
	BriefRevision time.Time
	// SourceRun is the run being replaced (model.Handoff.FromRun).
	SourceRun string
	// SourceRunFound reports whether SourceRun resolved to a run row. A non-empty
	// SourceRun with Found=false is a missing run: its frozen input versions are
	// unknown and are reported as such, never filled from the current ledger.
	SourceRunFound bool
	// SourcePremiseClaimVersions / SourcePremiseVersions / SourceContextFactVersions
	// are the replaced run's frozen input maps (references only; no content is
	// copied into the handoff). They are read from the run row so the next model
	// can compare the run's premises with the current assertions.
	SourcePremiseClaimVersions map[string]uint64
	SourcePremiseVersions      map[string]uint64
	SourceContextFactVersions  map[string]uint64
	// SourceBrief is that run's archived dispatch path as the ledger stores it:
	// relative to the cases root (or absolute when the archive could not be made
	// relative). handoffSection converts it for display; the stored form is not
	// rewritten.
	SourceBrief string
	// CaseRoot is the cases root the dispatch runs against. It is display-only
	// here: an absolute SourceBrief inside this case is shown relative to the
	// case, and an absolute path elsewhere is left as written.
	CaseRoot string
	// SourceArchiveStatus/Error say whether the path above is trustworthy. A
	// half-written archive (file exists, ledger path did not commit) must not be
	// presented as readable just because a path string was found.
	SourceArchiveStatus string
	SourceArchiveError  string
	// SourceArchiveIntegrity/Note report the result of checking the archived
	// file against BriefArchive's recorded size/SHA-256 at dispatch. Empty means
	// the check did not run (for example an old archive without a digest).
	SourceArchiveIntegrity     string
	SourceArchiveIntegrityNote string
}

// Archive integrity states from verifyBriefArchive. They describe this read,
// not a verdict on the old run.
const (
	BriefArchiveIntegrityVerified  = "verified"
	BriefArchiveIntegrityMissing   = "missing"
	BriefArchiveIntegrityMismatch  = "mismatch"
	BriefArchiveIntegrityUnchecked = "unchecked"
)

// handoffFactsShown bounds one brief's first screen. It is a display limit only:
// the snapshot keeps every cited id and its frozen versions, so an id beyond the
// limit is still resolvable and the reader is told how many were not expanded
// instead of assuming the list is complete.
const handoffFactsShown = 30

// briefPathForCase renders a stored archived-brief path relative to the current
// case directory. The ledger stores the path relative to the cases root
// (`in_1/.saker/briefs/r.md`), while the executor's workDir is the case itself;
// printing the stored form in the handoff made the only pointer to the previous
// task book resolve one directory too high. The stored value is display input
// only and is never rewritten.
//
// Already case-relative paths (`.saker/...`, `../...`) are kept as written, an
// absolute path inside this case is shown relative to it, and any other absolute
// or outside path is left as written rather than mangled into a fake relative
// path.
func briefPathForCase(caseRoot, caseID, p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	native := filepath.FromSlash(p)
	if filepath.IsAbs(native) {
		if caseRoot != "" && caseID != "" {
			caseDir := filepath.Join(caseRoot, caseID)
			if rel, err := filepath.Rel(caseDir, native); err == nil &&
				rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return filepath.ToSlash(rel)
			}
		}
		return filepath.ToSlash(native)
	}
	raw := filepath.ToSlash(native)
	first := raw
	if i := strings.IndexByte(raw, '/'); i >= 0 {
		first = raw[:i]
	}
	cleaned := filepath.ToSlash(filepath.Clean(native))
	// A path that already starts with "." is relative to the case (or to a
	// directory the caller resolved): keep it instead of treating its first
	// segment as a case name.
	if strings.HasPrefix(first, ".") {
		return strings.TrimPrefix(cleaned, "./")
	}
	if caseID != "" {
		if rel, err := filepath.Rel(filepath.FromSlash(caseID), filepath.FromSlash(cleaned)); err == nil && rel != "." {
			return filepath.ToSlash(rel)
		}
	}
	return cleaned
}

func clipHandoffNote(s string) string {
	return clipRunes(strings.TrimSpace(s), 160)
}

// handoffSourceInfo is the replaced run's frozen input, read only as version
// references. Nothing here carries old fact text.
type handoffSourceInfo struct {
	RunID           string
	Found           bool
	ClaimVersions   map[string]uint64
	RecordVersions  map[string]uint64
	ContextVersions map[string]uint64
}

func handoffSourceFromRun(run model.Run) handoffSourceInfo {
	return handoffSourceInfo{
		RunID:           run.ID,
		Found:           true,
		ClaimVersions:   run.PremiseClaimVersions,
		RecordVersions:  run.PremiseVersions,
		ContextVersions: run.ContextFactVersions,
	}
}

// handoffSourceFromAuth prefers the values dispatch already read from the
// replaced run. When a caller did not populate them, the run row in the
// snapshot is the same source; a missing run stays missing and is never
// guessed from the current ledger.
func handoffSourceFromAuth(db store.DB, h model.Handoff, auth handoffAuthorization, runID string) handoffSourceInfo {
	info := handoffSourceInfo{
		RunID: strings.TrimSpace(runID),
		Found: auth.SourceRunFound || len(auth.SourcePremiseClaimVersions) > 0 ||
			len(auth.SourcePremiseVersions) > 0 || len(auth.SourceContextFactVersions) > 0,
		ClaimVersions:   auth.SourcePremiseClaimVersions,
		RecordVersions:  auth.SourcePremiseVersions,
		ContextVersions: auth.SourceContextFactVersions,
	}
	if info.RunID == "" {
		info.RunID = strings.TrimSpace(h.FromRun)
	}
	if info.Found || info.RunID == "" {
		return info
	}
	for _, run := range db.Runs {
		if run.ID == info.RunID {
			return handoffSourceFromRun(run)
		}
	}
	return info
}

// writeHandoffSourcePremises renders the replaced run's frozen premise and
// context versions (references only). Current assertions come from the frozen
// dispatch snapshot and are compared by claim version; a missing row, an
// unrecorded map or an unknown version stays unknown.
func writeHandoffSourcePremises(b *strings.Builder, db store.DB, src handoffSourceInfo) {
	b.WriteString("\n### 被替换 run 的冻结前提版本（引用，不复制正文）\n")
	runID := strings.TrimSpace(src.RunID)
	switch {
	case runID == "":
		b.WriteString("交接时没有记录被替换的 run；没有可读取的冻结前提版本。\n")
		return
	case !src.Found:
		fmt.Fprintf(b, "来源 run `%s` 未在当前账本中找到；无法读取它的冻结前提/上下文版本，不推断、不补当前值。\n", runID)
		return
	case len(src.ClaimVersions) == 0 && len(src.RecordVersions) == 0 && len(src.ContextVersions) == 0:
		fmt.Fprintf(b, "来源 run `%s` 未记录冻结前提/上下文版本（旧运行或未执行到输入冻结）；需要时按 run 行与事实历史核对，不补当前值。\n", runID)
		return
	}
	fmt.Fprintf(b, "来源 run `%s` 的输入冻结记录：`GET $SAKER_BATTLE/runs/%s`（即 `GET /api/runs/<id>`，含 `premise_claim_versions` / `premise_versions` / `context_fact_versions`）。以下只引用版本，不复制旧正文：\n", runID, runID)
	byID := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		byID[f.ID] = f
	}
	premiseIDs := unionVersionIDs(src.ClaimVersions, src.RecordVersions)
	if len(premiseIDs) > 0 {
		b.WriteString("- 冻结前提（断言版本 `premise_claim_versions` / 记录版本 `premise_versions`）：\n")
		for _, id := range premiseIDs {
			claim, claimKnown := src.ClaimVersions[id]
			record, recordKnown := src.RecordVersions[id]
			claimKnown = claimKnown && claim > 0
			recordKnown = recordKnown && record > 0
			parts := make([]string, 0, 2)
			switch {
			case claimKnown && recordKnown:
				parts = append(parts, fmt.Sprintf("断言 v%d", claim), fmt.Sprintf("记录 v%d", record))
			case claimKnown:
				parts = append(parts, fmt.Sprintf("断言 v%d", claim), "记录版本未记录")
			case recordKnown:
				parts = append(parts, "断言版本未记录", fmt.Sprintf("记录 v%d", record))
			default:
				parts = append(parts, "断言版本未记录", "记录版本未记录")
			}
			cur, exists := byID[id]
			status := "当前快照不存在（无法比较）"
			if exists {
				switch {
				case cur.Unusable():
					status = fmt.Sprintf("当前已撤回（断言 v%d）", cur.ClaimVersion)
				case claimKnown && cur.ClaimVersion == claim:
					status = fmt.Sprintf("当前断言 v%d，一致", cur.ClaimVersion)
				case claimKnown:
					status = fmt.Sprintf("当前断言 v%d，已不同；旧版按 claim_version=%d 读取", cur.ClaimVersion, claim)
				default:
					status = fmt.Sprintf("当前断言 v%d；当时断言版本未记录，不能比较", cur.ClaimVersion)
				}
			}
			fmt.Fprintf(b, "  - `%s`：%s；%s\n", id, strings.Join(parts, " / "), status)
		}
	} else {
		b.WriteString("- 冻结前提：该 run 未记录 `premise_claim_versions` / `premise_versions`。\n")
	}
	if len(src.ContextVersions) > 0 {
		b.WriteString("- 冻结的上下文/置顶（`context_fact_versions`；仅记录版本，未冻结断言版本）：\n")
		for _, id := range sortedVersionIDs(src.ContextVersions) {
			status := "当前快照不存在"
			if cur, exists := byID[id]; exists {
				if cur.Unusable() {
					status = fmt.Sprintf("当前已撤回（断言 v%d）；仅作对照，当时断言版本未记录", cur.ClaimVersion)
				} else {
					status = fmt.Sprintf("当前断言 v%d（仅作对照，当时断言版本未记录）", cur.ClaimVersion)
				}
			}
			if record := src.ContextVersions[id]; record > 0 {
				fmt.Fprintf(b, "  - `%s`：记录 v%d；%s\n", id, record, status)
			} else {
				fmt.Fprintf(b, "  - `%s`：记录版本未记录；%s\n", id, status)
			}
		}
	} else {
		b.WriteString("- 冻结上下文/置顶：该 run 未记录 `context_fact_versions`（或当时没有选择）。\n")
	}
	b.WriteString("- 读法：旧内容按显式版本读取 `GET $SAKER_BATTLE/facts/<id>?claim_version=<n>` 或 `?record_version=<m>`；`saker_facts` 的 `ids` 模式对应 `claim_version` / `record_version` 参数。当前事实按 ID 读。历史版本只供核对当时依据，不构成本轮当前前提；旧版核验记录仍仅操作员可读。\n")
}

func unionVersionIDs(a, b map[string]uint64) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, m := range []map[string]uint64{a, b} {
		for id := range m {
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	sort.Strings(out)
	return out
}

func sortedVersionIDs(m map[string]uint64) []string {
	out := make([]string, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func handoffSection(db store.DB, in model.Intent, h model.Handoff, auth handoffAuthorization) string {
	var b strings.Builder
	b.WriteString("\n\n## 交接（新执行者）\n")
	b.WriteString("旧对话没有带过来。以下是交接索引：当前事实与证据可按 ID 续读，当前断言是唯一当前前提；旧断言可按显式版本读取核对，但不构成本轮当前前提；核验记录仍只有操作员能读；本轮前提和约束以当前任务书为准。")
	b.WriteString("历史判断描述当时条件；结合当前观察自主决定后续行动。\n")
	// A direction can be handed over more than once. Name the snapshot's own
	// version and time so a reader can tell which handoff this advice came from;
	// the generation fields stay untouched.
	version := "交接版本未记录"
	if h.Version > 0 {
		version = fmt.Sprintf("交接 v%d", h.Version)
	}
	created := "记录时间未记录"
	if !h.CreatedAt.IsZero() {
		created = h.CreatedAt.Format(time.RFC3339)
	}
	fmt.Fprintf(&b, "交接快照：%s，记录于 %s。\n", version, created)
	// The operator's own text comes before the previous model's account: a
	// replacement that reads the handoff first has already formed its picture by
	// the time it reaches the operator's words. The text is rendered verbatim;
	// no heading explains what it is or how it outranks the handoff note.
	writeScope(&b, auth.Briefing)
	revision := "未知（升级前写入的项目没有修订时间）"
	if !auth.BriefRevision.IsZero() {
		revision = auth.BriefRevision.Format(time.RFC3339)
	}
	b.WriteString("简报修订时间：" + revision + "。\n")
	b.WriteString("\n### 原文出处\n")
	sourceRun := strings.TrimSpace(auth.SourceRun)
	if sourceRun == "" {
		sourceRun = strings.TrimSpace(h.FromRun)
	}
	sourceBrief := briefPathForCase(auth.CaseRoot, in.ID, auth.SourceBrief)
	switch {
	case sourceBrief != "":
		where := "相对当前 case"
		if filepath.IsAbs(filepath.FromSlash(sourceBrief)) {
			where = "绝对路径，在当前 case 之外"
		}
		label := "脱敏副本，不是实时提示的逐字原文"
		if sourceRun != "" {
			fmt.Fprintf(&b, "- 被替换的 run：%s；它的下发文本归档（%s）：`%s`（%s）", sourceRun, where, sourceBrief, label)
		} else {
			// No replaced run was recorded; do not print an empty "被替换的 run：；".
			fmt.Fprintf(&b, "- 交接时没有记录被替换的 run；下发文本归档（%s）：`%s`（%s）", where, sourceBrief, label)
		}
		switch auth.SourceArchiveStatus {
		case model.BriefArchiveArchived:
			b.WriteString("；归档状态：已归档")
			switch auth.SourceArchiveIntegrity {
			case BriefArchiveIntegrityVerified:
				b.WriteString("；本次校验：文件存在，字节数与摘要一致\n")
			case BriefArchiveIntegrityMissing:
				b.WriteString("；本次校验：归档文件缺失或不可读（" + clipHandoffNote(auth.SourceArchiveIntegrityNote) + "）——不能按路径回看\n")
			case BriefArchiveIntegrityMismatch:
				b.WriteString("；本次校验：归档文件与记录摘要不符（" + clipHandoffNote(auth.SourceArchiveIntegrityNote) + "）——不能当作该 run 的下发原文\n")
			case BriefArchiveIntegrityUnchecked:
				b.WriteString("；本次校验：未校验或无法校验（" + clipHandoffNote(auth.SourceArchiveIntegrityNote) + "）——不保证可按路径读取\n")
			default:
				b.WriteString("；本次校验：未执行（不保证归档文件仍可按路径读取）\n")
			}
		case model.BriefArchivePending:
			b.WriteString("；归档状态：未确认——文件可能已写，但账本路径未写回，不能当作可按引用读取\n")
		case model.BriefArchiveWriteFailed:
			fmt.Fprintf(&b, "；归档状态：写入失败（%s），这份下发文本无法回看\n", auth.SourceArchiveError)
		default:
			b.WriteString("；归档状态：旧记录未记录状态\n")
		}
	case sourceRun != "":
		switch auth.SourceArchiveStatus {
		case model.BriefArchiveArchived:
			detail := clipHandoffNote(auth.SourceArchiveIntegrityNote)
			if detail == "" {
				detail = "账本未记录归档路径"
			}
			fmt.Fprintf(&b, "- 被替换的 run：%s；它标记为已归档，但没有可读取的归档路径（%s）——不能按路径回看\n", sourceRun, detail)
		case model.BriefArchiveWriteFailed:
			fmt.Fprintf(&b, "- 被替换的 run：%s；它没有下发归档：写入失败（%s），上一任读到的下发文本无法回看\n", sourceRun, auth.SourceArchiveError)
		case model.BriefArchivePending:
			fmt.Fprintf(&b, "- 被替换的 run：%s；它没有可引用的下发归档：文件可能已写但账本路径未写回，上一任读到的下发文本无法按引用回看\n", sourceRun)
		default:
			fmt.Fprintf(&b, "- 被替换的 run：%s；它没有下发归档，本节只能代表当前任务书的原文，上一任读到的那一份无法回看\n", sourceRun)
		}
	default:
		// A handoff of a direction that never ran has no previous run and no
		// archived brief; say that instead of leaving an empty run id.
		b.WriteString("- 交接时还没有上一任运行：没有可回看的下发归档，本节只能代表当前任务书的原文。\n")
	}
	source := handoffSourceFromAuth(db, h, auth, sourceRun)
	writeHandoffSourcePremises(&b, db, source)
	if h.Note != "" {
		b.WriteString("\n### 交接说明\n" + h.Note + "\n")
	}
	writeHandoffFacts(&b, db, h)
	writeHandoffEvidence(&b, in, h)
	writeHandoffAttempts(&b, h)
	if h.Wait != nil && !h.Wait.WakePending {
		writeHandoffWait(&b, h.Wait)
	}
	return b.String()
}

// writeHandoffFacts renders the first screen of the snapshot's cited facts. The
// snapshot stores all of them (and their versions); only this view is bounded,
// and the omitted ids are named so the reader can read them by id instead of
// mistaking the first screen for the whole set.
//
// The snapshot keeps facts in collection order (oldest first), so taking the
// first 30 showed the oldest rows and could hide the latest conclusion. The
// display sorts by the ledger's CreatedAt newest-first before cutting; the
// ledger order, the snapshot and its frozen versions are untouched.
func writeHandoffFacts(b *strings.Builder, db store.DB, h model.Handoff) {
	byID := map[string]model.Fact{}
	for _, f := range db.Facts {
		byID[f.ID] = f
	}
	ordered := append([]string(nil), h.Facts...)
	sort.SliceStable(ordered, func(i, j int) bool {
		fi, iOK := byID[ordered[i]]
		fj, jOK := byID[ordered[j]]
		switch {
		case iOK && jOK:
			return fi.CreatedAt.After(fj.CreatedAt)
		case iOK != jOK:
			// A row the current ledger cannot resolve has no time to compare;
			// keep it after the dated rows rather than guessing its age.
			return iOK
		default:
			return false
		}
	})
	shown := ordered
	if len(shown) > handoffFactsShown {
		shown = shown[:handoffFactsShown]
	}
	if len(shown) == 0 {
		return
	}
	b.WriteString("\n### 交接时登记的事实\n")
	for _, id := range shown {
		f, ok := byID[id]
		if !ok {
			fmt.Fprintf(b, "- `%s`：当前快照不存在，不能作为前提\n", id)
			continue
		}
		if f.Unusable() {
			if record, known := h.FactVersions[id]; known && record > 0 {
				fmt.Fprintf(b, "- `%s`：已撤回；不再作为本轮依据；交接时的旧版本可按 record_version=%d 读取核对（历史版本不构成本轮当前前提；若该记录仍在历史中）；核验记录仍仅操作员可读\n", id, record)
			} else {
				fmt.Fprintf(b, "- `%s`：已撤回；不再作为本轮依据；旧版本可按显式版本读取核对（历史版本不构成本轮当前前提）；核验记录仍仅操作员可读\n", id)
			}
			continue
		}
		if version, known := h.FactClaimVersions[id]; known && version > 0 && version != f.ClaimVersion {
			if record, recordKnown := h.FactVersions[id]; recordKnown && record > 0 {
				fmt.Fprintf(b, "- `%s`：交接时记录 v%d / 断言 v%d，当前断言 v%d；引用已过期，旧版可按 claim_version=%d 或 record_version=%d 读取核对（不作为本轮当前前提），当前按 ID 重读后重新判断\n", id, record, version, f.ClaimVersion, version, record)
			} else {
				fmt.Fprintf(b, "- `%s`：交接时断言 v%d，当前断言 v%d；引用已过期，旧版可按 claim_version=%d 读取核对（不作为本轮当前前提），当前按 ID 重读后重新判断\n", id, version, f.ClaimVersion, version)
			}
			continue
		}
		claim, claimKnown := h.FactClaimVersions[id]
		record, recordKnown := h.FactVersions[id]
		claimKnown = claimKnown && claim > 0
		recordKnown = recordKnown && record > 0
		switch {
		case !claimKnown && recordKnown && record > 0:
			fmt.Fprintf(b, "- `%s`：交接时记录 v%d / 断言版本未记录；当前断言 v%d；旧版可按 record_version=%d 读取核对（不作为本轮当前前提）；按当前账本重读后判断：\n", id, record, f.ClaimVersion, record)
		case !claimKnown:
			fmt.Fprintf(b, "- `%s`：交接时未记录断言版本；当前断言 v%d；按当前账本重读后判断：\n", id, f.ClaimVersion)
		case recordKnown && record > 0:
			fmt.Fprintf(b, "- `%s`：交接时记录 v%d / 断言 v%d；按当前账本状态展示：\n", id, record, claim)
		default:
			fmt.Fprintf(b, "- `%s`：断言 v%d；按当前账本状态展示：\n", id, claim)
		}
		// Same display rule as an ordinary dispatch: the id, kind and
		// evidence index are fixed, and the body follows the current ledger
		// row and claim version.
		b.WriteString(renderFact(f, factConditionLabels(db, f)...))
	}
	if omitted := len(ordered) - len(shown); omitted > 0 {
		fmt.Fprintf(b, "\n另有 %d 条未展开（%s）；快照保存了全部所引事实 ID 与交接时版本，可按 ID 读取当前账本；旧版本可按显式 claim_version/record_version 读取核对（不构成本轮当前前提）；核验记录仍仅操作员可读。\n",
			omitted, strings.Join(ordered[len(shown):], "、"))
	}
}

func writeHandoffEvidence(b *strings.Builder, in model.Intent, h model.Handoff) {
	if len(h.Evidence) == 0 {
		return
	}
	b.WriteString("\n### 交接时记录的证据位置（相对当前 case）\n")
	for _, uri := range h.Evidence {
		if rel, err := filepath.Rel(in.ID, filepath.FromSlash(uri)); err == nil {
			fmt.Fprintf(b, "- `%s`\n", filepath.ToSlash(rel))
		}
	}
}

func writeHandoffAttempts(b *strings.Builder, h model.Handoff) {
	if len(h.Attempts) == 0 {
		return
	}
	b.WriteString("\n### 此前的尝试与停止原因\n")
	for _, a := range h.Attempts {
		fmt.Fprintf(b, "- %s\n", a)
	}
}

// writeHandoffWait renders the wait condition recorded in the handoff snapshot.
// It is a snapshot, not this round's current wait: the claim may have consumed,
// rebound or replaced it, and any current wait is rendered separately by
// readyWaitSection. The data itself is printed unchanged.
func writeHandoffWait(b *strings.Builder, w *model.Wait) {
	b.WriteString("\n### 交接时记录的等待条件（本轮是否仍有效看当前输入）\n")
	if w.Operator != nil {
		fmt.Fprintf(b, "交接时记录的人工请求 %s：%s。人工是否完成以控制面收据为准，不能自行确认。\n", w.Operator.ID, w.Operator.Request)
		if w.Operator.Resolution == model.OperatorUnavailable {
			fmt.Fprintf(b, "交接时操作员明确无法完成：%s。缺失登录前提未获得，相关测试未覆盖，按授权与当前实际访问能力重新判断。\n", w.Operator.Response)
		} else if w.Operator.CompletedAt != nil {
			fmt.Fprintf(b, "交接时操作员完成说明：%s。完成回执不等于登录有效；继续前核对实际会话与访问权限。\n", w.Operator.Response)
		}
		return
	}
	if len(w.Actions) > 0 {
		fmt.Fprintf(b, "交接时记录仍在等待：%s（mode=%s，deadline=%s）。结果未知时需要核对，记录不代表执行或成功。\n", strings.Join(w.Actions, ", "), w.Mode, deadlineText(w.Deadline))
	}
}

// handoffHistorySection is the same snapshot read from a later turn of the
// session the handoff started. The snapshot is history now: it says which run
// this session replaced, not that this turn is another handoff. Rendering the
// replacement block here made a continuation carry both「本轮续跑」and「交接（新执行者）」,
// and re-presented the handoff-time wait as the current one.
//
// It stays reachable with the frozen versions so a reader can recover what the
// session was told when it started; the current identity, source run, premises
// and open items come from this round's task book and the current ledger.
func handoffHistorySection(db store.DB, in model.Intent, h model.Handoff) string {
	var b strings.Builder
	b.WriteString("\n\n## 上一轮接班记录（历史，不是本轮交接）\n")
	from := strings.TrimSpace(h.FromRun)
	if from == "" {
		from = "无（交接时该意图还没跑过）"
	}
	created := "未知"
	if !h.CreatedAt.IsZero() {
		created = h.CreatedAt.Format(time.RFC3339)
	}
	fmt.Fprintf(&b, "本意图的最近一次接班记录：交接 v%d，来源运行 %s（来源代次 %d → 接班代次 %d），快照记录于 %s。", h.Version, from, h.FromGeneration, h.ToGeneration, created)
	fmt.Fprintf(&b, "本轮是第 %d 代、同一意图的续跑，不是新的交接；来源运行如上，当前前提、进度与未决事项以本轮任务书和账本为准，旧说明只是历史判断。\n", in.Attempts)
	src := handoffSourceInfo{RunID: strings.TrimSpace(h.FromRun)}
	for _, run := range db.Runs {
		if run.ID == src.RunID {
			src = handoffSourceFromRun(run)
			break
		}
	}
	writeHandoffSourcePremises(&b, db, src)
	if h.Note != "" {
		b.WriteString("\n### 接班时的交接说明（历史，不是本轮指令）\n" + h.Note + "\n")
	}
	writeHandoffFacts(&b, db, h)
	writeHandoffAttempts(&b, h)
	if h.Wait != nil {
		// The old wait condition is exactly what must not be read as the current
		// one: the claim may have consumed it, rebound it or replaced it since.
		// The headings stay historical, so none of them can pass for this round's
		// wait section.
		b.WriteString("\n### 接班时的等待条件（历史，不代表本轮仍在等待）\n")
		switch {
		case h.Wait.WakePending:
			fmt.Fprintf(&b, "接班时等待已就绪（%s），结果随当班输入交付。\n", h.Wait.WakeReason)
			for _, r := range h.Wait.Results {
				fmt.Fprintf(&b, "- 外部动作 `%s` state=%s result=%q\n", r.ActionID, r.Status, r.Result)
			}
		case h.Wait.Operator != nil:
			fmt.Fprintf(&b, "接班时的人工交接：请求 %s：%s。人工是否完成以控制面收据为准，不能自行确认。\n", h.Wait.Operator.ID, h.Wait.Operator.Request)
		case len(h.Wait.Actions) > 0:
			fmt.Fprintf(&b, "接班时仍在等待：%s（mode=%s，deadline=%s）。\n", strings.Join(h.Wait.Actions, ", "), h.Wait.Mode, deadlineText(h.Wait.Deadline))
		}
		b.WriteString("以上是接班时的条件；本轮是否仍在等待、等待什么，以本轮输入与账本的当前记录为准。\n")
	}
	return b.String()
}
