package assets

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/ledger"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const MaxRecords = 2000

const MaxHosts = 500

type Record struct {
	IP         string `json:"ip"`
	Port       string `json:"port"`
	Protocol   string `json:"protocol"`
	Status     string `json:"status"`
	URI        string `json:"uri"`
	Host       string `json:"host"`
	Title      string `json:"title"`
	Midware    string `json:"midware"`
	Frameworks []struct {
		Name       string `json:"name"`
		Attributes struct {
			Version string `json:"version"`
		} `json:"attributes"`
	} `json:"frameworks"`
	Vulns []struct {
		Name string `json:"name"`
	} `json:"vulns"`
	Extracted map[string][]string `json:"extracted"`
}

func (r Record) Version() string {
	var parts []string
	for _, f := range r.Frameworks {
		if f.Name == "" {
			continue
		}
		if v := strings.TrimSpace(f.Attributes.Version); v != "" {
			parts = append(parts, f.Name+"/"+v)
			continue
		}
		parts = append(parts, f.Name)
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

// canonicalHost returns the same host identity RawHost parses from a host
// fact: trimmed, bracketed IPv6 unfolded, and case-folded for deduplication.
func canonicalHost(raw string) (string, bool) {
	host, ok := (model.Fact{Kind: "host", Title: raw}).RawHost()
	if !ok {
		return "", false
	}
	return strings.ToLower(host), true
}

func (r Record) Key() string {
	key, ok := model.RawServiceTitle(r.IP, r.Port)
	if !ok {
		return ""
	}
	return key
}

func ParseJSONL(path string) ([]Record, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(string(b))
	if text == "" {
		return nil, fmt.Errorf("文件是空的")
	}
	if strings.HasPrefix(text, "[") {
		var list []Record
		if err := json.Unmarshal([]byte(text), &list); err != nil {
			return nil, fmt.Errorf("不是合法的结果数组：%w", err)
		}
		return usable(list), nil
	}

	var out []Record
	var bad int
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if len(out) >= MaxRecords {
			break
		}
		var r Record
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			bad++
			continue
		}
		out = append(out, r)
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, fmt.Errorf("存在超过 4MiB 的单行结果（已读入 %d 条），请按主机拆分文件后重试", len(out))
		}
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("没有一条可用结果（%d 行无法解析）", bad)
	}
	return usable(out), nil
}

func usable(in []Record) []Record {
	out := make([]Record, 0, len(in))
	for _, r := range in {
		if r.Key() == "" {
			continue
		}
		if _, err := model.ValidateFactShape("host", nil, r.IP); err != nil {
			continue
		}
		if len(out) >= MaxRecords {
			break
		}
		out = append(out, r)
	}
	return out
}

type Result struct {
	IntentID   string `json:"intent_id"`
	EvidenceID string `json:"evidence_id"`
	Records    int    `json:"records"`
	Hosts      int    `json:"hosts"`
	Facts      int    `json:"facts"`
}

type Importer struct {
	Store    *store.Store
	CaseRoot string
}

func (im *Importer) Import(path string) (Result, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(im.CaseRoot, filepath.FromSlash(path))
	}
	records, err := ParseJSONL(path)
	if err != nil {
		return Result{}, err
	}

	att, err := ledger.AttachImport(im.Store, im.CaseRoot, path, "scan",
		"资产导入 "+time.Now().Format("01-02 15:04"),
		fmt.Sprintf("把 %s 的 %d 条扫描结果导入图谱", filepath.Base(path), len(records)))
	if err != nil {
		return Result{}, err
	}

	res := Result{IntentID: att.IntentID, EvidenceID: att.EvidenceID, Records: len(records)}

	knownHosts := map[string]bool{}
	knownServices := map[string]bool{}
	for _, f := range im.Store.ListFacts("", 0) {
		if host, ok := f.RawHost(); ok {
			knownHosts[strings.ToLower(host)] = true
		}
		if host, port, ok := f.RawService(); ok {
			if key, ok := model.RawServiceTitle(host, port); ok {
				knownServices[key] = true
			}
		}
	}

	byHost := map[string][]Record{}
	var order []string
	for _, r := range records {
		host, ok := canonicalHost(r.IP)
		if !ok {
			continue
		}
		if _, exists := byHost[host]; !exists {
			order = append(order, host)
		}
		byHost[host] = append(byHost[host], r)
	}
	sort.Strings(order)
	if len(order) > MaxHosts {
		order = order[:MaxHosts]
	}
	res.Hosts = len(order)

	for _, ip := range order {
		ports := byHost[ip]
		sort.SliceStable(ports, func(i, j int) bool { return ports[i].Port < ports[j].Port })
		for _, r := range ports {
			key := r.Key()
			if knownServices[key] {
				continue
			}
			if _, err := im.Store.AddFact(model.Fact{
				IntentID:           att.IntentID,
				Kind:               "service",
				Title:              key,
				Summary:            summarise(r),
				Doc:                docFor(r),
				DeclaredConfidence: "observed",
				Origin:             model.OriginDerived,
				EvidenceIDs:        []string{att.EvidenceID},
			}); err != nil {
				return res, err
			}
			knownServices[key] = true
			res.Facts++
		}

		if knownHosts[strings.ToLower(ip)] {
			continue
		}
		if _, err := im.Store.AddFact(model.Fact{
			IntentID:           att.IntentID,
			Kind:               "host",
			Title:              ip,
			Summary:            fmt.Sprintf("%d 个端口开放", len(ports)),
			Doc:                docForHost(ip, ports),
			DeclaredConfidence: "observed",
			Origin:             model.OriginDerived,
			EvidenceIDs:        []string{att.EvidenceID},
		}); err != nil {
			return res, err
		}
		knownHosts[strings.ToLower(ip)] = true
		res.Facts++
	}

	if _, err := im.Store.AddFact(model.Fact{
		IntentID:           att.IntentID,
		Kind:               "note",
		Title:              "资产导入",
		Summary:            fmt.Sprintf("%d 条结果 / %d 个主机", res.Records, res.Hosts),
		Doc:                docForImport(order, byHost),
		DeclaredConfidence: "observed",
		Origin:             model.OriginDerived,
		EvidenceIDs:        []string{att.EvidenceID},
	}); err != nil {
		return res, err
	}
	return res, nil
}

func summarise(r Record) string {
	var parts []string
	if r.Protocol != "" {
		parts = append(parts, r.Protocol)
	}
	if r.Status != "" {
		parts = append(parts, r.Status) //nolint:staticcheck // status is the harness's own field
	}
	if fw := r.Version(); fw != "" {
		parts = append(parts, fw)
	}
	if r.Title != "" {
		parts = append(parts, r.Title)
	}
	if len(r.Vulns) > 0 {
		parts = append(parts, fmt.Sprintf("%d 个漏洞指纹", len(r.Vulns)))
	}
	return strings.Join(parts, " · ")
}

func docFor(r Record) string {
	var b strings.Builder
	if r.URI != "" {
		b.WriteString("URI：" + r.URI + "\n")
	}
	if r.Host != "" {
		b.WriteString("Host 头：" + r.Host + "\n")
	}
	if r.Title != "" {
		b.WriteString("标题：" + r.Title + "\n")
	}
	if r.Midware != "" {
		b.WriteString("中间件：" + r.Midware + "\n")
	}
	if fw := r.Version(); fw != "" {
		b.WriteString("指纹：" + fw + "\n")
	}
	if len(r.Vulns) > 0 {
		names := make([]string, 0, len(r.Vulns))
		for _, v := range r.Vulns {
			if v.Name != "" {
				names = append(names, v.Name)
			}
		}
		sort.Strings(names)
		b.WriteString("漏洞指纹：" + strings.Join(names, ", ") + "\n")
	}
	if len(r.Extracted) > 0 {
		var keys []string
		for k := range r.Extracted {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteString("\n提取到的字段：\n")
		for _, k := range keys {
			vals := r.Extracted[k]
			if len(vals) > 5 {
				vals = vals[:5]
			}
			b.WriteString(fmt.Sprintf("- %s：%s\n", k, strings.Join(vals, ", ")))
		}
	}
	b.WriteString("\n这是扫描器看到的结果，不代表已经验证过这些服务的安全问题（D30）。")
	return b.String()
}

func docForHost(ip string, ports []Record) string {
	var b strings.Builder
	b.WriteString(ip + " 上开放的端口：\n")
	for _, r := range ports {
		line := "- " + r.Port
		if r.Protocol != "" {
			line += " " + r.Protocol
		}
		if r.Title != "" {
			line += " · " + r.Title
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func docForImport(order []string, byHost map[string][]Record) string {
	var b strings.Builder
	for i, ip := range order {
		if i >= 30 {
			b.WriteString(fmt.Sprintf("……其余 %d 个主机\n", len(order)-30))
			break
		}
		b.WriteString(fmt.Sprintf("- %s：%d 个端口\n", ip, len(byHost[ip])))
	}
	return b.String()
}
