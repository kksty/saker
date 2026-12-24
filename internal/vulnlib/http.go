package vulnlib

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"time"
)

func (l *Library) ServeList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "仅支持 GET", "method_not_allowed")
		return
	}
	f, err := FilterFromQuery(r.URL.Query())
	if err != nil {
		var qe *QueryError
		if errors.As(err, &qe) {
			writeJSONError(w, http.StatusBadRequest, qe.Error(), "bad_"+qe.Param)
			return
		}
		writeJSONError(w, http.StatusBadRequest, err.Error(), "bad_request")
		return
	}
	writeJSON(w, http.StatusOK, l.Query(f))
}

type labelRequest struct {
	IDs     []string `json:"ids"`
	Label   string   `json:"label"`
	Project string   `json:"project"`
}

func (l *Library) ServeLabel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "仅支持 POST", "method_not_allowed")
		return
	}
	var req labelRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体格式错误（须为合法 JSON 且字段类型匹配）", "bad_request")
		return
	}
	res, err := l.SetLabels(LabelChange{
		IDs:     req.IDs,
		Label:   req.Label,
		Project: strings.TrimSpace(req.Project),
	}, time.Now())
	if err != nil {
		switch {
		case errors.Is(err, ErrBadLabel):
			msg := fmt.Sprintf("无效的漏洞标签 %q；可用：%s", req.Label, availableLabelsText())
			writeJSONError(w, http.StatusBadRequest, msg, "bad_label")
		case errors.Is(err, ErrBadBatch):
			writeJSONError(w, http.StatusBadRequest, err.Error(), "bad_ids")
		default:
			var uerr *UnknownRefsError
			if errors.As(err, &uerr) {
				writeJSON(w, http.StatusNotFound, map[string]any{
					"error":       uerr.Error(),
					"code":        "vuln_not_found",
					"unknown_ids": uerr.Refs,
				})
				return
			}
			writeJSONError(w, http.StatusInternalServerError, err.Error(), "internal_error")
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (l *Library) ServeExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "仅支持 GET", "method_not_allowed")
		return
	}
	q := r.URL.Query()
	format := ExportFormat(q.Get("format"))
	switch format {
	case ExportMarkdown, ExportCSV, ExportJSON:
	default:
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("不支持的导出格式 %q；可用：md、csv、json", format), "bad_format")
		return
	}

	f, err := FilterFromQuery(q)
	if err != nil {
		var qe *QueryError
		if errors.As(err, &qe) {
			writeJSONError(w, http.StatusBadRequest, qe.Error(), "bad_"+qe.Param)
			return
		}
		writeJSONError(w, http.StatusBadRequest, err.Error(), "bad_request")
		return
	}

	now := time.Now()
	body, contentType, ext, err := l.Export(f, format, now)
	if err != nil {
		if errors.Is(err, ErrBadFormat) {
			writeJSONError(w, http.StatusBadRequest, err.Error(), "bad_format")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error(), "internal_error")
		return
	}

	filename := fmt.Sprintf("vulns-%s.%s", now.Format("20060102-150405"), ext)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func availableLabelsText() string {
	parts := make([]string, 0, len(Labels))
	for _, lbl := range Labels {
		parts = append(parts, lbl+" "+LabelText(lbl))
	}
	return strings.Join(parts, "、")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg, code string) {
	writeJSON(w, status, map[string]string{
		"error": msg,
		"code":  code,
	})
}
