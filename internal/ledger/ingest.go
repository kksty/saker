package ledger

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type Ingestor struct {
	Store               *store.Store
	MaxEvidence         int
	EvidenceLimitSource string
	RunsDir             string
}

func playbookSourceWarning(pb model.Playbook, facts map[string]model.Fact) string {
	if pb.Confirmed(facts) {
		return ""
	}
	detail := pb.SourceProblem(facts)
	if detail == "" {
		detail = "本次声明没有提供可确认的来源"
	}
	return fmt.Sprintf("打法「%s」已落库为候选（%s），需引用符合条件的来源事实重新确认", clipRunes(pb.Title, 80), detail)
}

var errEvidenceStorage = errors.New("证据账本写入失败")

func harvestCapWarning(max, omitted int) string {
	return fmt.Sprintf(
		"本轮自动证据登记达到上限（%d 份）：另有 %d 个本轮产出文件未自动登记（文件仍在 case 目录；需要时在新的交接中显式声明）",
		max, omitted)
}

func (g *Ingestor) OnFinish(runID, intentID, caseRoot, workDir string, since time.Time) int {
	return g.Settle(runID, intentID, caseRoot, workDir, since).Declared
}

func (g *Ingestor) Settle(runID, intentID, caseRoot, workDir string, since time.Time) model.IngestOutcome {
	return g.settle(runID, intentID, caseRoot, workDir, since, g.MaxEvidence, g.limitSource())
}

func (g *Ingestor) settle(runID, intentID, caseRoot, workDir string, since time.Time, limit int, source string) model.IngestOutcome {
	hadPriorAutoRecord := false
	if g.Store != nil && runID != "" {
		if prior, ok := g.Store.GetRun(runID); ok && prior.Ingest != nil && prior.Ingest.AutoEvidence != nil {
			hadPriorAutoRecord = true
			limit = prior.Ingest.AutoEvidence.EffectiveLimit
			if recorded := strings.TrimSpace(prior.Ingest.AutoEvidence.LimitSource); recorded != "" {
				source = recorded
			}
		}
	}
	if limit < 0 {
		limit = 0
	}
	if strings.TrimSpace(source) == "" {
		source = model.EvidenceLimitSourceInstance
	}
	out := model.IngestOutcome{
		Status:       model.IngestSettled,
		CursorBefore: Consumed(workDir),
		CursorAfter:  Consumed(workDir),
		RecordedAt:   time.Now(),
	}
	committed := true
	var failures []string
	fail := func(format string, args ...any) {
		failures = append(failures, fmt.Sprintf(format, args...))
	}
	pending := make(map[string]*model.PendingDeclaration, 4)
	var pendingOrder []string
	pendingFor := func(df DeclaredFact) *model.PendingDeclaration {
		key := df.DeclarationID
		if key == "" {
			key = df.Location
		}
		if p, ok := pending[key]; ok {
			return p
		}
		p := &model.PendingDeclaration{
			DeclarationID: df.DeclarationID,
			SourceRef:     df.SourceRef,
			Kind:          df.Kind,
			Title:         clipRunes(df.Title, 120),
			Location:      df.Location,
		}
		pending[key] = p
		pendingOrder = append(pendingOrder, key)
		return p
	}
	decl, err := ReadDeclaredSince(caseRoot, workDir)
	if err != nil {
		committed = false
		out.Status = model.IngestUnavailable
		fail("读交接文件失败：%v", err)
		out.Reasons = append(out.Reasons, fmt.Sprintf("读交接文件失败：%v", err))
		log.Printf("run %s：读交接文件失败（已落库的部分保留，下一轮会重读）：%v", runID, err)
	}
	out.Truncated = decl.Truncated
	out.Bad = decl.Bad
	if decl.Truncated {
		log.Printf("run %s：交接超过每次 %d 条，后续行留在 facts.jsonl 未消费", runID, MaxDeclaredFacts)
	}
	if decl.Bad > 0 {
		g.recordWarnings(runID, []string{fmt.Sprintf(
			"交接有 %d 行无法解析或越界已跳过：这些行已计入读取位置，下一轮不会重读；要入账请在新行重新声明（证据路径以本轮 case 目录为基准，不能是绝对路径或 ../../x）",
			decl.Bad)})
	}

	var facts, books []DeclaredFact
	for _, df := range decl.Facts {
		if df.Kind == "playbook" {
			books = append(books, df)
			continue
		}
		facts = append(facts, df)
	}
	out.Facts, out.Playbooks = len(facts), len(books)
	out.Declared = len(facts) + len(books)

	byRel := make(map[string]string, 16)
	declaredOrder := make([]string, 0, 8)
	declaredSet := make(map[string]bool, 8)
	declaredErrs := make(map[string]string, 4)
	conditionsByRel := make(map[string]*model.EvidenceConditions, 16)
	warnings := append([]string(nil), decl.Warnings...)
	infos := append([]string(nil), decl.Infos...)
	for _, df := range facts {
		for _, rel := range df.Evidence {
			if !declaredSet[rel] {
				declaredSet[rel] = true
				declaredOrder = append(declaredOrder, rel)
			}
			if _, ok := byRel[rel]; ok {
				if prev, seen := conditionsByRel[rel]; seen && !prev.Equal(df.Conditions[rel]) {
					warnings = append(warnings, fmt.Sprintf(
						"事实「%s」的证据「%s」声明了与同批其他事实不同的条件，已按首条记录：同一份原件只有一组条件",
						clipRunes(df.Title, 80), clipRunes(rel, 120)))
				}
				continue
			}
			conditionsByRel[rel] = df.Conditions[rel]
			id, err := g.addEvidenceFor(runID, intentID, caseRoot, workDir, rel, df.From[rel], df.Conditions[rel], nil)
			if err != nil {
				declaredErrs[rel] = err.Error()
				if errors.Is(err, errEvidenceStorage) {
					committed = false
					fail("证据「%s」无法写入账本：%v", clipRunes(rel, 120), err)
					pendingFor(df).Reasons = append(pendingFor(df).Reasons,
						"证据「"+clipRunes(rel, 120)+"」无法写入账本："+err.Error())
				}
				warnings = append(warnings, fmt.Sprintf(
					"事实「%s」的证据「%s」无法登记：%v",
					clipRunes(df.Title, 80), clipRunes(rel, 120), err))
				continue
			}
			byRel[rel] = id
			out.PersistedEvidence++
		}
	}

	var evidenceRows []model.Evidence
	var evidenceByID map[string]model.Evidence
	var seenDigests map[string]bool
	if g.Store != nil {
		evidenceRows = g.Store.Evidence()
		evidenceByID = evidenceByIDIndex(evidenceRows)
		seenDigests = seenEvidenceDigests(evidenceRows)
	}
	runsDir := g.runsDir(caseRoot)
	var prior map[string]priorAutoEntry
	if limit > 0 {
		var factsForRun []model.Fact
		if g.Store != nil {
			factsForRun = g.Store.ListFacts(intentID, 0)
		}
		var ledgerDeclared map[string]string
		prior, ledgerDeclared = g.priorAutoEvidence(runID, intentID, caseRoot, workDir, runsDir, declaredSet, evidenceRows, factsForRun, hadPriorAutoRecord)
		if len(ledgerDeclared) > 0 {
			rels := make([]string, 0, len(ledgerDeclared))
			for rel := range ledgerDeclared {
				rels = append(rels, rel)
			}
			sort.Strings(rels)
			for _, rel := range rels {
				if declaredSet[rel] {
					continue
				}
				declaredSet[rel] = true
				declaredOrder = append(declaredOrder, rel)
				byRel[rel] = ledgerDeclared[rel]
			}
		}
	}
	harvest := g.harvest(runID, intentID, caseRoot, workDir, since, limit, declaredSet, prior, evidenceByID, seenDigests)
	if harvest.StorageFailed {
		committed = false
		fail("自动证据登记发生存储写入失败")
		out.Reasons = append(out.Reasons, "自动证据登记发生存储写入失败")
	}
	harvestWarnings := harvest.Warnings
	if harvest.Omitted > 0 {
		harvestWarnings = append(harvestWarnings, harvestCapWarning(limit, harvest.Omitted))
	}
	out.PersistedEvidence += harvest.Registered
	warnings = append(warnings, harvestWarnings...)
	autoOut, autoWarnings := g.autoEvidenceOutcome(runID, intentID, caseRoot, workDir, runsDir, since, limit, source, declaredOrder, byRel, declaredErrs, evidenceByID, harvest.Entries)
	if autoOut.ManifestError != "" {
		log.Printf("run %s：自动证据清单写入失败：%s", runID, autoOut.ManifestError)
	}
	warnings = append(warnings, autoWarnings...)
	out.AutoEvidence = &autoOut
	g.recordWarnings(runID, warnings)
	g.recordInfos(runID, infos)

	warn := func(what string, err error) {
		if err != nil {
			committed = false
			detail := fmt.Sprintf("%s：%v", what, err)
			fail("%s", detail)
			out.Reasons = append(out.Reasons, detail)
			log.Printf("run %s：%s 失败：%v", runID, what, err)
		}
	}

	batch := NewPremiseBatch(facts)
	var premiseWarnings []string
	for _, df := range facts {
		var ids []string
		if evidenceDeclared(df.EvidenceRaw) {
			ids = make([]string, 0, len(df.Evidence))
			for _, rel := range df.Evidence {
				if id, ok := byRel[rel]; ok {
					ids = append(ids, id)
				}
			}
		}
		res, err := ApplyDeclarationBatch(g.Store, intentID, runID, df, ids, batch)
		if err != nil {
			warn("落事实 "+df.Title, err)
			pendingFor(df).Reasons = append(pendingFor(df).Reasons, "落事实失败："+err.Error())
		} else {
			batch.NoteCreated(res.FactID)
			premiseWarnings = append(premiseWarnings, res.Warnings...)
			out.PersistedFacts++
		}
	}
	if len(premiseWarnings) > 0 {
		g.recordWarnings(runID, premiseWarnings)
	}

	knownFacts := model.FactIndex(g.Store.Snapshot().Facts)
	for _, df := range books {
		resolved, sourceWarnings, valid := resolvePlaybookSources(g.Store, intentID, df.Title, df.FromFactIDs)
		for _, warning := range sourceWarnings {
			g.recordWarnings(runID, []string{warning})
		}
		if !valid {
			continue
		}
		pb, _, err := g.Store.UpsertPlaybook(playbookFromDeclaration(runID, intentID, df, resolved))
		warn("落打法 "+df.Title, err)
		if err != nil {
			pendingFor(df).Reasons = append(pendingFor(df).Reasons, "落打法失败："+err.Error())
		} else {
			out.PersistedPlaybooks++
		}
		if err == nil {
			if warning := playbookSourceWarning(pb, knownFacts); warning != "" {
				g.recordWarnings(runID, []string{warning})
			}
		}
	}
	if committed {
		if err := CommitDeclared(workDir, decl.Consumed); err != nil {
			warn("记录交接游标", err)
		} else {
			out.CursorAfter = decl.Consumed
		}
	}
	if !committed {
		if out.Status != model.IngestUnavailable {
			out.Status = model.IngestPartial
		}
		detail := clipRunes(strings.Join(failures, "；"), 1800)
		if detail == "" {
			detail = "未知写入失败"
		}
		g.recordWarnings(runID, []string{fmt.Sprintf(
			"交接未全部持久化：%s；保留消费游标 %d（修复后幂等重读本批声明）", detail, out.CursorBefore)})
	}
	out.Committed = committed
	for _, key := range pendingOrder {
		out.Pending = append(out.Pending, *pending[key])
	}
	out.Declared = len(facts) + len(books)
	g.recordIngestOutcome(runID, out)
	return out
}

func (g *Ingestor) recordIngestOutcome(runID string, out model.IngestOutcome) {
	if g.Store == nil || runID == "" {
		return
	}
	if err := g.Store.RecordRunIngest(runID, out); err != nil {
		log.Printf("run %s：写入账结果失败：%v", runID, err)
	}
}

func preserveEvidence(runID, intentID, caseRoot, workDir, rel, from string, conditions *model.EvidenceConditions) (model.Evidence, error) {
	abs := filepath.Join(workDir, filepath.FromSlash(rel))
	st, err := os.Stat(abs)
	if err != nil {
		return model.Evidence{}, fmt.Errorf("文件在结算时已不可读：%w", err)
	}
	if st.IsDir() {
		return model.Evidence{}, fmt.Errorf("是目录，不是文件")
	}
	preserved, err := evidence.Preserve(caseRoot, abs)
	if err != nil {
		var sourceError *os.PathError
		if os.IsNotExist(err) || errors.As(err, &sourceError) && sourceError.Path == abs {
			return model.Evidence{}, fmt.Errorf("原件不可读：%w", err)
		}
		return model.Evidence{}, fmt.Errorf("%w：无法保全原件：%w", errEvidenceStorage, err)
	}
	record := model.Evidence{
		RunID:      runID,
		IntentID:   intentID,
		Name:       filepath.Base(abs),
		Mime:       mimeByExt(abs),
		Size:       preserved.Size,
		URI:        preserved.URI,
		Digest:     preserved.Digest,
		SourceURI:  evidence.OriginPath(caseRoot, abs),
		From:       from,
		Conditions: conditions,
	}
	return record, nil
}

func (g *Ingestor) addEvidenceFor(runID, intentID, caseRoot, workDir, rel, from string, conditions *model.EvidenceConditions, guard *store.RunWriteGuard) (string, error) {
	record, err := preserveEvidence(runID, intentID, caseRoot, workDir, rel, from, conditions)
	if err != nil {
		return "", err
	}
	var e model.Evidence
	if guard != nil {
		e, err = g.Store.AddEvidenceIfRunCurrent(*guard, record)
	} else {
		e, err = g.Store.AddEvidence(record)
	}
	if err != nil {
		return "", fmt.Errorf("%w: %w", errEvidenceStorage, err)
	}
	return e.ID, nil
}

func resolvePlaybookSources(st *store.Store, intentID, title string, ids []string) (resolved []string, warnings []string, valid bool) {
	valid = true
	resolved = make([]string, 0, len(ids))
	for _, id := range ids {
		if factID, ok := ResolveFactReference(st, intentID, id); ok {
			resolved = append(resolved, factID)
			continue
		}
		warnings = append(warnings, fmt.Sprintf("跳过打法「%s」：来源 %s 不是账本事实 ID，且 declaration_id/source_ref 未能唯一解析；用 GET /api/facts?intent=%s 查询 f_ ID；本意图候选：%s",
			clipRunes(title, 80), clipRunes(id, 120), intentID, factReferenceCandidates(st, intentID)))
		valid = false
	}
	return resolved, warnings, valid
}

func playbookFromDeclaration(runID, intentID string, df DeclaredFact, resolved []string) model.Playbook {
	return model.Playbook{
		SourceRunID:  runID,
		FromFactIDs:  resolved,
		Pattern:      df.Pattern,
		RequiredTags: df.RequiredTags,
		Title:        df.Title,
		When:         clipRunes(df.Summary, 300),
		Doc:          clipRunes(df.Doc, 4000),
		Tags:         df.Tags,
		Outcome:      df.Outcome,
		Origin:       model.PlaybookFromExecutor,
		IntentID:     intentID,
	}
}

func ResolveFactReference(st *store.Store, intentID, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if f, ok := st.FactByID(ref); ok {
		return f.ID, true
	}
	return resolveFactAlias(st.ListFacts(intentID, 0), intentID, ref)
}

func resolveFactAlias(facts []model.Fact, intentID, ref string) (string, bool) {
	normalize := func(s string) string {
		for _, prefix := range []string{"decl_", "decl-", "d_"} {
			if strings.HasPrefix(s, prefix) {
				return strings.TrimPrefix(s, prefix)
			}
		}
		return s
	}
	var found string
	for _, f := range facts {
		if f.IntentID != intentID {
			continue
		}
		match := f.SourceRef != "" && f.SourceRef == ref || f.DeclarationID != "" && normalize(f.DeclarationID) == normalize(ref)
		if match {
			if found != "" && found != f.ID {
				return "", false
			}
			found = f.ID
		}
	}
	return found, found != ""
}

func factReferenceCandidates(st *store.Store, intentID string) string {
	var out []string
	for _, f := range st.ListFacts(intentID, 0) {
		if f.DeclarationID != "" {
			out = append(out, f.DeclarationID+" → "+f.ID)
		}
		if len(out) == 8 {
			break
		}
	}
	return strings.Join(out, ", ")
}

func (g *Ingestor) recordWarnings(runID string, warnings []string) {
	if g.Store == nil || len(warnings) == 0 {
		return
	}
	for _, w := range warnings {
		log.Printf("run %s：交接告警：%s", runID, w)
	}
	if _, err := g.Store.UpdateRunDiagnostics(runID, func(r *model.Run) {
		r.Warnings = mergeWarnings(r.Warnings, warnings)
	}); err != nil {
		log.Printf("run %s：写交接告警失败：%v", runID, err)
	}
}

func (g *Ingestor) recordInfos(runID string, infos []string) {
	if g.Store == nil || len(infos) == 0 {
		return
	}
	for _, info := range infos {
		log.Printf("run %s：交接提示：%s", runID, info)
	}
	if _, err := g.Store.UpdateRunDiagnostics(runID, func(r *model.Run) {
		r.Infos = mergeWarnings(r.Infos, infos)
	}); err != nil {
		log.Printf("run %s：写交接提示失败：%v", runID, err)
	}
}

func mergeWarnings(existing, incoming []string) []string {
	out := make([]string, 0, len(existing)+len(incoming))
	seen := make(map[string]bool, len(existing)+len(incoming))
	for _, w := range append(append([]string(nil), existing...), incoming...) {
		w = strings.TrimSpace(w)
		if w == "" || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
		if len(out) >= model.MaxRunWarnings {
			break
		}
	}
	return out
}

func clipRunes(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func mimeByExt(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".html", ".htm":
		return "text/html"
	case ".json":
		return "application/json"
	case ".md":
		return "text/markdown"
	case ".txt", ".log":
		return "text/plain"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".pdf":
		return "application/pdf"
	default:
		return "application/octet-stream"
	}
}
