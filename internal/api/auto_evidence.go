package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/kksty/saker/internal/ledger"
	"github.com/kksty/saker/internal/model"
)

func (s *Server) evidenceLimit() (int, string) {
	limit := 0
	if s.Ingest != nil {
		limit = s.Ingest.MaxEvidence
	}
	if s.Project != nil {
		return s.Project.EffectiveAutoEvidenceLimit(limit)
	}
	if limit < 0 {
		limit = 0
	}
	return limit, model.EvidenceLimitSourceInstance
}

func (s *Server) settleRun(runID, intentID, caseRoot, workDir string, since time.Time) model.IngestOutcome {
	limit, source := s.evidenceLimit()
	ing := ledger.Ingestor{Store: s.Store}
	if s.Ingest != nil {
		ing = *s.Ingest
	}
	if ing.Store == nil {
		ing.Store = s.Store
	}
	ing.MaxEvidence = limit
	ing.EvidenceLimitSource = source
	if strings.TrimSpace(ing.RunsDir) == "" {
		ing.RunsDir = filepath.Join(s.DataDir, "runs")
	}
	return ing.Settle(runID, intentID, caseRoot, workDir, since)
}

type autoEvidenceResponse struct {
	RunID    string                     `json:"run_id"`
	IntentID string                     `json:"intent_id,omitempty"`
	Manifest string                     `json:"manifest,omitempty"`
	Header   model.AutoEvidenceHeader   `json:"header"`
	Summary  *model.AutoEvidenceOutcome `json:"summary,omitempty"`
	Counts   model.AutoEvidenceCounts   `json:"counts"`
	Total    int                        `json:"total"`
	Entries  []model.AutoEvidenceEntry  `json:"entries"`
}

func (s *Server) runAutoEvidence(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !isPlainID(id) {
		writeErr(w, http.StatusNotFound, "没有这个 run："+id)
		return
	}
	run, ok := s.Store.GetRun(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "没有这个 run："+id)
		return
	}
	if harnessSession(r) || IsReviewerSurface(r.Context()) {
		if supportPurpose(run.Purpose) {
			writeErr(w, http.StatusNotFound, "没有这个 run："+id)
			return
		}
	}
	if !s.authorizeRunRead(w, r, run) {
		return
	}
	manifestRel := ledger.AutoEvidenceManifestRel(id)
	header, entries, err := ledger.ReadAutoEvidenceManifest(filepath.Join(s.DataDir, "runs", id+ledger.AutoEvidenceManifestSuffix))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			payload := map[string]any{
				"error":    "没有自动证据清单：本轮未启用自动登记（有效上限为 0）、清单写入失败，或它是升级前的运行",
				"run_id":   id,
				"manifest": manifestRel,
			}
			if run.Ingest != nil && run.Ingest.AutoEvidence != nil {
				payload["summary"] = run.Ingest.AutoEvidence
				if msg := run.Ingest.AutoEvidence.ManifestError; msg != "" {
					payload["error"] = "自动证据清单写入失败：" + msg
				}
			}
			writeJSON(w, http.StatusNotFound, payload)
			return
		}
		writeErr(w, http.StatusInternalServerError, "读取自动证据清单失败："+err.Error())
		return
	}
	if header.Run != id {
		writeErr(w, http.StatusInternalServerError, "自动证据清单头行的 run 与请求不一致："+header.Run)
		return
	}
	if entries == nil {
		entries = []model.AutoEvidenceEntry{}
	}
	resp := autoEvidenceResponse{
		RunID:    id,
		IntentID: run.IntentID,
		Manifest: manifestRel,
		Header:   header,
		Counts:   header.Counts,
		Total:    header.Total,
		Entries:  entries,
	}
	if run.Ingest != nil {
		resp.Summary = run.Ingest.AutoEvidence
	}
	writeJSON(w, http.StatusOK, resp)
}
