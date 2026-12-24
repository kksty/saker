package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kksty/saker/internal/aop"
	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/model"
)

func (s *Server) runNativeSession(w http.ResponseWriter, r *http.Request) (model.Run, bool) {
	run, ok := s.Store.GetRun(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "没有这个 run："+r.PathValue("id"))
		return model.Run{}, false
	}
	if !s.authorizeRunRead(w, r, run) {
		return model.Run{}, false
	}
	if run.SessionID == "" {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "这个 run 没有原生 AOP 会话（旧运行或本地 audit 节点），没有宿主侧历史可读。",
			"code":  "no_native_session",
		})
		return model.Run{}, false
	}
	if _, _, _, ok := s.hostForNode(run.Node); !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "运行所在节点没有可拨号的 AOP 宿主，无法读取宿主侧会话数据。",
			"code":  "host_unavailable",
		})
		return model.Run{}, false
	}
	return run, true
}

func (s *Server) authorizeRunRead(w http.ResponseWriter, r *http.Request, run model.Run) bool {
	if !harnessSession(r) {
		return true
	}
	if supportPurpose(run.Purpose) {
		writeErr(w, http.StatusNotFound, "没有这个 run："+run.ID)
		return false
	}
	if identity, participant := identityOf(r); participant && identity.IntentID != run.IntentID {
		writeErr(w, http.StatusForbidden, "只能读取自己意图的会话记录；其他意图通过事实与证据读取")
		return false
	}
	return true
}

func (s *Server) runHistory(w http.ResponseWriter, r *http.Request) {
	run, ok := s.runNativeSession(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	if expected := query.Get("session_id"); expected != "" && expected != run.SessionID {
		writeRunHistorySessionChanged(w)
		return
	}
	limit, _ := strconv.Atoi(query.Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	after := strings.TrimSpace(query.Get("after_cursor"))
	ctx, cancel := context.WithTimeout(r.Context(), 2*hostReadTimeout)
	defer cancel()
	base, token, _, _ := s.hostForNode(run.Node)
	page, err := aop.New(base, token).Events(ctx, run.SessionID, after, limit)
	current, exists := s.Store.GetRun(run.ID)
	if !exists || current.Node != run.Node || current.SessionID != run.SessionID {
		writeRunHistorySessionChanged(w)
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error": "读取宿主会话历史失败：" + s.redactSecrets(err.Error()),
			"code":  "host_read_failed",
		})
		return
	}
	events := page.Events
	if events == nil {
		events = []aop.SessionEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id":      run.ID,
		"session_id":  run.SessionID,
		"events":      events,
		"next_cursor": page.NextCursor,
		"has_more":    page.NextCursor != "",
		"source":      "aop.ListEvents",
	})
}

func writeRunHistorySessionChanged(w http.ResponseWriter) {
	writeJSON(w, http.StatusConflict, map[string]any{
		"error": "运行的宿主会话已变更，请刷新运行后从第一页读取历史。",
		"code":  "native_session_changed",
	})
}

func (s *Server) runCommands(w http.ResponseWriter, r *http.Request) {
	run, ok := s.runNativeSession(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), hostReadTimeout)
	defer cancel()
	base, token, _, _ := s.hostForNode(run.Node)
	commands, err := aop.New(base, token).Commands(ctx, run.SessionID)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error": "读取宿主会话命令失败：" + s.redactSecrets(err.Error()),
			"code":  "host_read_failed",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id":     run.ID,
		"session_id": run.SessionID,
		"commands":   commands,
		"source":     "aop.ListCommands",
	})
}

func (s *Server) resetGoneSession(ctx context.Context, run model.Run) (string, string) {
	if run.SessionID == "" {
		return "", "运行没有记录原生会话 id"
	}
	base, token, _, ok := s.hostForNode(run.Node)
	if !ok {
		return "", "节点没有可拨号的 AOP 宿主"
	}
	ctx, cancel := context.WithTimeout(ctx, hostReadTimeout)
	defer cancel()
	outcome, err := aop.New(base, token).ResetSession(ctx, "saker-resume-"+run.ID, run.SessionID, "", "saker: 续跑恢复")
	if err != nil {
		return "", "宿主拒绝 ResetSession：" + err.Error()
	}
	if !outcome.Accepted || outcome.Current == "" {
		code := strings.TrimSpace(outcome.Code)
		message := strings.TrimSpace(outcome.Message)
		return "", "宿主拒绝 ResetSession：" + strings.TrimSpace(code+" "+message)
	}
	workDir := filepath.Join(s.CaseRoot, run.IntentID)
	if err := aopexec.AdoptSessionForResume(workDir, outcome.Current); err != nil {
		return "", "ResetSession 已建立新会话，但写入会话标记失败：" + err.Error()
	}
	s.persistSessionPointer(run.ID, workDir)
	return outcome.Current, ""
}

func (s *Server) runMedia(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	name := r.PathValue("name")
	if !isPlainID(id) || !isPlainMediaName(name) {
		writeErr(w, http.StatusNotFound, "媒体文件不存在："+name)
		return
	}
	run, ok := s.Store.GetRun(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "没有这个 run："+id)
		return
	}
	if !s.authorizeRunRead(w, r, run) {
		return
	}
	if run.IntentID == "" {
		writeErr(w, http.StatusNotFound, "这个 run 没有意图工作目录，也就没有媒体文件")
		return
	}
	dir := filepath.Join(s.CaseRoot, run.IntentID, filepath.FromSlash(aopexec.MediaDir))
	absDir, err := filepath.Abs(dir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "解析媒体目录失败："+err.Error())
		return
	}
	abs := filepath.Join(absDir, name)
	if rel, err := filepath.Rel(absDir, abs); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		writeErr(w, http.StatusForbidden, "路径越界")
		return
	}
	info, err := os.Stat(abs)
	if err != nil || info.IsDir() {
		writeErr(w, http.StatusNotFound, "媒体文件不存在："+name)
		return
	}
	if info.Size() > aopexec.MaxMediaBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("媒体文件超过单条上限 %d 字节", aopexec.MaxMediaBytes))
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		writeErr(w, http.StatusNotFound, "媒体文件不可读："+name)
		return
	}
	defer f.Close()
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("Content-Disposition", `inline; filename="`+name+`"`)
	if ct := mediaContentType(name); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if isSandboxedDocument(name) {
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
	http.ServeContent(w, r, name, info.ModTime(), f)
}

func isPlainMediaName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

func mediaContentType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	case ".tiff":
		return "image/tiff"
	case ".svg":
		return "image/svg+xml"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".ogg":
		return "audio/ogg"
	case ".m4a":
		return "audio/mp4"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".pdf":
		return "application/pdf"
	case ".json":
		return "application/json"
	case ".txt":
		return "text/plain; charset=utf-8"
	case ".html":
		return "text/html; charset=utf-8"
	}
	return "application/octet-stream"
}

func isSandboxedDocument(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".svg", ".html", ".xml":
		return true
	}
	return false
}
