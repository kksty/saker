package access

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	pathpkg "path"
	"strconv"
	"strings"
	"unicode"
)

const (
	HeadersKind          = "headers"
	HeadersSchemaVersion = 1

	SharingProject  = "project"
	SharingIntents  = "intents"
	SharingOperator = "operator"

	maxHeaderCount    = 64
	maxSharingIntents = 64
	maxPathPrefixes   = 32
)

type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type HeaderMaterial struct {
	SchemaVersion int      `json:"schema_version"`
	Headers       []Header `json:"headers"`
}

type SharingPolicy struct {
	Mode    string   `json:"mode"`
	Intents []string `json:"intents,omitempty"`
}

var controlledHeaders = map[string]bool{
	"host":              true,
	"content-length":    true,
	"transfer-encoding": true,
	"connection":        true,
	"keep-alive":        true,
	"proxy-connection":  true,
	"upgrade":           true,
	"te":                true,
	"trailer":           true,
	"expect":            true,
}

func ParseHeaderMaterial(raw []byte) (HeaderMaterial, error) {
	var material HeaderMaterial
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&material); err != nil {
		return HeaderMaterial{}, fmt.Errorf("Header 凭据材料不是合法的单对象 JSON")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return HeaderMaterial{}, fmt.Errorf("Header 凭据材料只能包含一个 JSON 对象")
	}
	if material.SchemaVersion != HeadersSchemaVersion {
		return HeaderMaterial{}, fmt.Errorf("Header 凭据 schema_version 必须显式为 %d", HeadersSchemaVersion)
	}
	if len(material.Headers) == 0 {
		return HeaderMaterial{}, fmt.Errorf("Header 凭据至少需要一个 Header")
	}
	if len(material.Headers) > maxHeaderCount {
		return HeaderMaterial{}, fmt.Errorf("Header 凭据最多 %d 个 Header", maxHeaderCount)
	}
	for i, header := range material.Headers {
		if !validHeaderName(header.Name) {
			return HeaderMaterial{}, fmt.Errorf("第 %d 个 Header 名称无效", i+1)
		}
		if controlledHeaders[strings.ToLower(header.Name)] {
			return HeaderMaterial{}, fmt.Errorf("第 %d 个 Header 是传输层受控字段，不能存入凭据：%s", i+1, header.Name)
		}
		if !validHeaderValue(header.Value) {
			return HeaderMaterial{}, fmt.Errorf("第 %d 个 Header 值包含换行、NUL 或其他控制字符", i+1)
		}
	}
	return material, nil
}

func MarshalHeaderMaterial(material HeaderMaterial) ([]byte, error) {
	return json.Marshal(material)
}

func MaterialSHA256(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			continue
		}
		switch c {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		}
		return false
	}
	return true
}

func validHeaderValue(value string) bool {
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c == '\t' || c >= 0x20 && c != 0x7f {
			continue
		}
		return false
	}
	return true
}

func NormalizeSharing(in *SharingPolicy) (*SharingPolicy, error) {
	if in == nil {
		return nil, fmt.Errorf("Header 凭据必须显式声明 sharing")
	}
	out := &SharingPolicy{Mode: strings.TrimSpace(in.Mode)}
	switch out.Mode {
	case SharingProject, SharingOperator:
		if len(in.Intents) > 0 {
			return nil, fmt.Errorf("sharing.mode=%s 时不能填写 intents", out.Mode)
		}
	case SharingIntents:
		seen := map[string]bool{}
		for _, raw := range in.Intents {
			id := strings.TrimSpace(raw)
			if !validIntentTag(id) {
				return nil, fmt.Errorf("sharing.intents 含无效的意图 ID")
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			out.Intents = append(out.Intents, id)
		}
		if len(out.Intents) == 0 {
			return nil, fmt.Errorf("sharing.mode=intents 至少需要一个意图 ID")
		}
		if len(out.Intents) > maxSharingIntents {
			return nil, fmt.Errorf("sharing.intents 最多 %d 项", maxSharingIntents)
		}
	default:
		return nil, fmt.Errorf("sharing.mode 只能是 project、intents 或 operator")
	}
	return out, nil
}

func validIntentTag(id string) bool {
	if id == "" || len(id) > 160 || strings.TrimSpace(id) != id {
		return false
	}
	for _, r := range id {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func SharingAllows(sharing *SharingPolicy, intentID string) bool {
	if sharing == nil || intentID == "" {
		return false
	}
	switch sharing.Mode {
	case SharingProject:
		return true
	case SharingIntents:
		for _, id := range sharing.Intents {
			if id == intentID {
				return true
			}
		}
	}
	return false
}

func NormalizePathPrefixes(in []string) ([]string, error) {
	if len(in) > maxPathPrefixes {
		return nil, fmt.Errorf("path_prefixes 最多 %d 项", maxPathPrefixes)
	}
	var out []string
	seen := map[string]bool{}
	for _, raw := range in {
		prefix := strings.TrimSpace(raw)
		if prefix == "" || strings.ContainsAny(prefix, "?#\\") || strings.ContainsAny(prefix, "\r\n\x00") || !strings.HasPrefix(prefix, "/") {
			return nil, fmt.Errorf("path_prefixes 必须是以 / 开头且不含查询、片段或反斜杠的路径")
		}
		prefix = pathpkg.Clean(prefix)
		if !seen[prefix] {
			seen[prefix] = true
			out = append(out, prefix)
		}
	}
	return out, nil
}

func normalizeOriginURL(u *url.URL) (string, error) {
	if u == nil || u.Opaque != "" || u.User != nil {
		return "", fmt.Errorf("目标必须是没有内嵌凭据的 HTTP(S) 地址")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("目标必须是 HTTP(S) 地址")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", fmt.Errorf("目标缺少主机名")
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("目标端口无效")
		}
		if scheme == "http" && port == "80" || scheme == "https" && port == "443" {
			port = ""
		}
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host, nil
}

func NormalizeOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("来源必须是没有内嵌凭据的 HTTP(S) origin")
	}
	return normalizeOriginURL(u)
}

func CheckTarget(entry Entry, rawURL string) (targetOrigin, targetPath string, err error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || len(rawURL) > 4096 || strings.ContainsAny(rawURL, "\r\n\x00\t") {
		return "", "", fmt.Errorf("target_url 无效")
	}
	u, parseErr := url.Parse(rawURL)
	if parseErr != nil || u.Opaque != "" || u.User != nil || strings.Contains(u.Path, "\\") {
		return "", "", fmt.Errorf("target_url 必须是没有内嵌凭据的 HTTP(S) URL")
	}
	origin, originErr := normalizeOriginURL(u)
	if originErr != nil {
		return "", "", fmt.Errorf("target_url 必须是符合策略的 HTTP(S) URL")
	}
	targetPath = u.Path
	if targetPath == "" {
		targetPath = "/"
	}
	if strings.ContainsAny(targetPath, "\r\n\x00") {
		return origin, targetPath, fmt.Errorf("target_url 路径含控制字符")
	}
	targetPath = pathpkg.Clean(targetPath)
	if entry.Origin != origin {
		return origin, targetPath, fmt.Errorf("target_url 不属于凭据声明的 origin")
	}
	if !pathAllowed(targetPath, entry.PathPrefixes) {
		return origin, targetPath, fmt.Errorf("target_url 路径不在凭据允许的 path_prefixes 内")
	}
	return origin, targetPath, nil
}

func pathAllowed(target string, prefixes []string) bool {
	if len(prefixes) == 0 {
		return true
	}
	for _, prefix := range prefixes {
		if prefix == "/" || target == prefix || strings.HasPrefix(target, prefix+"/") {
			return true
		}
	}
	return false
}
