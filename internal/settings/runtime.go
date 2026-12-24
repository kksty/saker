package settings

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/kksty/saker/internal/ws"
)

const (
	defaultTrafficBodyStorage        = "disk"
	defaultTrafficBodyMaxBytes       = int64(8 << 20)
	defaultTrafficBodyRetentionBytes = int64(2 << 30)

	trafficEventEnvelopeReserve = int64(1 << 20)
)

func maxTrafficBodyBytes() int64 {
	return (ws.MaxMessage - trafficEventEnvelopeReserve) / 2
}

const MaxTrafficBodyRetentionBytes = int64(1 << 40)

type TrafficRetention struct {
	Bytes    int64
	Default  int64
	Min      int64
	Max      int64
	Explicit bool
	Source   string
}

func (s *Store) TrafficRetention() TrafficRetention {
	r := TrafficRetention{
		Default: defaultTrafficBodyRetentionBytes,
		Max:     MaxTrafficBodyRetentionBytes,
	}
	bodyMax := defaultTrafficBodyMaxBytes
	if s != nil && s.harness != "" {
		if _, doc, err := s.readDocument(); err == nil {
			if traffic := mapGet(doc, "traffic"); traffic != nil && traffic.Kind == yaml.MappingNode {
				if n, err := int64Field(traffic, "body_max_bytes"); err == nil && n > 0 {
					bodyMax = n
				}
				if mapGet(traffic, "body_retention_bytes") != nil {
					if n, err := int64Field(traffic, "body_retention_bytes"); err == nil && n > 0 {
						r.Bytes = n
						r.Explicit = true
					}
				}
			}
		}
	}
	if r.Bytes <= 0 {
		r.Bytes = r.Default
	}
	r.Min = 2 * bodyMax
	if r.Explicit {
		r.Source = "操作员 cyber.yaml 顶层 traffic.body_retention_bytes（所有项目共享该 scan 节点的捕获目录）"
	} else {
		r.Source = "默认值（cyber.yaml 未显式设置 traffic.body_retention_bytes；所有项目共享该 scan 节点的捕获目录）"
	}
	return r
}

func (s *Store) ValidateTrafficBodyRetention(bytes int64) error {
	if bytes < 0 {
		return fmt.Errorf("traffic_body_retention_bytes 不能为负数（0 表示使用默认 %d 字节）", defaultTrafficBodyRetentionBytes)
	}
	if bytes == 0 {
		return nil
	}
	min := s.TrafficRetention().Min
	if bytes < min {
		return fmt.Errorf("traffic_body_retention_bytes 至少要为 body_max_bytes 的两倍（当前至少 %d 字节）", min)
	}
	if bytes > MaxTrafficBodyRetentionBytes {
		return fmt.Errorf("traffic_body_retention_bytes 不能超过 1 TiB（%d 字节）", MaxTrafficBodyRetentionBytes)
	}
	return nil
}

func (s *Store) SetTrafficBodyRetention(bytes int64) error {
	if s.harness == "" {
		return fmt.Errorf("没有 harness 配置路径：设置 SAKER_HARNESS_CONFIG")
	}
	if err := s.ValidateTrafficBodyRetention(bytes); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	root, doc, err := s.readDocument()
	if err != nil {
		return err
	}
	traffic := mapGet(doc, "traffic")
	switch {
	case traffic == nil:
		traffic = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapSet(doc, "traffic", traffic)
	case traffic.Kind != yaml.MappingNode:
		return fmt.Errorf("harness 配置的 traffic 段必须是映射")
	}
	if bytes == 0 {
		mapDelete(traffic, "body_retention_bytes")
	} else {
		mapSet(traffic, "body_retention_bytes", intScalar(bytes))
	}
	if err := validateTraffic(traffic); err != nil {
		return err
	}
	return s.writeHarnessDocument(root)
}

func (s *Store) writeHarnessDocument(root *yaml.Node) error {
	flattenLegacyExtensions(documentRoot(root))
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(4)
	if err := enc.Encode(root); err != nil {
		return fmt.Errorf("编码 %s：%w", s.harness, err)
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("编码 %s：%w", s.harness, err)
	}
	return writeFileAtomic(s.harness, buf.Bytes())
}

func (s *Store) runtimeDocument() (*yaml.Node, error) {
	root := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	doc := root.Content[0]
	if s.harness != "" {
		var err error
		root, doc, err = s.readDocument()
		if err != nil {
			return nil, err
		}
		flattenLegacyExtensions(doc)
		if misc := mapGet(doc, "misc"); misc != nil {
			if dataDir := scalar(mapGet(misc, "data_dir")); dataDir != "" && !filepath.IsAbs(dataDir) {
				sourceDir, err := filepath.Abs(filepath.Dir(s.harness))
				if err != nil {
					return nil, err
				}
				setScalar(misc, "data_dir", filepath.Join(sourceDir, dataDir))
			}
		}
	}
	m := s.Effective()
	llm := ensureMapping(doc, "llm")
	mapDelete(llm, "providers")
	mapDelete(llm, "active_profile")
	for _, key := range []string{"pricing", "tier", "api_keys", "max_concurrency", "fallback", "paused"} {
		mapDelete(llm, key)
	}
	setScalar(llm, "provider", m.Provider)
	setScalar(llm, "base_url", m.BaseURL)
	setScalar(llm, "api_key", m.APIKey)
	setScalar(llm, "model", m.Model)
	setIntOrDelete(llm, "context_window", m.ContextWindow)
	setIntOrDelete(llm, "max_tokens", m.MaxTokens)

	if err := ensureTraffic(doc); err != nil {
		return nil, err
	}
	if err := validateRootDocument(doc); err != nil {
		return nil, err
	}
	return root, nil
}

func (s *Store) ValidateRuntimeConfig() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.runtimeDocument()
	return err
}

func (s *Store) RuntimeConfig(dir string) (string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	root, err := s.runtimeDocument()
	if err != nil {
		return "", err
	}
	return writeRuntimeDocument(dir, "runtime", root)
}

func (s *Store) SharedRuntimeConfig(dir string) (string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	root, err := s.runtimeDocument()
	if err != nil {
		return "", err
	}
	shared, err := projectSharedDocument(root)
	if err != nil {
		return "", err
	}
	return writeRuntimeDocument(dir, "shared", shared)
}

func writeRuntimeDocument(dir, prefix string, root *yaml.Node) (string, error) {
	data, err := yaml.Marshal(root)
	if err != nil {
		return "", fmt.Errorf("编码宿主运行配置失败")
	}
	digest := sha256.Sum256(data)
	path, err := filepath.Abs(filepath.Join(dir, fmt.Sprintf("%s-%x.yaml", prefix, digest[:12])))
	if err != nil {
		return "", err
	}
	if err := writeFileAtomic(path, data); err != nil {
		return "", err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func (s *Store) SecretValues() []string {
	values := []string{s.Effective().APIKey}
	if root, doc, err := s.readDocument(); err == nil {
		if gateway := sectionNode(doc, "gateway"); gateway != nil && gateway.Kind == yaml.MappingNode {
			for i := 1; i < len(gateway.Content); i += 2 {
				for _, field := range []string{"key", "url", "proxy"} {
					value := mapGet(gateway.Content[i], field)
					if value != nil && value.Tag == "!!str" && scalar(value) != "" {
						values = append(values, scalar(value))
					}
				}
			}
		}
		var walk func(*yaml.Node)
		walk = func(node *yaml.Node) {
			if node.Kind == yaml.MappingNode {
				for i := 0; i+1 < len(node.Content); i += 2 {
					key, value := node.Content[i].Value, node.Content[i+1]
					if key == "api_key" && value.Kind == yaml.ScalarNode {
						values = append(values, value.Value)
					}
					if key == "api_keys" {
						for _, item := range value.Content {
							if item.Kind == yaml.ScalarNode {
								values = append(values, item.Value)
							}
						}
					}
					walk(value)
				}
			} else {
				for _, item := range node.Content {
					walk(item)
				}
			}
		}
		walk(root)
	}
	return values
}

func ensureTraffic(doc *yaml.Node) error {
	traffic := mapGet(doc, "traffic")
	switch {
	case traffic == nil:
		traffic = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapSet(doc, "traffic", traffic)
	case traffic.Kind != yaml.MappingNode:
		return fmt.Errorf("harness 配置的 traffic 段必须是映射")
	}
	if mapGet(traffic, "body_storage") == nil {
		setScalar(traffic, "body_storage", defaultTrafficBodyStorage)
	}
	if mapGet(traffic, "body_max_bytes") == nil {
		mapSet(traffic, "body_max_bytes", intScalar(defaultTrafficBodyMaxBytes))
	}
	if mapGet(traffic, "body_retention_bytes") == nil {
		mapSet(traffic, "body_retention_bytes", intScalar(defaultTrafficBodyRetentionBytes))
	}
	if err := validateTraffic(traffic); err != nil {
		return err
	}
	return validateTrafficFrameBudget(traffic)
}

func validateTraffic(traffic *yaml.Node) error {
	storage := strings.ToLower(scalar(mapGet(traffic, "body_storage")))
	if storage == "" {
		storage = "none"
	}
	if storage != "none" && storage != "disk" {
		return fmt.Errorf("harness 配置的 traffic.body_storage 必须是 none 或 disk（当前 %q）", storage)
	}
	maxBytes, err := int64Field(traffic, "body_max_bytes")
	if err != nil {
		return err
	}
	retention, err := int64Field(traffic, "body_retention_bytes")
	if err != nil {
		return err
	}
	if maxBytes < 0 || retention < 0 {
		return fmt.Errorf("harness 配置的 traffic 上限不能为负（body_max_bytes=%d, body_retention_bytes=%d）", maxBytes, retention)
	}
	if maxBytes == 0 {
		maxBytes = defaultTrafficBodyMaxBytes
	}
	if retention == 0 {
		retention = defaultTrafficBodyRetentionBytes
	}
	if maxBytes > retention/2 {
		return fmt.Errorf("harness 配置的 traffic 限制不成立：body_max_bytes(%d) 不能超过 body_retention_bytes(%d) 的一半", maxBytes, retention)
	}
	return nil
}

func validateTrafficFrameBudget(traffic *yaml.Node) error {
	maxBytes, err := int64Field(traffic, "body_max_bytes")
	if err != nil {
		return err
	}
	if maxBytes == 0 {
		maxBytes = defaultTrafficBodyMaxBytes
	}
	if limit := maxTrafficBodyBytes(); maxBytes > limit {
		return fmt.Errorf("harness 配置的 traffic.body_max_bytes(%d) 超出 AOP 单帧上限：请求与响应两份正文加信封必须不超过 %d 字节，单份正文最多 %d 字节", maxBytes, int64(ws.MaxMessage), limit)
	}
	return nil
}

var sharedRootKeys = map[string]bool{
	"llm": true, "traffic": true, "agent": true, "inbox": true,
	"node": true, "output": true, "misc": true, "gateway": true,
}

func projectSharedDocument(root *yaml.Node) (*yaml.Node, error) {
	doc := documentRoot(root)
	if doc == nil || doc.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("harness 配置根节点必须是映射")
	}
	shared := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		key, value := doc.Content[i], doc.Content[i+1]
		if !sharedRootKeys[key.Value] {
			continue
		}
		shared.Content = append(shared.Content, key, value)
	}
	return &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{shared}}, nil
}

func flattenLegacyExtensions(doc *yaml.Node) {
	legacy := mapGet(doc, "extensions")
	if legacy == nil {
		return
	}
	mapDelete(doc, "extensions")
	if legacy.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(legacy.Content); i += 2 {
		key := legacy.Content[i].Value
		if key == "" || mapGet(doc, key) != nil {
			continue
		}
		mapSet(doc, key, legacy.Content[i+1])
	}
}

func sectionNode(doc *yaml.Node, key string) *yaml.Node {
	if node := mapGet(doc, key); node != nil {
		return node
	}
	return mapGet(mapGet(doc, "extensions"), key)
}

func validateRootDocument(doc *yaml.Node) error {
	if doc == nil || doc.Kind != yaml.MappingNode {
		return fmt.Errorf("harness 配置根节点必须是映射")
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		if doc.Content[i].Value == "extensions" {
			return fmt.Errorf("harness 配置根节点不能有 extensions: 信封；扩展段直接写在顶层（例如 mcp:）")
		}
	}
	return nil
}

func intScalar(value int64) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.FormatInt(value, 10)}
}

func int64Field(node *yaml.Node, key string) (int64, error) {
	value := mapGet(node, key)
	if value == nil || strings.TrimSpace(value.Value) == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(strings.TrimSpace(value.Value), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("harness 配置的 %s 不是整数：%q", key, value.Value)
	}
	return n, nil
}
