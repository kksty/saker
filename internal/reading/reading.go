package reading

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const SchemaVersion = 1

type View string

const (
	ViewOriginals View = "originals"
	ViewJudgments View = "judgments"
)

func (v View) Valid() bool { return v == ViewOriginals || v == ViewJudgments }

type Category string

const (
	CategoryTask          Category = "task"
	CategoryConstraints   Category = "constraints"
	CategoryAuthorization Category = "authorization"
	CategoryIntent        Category = "intent"
	CategoryOriginal      Category = "original"
	CategoryJudgment      Category = "judgment"
	CategoryCorrection    Category = "correction"
)

func (c Category) Valid() bool {
	switch c {
	case CategoryTask, CategoryConstraints, CategoryAuthorization, CategoryIntent, CategoryOriginal, CategoryJudgment, CategoryCorrection:
		return true
	}
	return false
}

const (
	StateVisible       = "visible"
	StateMissing       = "missing"
	StateUnavailable   = "unavailable"
	StateWithdrawn     = "withdrawn"
	StateSuperseded    = "superseded"
	StateNotApplicable = "not_applicable"
)

const (
	JudgmentFirst  = "first"
	JudgmentRevise = "revise"
)

const (
	FirstJudgmentUnknown = "unknown"
	FirstJudgmentSaved   = "saved"
)

const (
	ShownStateShown         = "shown"
	ShownStateNotShown      = "not_shown_in_session"
	ShownStateUnknown       = "unknown"
	ShownStateNotApplicable = "not_applicable"
)

const (
	DeliveryStateRecorded    = "recorded"
	DeliveryStateUnavailable = "unavailable"
	DeliveryStateError       = "error"
)

const (
	BodyShownUnknown     = "unknown"
	PriorDisplaysUnknown = "unknown"
	BlindReadNotClaimed  = "not_claimed"
)

const (
	sharedOriginalNote       = "共同原件只列一次；引用次数只表示有多少条记录引用它，不代表可信度、票数或正确性，不能按引用次数换算可信度。按证据 ID 或内容摘要归并：摘要相同只提示内容可能重复，不能证明采集独立；摘要不同也可能是同一原件不同节选，来源关系未知。"
	inspectNote              = "共享原件按证据身份（登记摘要优先，其次 URI）去重；各方判断分别保留，不合并、不按引用次数换算可信度。"
	blindReadNote            = "先看原件/查看已有判断只改变本入口的展示；平台无法让已看过结论的会话忘掉，也不能保证模型思考彼此独立。未观测到的首次展示或首次判断保持未知，不能声称完成盲读。"
	priorDisplaysNote        = "本记录只覆盖启动后的展示；会话启动前是否看过结论或原件未观测，标为未知，不推断为没有看过。"
	priorDisplaysMissingNote = "恢复的会话缺少历史：此前展示过什么标为未知，不推断为未展示，也不能声称完成盲读。"
	firstJudgmentNote        = "尚未观测到首次判断；标为未知，不推断为没有判断。"
	displayChannelsNote      = "会话标题、历史消息、文件名、模型已有上下文等其他渠道未覆盖；本记录不能证明完成盲读。"
	deliveryBodyNote         = "IOA 记录可核对投递与收件人；正文是否已展示给模型或已理解标为未知。"
	deliveriesNote           = "未接入或无法读取 IOA 原生消息；定向消息投递情况标为未知。"
	defaultNote              = "选择与实际展示分开记录；更正与定向消息不因阅读偏好隐藏或延迟；平台无法让已看过结论的会话忘掉。"
)

var (
	ErrSessionNotFound   = errors.New("阅读记录不存在")
	ErrViewInvalid       = errors.New("阅读视图只能是 originals（先看原件）或 judgments（查看已有判断）")
	ErrMaterialNotFound  = errors.New("材料不存在于本次阅读记录")
	ErrJudgmentEmpty     = errors.New("判断正文不能为空")
	ErrJudgmentExists    = errors.New("已有首次判断；改变判断请使用 revise，保留原文与改判理由")
	ErrJudgmentMissing   = errors.New("还没有可改判的首次判断；请先保存首次判断")
	ErrReasonRequired    = errors.New("改判必须填写改判理由")
	ErrJudgmentUnchanged = errors.New("改判正文与当前判断相同；如只是补充理由，请在新的判断正文中说明")
)

var sessionIDPattern = regexp.MustCompile(`^rd_[a-z0-9]{8,32}$`)

func ValidID(id string) bool { return sessionIDPattern.MatchString(strings.TrimSpace(id)) }

func NewID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("rd_%016x", time.Now().UnixNano())
	}
	return "rd_" + hex.EncodeToString(buf)
}

type Material struct {
	ID         string     `json:"id"`
	Key        string     `json:"key,omitempty"`
	Category   Category   `json:"category"`
	Title      string     `json:"title"`
	Source     string     `json:"source"`
	Version    string     `json:"version"`
	Order      int        `json:"order"`
	Text       string     `json:"text,omitempty"`
	State      string     `json:"state"`
	StateNote  string     `json:"state_note,omitempty"`
	Author     string     `json:"author,omitempty"`
	At         *time.Time `json:"at,omitempty"`
	CitedBy    []string   `json:"cited_by,omitempty"`
	CitedFacts []string   `json:"cited_facts,omitempty"`
	FactID     string     `json:"fact_id,omitempty"`
	EvidenceID string     `json:"evidence_id,omitempty"`
	Digest     string     `json:"digest,omitempty"`
	OriginURI  string     `json:"origin_uri,omitempty"`
	Verified   bool       `json:"verified,omitempty"`
	Truncated  bool       `json:"truncated,omitempty"`
}

type WatchedFact struct {
	FactID       string `json:"fact_id"`
	Title        string `json:"title,omitempty"`
	ClaimVersion uint64 `json:"claim_version"`
	Withdrawn    bool   `json:"withdrawn,omitempty"`
	Missing      bool   `json:"missing,omitempty"`
	MaterialID   string `json:"material_id,omitempty"`
}

type LiveFact struct {
	ID           string
	Title        string
	Summary      string
	Doc          string
	Source       string
	Author       string
	ClaimVersion uint64
	Withdrawn    bool
	Missing      bool
	CreatedAt    time.Time
}

func FactText(summary, doc string) string {
	text := strings.TrimSpace(summary)
	if doc := strings.TrimSpace(doc); doc != "" && doc != text {
		if text != "" {
			text += "\n\n" + doc
		} else {
			text = doc
		}
	}
	return text
}

type Selection struct {
	Seq         int       `json:"seq"`
	Kind        string    `json:"kind"`
	View        View      `json:"view,omitempty"`
	MaterialIDs []string  `json:"material_ids,omitempty"`
	At          time.Time `json:"at"`
}

type Display struct {
	Seq        int       `json:"seq"`
	MaterialID string    `json:"material_id"`
	Title      string    `json:"title,omitempty"`
	Category   Category  `json:"category"`
	Version    string    `json:"version"`
	Order      int       `json:"order"`
	ShownAt    time.Time `json:"shown_at"`
	Trigger    string    `json:"trigger"`
}

type Citation struct {
	MaterialID string   `json:"material_id"`
	Category   Category `json:"category"`
	Version    string   `json:"version"`
	Order      int      `json:"order"`
	Source     string   `json:"source"`
}

type Judgment struct {
	ID            string     `json:"id"`
	Author        string     `json:"author"`
	Kind          string     `json:"kind"`
	Text          string     `json:"text"`
	Reason        string     `json:"reason,omitempty"`
	Supersedes    string     `json:"supersedes,omitempty"`
	BasedOn       []string   `json:"based_on,omitempty"`
	Citations     []Citation `json:"citations"`
	CitationsNote string     `json:"citations_note,omitempty"`
	SavedAt       time.Time  `json:"saved_at"`
}

type JudgmentInput struct {
	Text    string
	Reason  string
	BasedOn []string
	Author  string
}

type RevisionInput struct {
	Text    string
	Reason  string
	BasedOn []string
	Author  string
}

type Delivery struct {
	Order        int       `json:"order"`
	IOAMessageID string    `json:"ioa_message_id,omitempty"`
	MessageID    string    `json:"message_id"`
	EventID      string    `json:"event_id,omitempty"`
	From         string    `json:"from,omitempty"`
	To           string    `json:"to,omitempty"`
	Kind         string    `json:"kind,omitempty"`
	ContentType  string    `json:"content_type,omitempty"`
	SentAt       string    `json:"sent_at,omitempty"`
	FirstSeenAt  time.Time `json:"first_seen_at"`
	Text         string    `json:"text,omitempty"`
	Receipt      string    `json:"receipt"`
	BodyShown    string    `json:"body_shown"`
	Note         string    `json:"note,omitempty"`
}

func (d Delivery) Key() string {
	for _, v := range []string{d.MessageID, d.EventID, d.IOAMessageID} {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

type Session struct {
	SchemaVersion  int           `json:"schema_version"`
	ID             string        `json:"id"`
	Reader         string        `json:"reader"`
	Recipient      string        `json:"recipient,omitempty"`
	IntentID       string        `json:"intent_id,omitempty"`
	FactIDs        []string      `json:"fact_ids,omitempty"`
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
	View           View          `json:"view,omitempty"`
	Materials      []Material    `json:"materials"`
	Watched        []WatchedFact `json:"watched,omitempty"`
	Expanded       []string      `json:"expanded,omitempty"`
	Selections     []Selection   `json:"selections"`
	Displays       []Display     `json:"displays"`
	Judgments      []Judgment    `json:"judgments"`
	Deliveries     []Delivery    `json:"deliveries"`
	DeliveryState  string        `json:"delivery_state,omitempty"`
	DeliveryNote   string        `json:"delivery_note,omitempty"`
	HistoryMissing bool          `json:"history_missing,omitempty"`
	HistoryNote    string        `json:"history_note,omitempty"`
	Notes          []string      `json:"notes,omitempty"`
}

type StartSpec struct {
	Reader        string
	Recipient     string
	IntentID      string
	FactIDs       []string
	Materials     []Material
	Watched       []WatchedFact
	Deliveries    []Delivery
	DeliveryState string
	DeliveryNote  string
	Resume        bool
	HistoryNote   string
	View          View
	Notes         []string
}

type MaterialView struct {
	Material
	ShownState   string     `json:"shown_state"`
	FirstShownAt *time.Time `json:"first_shown_at,omitempty"`
	ShownOrder   int        `json:"shown_order,omitempty"`
}

type JudgmentGroup struct {
	Author    string         `json:"author"`
	Judgments []MaterialView `json:"judgments"`
}

type SharedOriginal struct {
	MaterialID    string   `json:"material_id"`
	Source        string   `json:"source"`
	Version       string   `json:"version"`
	CitedBy       []string `json:"cited_by"`
	CitedFacts    []string `json:"cited_facts"`
	CitationCount int      `json:"citation_count"`
	CitationNote  string   `json:"citation_note"`
}

type Unknown struct {
	Key  string `json:"key"`
	Note string `json:"note"`
}

type BlindRead struct {
	Claimed bool   `json:"claimed"`
	State   string `json:"state"`
	Note    string `json:"note"`
}

type SessionMeta struct {
	SchemaVersion  int       `json:"schema_version"`
	ID             string    `json:"id"`
	Reader         string    `json:"reader"`
	Recipient      string    `json:"recipient,omitempty"`
	IntentID       string    `json:"intent_id,omitempty"`
	FactIDs        []string  `json:"fact_ids,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	View           View      `json:"view,omitempty"`
	HistoryMissing bool      `json:"history_missing"`
	HistoryNote    string    `json:"history_note,omitempty"`
	Notes          []string  `json:"notes,omitempty"`
}

type SessionResponse struct {
	SchemaVersion         int              `json:"schema_version"`
	Session               SessionMeta      `json:"session"`
	View                  View             `json:"view"`
	Materials             []MaterialView   `json:"materials"`
	DeferredJudgmentCount int              `json:"deferred_judgment_count"`
	JudgmentGroups        []JudgmentGroup  `json:"judgment_groups"`
	SharedOriginals       []SharedOriginal `json:"shared_originals"`
	SavedJudgments        []Judgment       `json:"saved_judgments"`
	FirstJudgmentState    string           `json:"first_judgment_state"`
	CurrentJudgment       *Judgment        `json:"current_judgment,omitempty"`
	Selections            []Selection      `json:"selections"`
	Displays              []Display        `json:"displays"`
	Deliveries            []Delivery       `json:"deliveries"`
	DeliveryState         string           `json:"delivery_state,omitempty"`
	DeliveryNote          string           `json:"delivery_note,omitempty"`
	PriorDisplays         string           `json:"prior_displays"`
	BlindRead             BlindRead        `json:"blind_read"`
	Unknowns              []Unknown        `json:"unknowns"`
}

type BundleInspection struct {
	Materials       []MaterialView   `json:"materials"`
	JudgmentGroups  []JudgmentGroup  `json:"judgment_groups"`
	SharedOriginals []SharedOriginal `json:"shared_originals"`
	Note            string           `json:"note"`
}

func NewSession(id string, spec StartSpec, now time.Time) Session {
	s := Session{
		SchemaVersion:  SchemaVersion,
		ID:             id,
		Reader:         strings.TrimSpace(spec.Reader),
		Recipient:      strings.TrimSpace(spec.Recipient),
		IntentID:       strings.TrimSpace(spec.IntentID),
		FactIDs:        normalizeStrings(spec.FactIDs),
		CreatedAt:      now,
		UpdatedAt:      now,
		Materials:      normalizeMaterials(spec.Materials),
		Watched:        append([]WatchedFact(nil), spec.Watched...),
		Selections:     []Selection{},
		Displays:       []Display{},
		Judgments:      []Judgment{},
		Deliveries:     []Delivery{},
		DeliveryState:  spec.DeliveryState,
		DeliveryNote:   spec.DeliveryNote,
		HistoryMissing: spec.Resume,
		HistoryNote:    strings.TrimSpace(spec.HistoryNote),
		Notes:          append([]string(nil), spec.Notes...),
	}
	if s.HistoryMissing && s.HistoryNote == "" {
		s.HistoryNote = priorDisplaysMissingNote
	}
	s.MergeDeliveries(spec.Deliveries, spec.DeliveryState, spec.DeliveryNote, now)
	if spec.View != "" {
		_ = s.Reveal(spec.View, nil, now)
	}
	return s
}

func normalizeMaterials(in []Material) []Material {
	out := make([]Material, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, m := range in {
		m.ID = strings.TrimSpace(m.ID)
		if m.ID == "" || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		if m.Key == "" {
			m.Key = m.ID
		}
		if m.State == "" {
			m.State = StateVisible
		}
		if m.Order == 0 {
			m.Order = (len(out) + 1) * 10
		}
		out = append(out, m)
	}
	return out
}

func normalizeStrings(in []string) []string {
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

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func timePtr(t time.Time) *time.Time {
	v := t
	return &v
}

func (s *Session) hasMaterial(id string) bool { return s.materialIndex(id) >= 0 }

func (s *Session) materialIndex(id string) int {
	for i := range s.Materials {
		if s.Materials[i].ID == id {
			return i
		}
	}
	return -1
}

func (s *Session) nextOrder() int {
	max := 0
	for i := range s.Materials {
		if s.Materials[i].Order > max {
			max = s.Materials[i].Order
		}
	}
	return max + 10
}

func (s *Session) Reveal(view View, materialIDs []string, now time.Time) error {
	ids := normalizeStrings(materialIDs)
	if view != "" && !view.Valid() {
		return ErrViewInvalid
	}
	if view == "" && len(ids) == 0 {
		return ErrViewInvalid
	}
	for _, id := range ids {
		if !s.hasMaterial(id) {
			return fmt.Errorf("%w：%s", ErrMaterialNotFound, id)
		}
	}
	if view != "" {
		s.View = view
		s.Selections = append(s.Selections, Selection{Seq: len(s.Selections) + 1, Kind: "view", View: view, At: now})
	}
	if len(ids) > 0 {
		for _, id := range ids {
			if !containsString(s.Expanded, id) {
				s.Expanded = append(s.Expanded, id)
			}
		}
		s.Selections = append(s.Selections, Selection{Seq: len(s.Selections) + 1, Kind: "expand", View: s.View, MaterialIDs: ids, At: now})
	}
	trigger := "reveal"
	if view == "" {
		trigger = "expand"
	}
	s.recordVisible(now, trigger)
	s.UpdatedAt = now
	return nil
}

func (s *Session) RecordVisible(now time.Time, trigger string) []Display {
	if strings.TrimSpace(trigger) == "" {
		trigger = "refresh"
	}
	return s.recordVisible(now, trigger)
}

func (s *Session) recordVisible(now time.Time, trigger string) []Display {
	if s.View == "" {
		return nil
	}
	shown := make(map[string]bool, len(s.Displays))
	for _, d := range s.Displays {
		shown[d.MaterialID] = true
	}
	added := []Display{}
	for _, m := range s.visibleMaterials() {
		if shown[m.ID] {
			continue
		}
		d := Display{Seq: len(s.Displays) + 1, MaterialID: m.ID, Title: m.Title, Category: m.Category, Version: m.Version, Order: m.Order, ShownAt: now, Trigger: trigger}
		s.Displays = append(s.Displays, d)
		shown[m.ID] = true
		added = append(added, d)
	}
	if len(added) > 0 {
		s.UpdatedAt = now
	}
	return added
}

func (s *Session) visibleMaterials() []Material {
	if s.View == "" || !s.View.Valid() {
		return []Material{}
	}
	shown := make(map[string]bool, len(s.Displays))
	for _, d := range s.Displays {
		shown[d.MaterialID] = true
	}
	expanded := make(map[string]bool, len(s.Expanded))
	for _, id := range s.Expanded {
		expanded[id] = true
	}
	out := make([]Material, 0, len(s.Materials))
	for _, m := range s.Materials {
		if m.Category == CategoryJudgment && s.View == ViewOriginals && !shown[m.ID] && !expanded[m.ID] {
			continue
		}
		out = append(out, m)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if s.View == ViewJudgments {
			if rankI, rankJ := readingViewRank(out[i].Category), readingViewRank(out[j].Category); rankI != rankJ {
				return rankI < rankJ
			}
		}
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func readingViewRank(category Category) int {
	switch category {
	case CategoryTask, CategoryConstraints, CategoryAuthorization, CategoryIntent:
		return 0
	case CategoryJudgment:
		return 1
	case CategoryOriginal:
		return 2
	case CategoryCorrection:
		return 3
	default:
		return 2
	}
}

func (s *Session) citations(ids []string) ([]Citation, string, error) {
	ids = normalizeStrings(ids)
	out := make([]Citation, 0, len(ids))
	for _, id := range ids {
		idx := s.materialIndex(id)
		if idx < 0 {
			return nil, "", fmt.Errorf("%w：%s", ErrMaterialNotFound, id)
		}
		m := s.Materials[idx]
		out = append(out, Citation{MaterialID: m.ID, Category: m.Category, Version: m.Version, Order: m.Order, Source: m.Source})
	}
	if len(out) == 0 {
		return out, "未注明引用材料；判断只作作者当时的记录，不代表已核对原件。", nil
	}
	return out, "", nil
}

func (s *Session) RecordJudgment(in JudgmentInput, now time.Time) (Judgment, error) {
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return Judgment{}, ErrJudgmentEmpty
	}
	if len(s.Judgments) > 0 {
		return Judgment{}, ErrJudgmentExists
	}
	citations, note, err := s.citations(in.BasedOn)
	if err != nil {
		return Judgment{}, err
	}
	j := Judgment{
		ID:            fmt.Sprintf("rj_%d", len(s.Judgments)+1),
		Author:        s.judgmentAuthor(in.Author),
		Kind:          JudgmentFirst,
		Text:          text,
		Reason:        strings.TrimSpace(in.Reason),
		BasedOn:       normalizeStrings(in.BasedOn),
		Citations:     citations,
		CitationsNote: note,
		SavedAt:       now,
	}
	s.Judgments = append(s.Judgments, j)
	s.UpdatedAt = now
	return j, nil
}

func (s *Session) Revise(in RevisionInput, now time.Time) (Judgment, error) {
	if len(s.Judgments) == 0 {
		return Judgment{}, ErrJudgmentMissing
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return Judgment{}, ErrJudgmentEmpty
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		return Judgment{}, ErrReasonRequired
	}
	current := s.Judgments[len(s.Judgments)-1]
	if text == current.Text {
		return Judgment{}, ErrJudgmentUnchanged
	}
	citations, note, err := s.citations(in.BasedOn)
	if err != nil {
		return Judgment{}, err
	}
	j := Judgment{
		ID:            fmt.Sprintf("rj_%d", len(s.Judgments)+1),
		Author:        s.judgmentAuthor(in.Author),
		Kind:          JudgmentRevise,
		Text:          text,
		Reason:        reason,
		Supersedes:    current.ID,
		BasedOn:       normalizeStrings(in.BasedOn),
		Citations:     citations,
		CitationsNote: note,
		SavedAt:       now,
	}
	if len(j.BasedOn) == 0 {
		j.CitationsNote = "未注明本次改判引用的材料；原判断及其引用保留在原文中。"
	}
	s.Judgments = append(s.Judgments, j)
	s.UpdatedAt = now
	return j, nil
}

func (s *Session) judgmentAuthor(explicit string) string {
	if v := strings.TrimSpace(explicit); v != "" {
		return v
	}
	if v := strings.TrimSpace(s.Reader); v != "" {
		return v
	}
	return "未记录"
}

func (s *Session) ApplyLiveFacts(live []LiveFact, now time.Time) []Material {
	if len(s.Watched) == 0 {
		return nil
	}
	byID := make(map[string]LiveFact, len(live))
	for _, lf := range live {
		byID[lf.ID] = lf
	}
	added := []Material{}
	for i := range s.Watched {
		w := &s.Watched[i]
		lf, ok := byID[w.FactID]
		if !ok {
			lf = LiveFact{ID: w.FactID, Missing: true}
		}
		if lf.Missing {
			if w.Missing {
				continue
			}
		} else if lf.ClaimVersion == w.ClaimVersion && lf.Withdrawn == w.Withdrawn {
			continue
		}
		withdrawn := lf.Withdrawn || lf.Missing
		oldID := w.MaterialID
		if idx := s.materialIndex(oldID); idx >= 0 {
			old := &s.Materials[idx]
			if old.Category == CategoryJudgment && old.State != StateSuperseded && old.State != StateWithdrawn {
				if withdrawn {
					old.State = StateWithdrawn
					old.StateNote = "事实已撤回或不可核对；旧版本正文与先前展示记录保留在历史中，不再作为当前判断。"
				} else {
					old.State = StateSuperseded
					old.StateNote = fmt.Sprintf("已被 claim v%d 取代；旧版本正文与先前展示记录保留，仅作历史。", lf.ClaimVersion)
				}
			}
		}
		title := strings.TrimSpace(lf.Title)
		if title == "" {
			title = w.Title
		}
		source := strings.TrimSpace(lf.Source)
		if source == "" {
			source = "fact:" + w.FactID
		}
		versionKey, versionLabel := "withdrawn", "withdrawn"
		state, stateNote, text := StateWithdrawn, "事实已撤回：当前不再展示该版本正文；之前的版本与展示记录仍保留在历史中。", ""
		switch {
		case lf.Missing:
			versionKey, versionLabel = "missing", "missing"
			state, stateNote = StateMissing, "事实已不在账本中：当前无法核对；之前的版本与展示记录仍保留在历史中。"
		case lf.Withdrawn:
		default:
			versionKey, versionLabel = fmt.Sprintf("v%d", lf.ClaimVersion), fmt.Sprintf("claim v%d", lf.ClaimVersion)
			state, stateNote, text = StateVisible, "事实已更正为新版本：旧版本保留在展示历史中；这是本次更正后的当前版本。", FactText(lf.Summary, lf.Doc)
		}
		corrID := fmt.Sprintf("correction:fact:%s@%s", w.FactID, versionKey)
		if !s.hasMaterial(corrID) {
			corr := Material{
				ID: corrID, Key: "correction:fact:" + w.FactID, Category: CategoryCorrection,
				Title: "更正：" + title, Source: source, Version: versionLabel, Order: s.nextOrder(),
				Text: text, State: state, StateNote: stateNote, Author: lf.Author, At: timePtr(now), FactID: w.FactID,
			}
			s.Materials = append(s.Materials, corr)
			added = append(added, corr)
		}
		if !withdrawn {
			jmID := fmt.Sprintf("judgment:fact:%s@v%d", w.FactID, lf.ClaimVersion)
			if !s.hasMaterial(jmID) {
				at := lf.CreatedAt
				if at.IsZero() {
					at = now
				}
				jm := Material{
					ID: jmID, Key: "judgment:fact:" + w.FactID, Category: CategoryJudgment,
					Title: title, Source: source, Version: versionLabel, Order: s.nextOrder(),
					Text: text, State: StateVisible, Author: lf.Author, At: timePtr(at), FactID: w.FactID,
				}
				s.Materials = append(s.Materials, jm)
				added = append(added, jm)
				w.MaterialID = jm.ID
			} else {
				w.MaterialID = jmID
			}
		} else {
			w.MaterialID = oldID
		}
		w.ClaimVersion = lf.ClaimVersion
		w.Withdrawn = withdrawn
		w.Missing = lf.Missing
		w.Title = title
	}
	if len(added) > 0 {
		s.UpdatedAt = now
	}
	return added
}

func (s *Session) MergeDeliveries(incoming []Delivery, state, note string, now time.Time) []Delivery {
	if state != "" {
		s.DeliveryState = state
	}
	if note != "" {
		s.DeliveryNote = note
	}
	seen := make(map[string]bool, len(s.Deliveries))
	for _, d := range s.Deliveries {
		if key := d.Key(); key != "" {
			seen[key] = true
		}
	}
	added := []Delivery{}
	for _, d := range incoming {
		key := d.Key()
		if key == "" || seen[key] {
			continue
		}
		d.Order = len(s.Deliveries) + 1
		if d.FirstSeenAt.IsZero() {
			d.FirstSeenAt = now
		}
		if d.BodyShown == "" {
			d.BodyShown = BodyShownUnknown
		}
		if d.Receipt == "" {
			d.Receipt = "未记录"
		}
		if d.Note == "" {
			d.Note = "IOA 有投递记录；不能证明正文已展示给模型或已理解。"
		}
		s.Deliveries = append(s.Deliveries, d)
		seen[key] = true
		added = append(added, d)
	}
	if len(added) > 0 {
		s.UpdatedAt = now
	}
	return added
}

func BuildView(s Session, now time.Time) SessionResponse {
	visible := s.visibleMaterials()
	displayed := make(map[string]Display, len(s.Displays))
	for _, d := range s.Displays {
		if _, ok := displayed[d.MaterialID]; !ok {
			displayed[d.MaterialID] = d
		}
	}
	views := make([]MaterialView, 0, len(visible))
	visibleSet := make(map[string]bool, len(visible))
	groups := []JudgmentGroup{}
	groupIdx := map[string]int{}
	for _, m := range visible {
		mv := MaterialView{Material: m}
		if d, ok := displayed[m.ID]; ok {
			mv.ShownState = ShownStateShown
			at := d.ShownAt
			mv.FirstShownAt = &at
			mv.ShownOrder = d.Seq
		} else if s.HistoryMissing {
			mv.ShownState = ShownStateUnknown
		} else {
			mv.ShownState = ShownStateNotShown
		}
		views = append(views, mv)
		visibleSet[m.ID] = true
		if m.Category == CategoryJudgment {
			author := strings.TrimSpace(m.Author)
			if author == "" {
				author = "未记录"
			}
			if idx, ok := groupIdx[author]; ok {
				groups[idx].Judgments = append(groups[idx].Judgments, mv)
			} else {
				groupIdx[author] = len(groups)
				groups = append(groups, JudgmentGroup{Author: author, Judgments: []MaterialView{mv}})
			}
		}
	}
	deferred := 0
	for _, m := range s.Materials {
		if m.Category == CategoryJudgment && !visibleSet[m.ID] {
			deferred++
		}
	}
	firstState := FirstJudgmentUnknown
	var current *Judgment
	if len(s.Judgments) > 0 {
		firstState = FirstJudgmentSaved
		c := s.Judgments[len(s.Judgments)-1]
		current = &c
	}
	meta := SessionMeta{
		SchemaVersion: SchemaVersion, ID: s.ID, Reader: s.Reader, Recipient: s.Recipient,
		IntentID: s.IntentID, FactIDs: append([]string{}, s.FactIDs...),
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt, View: s.View,
		HistoryMissing: s.HistoryMissing, HistoryNote: s.HistoryNote,
		Notes: append(append([]string{}, s.Notes...), defaultNote),
	}
	selections := append([]Selection{}, s.Selections...)
	displays := append([]Display{}, s.Displays...)
	deliveries := append([]Delivery{}, s.Deliveries...)
	judgments := append([]Judgment{}, s.Judgments...)
	return SessionResponse{
		SchemaVersion:         SchemaVersion,
		Session:               meta,
		View:                  s.View,
		Materials:             views,
		DeferredJudgmentCount: deferred,
		JudgmentGroups:        groups,
		SharedOriginals:       sharedOriginals(visible),
		SavedJudgments:        judgments,
		FirstJudgmentState:    firstState,
		CurrentJudgment:       current,
		Selections:            selections,
		Displays:              displays,
		Deliveries:            deliveries,
		DeliveryState:         s.DeliveryState,
		DeliveryNote:          s.DeliveryNote,
		PriorDisplays:         PriorDisplaysUnknown,
		BlindRead:             BlindRead{Claimed: false, State: BlindReadNotClaimed, Note: blindReadNote},
		Unknowns:              buildUnknowns(s),
	}
}

func buildUnknowns(s Session) []Unknown {
	out := []Unknown{}
	if s.HistoryMissing {
		out = append(out, Unknown{Key: "prior_displays", Note: priorDisplaysMissingNote})
	} else {
		out = append(out, Unknown{Key: "prior_displays", Note: priorDisplaysNote})
	}
	if len(s.Judgments) == 0 {
		out = append(out, Unknown{Key: "first_judgment", Note: firstJudgmentNote})
	}
	out = append(out, Unknown{Key: "display_channels", Note: displayChannelsNote})
	switch s.DeliveryState {
	case DeliveryStateRecorded:
		out = append(out, Unknown{Key: "delivery_body_shown", Note: deliveryBodyNote})
	case DeliveryStateUnavailable, DeliveryStateError:
		out = append(out, Unknown{Key: "deliveries", Note: deliveriesNote})
	}
	return out
}

func sharedOriginals(materials []Material) []SharedOriginal {
	out := []SharedOriginal{}
	for _, m := range materials {
		if m.Category != CategoryOriginal {
			continue
		}
		facts := normalizeStrings(m.CitedFacts)
		authors := normalizeStrings(m.CitedBy)
		if len(facts) <= 1 && len(authors) <= 1 {
			continue
		}
		out = append(out, SharedOriginal{
			MaterialID: m.ID, Source: m.Source, Version: m.Version,
			CitedBy: authors, CitedFacts: facts, CitationCount: len(facts), CitationNote: sharedOriginalNote,
		})
	}
	return out
}

func Inspect(materials []Material) BundleInspection {
	sorted := normalizeMaterials(materials)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Order != sorted[j].Order {
			return sorted[i].Order < sorted[j].Order
		}
		return sorted[i].ID < sorted[j].ID
	})
	views := make([]MaterialView, 0, len(sorted))
	groups := []JudgmentGroup{}
	groupIdx := map[string]int{}
	for _, m := range sorted {
		mv := MaterialView{Material: m, ShownState: ShownStateNotApplicable}
		views = append(views, mv)
		if m.Category == CategoryJudgment {
			author := strings.TrimSpace(m.Author)
			if author == "" {
				author = "未记录"
			}
			if idx, ok := groupIdx[author]; ok {
				groups[idx].Judgments = append(groups[idx].Judgments, mv)
			} else {
				groupIdx[author] = len(groups)
				groups = append(groups, JudgmentGroup{Author: author, Judgments: []MaterialView{mv}})
			}
		}
	}
	return BundleInspection{Materials: views, JudgmentGroups: groups, SharedOriginals: sharedOriginals(sorted), Note: inspectNote}
}

type Store struct {
	dir string
	mu  *sync.Mutex
}

var storeLocks sync.Map

func Open(projectDir string) *Store {
	dir := filepath.Join(projectDir, "reading", "sessions")
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	lock, _ := storeLocks.LoadOrStore(dir, &sync.Mutex{})
	return &Store{dir: dir, mu: lock.(*sync.Mutex)}
}

func (st *Store) dirPath() string { return st.dir }

func (st *Store) sessionPath(id string) (string, error) {
	if !ValidID(id) {
		return "", ErrSessionNotFound
	}
	return filepath.Join(st.dirPath(), id+".json"), nil
}

func (st *Store) Start(spec StartSpec, now time.Time) (Session, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	id := NewID()
	for i := 0; i < 8; i++ {
		if _, err := os.Stat(filepath.Join(st.dirPath(), id+".json")); errors.Is(err, os.ErrNotExist) {
			break
		}
		id = NewID()
	}
	s := NewSession(id, spec, now)
	if err := writeSession(st.dirPath(), s); err != nil {
		return Session{}, err
	}
	return s, nil
}

func (st *Store) Get(id string) (Session, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return loadSession(st.dirPath(), id)
}

func (st *Store) Update(id string, now time.Time, fn func(*Session, time.Time) error) (Session, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	s, err := loadSession(st.dirPath(), id)
	if err != nil {
		return Session{}, err
	}
	beforeUpdatedAt := s.UpdatedAt
	probe := s
	probe.UpdatedAt = time.Time{}
	before, err := json.Marshal(probe)
	if err != nil {
		return Session{}, err
	}
	if err := fn(&s, now); err != nil {
		return Session{}, err
	}
	probe = s
	probe.UpdatedAt = time.Time{}
	after, err := json.Marshal(probe)
	if err != nil {
		return Session{}, err
	}
	if bytes.Equal(before, after) {
		s.UpdatedAt = beforeUpdatedAt
		return s, nil
	}
	s.UpdatedAt = now
	if err := writeSession(st.dirPath(), s); err != nil {
		return Session{}, err
	}
	return s, nil
}

func loadSession(dir, id string) (Session, error) {
	if !ValidID(id) {
		return Session{}, ErrSessionNotFound
	}
	raw, err := os.ReadFile(filepath.Join(dir, id+".json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Session{}, ErrSessionNotFound
		}
		return Session{}, err
	}
	var s Session
	if err := json.Unmarshal(raw, &s); err != nil {
		return Session{}, fmt.Errorf("阅读记录 %s 损坏：%w", id, err)
	}
	if s.ID == "" {
		s.ID = id
	}
	if s.SchemaVersion == 0 {
		s.SchemaVersion = SchemaVersion
		s.HistoryMissing = true
		if strings.TrimSpace(s.HistoryNote) == "" {
			s.HistoryNote = priorDisplaysMissingNote
		}
	}
	if s.Materials == nil {
		s.Materials = []Material{}
	}
	if s.Selections == nil {
		s.Selections = []Selection{}
	}
	if s.Displays == nil {
		s.Displays = []Display{}
	}
	if s.Judgments == nil {
		s.Judgments = []Judgment{}
	}
	if s.Deliveries == nil {
		s.Deliveries = []Delivery{}
	}
	if s.Expanded == nil {
		s.Expanded = []string{}
	}
	return s, nil
}

func writeSession(dir string, s Session) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".session-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, filepath.Join(dir, s.ID+".json")); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
