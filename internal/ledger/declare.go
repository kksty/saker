package ledger

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/kksty/saker/internal/artifact"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kksty/saker/internal/model"
)

const (
	HandoffDir    = ".saker"
	HandoffFile   = "facts.jsonl"
	HandoffOffset = "facts.offset"
)

const MaxDeclaredFacts = 200

func declarationLengthWarnings(df DeclaredFact) []string {
	if df.Kind == "playbook" {
		return nil
	}
	var warnings []string
	label := clipRunes(df.Title, 80)
	if n := model.FactTitleLength(df.Kind, df.Title); n > model.FactTitleRunes {
		if kind := strings.ToLower(strings.TrimSpace(df.Kind)); kind == "host" || kind == "service" {
			warnings = append(warnings, fmt.Sprintf("事实「%s」的标题描述（不含地址原值）共 %d 字，建议不超过 %d 字；原文已保留", label, n, model.FactTitleRunes))
		} else {
			warnings = append(warnings, fmt.Sprintf("事实「%s」的标题共 %d 字，建议不超过 %d 字；原文已保留", label, n, model.FactTitleRunes))
		}
	}
	if n := utf8.RuneCountInString(df.Summary); n > model.FactSummaryRunes {
		warnings = append(warnings, fmt.Sprintf("事实「%s」的摘要共 %d 字，建议不超过 %d 字，原始输出请放入证据文件；原文已保留", label, n, model.FactSummaryRunes))
	}
	return warnings
}

type DeclaredFact struct {
	DeclarationID       string                   `json:"declaration_id,omitempty"`
	ObservedAt          *time.Time               `json:"observed_at,omitempty"`
	EffectiveAt         *time.Time               `json:"effective_at,omitempty"`
	ExecutionContextRef string                   `json:"execution_context_ref,omitempty"`
	EntityRef           string                   `json:"entity_ref,omitempty"`
	AppliesTo           *model.FactScope         `json:"applies_to,omitempty"`
	FromFactIDs         []string                 `json:"from_fact_ids,omitempty"`
	Premises            []model.Premise          `json:"premises,omitempty"`
	PremisesSet         bool                     `json:"-"`
	Pattern             *model.ExperiencePattern `json:"pattern,omitempty"`
	Offset              int64                    `json:"-"`
	RequiredTags        []string                 `json:"required_tags,omitempty"`
	Location            string                   `json:"-"`
	Kind                string                   `json:"kind"`
	Title               string                   `json:"title"`
	Summary             string                   `json:"summary"`
	Doc                 string                   `json:"doc"`
	Confidence          string                   `json:"confidence"`
	ClaimForm           string                   `json:"claim_form,omitempty"`
	Severity            string                   `json:"severity,omitempty"`
	SeverityBasis       string                   `json:"severity_basis,omitempty"`
	SourceRef           string                   `json:"source_ref"`
	Proof               string                   `json:"proof"`
	Tags                []string                 `json:"tags"`
	Outcome             string                   `json:"outcome"`

	EvidenceRaw      json.RawMessage                      `json:"evidence"`
	Evidence         []string                             `json:"-"`
	From             map[string]string                    `json:"-"`
	Conditions       map[string]*model.EvidenceConditions `json:"-"`
	Refs             []model.Ref                          `json:"-"`
	Invocation       *model.DeclarationInvocation         `json:"-"`
	DeclaredByRun    string                               `json:"-"`
	severitySet      bool
	severityBasisSet bool
}

func (df *DeclaredFact) UnmarshalJSON(data []byte) error {
	type plain DeclaredFact
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*df = DeclaredFact(decoded)
	if raw, ok := fields["premises"]; ok && strings.TrimSpace(string(raw)) != "null" {
		df.PremisesSet = true
	}
	_, df.severitySet = fields["severity"]
	_, df.severityBasisSet = fields["severity_basis"]
	return nil
}

type EvidenceRef struct {
	File       string
	URL        string
	Artifact   string
	Conditions *model.EvidenceConditions
}

func parseEvidenceRefs(raw json.RawMessage) ([]EvidenceRef, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, true
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, false
	}
	out := make([]EvidenceRef, 0, len(items))
	for _, item := range items {
		trimmed := strings.TrimSpace(string(item))
		if strings.HasPrefix(trimmed, `"`) {
			var path string
			if err := json.Unmarshal(item, &path); err != nil {
				return nil, false
			}
			out = append(out, EvidenceRef{File: path})
			continue
		}
		var obj struct {
			File      string                 `json:"file"`
			Path      string                 `json:"path"`
			URL       string                 `json:"url"`
			Artifact  string                 `json:"artifact"`
			Auth      string                 `json:"auth"`
			Principal string                 `json:"principal"`
			Request   *model.EvidenceRequest `json:"request"`
		}
		if err := json.Unmarshal(item, &obj); err != nil {
			return nil, false
		}
		file := strings.TrimSpace(obj.File)
		if file == "" {
			file = strings.TrimSpace(obj.Path)
		}
		conditions := &model.EvidenceConditions{Auth: obj.Auth, Principal: obj.Principal, Request: obj.Request}
		if conditions.Auth == "" && conditions.Principal == "" && conditions.Request == nil {
			conditions = nil
		}
		out = append(out, EvidenceRef{
			File:       file,
			URL:        strings.TrimSpace(obj.URL),
			Artifact:   strings.TrimSpace(obj.Artifact),
			Conditions: conditions,
		})
	}
	return out, true
}

type Declared struct {
	Facts     []DeclaredFact
	Lines     int
	Bad       int
	Truncated bool
	Warnings  []string
	Infos     []string
	Consumed  int64
}

func declarationKind(kind string) bool {
	return kind == "note" || kind == "playbook" || model.ReviewableKind(kind)
}

func HandoffPath(workDir string) string {
	return filepath.Join(workDir, HandoffDir, HandoffFile)
}

func ReadDeclared(casesRoot, workDir string) (Declared, error) {
	return readDeclared(casesRoot, workDir, 0, true)
}

func ReadDeclaredSince(casesRoot, workDir string) (Declared, error) {
	return readDeclared(casesRoot, workDir, readOffset(workDir), true)
}

func ReadDeclaredFrom(casesRoot, workDir string, start int64) (Declared, error) {
	return readDeclared(casesRoot, workDir, start, false)
}

func Consumed(workDir string) int64 { return readOffset(workDir) }

func CommitDeclared(workDir string, consumed int64) error {
	if workDir == "" {
		return nil
	}
	path := filepath.Join(workDir, HandoffDir, HandoffOffset)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strconv.FormatInt(consumed, 10)), 0o644)
}

func readOffset(workDir string) int64 {
	if workDir == "" {
		return 0
	}
	b, err := os.ReadFile(filepath.Join(workDir, HandoffDir, HandoffOffset))
	if err != nil {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func declarationLineID(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "line:" + hex.EncodeToString(sum[:8])
}

func readDeclared(casesRoot, workDir string, start int64, final bool) (Declared, error) {
	var d Declared
	f, err := os.Open(HandoffPath(workDir))
	if err != nil {
		if os.IsNotExist(err) {
			return d, nil
		}
		return d, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return d, err
	}
	if start > st.Size() {
		start = 0
	}
	if start > 0 {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return d, err
		}
	}
	consumed := start
	d.Consumed = consumed

	seen := map[string]int{}
	superseded := map[string]int{}
	supersededTotal := 0
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		line, n, complete, readErr := readHandoffLine(r)
		if readErr != nil && readErr != io.EOF {
			return d, readErr
		}
		if n == 0 && !complete {
			break
		}
		if !complete && !final {
			break
		}
		text := strings.TrimSpace(string(line))
		if text != "" && len(d.Facts) >= MaxDeclaredFacts {
			d.Truncated = true
			break
		}
		consumed += n
		d.Consumed = consumed
		if text == "" {
			if readErr == io.EOF {
				break
			}
			continue
		}
		d.Lines++

		if len(text) > maxHandoffLine {
			d.Bad++
			d.Warnings = append(d.Warnings, fmt.Sprintf(
				"facts.jsonl 第 %d 行超过 %d 字节，无法解析", d.Lines, maxHandoffLine))
			continue
		}
		var df DeclaredFact
		if err := json.Unmarshal([]byte(text), &df); err != nil {
			d.Bad++
			d.Warnings = append(d.Warnings, fmt.Sprintf(
				"facts.jsonl 第 %d 行无法解析：%v", d.Lines, err))
			continue
		}
		df.Kind = strings.ToLower(strings.TrimSpace(df.Kind))
		df.Title = strings.TrimSpace(df.Title)
		df.SourceRef = strings.TrimSpace(df.SourceRef)
		if df.Title == "" || !declarationKind(df.Kind) {
			d.Bad++
			d.Warnings = append(d.Warnings, fmt.Sprintf(
				"facts.jsonl 第 %d 行的 kind/title 无效（kind=%q），整行无法入账", d.Lines, df.Kind))
			continue
		}
		d.Warnings = append(d.Warnings, declarationLengthWarnings(df)...)
		if scope, reason := model.NormalizeScope(df.AppliesTo); reason != "" {
			d.Bad++
			d.Warnings = append(d.Warnings, fmt.Sprintf(
				"facts.jsonl 第 %d 行的 %s，整行无法入账", d.Lines, reason))
			continue
		} else {
			df.AppliesTo = scope
		}
		if form, reason := model.NormalizeClaimForm(df.ClaimForm); reason != "" {
			d.Bad++
			d.Warnings = append(d.Warnings, fmt.Sprintf(
				"facts.jsonl 第 %d 行的 %s，整行无法入账", d.Lines, reason))
			continue
		} else {
			df.ClaimForm = form
		}
		shapeWarnings, shapeErr := model.ValidateFactShape(df.Kind, df.AppliesTo, df.Title)
		d.Warnings = append(d.Warnings, shapeWarnings...)
		if shapeErr != nil {
			d.Bad++
			d.Warnings = append(d.Warnings, fmt.Sprintf(
				"facts.jsonl 第 %d 行的 %s，整行无法入账", d.Lines, shapeErr.Error()))
			continue
		}
		if df.Kind != "playbook" && len(df.FromFactIDs) > 0 {
			d.Warnings = append(d.Warnings, fmt.Sprintf(
				"事实「%s」的 from_fact_ids 已忽略：事实的推导依据用 premises 显式声明（fact_id + claim_version），意图的 from_fact_ids 语义不变；别把它当已登记的出处",
				clipRunes(df.Title, 80)))
			df.FromFactIDs = nil
		}
		if len(df.Premises) > 0 {
			df.PremisesSet = true
		}
		if df.Kind == "playbook" && (df.PremisesSet || len(df.Premises) > 0) {
			d.Warnings = append(d.Warnings, fmt.Sprintf(
				"打法「%s」不记录 premises，已忽略；打法来源用 from_fact_ids", clipRunes(df.Title, 80)))
			df.Premises, df.PremisesSet = nil, false
		} else if df.PremisesSet {
			if normalized, reason := model.NormalizePremises(df.Premises); reason == "" {
				df.Premises = normalized
			}
		}
		rawConfidence := df.Confidence
		df.Confidence = strings.ToLower(strings.TrimSpace(rawConfidence))
		switch df.Confidence {
		case "", "observed", "inferred":
		default:
			df.Confidence = ""
			d.Warnings = append(d.Warnings, fmt.Sprintf(
				"facts.jsonl 第 %d 行的 confidence %q 不在 observed|inferred 内，已忽略该值，事实本身保留",
				d.Lines, clipRunes(rawConfidence, 40)))
		}
		rawProof := df.Proof
		df.Proof = strings.ToLower(strings.TrimSpace(rawProof))
		switch df.Proof {
		case "", "static", "dynamic":
		default:
			df.Proof = ""
			d.Warnings = append(d.Warnings, fmt.Sprintf(
				"facts.jsonl 第 %d 行的 proof %q 不在 dynamic|static 内，已忽略该值，事实本身保留",
				d.Lines, clipRunes(rawProof, 40)))
		}
		df.Outcome = strings.ToLower(strings.TrimSpace(df.Outcome))
		if df.Outcome != model.PlaybookDeadEnd {
			df.Outcome = model.PlaybookSuccess
		}
		ev, from, conditions, citations, evidenceWarnings, ok := resolveEvidenceRefs(casesRoot, workDir, df.Title, df.EvidenceRaw)
		d.Warnings = append(d.Warnings, evidenceWarnings...)
		if !ok {
			d.Bad++
			if len(evidenceWarnings) == 0 {
				d.Warnings = append(d.Warnings, fmt.Sprintf(
					"事实「%s」的证据列表无法解析，整行已跳过：证据路径必须相对本轮 case 目录且落在项目 cases 目录内",
					clipRunes(df.Title, 80)))
			}
			continue
		}
		df.Evidence = ev
		df.From = from
		df.Conditions = conditions
		df.Refs = citations

		df.Location = fmt.Sprintf(".saker/facts.jsonl#bytes=%d-%d", consumed-n, consumed)
		df.DeclarationID = strings.TrimSpace(df.DeclarationID)
		df.ExecutionContextRef = strings.TrimSpace(df.ExecutionContextRef)
		rawSeverityField := df.Severity
		rawSeverity := strings.TrimSpace(rawSeverityField)
		df.Severity = model.NormalizeSeverity(rawSeverity)
		if rawSeverity != "" && df.Severity == "" {
			df.severitySet = false
			d.Warnings = append(d.Warnings, fmt.Sprintf(
				"事实「%s」的 severity %q 不在 critical|high|medium|low 内，已忽略等级，事实本身保留",
				clipRunes(df.Title, 80), clipRunes(rawSeverity, 40)))
		} else if rawSeverity == "" && rawSeverityField != "" {
			df.severitySet = false
		}
		rawBasis := df.SeverityBasis
		value, ok := model.NormalizeSeverityBasis(rawBasis)
		df.SeverityBasis = value
		if !ok {
			df.severityBasisSet = false
			d.Warnings = append(d.Warnings, fmt.Sprintf(
				"事实「%s」的 severity_basis 超过 %d 字，已忽略该说明，事实与等级本身保留",
				clipRunes(df.Title, 80), model.MaxSeverityBasisRunes))
		} else if strings.TrimSpace(rawBasis) == "" && rawBasis != "" {
			df.severityBasisSet = false
		}
		if df.ObservedAt != nil && df.ObservedAt.IsZero() {
			df.ObservedAt = nil
		}
		if df.EffectiveAt != nil && df.EffectiveAt.IsZero() {
			df.EffectiveAt = nil
		}
		if len(df.DeclarationID) > maxDeclarationID || len(df.ExecutionContextRef) > maxExecutionContextRef {
			d.Bad++
			d.Warnings = append(d.Warnings, fmt.Sprintf(
				"事实「%s」的 declaration_id 或 execution_context_ref 过长（上限 %d/%d 字符），整行已跳过",
				clipRunes(df.Title, 80), maxDeclarationID, maxExecutionContextRef))
			continue
		}
		if df.DeclarationID == "" {
			df.DeclarationID = declarationLineID(text)
		}
		identity := "decl\x00" + df.DeclarationID
		if df.SourceRef != "" {
			identity = "ref\x00" + df.SourceRef
		}
		if idx, repeated := seen[identity]; repeated {
			df = carryOmittedDeclarationFields(df, d.Facts[idx])
			df.Offset = consumed - n
			d.Facts[idx] = df
			superseded[df.DeclarationID]++
			supersededTotal++
			if readErr == io.EOF {
				break
			}
			continue
		}
		seen[identity] = len(d.Facts)
		df.Offset = consumed - n
		d.Facts = append(d.Facts, df)
		if readErr == io.EOF {
			break
		}
	}
	if supersededTotal > 0 {
		ids := make([]string, 0, len(superseded))
		for id := range superseded {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		parts := make([]string, 0, len(ids))
		for _, id := range ids {
			parts = append(parts, fmt.Sprintf("%s×%d", clipRunes(id, 80), superseded[id]))
		}
		d.Infos = append(d.Infos, fmt.Sprintf(
			"本批有 %d 条同 ID 声明被后一行覆盖（同一观察的更正，非错误）：%s",
			supersededTotal, strings.Join(parts, "、")))
	}
	return d, nil
}

func evidenceDeclared(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed != "" && trimmed != "null"
}

func carryOmittedDeclarationFields(next, previous DeclaredFact) DeclaredFact {
	if !evidenceDeclared(next.EvidenceRaw) {
		next.EvidenceRaw = previous.EvidenceRaw
		next.Evidence = cloneList(previous.Evidence)
		next.From = cloneStringMap(previous.From)
		next.Conditions = cloneConditionsMap(previous.Conditions)
	}
	next.Refs = mergeRefs(previous.Refs, next.Refs)
	if next.ClaimForm == "" {
		next.ClaimForm = previous.ClaimForm
	}
	if next.ObservedAt == nil {
		next.ObservedAt = cloneTime(previous.ObservedAt)
	}
	if next.EffectiveAt == nil {
		next.EffectiveAt = cloneTime(previous.EffectiveAt)
	}
	if !next.severitySet && next.Severity == "" {
		next.Severity = previous.Severity
		next.severitySet = previous.severitySet
	}
	if !next.severityBasisSet && next.SeverityBasis == "" {
		next.SeverityBasis = previous.SeverityBasis
		next.severityBasisSet = previous.severityBasisSet
	}
	if next.Confidence == "" {
		next.Confidence = previous.Confidence
	}
	if next.Proof == "" {
		next.Proof = previous.Proof
	}
	if next.SourceRef == "" {
		next.SourceRef = previous.SourceRef
	}
	if !next.PremisesSet {
		next.Premises = cloneList(previous.Premises)
		next.PremisesSet = previous.PremisesSet
	}
	return next
}

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneConditionsMap(in map[string]*model.EvidenceConditions) map[string]*model.EvidenceConditions {
	if in == nil {
		return nil
	}
	out := make(map[string]*model.EvidenceConditions, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

const (
	maxDeclarationID       = 200
	maxExecutionContextRef = 300
)

const maxHandoffLine = 1 << 20

func readHandoffLine(r *bufio.Reader) (line []byte, n int64, complete bool, err error) {
	for {
		chunk, readErr := r.ReadSlice('\n')
		n += int64(len(chunk))
		if len(line) < maxHandoffLine {
			room := maxHandoffLine - len(line)
			if len(chunk) > room {
				line = append(line, chunk[:room]...)
			} else {
				line = append(line, chunk...)
			}
		}
		switch readErr {
		case nil:
			return line, n, true, nil
		case bufio.ErrBufferFull:
			continue
		default:
			return line, n, false, readErr
		}
	}
}

const evidenceOutOfBoundsWarning = "路径越界，必须相对本轮 case 目录且落在项目 cases 目录内"

func resolveEvidenceRefs(casesRoot, workDir, title string, raw json.RawMessage) ([]string, map[string]string, map[string]*model.EvidenceConditions, []model.Ref, []string, bool) {
	refs, ok := parseEvidenceRefs(raw)
	if !ok {
		return nil, nil, nil, nil, nil, false
	}
	out := make([]string, 0, len(refs))
	var from map[string]string
	var conditions map[string]*model.EvidenceConditions
	var citations []model.Ref
	var warnings []string
	seen := map[string]bool{}
	warned := map[string]bool{}
	add := func(scheme, locator string) {
		locator = strings.TrimSpace(locator)
		if locator == "" {
			return
		}
		key := scheme + "\x00" + locator
		if seen[key] {
			return
		}
		seen[key] = true
		citations = append(citations, model.Ref{Scheme: scheme, Locator: locator})
	}
	warn := func(reason, path string) {
		path = clipRunes(strings.TrimSpace(path), 120)
		if warned[path] {
			return
		}
		warned[path] = true
		warnings = append(warnings, fmt.Sprintf(
			"事实「%s」的证据「%s」无法登记：%s", clipRunes(title, 80), path, reason))
	}

	for _, ref := range refs {
		if ref.File == "" && ref.Artifact != "" {
			if file, err := artifact.Materialize(casesRoot, workDir, ref.Artifact); err == nil {
				ref.File = file
			} else if !os.IsNotExist(err) {
				warn("原生结果无法取回："+err.Error(), ref.Artifact)
			}
		}
		if ref.File == "" {
			if ref.URL == "" && ref.Artifact == "" {
				return nil, nil, nil, nil, nil, false
			}
			if ref.URL != "" {
				add(model.RefURL, ref.URL)
			}
			if ref.Artifact != "" {
				add(model.RefArtifact, ref.Artifact)
			}
			continue
		}
		rel, state := resolveEvidence(casesRoot, workDir, ref.File)
		switch state {
		case evidenceInvalid:
			warn(evidenceOutOfBoundsWarning, ref.File)
			return nil, nil, nil, nil, warnings, false
		case evidenceMissing:
			reason := "文件不存在（已作为引用保留）"
			if near := missingEvidenceHint(workDir, rel); near != "" {
				reason += "；最接近的现有文件是「" + near + "」"
			}
			warn(reason, ref.File)
			add(model.RefFile, rel)
			if source, loc := ref.source(); source != "" {
				add(source, loc)
			}
		default:
			out = append(out, rel)
			if source, loc := ref.source(); source != "" {
				if from == nil {
					from = make(map[string]string, len(refs))
				}
				from[rel] = source + ":" + loc
			}
			if ref.Conditions != nil {
				normalized, reason := model.NormalizeConditions(ref.Conditions)
				if reason != "" {
					warnings = append(warnings, fmt.Sprintf("证据「%s」：%s", clipRunes(ref.File, 120), reason))
				}
				if normalized != nil {
					if conditions == nil {
						conditions = make(map[string]*model.EvidenceConditions, len(refs))
					}
					conditions[rel] = normalized
				}
			}
		}
	}
	return out, from, conditions, citations, warnings, true
}

func (r EvidenceRef) source() (string, string) {
	if r.URL != "" {
		return model.RefURL, r.URL
	}
	if r.Artifact != "" {
		return model.RefArtifact, r.Artifact
	}
	return "", ""
}

type evidenceState int

const (
	evidenceOK evidenceState = iota
	evidenceMissing
	evidenceInvalid
)

func resolveEvidence(casesRoot, workDir, name string) (string, evidenceState) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", evidenceInvalid
	}
	native := filepath.FromSlash(strings.ReplaceAll(name, "\\", "/"))
	if filepath.IsAbs(native) {
		return "", evidenceInvalid
	}
	abs := filepath.Join(workDir, native)
	if rel, err := filepath.Rel(casesRoot, abs); err == nil {
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) > 0 && (parts[0] == ".access" || parts[0] == ".native") {
			return "", evidenceInvalid
		}
		if len(parts) > 3 && parts[1] == ".saker" && parts[2] == "access" {
			return "", evidenceInvalid
		}
	}
	if !insideCasesTree(casesRoot, abs) {
		return "", evidenceInvalid
	}
	rel, err := filepath.Rel(workDir, abs)
	if err != nil || filepath.IsAbs(rel) {
		return "", evidenceInvalid
	}
	clean := filepath.ToSlash(rel)
	st, err := os.Stat(abs)
	if err != nil || st.IsDir() {
		return clean, evidenceMissing
	}
	return clean, evidenceOK
}

func insideCasesTree(casesRoot, abs string) bool {
	if casesRoot == "" {
		return false
	}
	rel, err := filepath.Rel(casesRoot, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return strings.ContainsRune(rel, filepath.Separator)
}

const (
	maxEvidenceHintCandidates = 512
	maxEvidenceHintDistance   = 2
)

func missingEvidenceHint(workDir, rel string) string {
	native := filepath.FromSlash(rel)
	dir, want := filepath.Dir(native), filepath.Base(native)
	entries, err := os.ReadDir(filepath.Join(workDir, dir))
	if err != nil {
		return ""
	}
	wantRunes := []rune(strings.ToLower(want))
	if len(wantRunes) < 4 {
		return ""
	}
	best, bestDist, tied := "", -1, false
	seen := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		seen++
		if seen > maxEvidenceHintCandidates {
			break
		}
		name := e.Name()
		if !strings.EqualFold(filepath.Ext(name), filepath.Ext(want)) {
			continue
		}
		got := []rune(strings.ToLower(name))
		if common := commonPrefixRunes(got, wantRunes); common < 4 || common*5 < len(wantRunes)*3 {
			continue
		}
		switch d := runeDistance(got, wantRunes); {
		case bestDist < 0 || d < bestDist:
			best, bestDist, tied = name, d, false
		case d == bestDist:
			tied = true
		}
	}
	if best == "" || tied || bestDist > maxEvidenceHintDistance {
		return ""
	}
	if dir == "." {
		return best
	}
	return filepath.ToSlash(filepath.Join(dir, best))
}

func commonPrefixRunes(a, b []rune) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

func runeDistance(a, b []rune) int {
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			curr[j] = min(prev[j]+1, curr[j-1]+1, prev[j-1]+cost)
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}
