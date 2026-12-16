package report

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// Validate checks a finished report against the evidence invariants that make it
// deliverable. Rules are structural, never stylistic: they must be things the
// model cannot argue its way around. The report body is free-form, so what the
// code guarantees is only that every row points at a live fact, copies the
// assertion version and review record it was handed, cites exactly the evidence
// the frozen snapshot copied (by digest), and fills the machine-readable fields.
// It does not judge the prose, its meaning or its redaction.
func Validate(dir string, db store.DB) []Check {
	findings, err := readFindings(dir)
	return validateFindings(dir, db, findings, err)
}

func validateFindings(dir string, db store.DB, findings []Finding, findingsErr error) []Check {
	var checks []Check
	add := func(rule string, ok bool, detail string) {
		checks = append(checks, Check{Rule: rule, OK: ok, Detail: detail})
	}

	// 1. findings.json parses into the agreed shape. A parse failure does not
	// stop the run: the remaining rules still report what else is missing.
	if findingsErr != nil {
		add("findings_json", false, findingsErr.Error())
	} else {
		add("findings_json", true, "")
	}

	byID := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		byID[f.ID] = f
	}

	// 2. Every row names a fact that exists and may be reported. "May be
	// reported" is exactly reportable(): a conclusion kind the snapshot carries
	// and not withdrawn. A row pointing at an id nobody recorded is a claim
	// attached to nothing; a row for a withdrawn fact would report something the
	// operator took back.
	expected := reportable(db.Facts)
	usable := make(map[string]bool, len(expected))
	for _, f := range expected {
		usable[f.ID] = true
	}
	var citations []FindingCitation
	for _, finding := range findings {
		citations = append(citations, finding.Citations()...)
	}
	seen := make(map[string]bool, len(expected))
	var coverage []string
	var stray []string
	for _, f := range citations {
		if !usable[f.Fact] {
			stray = append(stray, f.Fact)
		} else if seen[f.Fact] {
			coverage = append(coverage, "重复引用 "+f.Fact)
		}
		seen[f.Fact] = true
	}
	for _, f := range expected {
		if !seen[f.ID] {
			coverage = append(coverage, "缺少引用 "+f.ID)
		}
	}
	if len(stray) > 0 {
		add("fact_exists", false, "账本里没有、已撤回或不可报告："+strings.Join(stray, "；"))
	} else {
		add("fact_exists", true, "")
	}
	add("finding_coverage", len(coverage) == 0, strings.Join(coverage, "；"))

	// 3. Every row binds the assertion version it described. Without it a
	// citation is only a fact id, and a later correction would look covered by
	// an old report. The copy must match the ledger row the writer saw; a
	// version-unknown row is a writing error in a new report (old reports are
	// not re-validated on read, and the precheck treats their rows as unknown).
	var badVersion []string
	for _, f := range citations {
		fact, ok := byID[f.Fact]
		if !ok {
			continue // fact_exists already reports a row that resolves to nothing
		}
		switch {
		case f.FactClaimVersion == 0:
			badVersion = append(badVersion, f.Fact+" 缺少 fact_claim_version")
		case f.FactClaimVersion != fact.ClaimVersion:
			badVersion = append(badVersion, fmt.Sprintf("%s 报告 v%d / 账本 v%d", f.Fact, f.FactClaimVersion, fact.ClaimVersion))
		}
	}
	add("finding_claim_versions", len(badVersion) == 0, strings.Join(badVersion, "；"))

	// 4. Every evidence path resolves to a real file inside the report, and the
	// file belongs to the fact it is attached to: a report that swaps two proofs
	// is worse than one with no proof at all. The path is model-written, so it
	// goes through safeJoin; `../..` must not turn the check into a filesystem
	// probe outside the report directory.
	// Index only evidence belonging to facts with report citations. Matching a
	// path used to scan the entire ledger for every candidate evidence ID.
	evidenceByID := make(map[string]*model.Evidence)
	for _, f := range citations {
		if len(f.Evidence) == 0 {
			continue
		}
		for _, id := range byID[f.Fact].EvidenceIDs {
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

	// 5. The frozen snapshot is the reference for the two things the ledger
	// cannot answer for the delivered folder: which originals were copied, and
	// what review record the writer was handed. Checks 6 and 7 compare against
	// that snapshot, not the current ledger: a later correction must not make an
	// old report look like it cited what it never saw.
	snap, snapErr := readSnapshot(dir)
	snapFacts := make(map[string]factView, len(snap.Facts))
	// The snapshot is a file inside the report folder, so a writer with file
	// access can rewrite it. A row may keep its id and claim version while
	// dropping the copied evidence and the review record the ledger froze; both
	// comparisons below would then pass vacuously (there is nothing in the
	// snapshot to cite and nothing to compare), and an emptied findings row would
	// read as a complete report. These two lists re-derive the frozen content from
	// the same db and refuse a snapshot that lost it.
	var snapshotEvidenceIssues, snapshotReviewIssues []string
	if snapErr == nil {
		for _, f := range snap.Facts {
			if _, duplicate := snapFacts[f.ID]; duplicate || !usable[f.ID] {
				snapErr = fmt.Errorf("快照来源重复或不属于本次报告：%s", f.ID)
			}
			snapFacts[f.ID] = f
		}
		for _, f := range expected {
			row, ok := snapFacts[f.ID]
			if !ok || row.ClaimVersion != f.ClaimVersion {
				snapErr = fmt.Errorf("快照缺少来源或断言版本不符：%s", f.ID)
				break
			}
		}
		if snapErr == nil {
			evidenceRows := make(map[string]model.Evidence, len(db.Evidence))
			for _, e := range db.Evidence {
				evidenceRows[e.ID] = e
			}
			reviews := reviewsByFact(db.Reviews)
			for _, f := range expected {
				row := snapFacts[f.ID]
				// The original copies the ledger says this claim has. A claim
				// version freezes its evidence set (evidence is part of the
				// assertion), so with equal versions the set must match exactly.
				// rel -> the frozen row's digest and conditions. Both are part of
				// the frozen claim: a writer can edit snapshot.json, so the copy
				// set alone is not enough. An emptied digest must fail, not fall
				// back to "unconfirmed", or the same writer who controls the
				// snapshot also controls the only reference the hash is checked
				// against.
				wantEvidence := make(map[string]string, len(f.EvidenceIDs))
				wantConditions := make(map[string]*model.EvidenceConditions, len(f.EvidenceIDs))
				for _, eid := range f.EvidenceIDs {
					e, ok := evidenceRows[eid]
					if !ok {
						continue // generation refuses this; evidence_inside names it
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
						snapshotEvidenceIssues = append(snapshotEvidenceIssues, f.ID+" 快照缺少证据副本 "+rel)
					}
					if digest == "" {
						continue // the frozen row itself predates digests
					}
					got, present := row.EvidenceDigests[rel]
					switch {
					case !present || strings.TrimSpace(got) == "":
						snapshotEvidenceIssues = append(snapshotEvidenceIssues,
							f.ID+" 快照缺少证据摘要 "+rel)
					case !strings.EqualFold(got, digest):
						snapshotEvidenceIssues = append(snapshotEvidenceIssues,
							f.ID+" 快照证据摘要与账本不符 "+rel)
					}
				}
				for rel := range gotEvidence {
					if _, wanted := wantEvidence[rel]; !wanted {
						snapshotEvidenceIssues = append(snapshotEvidenceIssues, f.ID+" 快照多出账本没有的证据副本 "+rel)
					}
				}
				for rel, conditions := range wantConditions {
					gotConditions := row.EvidenceConditions[rel]
					if conditions == nil {
						if gotConditions != nil {
							snapshotEvidenceIssues = append(snapshotEvidenceIssues,
								f.ID+" 快照写入了账本没有的证据条件 "+rel)
						}
					} else if gotConditions == nil || !gotConditions.Equal(conditions) {
						snapshotEvidenceIssues = append(snapshotEvidenceIssues,
							f.ID+" 快照证据条件与账本不符 "+rel)
					}
				}
				// The review record the writer was handed, from the same freeze.
				// A snapshot without it (and without the gap note that says why)
				// is not "no review", it is a missing record.
				if review, ok := model.LatestReviewForClaim(f, reviews[f.ID]); ok {
					want := viewOf(review)
					if row.Review == nil {
						snapshotReviewIssues = append(snapshotReviewIssues,
							f.ID+" 快照丢失核验记录（冻结记录："+reviewLine(want)+"）")
					} else if diff := reviewDiff(want, row.Review); diff != "" {
						snapshotReviewIssues = append(snapshotReviewIssues, f.ID+" 快照核验记录与账本不符："+diff)
					}
				} else if row.Review != nil {
					snapshotReviewIssues = append(snapshotReviewIssues, f.ID+" 快照写入了账本没有的核验记录")
				} else if strings.TrimSpace(row.ReviewGap) == "" {
					snapshotReviewIssues = append(snapshotReviewIssues, f.ID+" 快照既没有核验记录也没有缺失说明")
				}
			}
		}
	}

	// 6. Every original the snapshot put inside the report must be cited by the
	// citation for that fact, and its bytes must still hash to the frozen
	// digest. The old path-only rule passed a source whose evidence list was
	// emptied, and passed a copy edited to the same length. A source that only
	// has refs has no copied original in the snapshot, so it has nothing to
	// cite and cannot be flagged here.
	var copyIssues []string
	var unconfirmed []string
	if snapErr != nil {
		copyIssues = append(copyIssues, "无法确认 "+Snapshot+"，不能核对证据副本："+snapErr.Error())
	}
	copyIssues = append(copyIssues, snapshotEvidenceIssues...)
	for _, finding := range findings {
		for _, f := range finding.Citations() {
			sv, ok := snapFacts[f.Fact]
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
					continue // evidence_inside reports the escape
				}
				got, err := fileDigest(abs)
				if err != nil {
					if !os.IsNotExist(err) {
						// The path exists but its bytes cannot be read: the copy
						// cannot be handed over as proof, and the frozen digest
						// cannot be checked. A missing file is already named by
						// evidence_inside and stays there.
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
		// A historical snapshot with no digest cannot confirm the copy. Say so
		// explicitly; do not fail a report for a field that did not exist then,
		// and do not round "unknown" up to "matches".
		if detail != "" {
			detail += "；"
		}
		detail += fmt.Sprintf("%d 份证据副本在快照里没有摘要，无法确认是否与冻结来源一致（%s）",
			len(unconfirmed), strings.Join(unconfirmed, "、"))
	}
	add("evidence_copies", len(copyIssues) == 0, detail)

	// 7. The review record the writer was handed must be copied, not rewritten.
	// A changed verdict, note, author or time is a claim about the assertion that
	// no record supports. Attempts that produced no judgment never appear in the
	// snapshot, so writing one here is also an addition. Main and merged
	// citations are checked the same way, and each difference names the field.
	var reviewIssues []string
	if snapErr != nil {
		reviewIssues = append(reviewIssues, "无法确认 "+Snapshot+"，不能核对核验记录："+snapErr.Error())
	}
	reviewIssues = append(reviewIssues, snapshotReviewIssues...)
	for _, finding := range findings {
		for _, f := range finding.Citations() {
			sv, ok := snapFacts[f.Fact]
			if !ok {
				continue // Snapshot coverage was checked above.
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

	// 8. The machine-readable fields a reader uses to understand the entry must
	// be present. An entry with a non-empty index.md but empty title,
	// description and reproduction is a shell: the body may be prose, but these
	// are the fields the console and the client open. Only presence is checked;
	// prose completeness, correctness and redaction are outside the code.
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
	return checks
}

// readSnapshot loads the frozen input the report writer saw. It is the only
// source for the copied-original set, the frozen digests and the review record;
// the validator must not substitute the current ledger for it.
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

// fileDigest is the SHA-256 (hex) of one file's bytes, matching the format the
// evidence ledger records.
func fileDigest(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

// reviewLine renders a frozen review record so a "lost" or "rewritten" report
// can be compared without opening the snapshot by hand.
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

// reviewDiff names the fields that differ between the frozen record and the one
// the report wrote. Empty means the copies are the same record.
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

// ownedBy matches the report-relative path produced by copyEvidence.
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
	// A Windows drive-relative path ("C:x") is not caught by IsAbs.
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

// ReadFindings is the read-only accessor for one report's finding rows. The
// control plane compares the fact ids a report cites against the ledger, and it
// must read the same file the validator reads: a second parser would let the
// console's answer and the report's own checks disagree about one format.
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

// BuildPrompt is the whole brief of a report run. It carries the material, the
// two artifacts and the hard invariants — the ones the code also checks. The
// body's outline and wording live in the saker-report skill, which travels into
// the same turn prompt; restating them here is how the two drift apart.
func BuildPrompt(findings int, scope string) string {
	var b strings.Builder
	// The style half — two artifacts, per-finding sections, the findings.json
	// fields, what not to write — lives in the saker-report skill body, which the
	// generator prepends to this text. Restating it here made a second copy that
	// drifted from the validated skill; this prompt is only the control-plane
	// half: where the material is, how many findings may be written, and the
	// authorization scope.
	b.WriteString("你是报告撰写者。材料在当前目录；体例、产物与 findings.json 字段按上面的 saker-report 技能执行（只写 " + IndexFile + " 与 " + Findings + "，不建其他文件或目录）。\n\n")
	b.WriteString("## 材料（都在当前目录）\n")
	b.WriteString("- " + Snapshot + "：本次要写的事实、目标、范围（唯一的结论来源）；每条事实带它当前断言的有效核验记录，缺失时快照里写明原因（缺失说明不是判定，不要当成核验结论）\n")
	b.WriteString("- report.json：本报告的编号与生成时间\n")
	b.WriteString("- " + EvidenceDir + "/：证据原文件，文件名形如 <证据id>-<原名>\n")
	fmt.Fprintf(&b, "- 来源事实 %d 条\n", findings)
	if scope != "" {
		b.WriteString("\n" + scope + "\n")
	}
	return b.String()
}
