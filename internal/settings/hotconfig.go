package settings

func (m Model) ConnectConfig() map[string]any {
	entry := map[string]any{
		"provider": m.Provider,
		"base_url": m.BaseURL,
		"api_key":  m.APIKey,
		"model":    m.Model,
	}
	if m.ContextWindow > 0 {
		entry["context_window"] = m.ContextWindow
	}
	if m.MaxTokens > 0 {
		entry["max_tokens"] = m.MaxTokens
	}
	return map[string]any{"llm": map[string]any{"providers": []any{entry}}}
}
