package modelclient

import (
	"net/http"
	"net/url"
	"strings"
)

func IsOpenCodeEndpoint(base string) bool {
	u, err := url.Parse(strings.TrimSpace(base))
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), "opencode.ai")
}

func NormalizeOpenCodeBase(base string) string {
	if !IsOpenCodeEndpoint(base) {
		return base
	}
	return strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(base), "/"), "/chat/completions")
}

func ApplyEndpointHeaders(req *http.Request, sessionID string) {
	if !IsOpenCodeEndpoint(req.URL.String()) {
		return
	}
	req.Header.Set("User-Agent", "saker/0.x")
	if sessionID != "" {
		req.Header.Set("x-opencode-session", sessionID)
	}
}
