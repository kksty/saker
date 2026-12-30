package access

import (
	"encoding/json"
	"strings"
)

func SecretValues(cases string) []string {
	rows, err := List(cases)
	if err != nil {
		return nil
	}
	var values []string
	for _, row := range rows {
		raw, err := Material(cases, row.ID)
		if err != nil {
			continue
		}
		switch row.Kind {
		case "state":
			var state struct {
				Cookies []struct {
					Value string `json:"value"`
				} `json:"cookies"`
				Origins []struct {
					LocalStorage []struct {
						Value string `json:"value"`
					} `json:"localStorage"`
				} `json:"origins"`
			}
			if json.Unmarshal(raw, &state) != nil {
				continue
			}
			for _, cookie := range state.Cookies {
				values = append(values, cookie.Value)
			}
			for _, origin := range state.Origins {
				for _, item := range origin.LocalStorage {
					values = append(values, item.Value)
				}
			}
		case "request":
			var request struct {
				Headers map[string]string `json:"headers"`
			}
			if json.Unmarshal(raw, &request) != nil {
				continue
			}
			for name, value := range request.Headers {
				if benignHeaderName(name) {
					continue
				}
				appendHeaderSecrets(&values, name, value)
			}
		case HeadersKind:
			material, err := ParseHeaderMaterial(raw)
			if err != nil {
				continue
			}
			for _, header := range material.Headers {
				if benignHeaderName(header.Name) {
					continue
				}
				appendHeaderSecrets(&values, header.Name, header.Value)
			}
		}
	}
	return values
}

func benignHeaderName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch lower {
	case "accept", "accept-charset", "accept-encoding", "accept-language", "accept-ranges",
		"baggage", "cache-control", "content-encoding", "content-language", "content-type",
		"dnt", "if-match", "if-modified-since", "if-none-match", "if-unmodified-since",
		"origin", "pragma", "prefer", "range", "referer", "te", "trailer", "traceparent",
		"tracestate", "transfer-encoding", "upgrade", "upgrade-insecure-requests",
		"user-agent", "via", "warning", "x-request-id", "x-requested-with":
		return true
	}
	return strings.HasPrefix(lower, "sec-ch-") || strings.HasPrefix(lower, "sec-fetch-")
}

func appendHeaderSecrets(values *[]string, name, value string) {
	if value == "" {
		return
	}
	*values = append(*values, value)
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "cookie" {
		appendCookieSecrets(values, value)
	}
	if token := authToken(value, lower == "authorization" || lower == "proxy-authorization"); token != "" {
		*values = append(*values, token)
	}
}

func appendCookieSecrets(values *[]string, value string) {
	for _, part := range strings.Split(value, ";") {
		if _, v, ok := strings.Cut(part, "="); ok {
			v = strings.TrimSpace(v)
			if v != "" {
				*values = append(*values, v)
				if unquoted := strings.Trim(v, `"`); unquoted != "" && unquoted != v {
					*values = append(*values, unquoted)
				}
			}
		}
	}
}

func authToken(value string, anyScheme bool) string {
	value = strings.TrimSpace(value)
	space := strings.IndexAny(value, " \t")
	if space <= 0 {
		return ""
	}
	if !anyScheme {
		switch strings.ToLower(value[:space]) {
		case "bearer", "basic", "token", "digest", "negotiate", "ntlm", "apikey", "bot", "aws4-hmac-sha256":
		default:
			return ""
		}
	}
	return strings.TrimSpace(value[space+1:])
}
