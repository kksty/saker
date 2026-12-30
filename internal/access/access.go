package access

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/store"
)

const MaxMaterial = 2 << 20

type Entry struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Kind           string         `json:"kind"`
	Origin         string         `json:"origin"`
	URL            string         `json:"url"`
	Account        string         `json:"account,omitempty"`
	Role           string         `json:"role,omitempty"`
	Tenant         string         `json:"tenant,omitempty"`
	Note           string         `json:"note,omitempty"`
	Session        string         `json:"session,omitempty"`
	Profile        string         `json:"profile,omitempty"`
	IntentID       string         `json:"intent_id,omitempty"`
	PathPrefixes   []string       `json:"path_prefixes,omitempty"`
	Sharing        *SharingPolicy `json:"sharing,omitempty"`
	HeaderCount    int            `json:"header_count,omitempty"`
	MaterialSHA256 string         `json:"material_sha256,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
	Lease          *BrowserLease  `json:"lease,omitempty"`
}

type Input struct {
	Name         string          `json:"name"`
	Kind         string          `json:"kind"`
	Origin       string          `json:"origin"`
	Account      string          `json:"account"`
	Role         string          `json:"role"`
	Tenant       string          `json:"tenant"`
	Note         string          `json:"note"`
	CDPURL       string          `json:"cdp_url"`
	Profile      string          `json:"profile"`
	Session      string          `json:"session"`
	IntentID     string          `json:"intent_id"`
	RequestID    string          `json:"request_id"`
	PathPrefixes []string        `json:"path_prefixes"`
	Sharing      *SharingPolicy  `json:"sharing"`
	Material     json.RawMessage `json:"material"`
}

type BrowserBinding struct {
	CDPURL          string `json:"cdp_url"`
	Session         string `json:"session"`
	Profile         string `json:"profile"`
	ExistingSession bool   `json:"existing_session,omitempty"`
	Connected       bool   `json:"connected,omitempty"`
}

func SaveBrowserBinding(cases, id string, binding BrowserBinding) error {
	dir, err := path(cases, id)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(binding)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".binding-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(raw); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, "material.json"))
}

func root(cases string) string { return filepath.Join(cases, ".access") }
func path(cases, id string) (string, error) {
	if !strings.HasPrefix(id, "ac_") || strings.ContainsAny(id, "/\\:") || len(id) > 80 {
		return "", fmt.Errorf("无效的登录材料 id")
	}
	return filepath.Join(root(cases), id), nil
}

func Create(cases string, in Input) (Entry, error) {
	if len(in.Material) > MaxMaterial {
		return Entry{}, fmt.Errorf("登录材料超过 2 MiB")
	}
	in.Origin = strings.TrimSpace(in.Origin)
	in.CDPURL = strings.TrimSpace(in.CDPURL)
	u, err := url.Parse(in.Origin)
	cdpOnly := in.Kind == "browser" && in.CDPURL != "" && in.Origin == ""
	if !cdpOnly && (err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil) {
		return Entry{}, fmt.Errorf("适用站点必须是无内嵌凭据的 HTTP(S) 地址")
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = u.Host
		if cdpOnly {
			if cdp, err := url.Parse(in.CDPURL); err == nil {
				in.Name = "浏览器 · " + cdp.Host
			}
		}
	}
	if strings.TrimSpace(in.Name) == "" || len([]rune(in.Name)) > 100 || len([]rune(in.Note)) > 2000 {
		return Entry{}, fmt.Errorf("名称应为 1–100 字（留空自动生成），备注不超过 2000 字")
	}
	for _, value := range []string{in.Name, in.Account, in.Role, in.Tenant, in.Profile, in.CDPURL, in.Origin, in.Session, in.IntentID} {
		if len(value) > 2048 || strings.ContainsAny(value, "\r\n\x00") {
			return Entry{}, fmt.Errorf("登录材料标签或地址包含换行或过长")
		}
	}
	for _, value := range []string{in.Account, in.Role, in.Tenant, in.Profile} {
		if len([]rune(value)) > 160 {
			return Entry{}, fmt.Errorf("账号、角色、租户和模型宿主标注不能超过 160 字")
		}
	}
	rows, err := List(cases)
	if err != nil {
		return Entry{}, err
	}
	if len(rows) >= 32 {
		return Entry{}, fmt.Errorf("每项目最多 32 份登录材料，请删除不再使用的材料")
	}
	entry := Entry{ID: store.NewID("ac"), Name: strings.TrimSpace(in.Name), Kind: in.Kind,
		Origin: u.Scheme + "://" + u.Host, URL: in.Origin, Account: in.Account, Role: in.Role, Tenant: in.Tenant, Note: in.Note, Profile: in.Profile, IntentID: in.IntentID, CreatedAt: time.Now()}
	if cdpOnly {
		entry.Origin = ""
	}
	if in.Kind != HeadersKind && (in.Sharing != nil || len(in.PathPrefixes) > 0) {
		return Entry{}, fmt.Errorf("只有 headers 凭据接受 path_prefixes 与 sharing")
	}
	material := in.Material
	switch in.Kind {
	case HeadersKind:
		if p := u.EscapedPath(); (p != "" && p != "/") || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
			return Entry{}, fmt.Errorf("headers 的 origin 只接受 scheme://host[:port]，路径范围请填 path_prefixes")
		}
		origin, err := normalizeOriginURL(u)
		if err != nil {
			return Entry{}, fmt.Errorf("适用站点必须是没有内嵌凭据的 HTTP(S) origin")
		}
		prefixes, err := NormalizePathPrefixes(in.PathPrefixes)
		if err != nil {
			return Entry{}, err
		}
		sharing, err := NormalizeSharing(in.Sharing)
		if err != nil {
			return Entry{}, err
		}
		headers, err := ParseHeaderMaterial(material)
		if err != nil {
			return Entry{}, err
		}
		material, err = MarshalHeaderMaterial(headers)
		if err != nil {
			return Entry{}, err
		}
		if len(material) > MaxMaterial {
			return Entry{}, fmt.Errorf("登录材料超过 2 MiB")
		}
		entry.Origin, entry.URL = origin, origin
		entry.PathPrefixes, entry.Sharing = prefixes, sharing
		entry.HeaderCount, entry.MaterialSHA256 = len(headers.Headers), MaterialSHA256(material)
	case "browser":
		cdp, err := url.Parse(in.CDPURL)
		if in.CDPURL != "" && (err != nil || cdp.User != nil || cdp.Host == "" ||
			(cdp.Scheme != "http" && cdp.Scheme != "https" && cdp.Scheme != "ws" && cdp.Scheme != "wss") ||
			!localCDPHost(cdp.Hostname())) {
			return Entry{}, fmt.Errorf("CDP 地址必须是 loopback 或私有网段地址（WSL 访问 Windows 宿主可填网关 IP，如 http://172.26.64.1:9222），且不能带凭据")
		}
		entry.Session = "saker_" + entry.ID
		if in.Session != "" {
			if len(in.Session) > 160 || strings.ContainsAny(in.Session, " \t/\\") {
				return Entry{}, fmt.Errorf("浏览器 session 无效")
			}
			entry.Session = in.Session
		}
		for _, row := range rows {
			if row.Kind != "browser" {
				continue
			}
			raw, err := Material(cases, row.ID)
			if err != nil {
				return Entry{}, err
			}
			var binding struct {
				CDPURL string `json:"cdp_url"`
			}
			if err := json.Unmarshal(raw, &binding); err != nil {
				return Entry{}, err
			}
			if (in.Session != "" && row.Profile == in.Profile && row.Session == in.Session) || (in.CDPURL != "" && sameCDP(in.CDPURL, binding.CDPURL)) {
				return Entry{}, fmt.Errorf("该浏览器已登记为「%s」，请复用原现场，不要重复登记", row.Name)
			}
		}
		material, _ = json.Marshal(BrowserBinding{CDPURL: in.CDPURL, Session: entry.Session, Profile: entry.Profile, ExistingSession: in.Session != ""})
	case "state":
		var state struct {
			Cookies []json.RawMessage `json:"cookies"`
			Origins []json.RawMessage `json:"origins"`
		}
		var object map[string]json.RawMessage
		if json.Unmarshal(material, &object) != nil || object == nil || json.Unmarshal(material, &state) != nil || (object["cookies"] == nil && object["origins"] == nil) {
			return Entry{}, fmt.Errorf("状态文件必须是含 cookies 或 origins 的 JSON 对象")
		}
	case "request":
		var request struct {
			Method  string            `json:"method"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
			Body    string            `json:"body,omitempty"`
		}
		if json.Unmarshal(material, &request) != nil || request.Method == "" {
			return Entry{}, fmt.Errorf("请求材料需要 method、url、headers，可选 body")
		}
		target, err := url.Parse(request.URL)
		if err != nil || target.User != nil || target.Scheme+"://"+target.Host != entry.Origin || target.Host == "" {
			return Entry{}, fmt.Errorf("请求 URL 必须属于适用站点")
		}
	default:
		return Entry{}, fmt.Errorf("kind 只能是 browser、state、request 或 headers")
	}
	dir, _ := path(cases, entry.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Entry{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "material.json"), material, 0o600); err != nil {
		return Entry{}, err
	}
	raw, _ := json.MarshalIndent(entry, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "entry.json"), raw, 0o600); err != nil {
		return Entry{}, err
	}
	return entry, nil
}

func localCDPHost(host string) bool {
	if strings.EqualFold(strings.TrimSpace(host), "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
}

func sameCDP(a, b string) bool {
	if b == "" {
		return false
	}
	x, ex := url.Parse(a)
	y, ey := url.Parse(b)
	if ex != nil || ey != nil {
		return false
	}
	return cdpPort(x) == cdpPort(y) && cdpHostKey(x.Hostname()) == cdpHostKey(y.Hostname())
}

func cdpPort(u *url.URL) string {
	if u.Port() != "" {
		return u.Port()
	}
	if u.Scheme == "https" || u.Scheme == "wss" {
		return "443"
	}
	return "80"
}

func cdpHostKey(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "localhost" {
		return "loopback"
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	if addr.Unmap().IsLoopback() {
		return "loopback"
	}
	return addr.Unmap().String()
}

func List(cases string) ([]Entry, error) {
	dirs, err := os.ReadDir(root(cases))
	if os.IsNotExist(err) {
		return []Entry{}, nil
	}
	if err != nil {
		return nil, err
	}
	rows := []Entry{}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		entry, err := Get(cases, d.Name())
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		rows = append(rows, entry)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].CreatedAt.Before(rows[j].CreatedAt) })
	return rows, nil
}

func Get(cases, id string) (Entry, error) {
	dir, err := path(cases, id)
	if err != nil {
		return Entry{}, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "entry.json"))
	if err != nil {
		return Entry{}, err
	}
	var entry Entry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return Entry{}, err
	}
	if entry.ID != id {
		return Entry{}, fmt.Errorf("登录材料身份不匹配")
	}
	lease, err := readLease(dir)
	if err != nil {
		return Entry{}, err
	}
	entry.Lease = lease
	return entry, nil
}

func Material(cases, id string) ([]byte, error) {
	if _, err := Get(cases, id); err != nil {
		return nil, err
	}
	dir, _ := path(cases, id)
	return os.ReadFile(filepath.Join(dir, "material.json"))
}

func Delete(cases, id string) error {
	entry, err := Get(cases, id)
	if err != nil {
		return err
	}
	if entry.Lease != nil {
		return fmt.Errorf("浏览器现场仍被占用，请先归还或恢复")
	}
	dir, _ := path(cases, id)
	for _, name := range []string{"material.json", "control-session.json", "state-export.json"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := os.Remove(filepath.Join(dir, "entry.json")); err != nil {
		return err
	}
	_ = os.Remove(dir)
	return nil
}
