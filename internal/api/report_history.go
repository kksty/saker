package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/report"
	"github.com/kksty/saker/internal/store"
)

type reportView struct {
	report.Meta
	HistoryAvailable  bool   `json:"history_available"`
	DeliveryAvailable bool   `json:"delivery_available"`
	Latest            bool   `json:"latest"`
	Consistent        bool   `json:"consistent"`
	Integrity         string `json:"integrity"`
	Reason            string `json:"reason,omitempty"`
	Detail            string `json:"detail,omitempty"`
}

func reportViewOf(h report.HistoryReport) reportView {
	return reportView{
		Meta: h.Meta, HistoryAvailable: h.History.Readable,
		DeliveryAvailable: h.Current.Deliverable, Latest: h.Current.Latest,
		Consistent: h.Current.Consistent, Integrity: h.Integrity.Status,
		Reason: h.Current.Reason, Detail: h.Current.Detail,
	}
}

func (s *Server) assessReportHistory(id string) (report.HistoryReport, error) {
	dir, ok := s.reportDir(id)
	if !ok {
		return report.HistoryReport{}, os.ErrNotExist
	}
	var db *store.DB
	if s.Store != nil {
		snap := s.Store.Snapshot()
		db = &snap
	}
	return report.AssessHistory(report.HistoryOptions{
		CaseRoot: s.CaseRoot, Dir: dir, Store: s.Store, DB: db, Scope: s.ReportScope(),
	})
}

func (s *Server) reportHistory(w http.ResponseWriter, r *http.Request) {
	h, err := s.assessReportHistory(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "report not found")
		return
	}
	writeJSON(w, http.StatusOK, h)
}

func (s *Server) serveReportHistoryFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	dir, ok := s.reportDir(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "report not found")
		return
	}
	rel := r.URL.Query().Get("path")
	if rel == "" {
		rel = report.IndexFile
	}
	abs, ok := report.SafePath(dir, rel)
	if !ok {
		writeErr(w, http.StatusForbidden, "路径越界")
		return
	}
	h, err := s.assessReportHistory(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "report not found")
		return
	}
	if !h.History.Readable {
		writeErr(w, http.StatusConflict, reportHistoryNotReadable(h))
		return
	}
	if st, err := os.Stat(abs); err != nil || st.IsDir() {
		writeErr(w, http.StatusNotFound, "文件不存在："+rel)
		return
	}
	serveReportContent(w, r, rel, abs)
}

func reportHistoryNotReadable(h report.HistoryReport) string {
	detail := strings.TrimSpace(h.History.Detail)
	switch h.History.Reason {
	case report.StatusDraft:
		if detail == "" {
			detail = "报告还在生成中（draft），没有可查阅的历史正文"
		}
	case report.StatusIncomplete:
		if detail == "" {
			detail = "报告校验未通过，不是完整交付版本"
		}
	case "delivery_integrity":
		if detail == "" {
			detail = "交付文件或证据副本被改动/缺失，无法作为完整历史报告提供"
		}
	default:
		if detail == "" {
			detail = "该报告当前不能作为完整历史报告提供"
		}
	}
	return "历史正文不可读：" + detail + "；完整性诊断见 /api/reports/" + h.ReportID + "/history"
}

func serveReportContent(w http.ResponseWriter, r *http.Request, rel, abs string) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if strings.EqualFold(filepath.Ext(rel), ".md") {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	} else if ct, ok := evidence.DocumentType("", abs); ok {
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
	http.ServeFile(w, r, abs)
}
