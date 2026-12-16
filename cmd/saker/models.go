package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/modelclient"
	"github.com/kksty/saker/internal/settings"
)

// GET lists the saved endpoint. POST checks the form without saving it.
// A host rejection is definitive: repeating the request directly can hide
// an authentication failure or a different network configuration.
func (h *hub) serveModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		writeJSON(w, 405, map[string]string{"error": "只支持 GET / POST"})
		return
	}
	m, err := h.probeModel(r)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	if strings.TrimSpace(m.BaseURL) == "" || strings.TrimSpace(m.APIKey) == "" {
		writeJSON(w, 400, map[string]string{"error": "请填写接口地址和 API Key"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var models []string
	limits := map[string]int{}
	source := "self"
	if base, token, _, linked := h.settingsOnlineLink(); linked {
		source = "host"
		var supported bool
		models, supported, err = h.settings.ModelsOnline(ctx, base, token, m)
		if err == nil && !supported {
			err = fmt.Errorf("此接口不支持列出模型，请手动填写模型名称")
		}
	} else {
		models, limits, err = listModels(ctx, m)
	}
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": h.settings.ProbeError(m, err.Error())})
		return
	}
	if len(models) == 0 {
		writeJSON(w, 502, map[string]string{"error": "接口未返回模型，请手动填写模型名称"})
		return
	}
	if source == "self" {
		h.rememberModelLimits(m, limits)
	}
	writeJSON(w, 200, map[string]any{
		"models": models, "limits": limits, "base_url": m.BaseURL, "provider": m.Provider, "source": source,
	})
}

// modelLimitDoc is one entry of a provider's /models catalogue. OpenAI-compatible
// gateways publish max_output_tokens; Anthropic's list does not, in which case
// the field is 0 and no clamp is applied.
type modelLimitDoc struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	MaxOutputTokens int    `json:"max_output_tokens"`
}

func listModels(ctx context.Context, m settings.Model) ([]string, map[string]int, error) {
	u, headers := modelsURL(m)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("模型列表请求：%w", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept", "application/json")
	res, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("连不上 %s：%w", u, err)
	}
	defer res.Body.Close()
	const maxCatalogue = 8 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, maxCatalogue+1))
	if err != nil {
		return nil, nil, fmt.Errorf("读取模型列表失败：%w", err)
	}
	if len(body) > maxCatalogue {
		return nil, nil, fmt.Errorf("模型列表响应超过 8 MiB")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("模型列表请求返回 HTTP %d", res.StatusCode)
	}
	var payload struct {
		Data   []modelLimitDoc `json:"data"`
		Models []modelLimitDoc `json:"models"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, nil, fmt.Errorf("%s 不是模型列表：%w", u, err)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(payload.Data)+len(payload.Models))
	limits := map[string]int{}
	add := func(id string, maxOutput int) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
		if maxOutput > 0 {
			limits[id] = maxOutput
		}
	}
	for _, d := range append(payload.Data, payload.Models...) {
		add(d.ID, d.MaxOutputTokens)
		if d.ID == "" {
			add(d.Name, d.MaxOutputTokens)
		}
	}
	sort.Strings(out)
	return out, limits, nil
}

// modelsURL builds the provider-specific endpoint. It reuses the chat client's
// base-URL normalisation (modelclient.Endpoint): the configured base is usually
// "http://host:8080" and chat goes to /v1/chat/completions, so the model list
// must go to /v1/models rather than /models.
func modelsURL(m settings.Model) (string, map[string]string) {
	base, provider := modelclient.Endpoint(m.BaseURL, m.Provider)
	key := strings.TrimSpace(m.APIKey)
	if provider == modelclient.ProviderAnthropic {
		return base + "/models?limit=100", map[string]string{
			"x-api-key":         key,
			"anthropic-version": "2023-06-01",
		}
	}
	if strings.HasSuffix(base, "/models") {
		return base, map[string]string{"Authorization": "Bearer " + key}
	}
	return base + "/models", map[string]string{"Authorization": "Bearer " + key}
}
