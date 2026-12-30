package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/kksty/saker/internal/access"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/store"
)

type accessUseRequest struct {
	TargetURL string `json:"target_url"`
	Purpose   string `json:"purpose"`
}

type accessUseResponse struct {
	UseID          string          `json:"use_id"`
	AccessID       string          `json:"access_id"`
	SchemaVersion  int             `json:"schema_version"`
	MaterialSHA256 string          `json:"material_sha256"`
	Origin         string          `json:"origin"`
	PathPrefixes   []string        `json:"path_prefixes,omitempty"`
	TargetOrigin   string          `json:"target_origin,omitempty"`
	TargetPath     string          `json:"target_path,omitempty"`
	Headers        []access.Header `json:"headers"`
	At             time.Time       `json:"at"`
}

func (s *Server) useAccess(w http.ResponseWriter, r *http.Request) {
	id, ok := identityOf(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "缺少本轮协作身份")
		return
	}
	var req accessUseRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "取用请求 JSON 无效")
		return
	}
	req.TargetURL = strings.TrimSpace(req.TargetURL)
	req.Purpose = strings.TrimSpace(req.Purpose)
	if req.TargetURL == "" || len(req.TargetURL) > 4096 {
		writeErr(w, http.StatusBadRequest, "取用凭据必须填写 target_url")
		return
	}
	if len([]rune(req.Purpose)) > 500 {
		writeErr(w, http.StatusBadRequest, "取用目的不超过 500 字")
		return
	}
	purpose := s.accessAuditPurpose(req.Purpose)
	s.accessMu.Lock()
	defer s.accessMu.Unlock()
	entry, err := access.Get(s.CaseRoot, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "登录材料不可用")
		return
	}
	if entry.Kind != access.HeadersKind {
		s.denyAccessUse(&entry, id, "", "", purpose, "材料类型不是 headers")
		writeErr(w, http.StatusBadRequest, "只有 headers 类型的凭据可通过 /use 取用")
		return
	}
	targetOrigin, targetPath, targetErr := access.CheckTarget(entry, req.TargetURL)
	owner, ownerErr := s.browserOwner(r)
	if ownerErr != nil {
		s.denyAccessUse(&entry, id, targetOrigin, targetPath, purpose, "当前运行、意图或代次无效")
		writeErr(w, http.StatusConflict, "只能由当前运行的执行者按当前代次取用凭据")
		return
	}
	if !access.SharingAllows(entry.Sharing, owner.IntentID) {
		s.denyAccessUse(&entry, id, targetOrigin, targetPath, purpose, "sharing 不允许当前意图取用")
		writeErr(w, http.StatusForbidden, "sharing 不允许当前意图取用该凭据")
		return
	}
	if targetErr != nil {
		s.denyAccessUse(&entry, id, targetOrigin, targetPath, purpose, targetErr.Error())
		writeErr(w, http.StatusForbidden, targetErr.Error())
		return
	}
	raw, err := access.Material(s.CaseRoot, entry.ID)
	if err != nil {
		s.denyAccessUse(&entry, id, targetOrigin, targetPath, purpose, "材料不可读")
		writeErr(w, http.StatusConflict, "凭据材料不可读，未发放")
		return
	}
	material, err := access.ParseHeaderMaterial(raw)
	if err != nil {
		s.denyAccessUse(&entry, id, targetOrigin, targetPath, purpose, "材料格式无效")
		writeErr(w, http.StatusConflict, "凭据材料格式无效，未发放")
		return
	}
	actual := access.MaterialSHA256(raw)
	if entry.MaterialSHA256 == "" || actual != entry.MaterialSHA256 {
		s.denyAccessUse(&entry, id, targetOrigin, targetPath, purpose, "材料摘要与登记版本不一致")
		writeErr(w, http.StatusConflict, "凭据材料摘要与登记版本不一致，未发放")
		return
	}
	useID := store.NewID("au")
	at := time.Now()
	record := access.AuditRecord{
		At: at, Event: "use_issued", UseID: useID, AccessID: entry.ID,
		MaterialSHA256: actual, ParticipantID: id.ParticipantID, RunID: owner.RunID,
		IntentID: owner.IntentID, Generation: owner.Generation, TargetOrigin: targetOrigin,
		TargetPath: s.redactSecrets(targetPath), Sharing: sharingMode(entry.Sharing), Purpose: purpose,
	}
	if err := access.AppendAudit(s.CaseRoot, record); err != nil {
		writeErr(w, http.StatusInternalServerError, "凭据取用审计写入失败，未发放凭据")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, accessUseResponse{
		UseID: useID, AccessID: entry.ID, SchemaVersion: material.SchemaVersion,
		MaterialSHA256: actual, Origin: entry.Origin, PathPrefixes: entry.PathPrefixes,
		TargetOrigin: targetOrigin, TargetPath: targetPath, Headers: material.Headers, At: at,
	})
}

func (s *Server) denyAccessUse(entry *access.Entry, id collab.Identity, targetOrigin, targetPath, purpose, reason string) {
	record := access.AuditRecord{
		At: time.Now(), Event: "use_denied", UseID: store.NewID("au"), AccessID: entry.ID,
		MaterialSHA256: entry.MaterialSHA256, ParticipantID: id.ParticipantID, RunID: id.RunID,
		IntentID: id.IntentID, Generation: id.Generation, TargetOrigin: targetOrigin,
		TargetPath: s.redactSecrets(targetPath), Sharing: sharingMode(entry.Sharing), Purpose: purpose, Reason: reason,
	}
	_ = access.AppendAudit(s.CaseRoot, record)
}

func (s *Server) accessAuditPurpose(raw string) string {
	if raw == "" {
		return ""
	}
	redacted := s.redactSecrets(raw)
	if len([]rune(redacted)) > 500 {
		redacted = string([]rune(redacted)[:500]) + "…"
	}
	return redacted
}

func sharingMode(policy *access.SharingPolicy) string {
	if policy == nil {
		return ""
	}
	return policy.Mode
}

func sharingLabel(policy *access.SharingPolicy) string {
	if policy == nil {
		return "未声明"
	}
	switch policy.Mode {
	case access.SharingProject:
		return "本项目执行者"
	case access.SharingIntents:
		return "指定意图（" + strings.Join(policy.Intents, "、") + "）"
	case access.SharingOperator:
		return "仅操作员"
	default:
		return policy.Mode
	}
}
