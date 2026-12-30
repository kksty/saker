package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/reading"
	"github.com/kksty/saker/internal/store"
)

const (
	readingTrialEnv                = "SAKER_READING_TRIAL"
	readingMaxInlineEvidenceBytes  = 64 << 10
	readingSessionBodyBytes        = 64 << 10
	readingOriginalOrderBase       = 100
	readingJudgmentOrderBase       = 500
	readingUnavailableDeliveryNote = "未接入 IOA 原生消息：无法核对定向消息投递；阅读视图不影响现有消息路由。"
	readingDeliveryRecordedNote    = "读取自 IOA 原生消息（after 空，读取不推进游标）；阅读偏好不影响原投递与收件人规则；正文是否已展示给模型未知。"
	readingOperatorStatusNote      = "独立阅读试验入口：仅操作员手动打开，只读；不接入会话上下文、消息投递、报告或账本写入。"
)

func readingTrialEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(readingTrialEnv))) {
	case "0", "false", "off", "no", "disable", "disabled":
		return false
	}
	return true
}

func (s *Server) registerReading(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/reading/status", s.readingStatus)
	mux.HandleFunc("POST /api/reading/sessions", s.createReadingSession)
	mux.HandleFunc("GET /api/reading/sessions/{id}", s.getReadingSession)
	mux.HandleFunc("POST /api/reading/sessions/{id}/reveal", s.revealReadingSession)
	mux.HandleFunc("POST /api/reading/sessions/{id}/judgment", s.recordReadingJudgment)
	mux.HandleFunc("POST /api/reading/sessions/{id}/revise", s.reviseReadingJudgment)
	mux.HandleFunc("GET /api/reading/materials", s.readingMaterials)
}

func (s *Server) readingOperator(w http.ResponseWriter, r *http.Request) bool {
	if !operatorScopeOperatorOnly(w, r) {
		return false
	}
	if !readingTrialEnabled() {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "独立阅读试验未启用（" + readingTrialEnv + "=0）", "code": "reading_trial_disabled"})
		return false
	}
	return true
}

func (s *Server) readingStatus(w http.ResponseWriter, r *http.Request) {
	if !operatorScopeOperatorOnly(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":           readingTrialEnabled(),
		"trial":             true,
		"operator_only":     true,
		"agent_surface":     false,
		"auto_enter":        false,
		"store":             "independent-json",
		"note":              readingOperatorStatusNote,
		"trial_switch_env":  readingTrialEnv,
		"trial_switch_note": "设置 SAKER_READING_TRIAL=0|false|off 可关闭全部阅读路由与工作台入口；关闭后已保存的阅读记录仍保留在项目 reading/ 目录，重新启用只读可查。",
	})
}

func (s *Server) readingStore(w http.ResponseWriter) (*reading.Store, bool) {
	dir := strings.TrimSpace(s.projectDir())
	if dir == "" {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "项目数据目录不可用，无法记录阅读试验", "code": "reading_store_unavailable"})
		return nil, false
	}
	return reading.Open(dir), true
}

func decodeReadingJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.Body == nil {
		return true
	}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, readingSessionBodyBytes)).Decode(v)
	if err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "阅读请求不是合法 JSON 或超出大小限制", "code": "reading_invalid_json"})
		return false
	}
	return true
}

func writeReadingError(w http.ResponseWriter, err error) {
	status, code := http.StatusBadRequest, "reading_invalid"
	switch {
	case errors.Is(err, reading.ErrSessionNotFound):
		status, code = http.StatusNotFound, "reading_session_not_found"
	case errors.Is(err, reading.ErrViewInvalid):
		code = "reading_view_invalid"
	case errors.Is(err, reading.ErrMaterialNotFound):
		code = "reading_material_not_found"
	case errors.Is(err, reading.ErrJudgmentEmpty):
		code = "reading_judgment_empty"
	case errors.Is(err, reading.ErrJudgmentExists):
		status, code = http.StatusConflict, "reading_judgment_exists"
	case errors.Is(err, reading.ErrJudgmentMissing):
		status, code = http.StatusConflict, "reading_judgment_missing"
	case errors.Is(err, reading.ErrReasonRequired):
		code = "reading_reason_required"
	case errors.Is(err, reading.ErrJudgmentUnchanged):
		code = "reading_judgment_unchanged"
	default:
		status, code = http.StatusInternalServerError, "reading_internal"
	}
	writeJSON(w, status, map[string]any{"error": err.Error(), "code": code})
}

func readingStrings(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func readingAppendUnique(list []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return list
	}
	for _, item := range list {
		if item == value {
			return list
		}
	}
	return append(list, value)
}

func readingTimePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	v := t
	return &v
}

func (s *Server) readingFactAuthor(f model.Fact) string {
	if id := strings.TrimSpace(f.SourceRunID); id != "" {
		if run, ok := s.Store.GetRun(id); ok {
			if run.Purpose == "commander" {
				return collab.CommanderID
			}
			if strings.TrimSpace(run.IntentID) != "" {
				return collab.ParticipantID(run.IntentID)
			}
		}
	}
	return "未记录"
}

func readingDocumentVersion(d documentView) string {
	if d.Revision > 0 {
		return fmt.Sprintf("rev %d", d.Revision)
	}
	return "未记录修订号"
}

func (s *Server) readingDocumentMaterials() []reading.Material {
	docs := s.documentsView()
	out := make([]reading.Material, 0, 2)
	task := docs[store.DocumentTask]
	tm := reading.Material{
		ID: "doc:task", Key: "doc:task", Category: reading.CategoryTask, Title: "项目原文（任务文档）",
		Source: "documents/task", Version: readingDocumentVersion(task), Order: 10, Text: task.Text, State: reading.StateVisible,
	}
	if v := strings.TrimSpace(task.UpdatedBy); v != "" {
		tm.Author = v
	}
	tm.At = readingTimePtr(task.UpdatedAt)
	if strings.TrimSpace(task.Text) == "" {
		tm.State = reading.StateMissing
		tm.StateNote = "任务文档未填写；不能从其他材料推断目标或授权范围。"
	}
	out = append(out, tm)
	constraints := docs[store.DocumentConstraints]
	cm := reading.Material{
		ID: "doc:constraints", Key: "doc:constraints", Category: reading.CategoryConstraints, Title: "内置约束",
		Source: "documents/constraints", Version: readingDocumentVersion(constraints), Order: 20, Text: constraints.Text, State: reading.StateVisible,
	}
	if v := strings.TrimSpace(constraints.UpdatedBy); v != "" {
		cm.Author = v
	}
	cm.At = readingTimePtr(constraints.UpdatedAt)
	if strings.TrimSpace(constraints.Text) == "" {
		cm.State = reading.StateMissing
		cm.StateNote = "未设置内置约束；不因此放宽任务文档或授权边界。"
	}
	out = append(out, cm)
	return out
}

func (s *Server) readingAuthorizationMaterial() reading.Material {
	m := reading.Material{
		ID: "auth:operator-scope", Key: "auth:operator-scope", Category: reading.CategoryAuthorization,
		Title: "授权边界（操作员范围记录）", Source: store.OperatorScopeFile,
		Version: fmt.Sprintf("operator-scope v%d · 0 条", store.OperatorScopeVersion), Order: 30, State: reading.StateVisible,
	}
	scope, err := s.readOperatorScope()
	if err != nil {
		m.State = reading.StateUnavailable
		m.StateNote = "读取 operator-scope.jsonl 失败：" + err.Error() + "；授权边界未能核对，不据此扩大范围。"
		return m
	}
	m.Version = fmt.Sprintf("operator-scope v%d · %d 条", store.OperatorScopeVersion, len(scope.Entries))
	if len(scope.Entries) == 0 {
		m.State = reading.StateMissing
		m.StateNote = "未登记 operator-scope 授权/停止条目；不额外扩大范围；任务文档、内置约束与现有审批边界仍按原规则生效。"
		return m
	}
	var b strings.Builder
	b.WriteString("照录 operator-scope.jsonl 中的操作员范围记录（只读；不解释为新的授权）：")
	for _, e := range scope.Entries {
		intents := "未限定"
		if len(e.IntentIDs) > 0 {
			intents = strings.Join(e.IntentIDs, "、")
		}
		entities := "未限定"
		if len(e.EntityRefs) > 0 {
			entities = strings.Join(e.EntityRefs, "、")
		}
		fmt.Fprintf(&b, "\n- [%s] %s · %s · actor=%s\n  摘要：%s\n  意图：%s\n  实体：%s",
			e.Kind, e.ID, e.At.Format(time.RFC3339), e.Actor, e.Summary, intents, entities)
		if note := strings.TrimSpace(e.Note); note != "" {
			b.WriteString("\n  备注：" + note)
		}
	}
	m.Text = strings.TrimSpace(b.String())
	if len(scope.BadLines) > 0 || scope.TruncatedTail {
		m.StateNote = "operator-scope.jsonl 有无法解析的行或尾部半行；未据此扩大授权范围，只照录可解析条目。"
	}
	return m
}

func readingIntentMaterial(in *model.Intent) reading.Material {
	if in == nil {
		return reading.Material{
			ID: "intent:unselected", Key: "intent:unselected", Category: reading.CategoryIntent, Title: "本轮意图与验收",
			Source: "intent", Version: "未选择", Order: 40, State: reading.StateNotApplicable,
			StateNote: "未选择本轮意图；项目级阅读不展示本轮意图与验收。",
		}
	}
	m := reading.Material{
		ID: "intent:" + in.ID, Key: "intent:" + in.ID, Category: reading.CategoryIntent, Title: "本轮意图与验收",
		Source: "intent:" + in.ID, Version: fmt.Sprintf("edit v%d · context v%d", in.EditVersion, in.ContextVersion),
		Order: 40, State: reading.StateVisible, At: readingTimePtr(in.UpdatedAt),
	}
	if in.EditVersion == 0 && in.ContextVersion == 0 {
		m.Version = "版本未记录"
	}
	var b strings.Builder
	b.WriteString("意图：" + in.Title + "（" + in.ID + "）\n")
	if d := strings.TrimSpace(in.Description); d != "" {
		b.WriteString("\n说明：\n" + d + "\n")
	}
	if d := strings.TrimSpace(in.Doc); d != "" {
		b.WriteString("\n细节与约束：\n" + d + "\n")
	}
	if e := strings.TrimSpace(in.Eval); e != "" {
		b.WriteString("\n验收标准：\n" + e + "\n")
	} else {
		b.WriteString("\n验收标准：未填写\n")
	}
	if r := strings.TrimSpace(in.EvalRounds); r != "" {
		b.WriteString("\n验收轮次：\n" + r + "\n")
	}
	b.WriteString("\n当前状态：" + in.Status + "\n")
	m.Text = b.String()
	return m
}

func readingEvidenceIdentity(e model.Evidence) string {
	if digest := strings.TrimSpace(e.Digest); digest != "" {
		return "digest:" + digest
	}
	if uri := strings.TrimSpace(e.URI); uri != "" {
		return "uri:" + uri
	}
	return "evidence:" + e.ID
}

func readingEvidencePathNote(err error) string {
	switch {
	case errors.Is(err, evidence.ErrOutside):
		return "证据路径越界，拒绝读取；仅展示登记元数据。"
	case errors.Is(err, evidence.ErrMissing):
		return "原件文件不存在（可能未保全或已移动）；仅展示登记元数据，不能把摘要当原件。"
	default:
		return "原件不可读：" + err.Error() + "；仅展示登记元数据。"
	}
}

func readingEvidenceVerifyNote(err error) string {
	switch {
	case errors.Is(err, evidence.ErrDigestMismatch), errors.Is(err, evidence.ErrCorrupt):
		return "原件内容与登记摘要不符，已拒绝提供正文；登记元数据与摘要仍可核对。"
	case errors.Is(err, evidence.ErrNoDigest):
		return "原件没有登记摘要，无法核对内容；仅展示元数据，不内联正文。"
	case errors.Is(err, evidence.ErrOutside):
		return "证据路径越界，拒绝读取；仅展示登记元数据。"
	case errors.Is(err, evidence.ErrMissing):
		return "原件文件不存在；仅展示登记元数据。"
	default:
		return "原件校验失败：" + err.Error() + "；不内联正文。"
	}
}

func readingUTF8Prefix(b []byte, limit int) []byte {
	if len(b) <= limit {
		return b
	}
	cut := b[:limit]
	for len(cut) > 0 && !utf8.Valid(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

func (s *Server) readingOriginalMaterial(e model.Evidence) reading.Material {
	title := strings.TrimSpace(e.Name)
	if title == "" {
		title = path.Base(strings.ReplaceAll(strings.TrimSpace(e.URI), "\\", "/"))
	}
	if title == "" || title == "." || title == "/" {
		title = "未命名原件"
	}
	m := reading.Material{
		ID: "original:" + e.ID, Key: "original:" + e.ID, Category: reading.CategoryOriginal, Title: title,
		Source: "evidence:" + e.ID, Version: "未登记摘要", Order: 0, State: reading.StateVisible,
		EvidenceID: e.ID, At: readingTimePtr(e.CreatedAt), OriginURI: e.SourceURI, Digest: e.Digest,
	}
	if uri := strings.TrimSpace(e.URI); uri != "" {
		m.Source += " · " + uri
	}
	if digest := strings.TrimSpace(e.Digest); digest != "" {
		m.Version = "sha256:" + digest
	}
	if strings.TrimSpace(e.URI) == "" {
		m.State, m.StateNote = reading.StateMissing, "证据没有 URI，无法读取原件；仅展示登记元数据。"
		return m
	}
	if _, err := evidence.Path(s.CaseRoot, e); err != nil {
		m.State, m.StateNote = reading.StateMissing, readingEvidencePathNote(err)
		return m
	}
	if err := evidence.Verify(s.CaseRoot, e); err != nil {
		m.State, m.StateNote = reading.StateUnavailable, readingEvidenceVerifyNote(err)
		return m
	}
	m.Verified = true
	body, err := evidence.Read(s.CaseRoot, e)
	if err != nil {
		m.State, m.StateNote = reading.StateUnavailable, "读取原件失败："+err.Error()+"；不展示可能已被更改的内容。"
		return m
	}
	if len(body) == 0 {
		m.StateNote = "原件为空（0 字节）；摘要校验通过。"
		return m
	}
	if !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
		m.StateNote = "二进制原件：仅展示元数据（摘要校验通过）；需按原权限通过 /api/evidence/" + e.ID + " 只读查看。"
		return m
	}
	if len(body) > readingMaxInlineEvidenceBytes {
		cut := readingUTF8Prefix(body, readingMaxInlineEvidenceBytes)
		m.Text = string(cut)
		m.Truncated = true
		m.StateNote = fmt.Sprintf("原件较长：本次展示前 %d 字节（共 %d 字节）；完整原件需按原权限通过 /api/evidence/%s 读取。", len(cut), len(body), e.ID)
		return m
	}
	m.Text = string(body)
	return m
}

func (s *Server) readingOriginalMaterials(facts []model.Fact) []reading.Material {
	evidenceByID := make(map[string]model.Evidence)
	for _, e := range s.Store.Evidence() {
		evidenceByID[e.ID] = e
	}
	type aggregate struct {
		mat     reading.Material
		facts   []string
		authors []string
	}
	order := []string{}
	byIdentity := map[string]*aggregate{}
	add := func(identity string, mat reading.Material, factID, author string) {
		agg, ok := byIdentity[identity]
		if !ok {
			agg = &aggregate{mat: mat}
			byIdentity[identity] = agg
			order = append(order, identity)
		} else {
			agg.mat = moreSevereReadingOriginal(agg.mat, mat)
		}
		agg.facts = readingAppendUnique(agg.facts, factID)
		agg.authors = readingAppendUnique(agg.authors, author)
	}
	for _, f := range facts {
		author := s.readingFactAuthor(f)
		if len(f.EvidenceIDs) == 0 {
			add("gap:"+f.ID, reading.Material{
				ID: "original:gap:" + f.ID, Key: "original:gap:" + f.ID, Category: reading.CategoryOriginal,
				Title: "缺少可核对原件：" + f.Title, Source: "fact:" + f.ID, Version: "无", State: reading.StateMissing,
				StateNote: "这条判断没有登记可读原件；不能把摘要或转述当原件。", FactID: f.ID,
			}, f.ID, author)
		} else {
			for _, eid := range f.EvidenceIDs {
				e, ok := evidenceByID[eid]
				if !ok {
					add("missing-evidence:"+eid, reading.Material{
						ID: "original:missing:" + eid, Key: "original:missing:" + eid, Category: reading.CategoryOriginal,
						Title: "原件记录缺失：" + eid, Source: "evidence:" + eid, Version: "未记录", State: reading.StateMissing,
						StateNote: "账本没有这条证据记录；无法读取原件，不能把摘要或转述当原件。", EvidenceID: eid,
					}, f.ID, author)
					continue
				}
				add(readingEvidenceIdentity(e), s.readingOriginalMaterial(e), f.ID, author)
			}
		}
		if len(f.PendingEvidence) > 0 {
			add("pending:"+f.ID, reading.Material{
				ID: "original:pending:" + f.ID, Key: "original:pending:" + f.ID, Category: reading.CategoryOriginal,
				Title: "声明原件未完整保全：" + f.Title, Source: "fact:" + f.ID, Version: "部分未登记", State: reading.StateMissing,
				StateNote: fmt.Sprintf("声明了 %d 项原件但未确认登记完整；未登记项不能当已展示原件。", len(f.PendingEvidence)), FactID: f.ID,
			}, f.ID, author)
		}
	}
	out := make([]reading.Material, 0, len(order))
	for i, identity := range order {
		agg := byIdentity[identity]
		agg.mat.Order = readingOriginalOrderBase + i*10
		agg.mat.CitedFacts = agg.facts
		agg.mat.CitedBy = agg.authors
		out = append(out, agg.mat)
	}
	return out
}

func readingOriginalSeverity(state string) int {
	switch state {
	case reading.StateUnavailable:
		return 3
	case reading.StateMissing:
		return 2
	case reading.StateVisible:
		return 1
	default:
		return 2
	}
}

func moreSevereReadingOriginal(current, next reading.Material) reading.Material {
	currentRank, nextRank := readingOriginalSeverity(current.State), readingOriginalSeverity(next.State)
	if nextRank != currentRank {
		if nextRank > currentRank {
			return next
		}
		return current
	}
	if next.ID != "" && (current.ID == "" || next.ID < current.ID) {
		return next
	}
	return current
}

func readingFactText(f model.Fact) string {
	return reading.FactText(f.Summary, f.Doc)
}

func (s *Server) readingJudgmentMaterials(intent *model.Intent, facts []model.Fact, startOrder int) ([]reading.Material, []reading.WatchedFact) {
	mats := make([]reading.Material, 0, len(facts)+2)
	watched := make([]reading.WatchedFact, 0, len(facts))
	order := startOrder
	next := func() int {
		v := order
		order += 10
		return v
	}
	for _, f := range facts {
		author := s.readingFactAuthor(f)
		mat := reading.Material{
			ID: fmt.Sprintf("judgment:fact:%s@v%d", f.ID, f.ClaimVersion), Key: "judgment:fact:" + f.ID,
			Category: reading.CategoryJudgment, Title: f.Title, Source: "fact:" + f.ID,
			Version: fmt.Sprintf("claim v%d", f.ClaimVersion), Order: next(), Author: author,
			FactID: f.ID, At: readingTimePtr(f.CreatedAt),
		}
		if f.Withdrawn() {
			mat.State = reading.StateWithdrawn
			mat.StateNote = "事实已撤回：不展示当前正文；已展示历史保留。"
		} else {
			mat.State = reading.StateVisible
			mat.Text = readingFactText(f)
			if len(f.EvidenceIDs) == 0 {
				mat.StateNote = "没有登记可核对原件；摘要与转述不等于原件。"
			}
			if len(f.PendingEvidence) > 0 {
				mat.StateNote = "声明了原件但未完整保全；未登记项不能当原件。"
			}
		}
		mats = append(mats, mat)
		watched = append(watched, reading.WatchedFact{
			FactID: f.ID, Title: f.Title, ClaimVersion: f.ClaimVersion, Withdrawn: f.Withdrawn(), MaterialID: mat.ID,
		})
	}
	if intent != nil {
		for i, note := range intent.Notes {
			mat := reading.Material{
				ID: fmt.Sprintf("judgment:note:%s:%d", intent.ID, i+1), Key: fmt.Sprintf("judgment:note:%s:%d", intent.ID, i+1),
				Category: reading.CategoryJudgment, Title: "意图笔记", Source: fmt.Sprintf("intent:%s:notes#%d", intent.ID, i+1),
				Version: "未记录", Order: next(), Text: note.Text, State: reading.StateVisible, Author: "未记录",
				At: readingTimePtr(note.At),
			}
			if kind := strings.TrimSpace(note.Kind); kind != "" {
				mat.Title = "意图笔记 · " + kind
			}
			mats = append(mats, mat)
		}
	}
	if s.State != nil {
		if nb, err := s.State.Snapshot(); err == nil && nb.Version > 0 && strings.TrimSpace(nb.State) != "" {
			mat := reading.Material{
				ID: "judgment:commander-note", Key: "judgment:commander-note", Category: reading.CategoryJudgment,
				Title: "指挥官笔记", Source: "state", Version: fmt.Sprintf("note v%d", nb.Version),
				Order: next(), Text: nb.State, State: reading.StateVisible, Author: "未记录",
				At: readingTimePtr(nb.WrittenAt),
			}
			if writer := strings.TrimSpace(nb.Writer); writer != "" {
				mat.Author = writer
			}
			mats = append(mats, mat)
		}
	}
	return mats, watched
}

func (s *Server) buildReadingMaterials(intent *model.Intent, facts []model.Fact, missing []string) ([]reading.Material, []reading.WatchedFact) {
	mats := make([]reading.Material, 0, 8+len(facts))
	mats = append(mats, s.readingDocumentMaterials()...)
	mats = append(mats, s.readingAuthorizationMaterial())
	mats = append(mats, readingIntentMaterial(intent))
	originals := s.readingOriginalMaterials(facts)
	missingMats := make([]reading.Material, 0, len(missing))
	for i, id := range missing {
		missingMats = append(missingMats, reading.Material{
			ID: "original:missing-fact:" + id, Key: "original:missing-fact:" + id, Category: reading.CategoryOriginal,
			Title: "未找到的挂载事实", Source: "fact:" + id, Version: "未记录",
			Order: readingOriginalOrderBase + (len(originals)+i)*10, State: reading.StateMissing,
			StateNote: "挂载的事实不在账本里；无法读取原件或判断，按未成立处理，不补写摘要。", FactID: id,
		})
	}
	mats = append(mats, originals...)
	mats = append(mats, missingMats...)
	judgmentStart := readingJudgmentOrderBase
	if used := readingOriginalOrderBase + (len(originals)+len(missingMats))*10; used >= judgmentStart {
		judgmentStart = used + 10
	}
	judgments, watched := s.readingJudgmentMaterials(intent, facts, judgmentStart)
	mats = append(mats, judgments...)
	return mats, watched
}

func (s *Server) readingSelectFacts(intent *model.Intent, explicit []string) (facts []model.Fact, inferredMissing []string, unknownExplicit []string) {
	ids := readingStrings(explicit)
	if len(ids) > 0 {
		for _, id := range ids {
			f, ok := s.Store.FactByID(id)
			if !ok {
				unknownExplicit = append(unknownExplicit, id)
				continue
			}
			facts = append(facts, f)
		}
		return facts, nil, unknownExplicit
	}
	if intent == nil {
		return nil, nil, nil
	}
	ids = readingStrings(append(append(append([]string{}, intent.FromFactIDs...), intent.PinnedFactIDs...), intent.ContextFactIDs...))
	for _, id := range ids {
		if f, ok := s.Store.FactByID(id); ok {
			facts = append(facts, f)
		} else {
			inferredMissing = append(inferredMissing, id)
		}
	}
	return facts, inferredMissing, nil
}

func (s *Server) readingDeliveries(recipient string) ([]reading.Delivery, string, string) {
	recipient = strings.TrimSpace(recipient)
	if recipient == "" {
		return nil, reading.DeliveryStateUnavailable, "未指定收件人：无法核对定向消息。"
	}
	if s.NativeInbox == nil {
		return nil, reading.DeliveryStateUnavailable, readingUnavailableDeliveryNote
	}
	msgs, err := s.NativeInbox(recipient, "")
	if err != nil {
		return nil, reading.DeliveryStateError, "读取 IOA 原生消息失败：" + err.Error() + "；投递情况以原消息渠道为准。"
	}
	out := make([]reading.Delivery, 0, len(msgs))
	for _, m := range msgs {
		if to := strings.TrimSpace(m.To); to != "" && to != recipient {
			continue
		}
		identity := strings.TrimSpace(nativeMessageIdentity(m))
		if identity == "" {
			continue
		}
		receipt := strings.TrimSpace(m.Status)
		if receipt == "" {
			receipt = "未记录"
		}
		out = append(out, reading.Delivery{
			IOAMessageID: m.IOAMessageID, MessageID: identity, EventID: m.EventID,
			From: m.From, To: m.To, Kind: m.Kind, ContentType: m.ContentType,
			SentAt: m.CreatedAt, Text: m.Text, Receipt: receipt,
			BodyShown: reading.BodyShownUnknown,
			Note:      "IOA 有投递记录；不能证明正文已展示给模型或已理解。",
		})
	}
	return out, reading.DeliveryStateRecorded, readingDeliveryRecordedNote
}

type readingStartRequest struct {
	IntentID    string   `json:"intent_id"`
	FactIDs     []string `json:"fact_ids"`
	Reader      string   `json:"reader"`
	Recipient   string   `json:"recipient"`
	View        string   `json:"view"`
	Resume      bool     `json:"resume"`
	HistoryNote string   `json:"history_note"`
}

func (s *Server) createReadingSession(w http.ResponseWriter, r *http.Request) {
	if !s.readingOperator(w, r) {
		return
	}
	var req readingStartRequest
	if !decodeReadingJSON(w, r, &req) {
		return
	}
	view := reading.View(strings.TrimSpace(req.View))
	if view != "" && !view.Valid() {
		writeReadingError(w, reading.ErrViewInvalid)
		return
	}
	intentID := strings.TrimSpace(req.IntentID)
	var intent *model.Intent
	if intentID != "" {
		in, ok := s.Store.GetIntent(intentID)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "意图不存在：" + intentID, "code": "reading_intent_not_found"})
			return
		}
		intent = &in
	}
	facts, inferredMissing, unknownExplicit := s.readingSelectFacts(intent, req.FactIDs)
	if len(unknownExplicit) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "fact_ids 含账本里不存在的事实：" + strings.Join(unknownExplicit, "、"), "code": "reading_fact_unknown"})
		return
	}
	selectedIDs := make([]string, 0, len(facts)+len(inferredMissing))
	for _, f := range facts {
		selectedIDs = append(selectedIDs, f.ID)
	}
	selectedIDs = append(selectedIDs, inferredMissing...)
	reader := strings.TrimSpace(req.Reader)
	if reader == "" {
		if intent != nil {
			reader = collab.ParticipantID(intent.ID)
		} else {
			reader = collab.OperatorID
		}
	}
	recipient := strings.TrimSpace(req.Recipient)
	if recipient == "" {
		recipient = reader
	}
	mats, watched := s.buildReadingMaterials(intent, facts, inferredMissing)
	deliveries, deliveryState, deliveryNote := s.readingDeliveries(recipient)
	spec := reading.StartSpec{
		Reader: reader, Recipient: recipient, IntentID: intentID, FactIDs: selectedIDs,
		Materials: mats, Watched: watched, Deliveries: deliveries,
		DeliveryState: deliveryState, DeliveryNote: deliveryNote,
		Resume: req.Resume, HistoryNote: strings.TrimSpace(req.HistoryNote), View: view,
		Notes: []string{
			"只读：本入口不写账本、不发送消息、不推进 IOA 游标；读取原件只包含当前可读、已保全且摘要校验通过的文件。",
			"阅读视图只影响本入口的展示顺序与暂缓项；更正、撤回与定向消息始终按原有规则出现/投递，不因阅读偏好隐藏或延迟。",
			"本试验不向 agent 上下文、消息或报告注入任何阅读设置；仅操作员手动入口。",
		},
	}
	st, ok := s.readingStore(w)
	if !ok {
		return
	}
	now := time.Now()
	sess, err := st.Start(spec, now)
	if err != nil {
		writeReadingError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, reading.BuildView(sess, now))
}

func (s *Server) refreshReadingSession(sess *reading.Session, now time.Time) {
	live := make([]reading.LiveFact, 0, len(sess.Watched))
	for _, watched := range sess.Watched {
		f, ok := s.Store.FactByID(watched.FactID)
		if !ok {
			live = append(live, reading.LiveFact{ID: watched.FactID, Missing: true})
			continue
		}
		live = append(live, reading.LiveFact{
			ID: f.ID, Title: f.Title, Summary: f.Summary, Doc: f.Doc, Source: "fact:" + f.ID,
			Author: s.readingFactAuthor(f), ClaimVersion: f.ClaimVersion, Withdrawn: f.Withdrawn(), CreatedAt: f.CreatedAt,
		})
	}
	sess.ApplyLiveFacts(live, now)
	deliveries, state, note := s.readingDeliveries(sess.Recipient)
	sess.MergeDeliveries(deliveries, state, note, now)
	sess.RecordVisible(now, "refresh")
}

func (s *Server) getReadingSession(w http.ResponseWriter, r *http.Request) {
	if !s.readingOperator(w, r) {
		return
	}
	st, ok := s.readingStore(w)
	if !ok {
		return
	}
	now := time.Now()
	sess, err := st.Update(r.PathValue("id"), now, func(cur *reading.Session, now time.Time) error {
		s.refreshReadingSession(cur, now)
		return nil
	})
	if err != nil {
		writeReadingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reading.BuildView(sess, now))
}

func (s *Server) revealReadingSession(w http.ResponseWriter, r *http.Request) {
	if !s.readingOperator(w, r) {
		return
	}
	var req struct {
		View        string   `json:"view"`
		MaterialIDs []string `json:"material_ids"`
	}
	if !decodeReadingJSON(w, r, &req) {
		return
	}
	st, ok := s.readingStore(w)
	if !ok {
		return
	}
	now := time.Now()
	sess, err := st.Update(r.PathValue("id"), now, func(cur *reading.Session, now time.Time) error {
		s.refreshReadingSession(cur, now)
		return cur.Reveal(reading.View(strings.TrimSpace(req.View)), req.MaterialIDs, now)
	})
	if err != nil {
		writeReadingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reading.BuildView(sess, now))
}

func (s *Server) recordReadingJudgment(w http.ResponseWriter, r *http.Request) {
	if !s.readingOperator(w, r) {
		return
	}
	var req struct {
		Text    string   `json:"text"`
		Reason  string   `json:"reason"`
		BasedOn []string `json:"based_on"`
		Author  string   `json:"author"`
	}
	if !decodeReadingJSON(w, r, &req) {
		return
	}
	st, ok := s.readingStore(w)
	if !ok {
		return
	}
	now := time.Now()
	sess, err := st.Update(r.PathValue("id"), now, func(cur *reading.Session, now time.Time) error {
		s.refreshReadingSession(cur, now)
		_, err := cur.RecordJudgment(reading.JudgmentInput{Text: req.Text, Reason: req.Reason, BasedOn: req.BasedOn, Author: req.Author}, now)
		return err
	})
	if err != nil {
		writeReadingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reading.BuildView(sess, now))
}

func (s *Server) reviseReadingJudgment(w http.ResponseWriter, r *http.Request) {
	if !s.readingOperator(w, r) {
		return
	}
	var req struct {
		Text    string   `json:"text"`
		Reason  string   `json:"reason"`
		BasedOn []string `json:"based_on"`
		Author  string   `json:"author"`
	}
	if !decodeReadingJSON(w, r, &req) {
		return
	}
	st, ok := s.readingStore(w)
	if !ok {
		return
	}
	now := time.Now()
	sess, err := st.Update(r.PathValue("id"), now, func(cur *reading.Session, now time.Time) error {
		s.refreshReadingSession(cur, now)
		_, err := cur.Revise(reading.RevisionInput{Text: req.Text, Reason: req.Reason, BasedOn: req.BasedOn, Author: req.Author}, now)
		return err
	})
	if err != nil {
		writeReadingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reading.BuildView(sess, now))
}

func (s *Server) readingFactSharesEvidence(keys map[string]bool, f model.Fact) bool {
	for _, id := range f.EvidenceIDs {
		if keys["evidence:"+id] {
			return true
		}
		if e, ok := s.Store.EvidenceByID(id); ok && keys[readingEvidenceIdentity(e)] {
			return true
		}
	}
	return false
}

func (s *Server) readingMaterials(w http.ResponseWriter, r *http.Request) {
	if !s.readingOperator(w, r) {
		return
	}
	requested := readingStrings(r.URL.Query()["fact"])
	if len(requested) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "需要 fact 查询参数（可重复）", "code": "reading_fact_required"})
		return
	}
	db := s.Store.Snapshot()
	byID := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		byID[f.ID] = f
	}
	targets := make([]model.Fact, 0, len(requested))
	keys := map[string]bool{}
	for _, id := range requested {
		f, ok := byID[id]
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "事实不存在：" + id, "code": "reading_fact_not_found"})
			return
		}
		targets = append(targets, f)
		for _, eid := range f.EvidenceIDs {
			keys["evidence:"+eid] = true
			if e, ok := s.Store.EvidenceByID(eid); ok {
				keys[readingEvidenceIdentity(e)] = true
			}
		}
	}
	related := make([]model.Fact, 0, len(targets)+4)
	seen := map[string]bool{}
	for _, f := range targets {
		if !seen[f.ID] {
			related = append(related, f)
			seen[f.ID] = true
		}
	}
	for _, f := range db.Facts {
		if seen[f.ID] || len(keys) == 0 || !s.readingFactSharesEvidence(keys, f) {
			continue
		}
		related = append(related, f)
		seen[f.ID] = true
	}
	originals := s.readingOriginalMaterials(related)
	judgments, _ := s.readingJudgmentMaterials(nil, related, 100+len(originals)*10)
	mats := append(append([]reading.Material{}, originals...), judgments...)
	inspection := reading.Inspect(mats)
	relatedIDs := make([]string, 0, len(related))
	for _, f := range related {
		relatedIDs = append(relatedIDs, f.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"requested_facts":  requested,
		"facts":            relatedIDs,
		"materials":        inspection.Materials,
		"judgment_groups":  inspection.JudgmentGroups,
		"shared_originals": inspection.SharedOriginals,
		"note":             inspection.Note + " 本响应只读，不创建阅读记录、不记录展示；可见范围沿用操作员只读面。",
	})
}
