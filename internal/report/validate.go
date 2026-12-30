package report

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func Validate(dir string, db store.DB) []Check {
	findings, err := readFindings(dir)
	return validateFindings(dir, db, findings, err)
}

func validateFindings(dir string, db store.DB, findings []Finding, findingsErr error) []Check {
	var checks []Check
	add := func(rule string, ok bool, detail string) {
		checks = append(checks, Check{Rule: rule, OK: ok, Detail: detail})
	}

	if findingsErr != nil {
		add("findings_json", false, findingsErr.Error())
	} else {
		add("findings_json", true, "")
	}

	byID := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		byID[f.ID] = f
	}
	evidenceRows := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		evidenceRows[e.ID] = e
	}

	snap, snapErr := readSnapshot(dir)
	snapReadable := snapErr == nil
	findingRows := map[string]factView{}
	basisRows := map[string]factView{}
	clueRows := map[string]factView{}
	if snapReadable {
		var structure []string
		seen := map[string]bool{}
		record := func(row factView, section string) {
			if seen[row.ID] {
				structure = append(structure, "快照事实 ID 重复："+row.ID)
				return
			}
			seen[row.ID] = true
			fact, ok := byID[row.ID]
			switch {
			case !ok:
				structure = append(structure, "快照包含账本里不存在的事实："+row.ID)
				return
			case fact.Withdrawn():
				structure = append(structure, "快照包含已撤回的事实："+row.ID)
				return
			}
			switch section {
			case "facts":
				if !model.ReportFindingKind(fact.Kind) {
					structure = append(structure, "快照 facts 含非发现类事实："+row.ID)
					return
				}
				role := row.Role
				if role == "" {
					role = "finding"
				}
				switch role {
				case "finding":
					findingRows[row.ID] = row
				case "clue":
					clueRows[row.ID] = row
				default:
					structure = append(structure, "快照 facts 的 role 未知："+row.ID+"（"+role+"）")
					return
				}
			case "basis":
				if model.ReportFindingKind(fact.Kind) {
					structure = append(structure, "快照 basis_facts 含发现类事实："+row.ID)
					return
				}
				role := row.Role
				if role == "" {
					role = "basis"
				}
				if role != "basis" {
					structure = append(structure, "快照 basis_facts 的 role 不是 basis："+row.ID)
					return
				}
				basisRows[row.ID] = row
			case "clues":
				role := row.Role
				if role == "" {
					role = "clue"
				}
				if role != "clue" {
					structure = append(structure, "快照 clues 的 role 不是 clue："+row.ID)
					return
				}
				clueRows[row.ID] = row
			}
			if row.ClaimVersion != fact.ClaimVersion {
				structure = append(structure, fmt.Sprintf("快照 %s 的断言版本与账本不符：报告 v%d / 账本 v%d", row.ID, row.ClaimVersion, fact.ClaimVersion))
			}
		}
		for _, row := range snap.Facts {
			record(row, "facts")
		}
		for _, row := range snap.BasisFacts {
			record(row, "basis")
		}
		for _, row := range snap.Clues {
			record(row, "clues")
		}
		for _, f := range db.Facts {
			if f.Withdrawn() || !model.ReportFindingKind(f.Kind) {
				continue
			}
			row, ok := findingRows[f.ID]
			if !ok {
				if _, isClue := clueRows[f.ID]; isClue {
					continue
				}
				structure = append(structure, "快照缺少来源："+f.ID)
				continue
			}
			if row.ClaimVersion != f.ClaimVersion {
				structure = append(structure, "快照缺少来源或断言版本不符："+f.ID)
			}
		}
		if len(structure) > 0 {
			snapErr = fmt.Errorf("%s", strings.Join(structure, "；"))
		}
	}

	var citations []FindingCitation
	for _, finding := range findings {
		citations = append(citations, finding.Citations()...)
	}

	var stray []string
	for _, f := range citations {
		fact, ok := byID[f.Fact]
		switch {
		case !ok:
			stray = append(stray, f.Fact+"（账本里没有这一条）")
			continue
		case fact.Withdrawn():
			stray = append(stray, f.Fact+"（已撤回）")
			continue
		case !model.ReportFindingKind(fact.Kind):
			stray = append(stray, f.Fact+"（"+fact.Kind+" 不可收录为发现）")
			continue
		}
		if !snapReadable {
			continue
		}
		if _, isFinding := findingRows[f.Fact]; !isFinding {
			_, isBasis := basisRows[f.Fact]
			_, isClue := clueRows[f.Fact]
			switch {
			case isBasis:
				stray = append(stray, f.Fact+" 是评估依据（范围材料），不能写入 findings.json")
			case isClue:
				stray = append(stray, f.Fact+" 是线索或未满足条件的发现候选，不能写入 findings.json")
			default:
				stray = append(stray, f.Fact+" 未出现在本版快照的发现候选中")
			}
		}
	}
	if len(stray) > 0 {
		add("fact_exists", false, "账本里没有、已撤回或不可报告："+strings.Join(stray, "；"))
	} else {
		add("fact_exists", true, "")
	}

	expectedIDs := make([]string, 0, len(findingRows))
	if snapReadable {
		for id := range findingRows {
			expectedIDs = append(expectedIDs, id)
		}
	} else {
		for _, f := range db.Facts {
			if !f.Withdrawn() && model.ReportFindingKind(f.Kind) {
				expectedIDs = append(expectedIDs, f.ID)
			}
		}
	}
	sort.Strings(expectedIDs)
	seen := make(map[string]int, len(expectedIDs))
	var coverage []string
	for _, f := range citations {
		if seen[f.Fact] > 0 {
			coverage = append(coverage, "重复引用 "+f.Fact)
		}
		seen[f.Fact]++
	}
	for _, id := range expectedIDs {
		if seen[id] == 0 {
			coverage = append(coverage, "缺少引用 "+id)
		}
	}
	add("finding_coverage", len(coverage) == 0, strings.Join(coverage, "；"))

	var badVersion []string
	for _, f := range citations {
		fact, ok := byID[f.Fact]
		if !ok {
			continue
		}
		switch {
		case f.FactClaimVersion == 0:
			badVersion = append(badVersion, f.Fact+" 缺少 fact_claim_version")
		case f.FactClaimVersion != fact.ClaimVersion:
			badVersion = append(badVersion, fmt.Sprintf("%s 报告 v%d / 账本 v%d", f.Fact, f.FactClaimVersion, fact.ClaimVersion))
		}
	}
	add("finding_claim_versions", len(badVersion) == 0, strings.Join(badVersion, "；"))

	evidenceByID := make(map[string]*model.Evidence)
	for _, f := range citations {
		if len(f.Evidence) == 0 {
			continue
		}
		fact, ok := byID[f.Fact]
		if !ok {
			continue
		}
		for _, id := range fact.EvidenceIDs {
			evidenceByID[id] = nil
		}
	}
	if len(evidenceByID) > 0 {
		for i := range db.Evidence {
			e := &db.Evidence[i]
			if _, wanted := evidenceByID[e.ID]; wanted {
				evidenceByID[e.ID] = e
			}
		}
	}
	var dangling []string
	for _, f := range citations {
		for _, rel := range f.Evidence {
			abs, ok := safeJoin(dir, rel)
			if !ok {
				dangling = append(dangling, f.Fact+" 路径越界 "+rel)
				continue
			}
			if st, err := os.Stat(abs); err != nil || st.IsDir() {
				dangling = append(dangling, f.Fact+" 证据不存在 "+rel)
				continue
			}
			if fact, ok := byID[f.Fact]; ok && !ownedBy(evidenceByID, fact, rel) {
				dangling = append(dangling, f.Fact+" 证据不属于该事实 "+rel)
			}
		}
	}
	add("evidence_inside", len(dangling) == 0, strings.Join(dangling, "；"))

	var checkRows []factView
	if snapReadable {
		for id, row := range findingRows {
			r := row
			if r.Role == "" {
				r.Role = "finding"
			}
			r.ID = id
			checkRows = append(checkRows, r)
		}
		for id, row := range basisRows {
			r := row
			if r.Role == "" {
				r.Role = "basis"
			}
			r.ID = id
			checkRows = append(checkRows, r)
		}
		sort.SliceStable(checkRows, func(i, j int) bool { return checkRows[i].ID < checkRows[j].ID })
	}

	var snapshotEvidenceIssues, snapshotReviewIssues []string
	if snapErr == nil {
		reviews := reviewsByFact(db.Reviews)
		for _, row := range checkRows {
			f, ok := byID[row.ID]
			if !ok {
				continue
			}
			wantEvidence := make(map[string]string, len(f.EvidenceIDs))
			wantConditions := make(map[string]*model.EvidenceConditions, len(f.EvidenceIDs))
			for _, eid := range f.EvidenceIDs {
				e, ok := evidenceRows[eid]
				if !ok {
					continue
				}
				rel := EvidenceDir + "/" + eid + "-" + evidenceCopyName(e)
				wantEvidence[rel] = e.Digest
				wantConditions[rel] = e.Conditions
			}
			gotEvidence := make(map[string]bool, len(row.Evidence))
			for _, rel := range row.Evidence {
				gotEvidence[rel] = true
			}
			for rel, digest := range wantEvidence {
				if !gotEvidence[rel] {
					snapshotEvidenceIssues = append(snapshotEvidenceIssues, row.ID+" 快照缺少证据副本 "+rel)
				}
				if digest == "" {
					continue
				}
				got, present := row.EvidenceDigests[rel]
				switch {
				case !present || strings.TrimSpace(got) == "":
					snapshotEvidenceIssues = append(snapshotEvidenceIssues,
						row.ID+" 快照缺少证据摘要 "+rel)
				case !strings.EqualFold(got, digest):
					snapshotEvidenceIssues = append(snapshotEvidenceIssues,
						row.ID+" 快照证据摘要与账本不符 "+rel)
				}
			}
			for rel := range gotEvidence {
				if _, wanted := wantEvidence[rel]; !wanted {
					snapshotEvidenceIssues = append(snapshotEvidenceIssues, row.ID+" 快照多出账本没有的证据副本 "+rel)
				}
			}
			for rel, conditions := range wantConditions {
				gotConditions := row.EvidenceConditions[rel]
				if conditions == nil {
					if gotConditions != nil {
						snapshotEvidenceIssues = append(snapshotEvidenceIssues,
							row.ID+" 快照写入了账本没有的证据条件 "+rel)
					}
				} else if gotConditions == nil || !gotConditions.Equal(conditions) {
					snapshotEvidenceIssues = append(snapshotEvidenceIssues,
						row.ID+" 快照证据条件与账本不符 "+rel)
				}
			}
			if review, ok := model.LatestReviewForClaim(f, reviews[f.ID]); ok {
				want := viewOf(review)
				if row.Review == nil {
					snapshotReviewIssues = append(snapshotReviewIssues,
						row.ID+" 快照丢失核验记录（冻结记录："+reviewLine(want)+"）")
				} else if diff := reviewDiff(want, row.Review); diff != "" {
					snapshotReviewIssues = append(snapshotReviewIssues, row.ID+" 快照核验记录与账本不符："+diff)
				}
			} else if row.Review != nil {
				snapshotReviewIssues = append(snapshotReviewIssues, row.ID+" 快照写入了账本没有的核验记录")
			} else if strings.TrimSpace(row.ReviewGap) == "" {
				snapshotReviewIssues = append(snapshotReviewIssues, row.ID+" 快照既没有核验记录也没有缺失说明")
			}
		}
	}

	var copyIssues []string
	var unconfirmed []string
	if snapErr != nil {
		copyIssues = append(copyIssues, "无法确认 "+Snapshot+"，不能核对证据副本："+snapErr.Error())
	}
	copyIssues = append(copyIssues, snapshotEvidenceIssues...)
	for _, finding := range findings {
		for _, f := range finding.Citations() {
			sv, ok := snapFactsByName(snap, f.Fact)
			if !ok || len(sv.Evidence) == 0 {
				continue
			}
			cited := make(map[string]bool, len(f.Evidence))
			for _, rel := range f.Evidence {
				cited[rel] = true
			}
			for _, rel := range sv.Evidence {
				if !cited[rel] {
					copyIssues = append(copyIssues, f.Fact+" 漏引证据 "+rel)
					continue
				}
				abs, ok := safeJoin(dir, rel)
				if !ok {
					continue
				}
				got, err := fileDigest(abs)
				if err != nil {
					if !os.IsNotExist(err) {
						copyIssues = append(copyIssues, f.Fact+" 证据副本无法读取，不能核对摘要 "+rel)
					}
					continue
				}
				want := sv.EvidenceDigests[rel]
				if want == "" {
					unconfirmed = append(unconfirmed, rel)
					continue
				}
				if !strings.EqualFold(got, want) {
					copyIssues = append(copyIssues, f.Fact+" 证据副本与冻结来源摘要不同 "+rel)
				}
			}
		}
	}
	detail := strings.Join(copyIssues, "；")
	if len(unconfirmed) > 0 {
		if detail != "" {
			detail += "；"
		}
		detail += fmt.Sprintf("%d 份证据副本在快照里没有摘要，无法确认是否与冻结来源一致（%s）",
			len(unconfirmed), strings.Join(unconfirmed, "、"))
	}
	add("evidence_copies", len(copyIssues) == 0, detail)

	var reviewIssues []string
	if snapErr != nil {
		reviewIssues = append(reviewIssues, "无法确认 "+Snapshot+"，不能核对核验记录："+snapErr.Error())
	}
	reviewIssues = append(reviewIssues, snapshotReviewIssues...)
	for _, finding := range findings {
		for _, f := range finding.Citations() {
			sv, ok := snapFactsByName(snap, f.Fact)
			if !ok {
				continue
			}
			want, got := sv.Review, f.Review
			switch {
			case want == nil && got == nil:
			case want == nil:
				reviewIssues = append(reviewIssues, f.Fact+" 增写了快照没有的核验记录")
			case got == nil:
				reviewIssues = append(reviewIssues, f.Fact+" 丢失核验记录（冻结记录："+reviewLine(want)+"）")
			default:
				if diff := reviewDiff(want, got); diff != "" {
					reviewIssues = append(reviewIssues, f.Fact+" 核验记录被改写："+diff)
				}
			}
		}
	}
	add("finding_reviews", len(reviewIssues) == 0, strings.Join(reviewIssues, "；"))

	var missingFields []string
	for _, f := range findings {
		for _, field := range []struct{ name, value string }{
			{"title", f.Title},
			{"description", f.Description},
			{"reproduction", f.Reproduction},
		} {
			if strings.TrimSpace(field.value) == "" {
				missingFields = append(missingFields, f.Fact+" 缺少 "+field.name)
			}
		}
	}
	fieldDetail := "标题、描述与复现说明均非空；正文是否完整、文义是否正确、是否已脱敏不在机械检查范围内"
	if len(missingFields) > 0 {
		fieldDetail = strings.Join(missingFields, "；")
	}
	add("finding_fields", len(missingFields) == 0, fieldDetail)

	body, err := os.ReadFile(filepath.Join(dir, IndexFile))
	switch {
	case err != nil:
		add("report_body", false, "无法读取 "+IndexFile)
	case strings.TrimSpace(string(body)) == "":
		add("report_body", false, IndexFile+" 为空")
	default:
		add("report_body", true, IndexFile+" 非空；正文内容、文义与脱敏未校验")
	}

	var scopeIssues []string
	if snapErr != nil {
		scopeIssues = append(scopeIssues, "无法确认 "+Snapshot+"，不能核对范围材料："+snapErr.Error())
	} else {
		if snap.ScopeMeta != nil && snap.ScopeMeta.ScopeDigest != "" && snap.ScopeMeta.ScopeDigest != ScopeDigest(snap.Scope) {
			scopeIssues = append(scopeIssues, "快照 scope_meta 的范围摘要与冻结范围文本不一致")
		}
		for _, row := range snap.BasisFacts {
			if len(row.Evidence) == 0 {
				scopeIssues = append(scopeIssues, "范围材料 "+row.ID+" 没有冻结可核对的原件副本")
			}
			if len(row.EvidenceDigests) == 0 && len(row.Evidence) > 0 {
				scopeIssues = append(scopeIssues, "范围材料 "+row.ID+" 没有冻结证据摘要，不能复核")
			}
			for _, rel := range row.Evidence {
				abs, ok := safeJoin(dir, rel)
				if !ok {
					scopeIssues = append(scopeIssues, "范围材料 "+row.ID+" 证据路径越界 "+rel)
					continue
				}
				got, err := fileDigest(abs)
				if err != nil {
					scopeIssues = append(scopeIssues, "范围材料 "+row.ID+" 证据副本不存在或无法读取 "+rel)
					continue
				}
				want := row.EvidenceDigests[rel]
				if want == "" {
					scopeIssues = append(scopeIssues, "范围材料 "+row.ID+" 证据副本没有冻结摘要 "+rel)
					continue
				}
				if !strings.EqualFold(got, want) {
					scopeIssues = append(scopeIssues, "范围材料 "+row.ID+" 证据副本与冻结来源摘要不同 "+rel)
				}
			}
		}
		for _, fact := range db.Facts {
			if fact.Withdrawn() || model.ReportFindingKind(fact.Kind) {
				continue
			}
			if row, ok := basisRows[fact.ID]; ok {
				if row.ClaimVersion != fact.ClaimVersion {
					scopeIssues = append(scopeIssues, fmt.Sprintf("范围材料 %s 断言版本不符：报告 v%d / 账本 v%d", fact.ID, row.ClaimVersion, fact.ClaimVersion))
				}
				continue
			}
			if row, ok := clueRows[fact.ID]; ok {
				if row.ClaimVersion != fact.ClaimVersion {
					scopeIssues = append(scopeIssues, fmt.Sprintf("线索 %s 断言版本不符：报告 v%d / 账本 v%d", fact.ID, row.ClaimVersion, fact.ClaimVersion))
				}
				continue
			}
			scopeIssues = append(scopeIssues, "快照缺少范围材料或线索："+fact.ID)
		}
		for _, f := range citations {
			if _, ok := basisRows[f.Fact]; ok {
				scopeIssues = append(scopeIssues, "发现引用了范围材料："+f.Fact)
			}
			if _, ok := clueRows[f.Fact]; ok {
				scopeIssues = append(scopeIssues, "发现引用了线索："+f.Fact)
			}
		}
	}
	add("scope_materials", len(scopeIssues) == 0, strings.Join(scopeIssues, "；"))

	var countIssues []string
	if snapErr != nil {
		countIssues = append(countIssues, "无法确认 "+Snapshot+"，不能核对材料计数："+snapErr.Error())
	} else {
		actualFindings := len(findingRows)
		actualClueVuln := 0
		for _, row := range snap.Facts {
			if row.Role == "clue" {
				actualClueVuln++
			}
		}
		actualClues := actualClueVuln + len(snap.Clues)
		actualWithdrawn := 0
		for _, f := range db.Facts {
			if f.Withdrawn() {
				actualWithdrawn++
			}
		}
		actual := MaterialCounts{
			Findings: actualFindings, Basis: len(basisRows), Clues: actualClues,
			Withdrawn: actualWithdrawn, FindingCandidates: len(snap.Facts),
			BasisEligible: actualFindings + len(basisRows), Total: len(db.Facts),
		}
		if snap.Counts == nil {
			if actual.BasisEligible < 1 {
				countIssues = append(countIssues, "旧快照没有冻结材料计数，也没有可收录发现或评估依据；不能证明存在可核对原件的评估材料")
			}
		} else {
			want := *snap.Counts
			compare := func(label string, got, want int) {
				if got != want {
					countIssues = append(countIssues, fmt.Sprintf("快照计数与材料不一致：%s 冻结=%d 实际=%d", label, got, want))
				}
			}
			compare("findings", actual.Findings, want.Findings)
			compare("basis", actual.Basis, want.Basis)
			compare("clues", actual.Clues, want.Clues)
			compare("withdrawn", actual.Withdrawn, want.Withdrawn)
			compare("finding_candidates", actual.FindingCandidates, want.FindingCandidates)
			compare("basis_eligible", actual.BasisEligible, want.BasisEligible)
			compare("total", actual.Total, want.Total)
			if actual.BasisEligible < 1 {
				countIssues = append(countIssues, "快照没有可核对原件的评估依据（findings+basis=0），不能作为已完成评估交付")
			}
		}
	}
	add("material_counts", len(countIssues) == 0, strings.Join(countIssues, "；"))
	return checks
}

func snapFactsByName(snap snapshot, id string) (factView, bool) {
	for _, row := range snap.Facts {
		if row.ID == id {
			return row, true
		}
	}
	return factView{}, false
}

func readSnapshot(dir string) (snapshot, error) {
	b, err := os.ReadFile(filepath.Join(dir, Snapshot))
	if err != nil {
		return snapshot{}, fmt.Errorf("缺少 %s", Snapshot)
	}
	var s snapshot
	if err := json.Unmarshal(b, &s); err != nil {
		return snapshot{}, fmt.Errorf("%s 不是合法 JSON：%v", Snapshot, err)
	}
	return s, nil
}

func fileDigest(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

func reviewLine(r *ReviewRecord) string {
	parts := []string{r.Verdict}
	if r.Notes != "" {
		parts = append(parts, "说明 "+r.Notes)
	}
	if r.Diagnostic != "" {
		parts = append(parts, "平台诊断 "+r.Diagnostic)
	}
	parts = append(parts, fmt.Sprintf("断言 v%d", r.ClaimVersion))
	if r.By != "" {
		parts = append(parts, "作者 "+r.By)
	}
	if r.VerifierRun != "" {
		parts = append(parts, "运行 "+r.VerifierRun)
	}
	if !r.At.IsZero() {
		parts = append(parts, "时间 "+r.At.Format("2006-01-02T15:04:05Z07:00"))
	}
	return strings.Join(parts, " · ")
}

func reviewDiff(want, got *ReviewRecord) string {
	var diff []string
	if want.Verdict != got.Verdict {
		diff = append(diff, fmt.Sprintf("判定 冻结=%q 报告=%q", want.Verdict, got.Verdict))
	}
	if want.Notes != got.Notes {
		diff = append(diff, fmt.Sprintf("说明 冻结=%q 报告=%q", want.Notes, got.Notes))
	}
	if want.Diagnostic != got.Diagnostic {
		diff = append(diff, fmt.Sprintf("平台诊断 冻结=%q 报告=%q", want.Diagnostic, got.Diagnostic))
	}
	if want.ClaimVersion != got.ClaimVersion {
		diff = append(diff, fmt.Sprintf("断言版本 冻结=v%d 报告=v%d", want.ClaimVersion, got.ClaimVersion))
	}
	if !want.At.Equal(got.At) {
		diff = append(diff, fmt.Sprintf("时间 冻结=%s 报告=%s",
			want.At.Format("2006-01-02T15:04:05Z07:00"), got.At.Format("2006-01-02T15:04:05Z07:00")))
	}
	if want.By != got.By {
		diff = append(diff, fmt.Sprintf("作者 冻结=%q 报告=%q", want.By, got.By))
	}
	if want.VerifierRun != got.VerifierRun {
		diff = append(diff, fmt.Sprintf("运行 冻结=%q 报告=%q", want.VerifierRun, got.VerifierRun))
	}
	return strings.Join(diff, "；")
}

func ownedBy(evidenceByID map[string]*model.Evidence, fact model.Fact, rel string) bool {
	for _, eid := range fact.EvidenceIDs {
		if e := evidenceByID[eid]; e != nil && rel == EvidenceDir+"/"+eid+"-"+evidenceCopyName(*e) {
			return true
		}
	}
	return false
}

func safeJoin(dir, rel string) (string, bool) {
	rel = strings.TrimSpace(strings.TrimPrefix(rel, "./"))
	if rel == "" || filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) {
		return "", false
	}
	if vol := filepath.VolumeName(rel); vol != "" {
		return "", false
	}
	abs := filepath.Join(dir, filepath.FromSlash(rel))
	out, err := filepath.Rel(dir, abs)
	if err != nil || out == ".." || strings.HasPrefix(out, ".."+string(filepath.Separator)) {
		return "", false
	}
	return abs, true
}

func ReadFindings(dir string) ([]Finding, error) { return readFindings(dir) }

func readFindings(dir string) ([]Finding, error) {
	b, err := os.ReadFile(filepath.Join(dir, Findings))
	if err != nil {
		return nil, fmt.Errorf("缺少 %s", Findings)
	}
	var out []Finding
	if err := json.Unmarshal(b, &out); err != nil || out == nil {
		return nil, fmt.Errorf("%s 不是合法的 JSON 数组", Findings)
	}
	return out, nil
}

func BuildPrompt(counts MaterialCounts, scope string) string {
	var b strings.Builder
	b.WriteString("你是报告撰写者。材料在当前目录；体例、产物与 findings.json 字段按上面的 saker-report 技能执行（只写 " + IndexFile + " 与 " + Findings + "，不建其他文件或目录）。\n\n")
	b.WriteString("## 材料（都在当前目录）\n")
	b.WriteString("- " + Snapshot + "：本次冻结的发现候选（facts，role=finding 才可写入 findings.json；role=clue 只能用于范围与局限）、评估依据（basis_facts）、线索与缺口（clues/gaps）、目标与覆盖回执（goals）、范围与文档修订（scope/scope_meta）、每条事实的证据副本、摘要、条件与核验记录（唯一的结论来源）；缺失核验记录时快照里写明原因（缺失说明不是判定，不要当成核验结论）\n")
	b.WriteString("- report.json：本报告的编号、生成时间与材料计数\n")
	b.WriteString("- " + EvidenceDir + "/：证据原文件，文件名形如 <证据id>-<原名>\n")
	fmt.Fprintf(&b, "- 本次材料选择（与预检一致）：来源事实 %d 条（可收录发现 %d 条、评估依据 %d 条、线索/缺口 %d 条、撤回 %d 条）；可生成报告：%s\n",
		counts.Total, counts.Findings, counts.Basis, counts.Clues, counts.Withdrawn, yesNo(counts.BasisEligible > 0))
	if counts.Findings == 0 {
		b.WriteString("- 本次没有可收录的发现候选：" + Findings + " 写 []；正文仍须写清范围、已经观察到的结果、可复查的证据、局限与空发现清单；未发现不能推出不存在，未达成或未验收的目标照实列出。\n")
	}
	if counts.Clues > 0 {
		b.WriteString("- 线索与缺口只用于说明范围、条件与局限，不能写成发现，也不能单独构成已经完成评估的依据。\n")
	}
	if counts.Withdrawn > 0 {
		b.WriteString("- 撤回的记录不进入发现或评估依据，不得写成结论。\n")
	}
	if scope != "" {
		b.WriteString("\n" + scope + "\n")
	}
	return b.String()
}

func yesNo(v bool) string {
	if v {
		return "是"
	}
	return "否"
}
