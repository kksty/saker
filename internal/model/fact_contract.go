package model

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const contractClipRunes = 80

// FactTitleLength counts the title runes the length guidance applies to: for
// host/service the mandatory host[:port] token is an identity, so only the
// description after it counts; every other kind counts the whole title.
func FactTitleLength(kind, title string) int {
	trimmed := strings.TrimSpace(title)
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "host":
		if _, ok := parseHostTitle(trimmed); ok {
			return utf8.RuneCountInString(strings.TrimSpace(strings.TrimPrefix(trimmed, leadingToken(trimmed))))
		}
	case "service":
		if _, _, ok := parseServiceTitle(trimmed); ok {
			return utf8.RuneCountInString(strings.TrimSpace(strings.TrimPrefix(trimmed, leadingToken(trimmed))))
		}
	}
	return utf8.RuneCountInString(trimmed)
}

func ValidateFactShape(kind string, scope *FactScope, title string) (warnings []string, err error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "service":
		if scope != nil && !serviceScopeAllowed(scope.Kind) {
			return nil, fmt.Errorf("service 的 applies_to 只允许省略、host 或 service（当前 kind=%s）：端点行为/否定观察改用 kind=note，保留 applies_to、result:* 与原件", scope.Kind)
		}
		if scope == nil {
			warnings = append(warnings, fmt.Sprintf(
				"事实「%s」kind=service 未写 applies_to：建议写 applies_to.kind=service（端口/服务级 selector）",
				clipContract(title, contractClipRunes)))
		}
		if _, _, ok := parseServiceTitle(title); !ok {
			return warnings, fmt.Errorf(
				"service 标题必须以合法 host:port 开头（端口 1–65535，IPv6 用 [..]:port，host:port 后可接空白和描述），得到 %q",
				clipContract(title, contractClipRunes))
		}
		return warnings, nil
	case "host":
		if scope != nil && !hostScopeAllowed(scope.Kind) {
			return nil, fmt.Errorf("host 的 applies_to 只允许省略或 host（当前 kind=%s）：端点行为/否定观察改用 kind=note，保留 applies_to、result:* 与原件", scope.Kind)
		}
		if _, ok := parseHostTitle(title); !ok {
			return nil, fmt.Errorf(
				"host 标题必须以合法 host 开头（可带 :port，后可接空白和描述；IPv6 用裸地址或 [..]），得到 %q",
				clipContract(title, contractClipRunes))
		}
		return nil, nil
	default:
		return nil, nil
	}
}

// RawServiceTitle 把主机与端口格式化为合法的 service 原值标题：IPv6 自动加方括号，
// 端口归一化为十进制 1–65535，主机转小写。
func RawServiceTitle(host, port string) (string, bool) {
	host = strings.ToLower(strings.TrimSpace(host))
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	n, err := strconv.Atoi(strings.TrimSpace(port))
	if err != nil || n < 1 || n > 65535 || host == "" {
		return "", false
	}
	title := net.JoinHostPort(host, strconv.Itoa(n))
	if _, err := ValidateFactShape("service", nil, title); err != nil {
		return "", false
	}
	return title, true
}

func (f Fact) RawService() (host, port string, ok bool) {
	if strings.ToLower(strings.TrimSpace(f.Kind)) != "service" {
		return "", "", false
	}
	if f.AppliesTo != nil && !serviceScopeAllowed(f.AppliesTo.Kind) {
		return "", "", false
	}
	return parseServiceTitle(f.Title)
}

func (f Fact) RawHost() (host string, ok bool) {
	if strings.ToLower(strings.TrimSpace(f.Kind)) != "host" {
		return "", false
	}
	if f.AppliesTo != nil && !hostScopeAllowed(f.AppliesTo.Kind) {
		return "", false
	}
	return parseHostTitle(f.Title)
}

func serviceScopeAllowed(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case ScopeHost, ScopeService:
		return true
	}
	return false
}

func hostScopeAllowed(kind string) bool {
	return strings.ToLower(strings.TrimSpace(kind)) == ScopeHost
}

func clipContract(value string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(value) <= limit {
		return value
	}
	return string([]rune(value)[:limit]) + "…"
}

func leadingToken(title string) string {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return ""
	}
	if i := strings.IndexFunc(trimmed, unicode.IsSpace); i >= 0 {
		return trimmed[:i]
	}
	return trimmed
}

func parseServiceTitle(title string) (host, port string, ok bool) {
	token := leadingToken(title)
	if token == "" {
		return "", "", false
	}
	if strings.HasPrefix(token, "[") {
		return parseBracketHostPort(token, true)
	}
	if net.ParseIP(token) != nil {
		return "", "", false
	}
	if strings.Count(token, ":") != 1 {
		return "", "", false
	}
	i := strings.IndexByte(token, ':')
	host, port = token[:i], token[i+1:]
	if !validContractHost(host) || !validContractPort(port) {
		return "", "", false
	}
	return host, port, true
}

func parseHostTitle(title string) (string, bool) {
	token := leadingToken(title)
	if token == "" {
		return "", false
	}
	if strings.HasPrefix(token, "[") {
		host, _, ok := parseBracketHostPort(token, false)
		return host, ok
	}
	if net.ParseIP(token) != nil {
		return token, true
	}
	switch strings.Count(token, ":") {
	case 0:
		if !validContractHost(token) {
			return "", false
		}
		return token, true
	case 1:
		i := strings.IndexByte(token, ':')
		host, port := token[:i], token[i+1:]
		if !validContractHost(host) || !validContractPort(port) {
			return "", false
		}
		return host, true
	default:
		return "", false
	}
}

func parseBracketHostPort(token string, requirePort bool) (host, port string, ok bool) {
	end := strings.IndexByte(token, ']')
	if end < 0 {
		return "", "", false
	}
	inner := token[1:end]
	if !validContractIPv6(inner) {
		return "", "", false
	}
	rest := token[end+1:]
	if rest == "" {
		if requirePort {
			return "", "", false
		}
		return inner, "", true
	}
	if !strings.HasPrefix(rest, ":") {
		return "", "", false
	}
	port = rest[1:]
	if !validContractPort(port) {
		return "", "", false
	}
	return inner, port, true
}

func validContractHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	if strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") {
		return false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_' {
			continue
		}
		return false
	}
	numeric := true
	for i := 0; i < len(host); i++ {
		if host[i] != '.' && (host[i] < '0' || host[i] > '9') {
			numeric = false
			break
		}
	}
	if numeric {
		ip := net.ParseIP(host)
		return ip != nil && ip.To4() != nil
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
	}
	return true
}

func validContractIPv6(host string) bool {
	if host == "" || !strings.Contains(host, ":") {
		return false
	}
	return net.ParseIP(host) != nil
}

func validContractPort(raw string) bool {
	if raw == "" {
		return false
	}
	n := 0
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
		if n > 65535 {
			return false
		}
	}
	return n >= 1
}
