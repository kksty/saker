package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/kksty/saker/internal/settings"
)

// A draft never updates the profile. An edited URL must not receive a saved
// key just because the password field was left empty.
func (h *hub) probeModel(r *http.Request) (settings.Model, error) {
	if h.settings == nil {
		return settings.Model{}, errors.New("设置存储未初始化")
	}
	saved := h.settings.Effective()
	if r.Method == http.MethodGet || r.ContentLength == 0 {
		return saved, nil
	}
	var draft settings.View
	if err := json.NewDecoder(r.Body).Decode(&draft); err != nil {
		return settings.Model{}, errors.New("模型配置不是有效的 JSON")
	}
	m := settings.ApplyView(saved, draft)
	if m.BaseURL == "" || m.Validate() != nil {
		return settings.Model{}, errors.New("请填写有效的接口地址")
	}
	if strings.TrimSpace(draft.APIKey) == "" && m.BaseURL != saved.BaseURL {
		return settings.Model{}, errors.New("接口地址已更改，请填写该地址的 API Key")
	}
	if m.APIKey == "" {
		return settings.Model{}, errors.New("请填写 API Key")
	}
	return m, nil
}

// serveModelCheck runs the settings page's explicit connectivity probe: one
// lightweight inference through the live host when it is online, the direct
// probe otherwise. It never issues a request unless the operator asks for one.
func (h *hub) serveModelCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, 405, map[string]any{"error": "只支持 POST"})
		return
	}
	m, err := h.probeModel(r)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	if r.ContentLength != 0 && m.Model == "" {
		writeJSON(w, 400, map[string]string{"error": "请先选择或填写模型名称"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	writeJSON(w, 200, h.checkModel(ctx, m, r.ContentLength == 0))
}
