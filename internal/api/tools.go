package api

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/platform"
)

type ToolStat struct {
	Tool       string          `json:"tool"`
	Calls      int             `json:"calls"`
	Runs       int             `json:"runs"`
	LastAt     *time.Time      `json:"last_at,omitempty"`
	Local      bool            `json:"local,omitempty"`
	Completed  int             `json:"completed"`
	Failures   int             `json:"failures"`
	DurationMS int64           `json:"duration_ms,omitempty"`
	ErrorKinds []ToolErrorKind `json:"error_kinds,omitempty"`
}

type ToolErrorKind struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

type ArsenalTool struct {
	Name        string   `json:"name"`
	Version     string   `json:"version,omitempty"`
	Size        int64    `json:"size,omitempty"`
	Source      string   `json:"source,omitempty"`
	ManagedBy   string   `json:"managed_by,omitempty"`
	InstalledAt string   `json:"installed_at,omitempty"`
	Dirs        []string `json:"dirs,omitempty"`
}

type toolRoot struct {
	Path         string `json:"path"`
	Bin          string `json:"bin"`
	Source       string `json:"source"`
	Exists       bool   `json:"exists"`
	Resolved     bool   `json:"resolved,omitempty"`
	PathInjected bool   `json:"path_injected,omitempty"`
	Note         string `json:"note,omitempty"`
}

type toolsResponse struct {
	Leaderboard   []ToolStat            `json:"leaderboard"`
	RunsScanned   int                   `json:"runs_scanned"`
	Arsenal       []ArsenalTool         `json:"arsenal"`
	ArsenalDirs   []string              `json:"arsenal_dirs,omitempty"`
	ToolRoots     []toolRoot            `json:"tool_roots,omitempty"`
	ToolRootsNote string                `json:"tool_roots_note,omitempty"`
	Runtime       *runtimeToolsResponse `json:"runtime,omitempty"`
}

type toolFile struct {
	size      int64
	mod       time.Time
	calls     map[string]int
	last      map[string]time.Time
	completed map[string]int
	failures  map[string]int
	duration  map[string]int64
	errors    map[string]map[string]int
}

func (s *Server) listTools(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	roots := s.toolRoots()
	arsenal, dirs := s.arsenalTools(roots)
	rows, scanned := s.toolLeaderboard(arsenal)
	runtime := s.runtimeCatalogue(r.Context(), runtimeCatalogueTimeout)
	writeJSON(w, http.StatusOK, toolsResponse{
		Leaderboard:   rows,
		RunsScanned:   scanned,
		Arsenal:       arsenal,
		ArsenalDirs:   dirs,
		ToolRoots:     roots,
		ToolRootsNote: toolRootsNote,
		Runtime:       &runtime,
	})
}

func (s *Server) toolLeaderboard(scannedArsenal ...[]ArsenalTool) ([]ToolStat, int) {
	dir := filepath.Join(s.DataDir, "runs")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0
	}

	type tally struct {
		calls               int
		runs                int
		last                time.Time
		completed, failures int
		duration            int64
		errors              map[string]int
	}
	var arsenal []ArsenalTool
	if len(scannedArsenal) > 0 {
		arsenal = scannedArsenal[0]
	} else {
		arsenal, _ = s.arsenalTools(s.toolRoots())
	}
	localNames := map[string]bool{}
	for _, name := range strings.Fields("gogo curl katana spray playwright proton neutron passive zombie scan loop mitm fetch rg python python3 node") {
		localNames[name] = true
	}
	for _, tool := range arsenal {
		localNames[strings.ToLower(tool.Name)] = true
	}
	byTool := map[string]*tally{}
	scanned := 0

	for _, ent := range ents {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".jsonl") {
			continue
		}
		path := filepath.Join(dir, ent.Name())
		st, err := os.Stat(path)
		if err != nil {
			continue
		}
		scanned++

		s.mu.Lock()
		cached, ok := s.toolCache[path]
		s.mu.Unlock()
		if !ok || cached.size != st.Size() || !cached.mod.Equal(st.ModTime()) {
			cached = readToolCalls(path, st)
			s.mu.Lock()
			s.toolCache[path] = cached
			s.mu.Unlock()
		}

		for tool, n := range cached.calls {
			if strings.HasPrefix(tool, "local:") && !localNames[strings.TrimPrefix(tool, "local:")] {
				continue
			}
			t := byTool[tool]
			if t == nil {
				t = &tally{}
				byTool[tool] = t
			}
			t.calls += n
			t.completed += cached.completed[tool]
			t.failures += cached.failures[tool]
			t.duration += cached.duration[tool]
			for label, count := range cached.errors[tool] {
				if t.errors == nil {
					t.errors = map[string]int{}
				}
				t.errors[label] += count
			}
			t.runs++
			if at := cached.last[tool]; at.After(t.last) {
				t.last = at
			}
		}
	}

	out := make([]ToolStat, 0, len(byTool))
	for tool, t := range byTool {
		row := ToolStat{Tool: tool, Calls: t.calls, Runs: t.runs}
		row.Completed, row.Failures, row.DurationMS = t.completed, t.failures, t.duration
		row.ErrorKinds = topErrorKinds(t.errors, 3)
		if strings.HasPrefix(tool, "local:") {
			row.Tool = strings.TrimPrefix(tool, "local:")
			row.Local = true
		}
		if !t.last.IsZero() {
			at := t.last
			row.LastAt = &at
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Calls != out[j].Calls {
			return out[i].Calls > out[j].Calls
		}
		return out[i].Tool < out[j].Tool
	})
	return out, scanned
}

func readToolCalls(path string, st os.FileInfo) toolFile {
	out := toolFile{
		size:      st.Size(),
		mod:       st.ModTime(),
		calls:     map[string]int{},
		last:      map[string]time.Time{},
		completed: map[string]int{}, failures: map[string]int{}, duration: map[string]int64{},
		errors: map[string]map[string]int{},
	}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 1<<20)
	toolsByCall := map[string]string{}
	first := true
	for {
		line, readErr := reader.ReadString('\n')
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			if first {
				first = false
				if journalFileVersion([]byte(trimmed)) != executor.JournalSchemaVersion {
					return out
				}
			}
			var ev struct {
				Kind       string          `json:"kind"`
				Tool       string          `json:"tool"`
				At         time.Time       `json:"at"`
				CallID     string          `json:"call_id"`
				OK         *bool           `json:"ok"`
				Text       string          `json:"text"`
				DurationMS int64           `json:"duration_ms"`
				Raw        json.RawMessage `json:"raw"`
			}
			if json.Unmarshal([]byte(trimmed), &ev) == nil && ev.Kind == "tool_call" && ev.Tool != "" {
				out.calls[ev.Tool]++
				if ev.CallID != "" {
					toolsByCall[ev.CallID] = ev.Tool
				}
				if ev.Tool == "bash" {
					commands := shellCommands(toolCommand(ev.Raw))
					for _, command := range commands {
						key := "local:" + command
						out.calls[key]++
						if ev.At.After(out.last[key]) {
							out.last[key] = ev.At
						}
					}
				}
				if ev.At.After(out.last[ev.Tool]) {
					out.last[ev.Tool] = ev.At
				}
			}
			if ev.Kind == "tool_result" {
				tool := ev.Tool
				if tool == "" {
					tool = toolsByCall[ev.CallID]
				}
				delete(toolsByCall, ev.CallID)
				if tool != "" {
					out.completed[tool]++
					if failed(ev.OK) {
						out.failures[tool]++
						if label := failureLabel(ev.Text, ev.Raw); label != "" {
							bucket := out.errors[tool]
							if bucket == nil {
								bucket = map[string]int{}
								out.errors[tool] = bucket
							}
							bucket[label]++
						}
					}
					out.duration[tool] += ev.DurationMS
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	return out
}

func (s *Server) toolRoots() []toolRoot {
	if len(s.ArsenalDirs) > 0 {
		out := make([]toolRoot, 0, len(s.ArsenalDirs))
		for _, root := range s.ArsenalDirs {
			out = append(out, newToolRoot(root, "configured"))
		}
		return out
	}
	return defaultToolRoots(s.DataDir)
}

func newToolRoot(root, source string) toolRoot {
	root = filepath.Clean(root)
	out := toolRoot{Path: root, Bin: filepath.Join(root, "bin"), Source: source}
	if st, err := os.Stat(out.Bin); err == nil && st.IsDir() {
		out.Exists = true
	}
	return out
}

const toolRootsNote = "按 harness 数据目录规则推导：scan 工作目录下的 .cyber 优先，其次 ~/.cyber；配置里显式的 misc.data_dir 与 scan 可执行文件旁的 .cyber 读不到，以宿主实际配置为准。"

func instanceDataDir(projectDir string) string {
	clean := filepath.Clean(projectDir)
	if filepath.Base(filepath.Dir(clean)) == "projects" {
		return filepath.Dir(filepath.Dir(clean))
	}
	return clean
}

func defaultToolRoots(projectDir string) []toolRoot {
	instance := instanceDataDir(projectDir)
	var roots []toolRoot
	if legacy := newToolRoot(filepath.Join(instance, "arsenal"), "instance"); legacy.Exists {
		roots = append(roots, legacy)
	}

	harnessData := filepath.Join(instance, ".cyber")
	harness := newToolRoot(filepath.Join(harnessData, "arsenal"), "harness")
	if st, err := os.Stat(harnessData); err == nil && st.IsDir() {
		harness.Resolved = true
		harness.PathInjected = true
		if !harness.Exists {
			harness.Note = "harness 解析到此，还没有装任何工具"
		}
	} else {
		harness.Note = "scan 工作目录下还没有 .cyber；harness 回退到用户目录"
	}
	roots = append(roots, harness)

	if home, err := os.UserHomeDir(); err == nil {
		user := newToolRoot(filepath.Join(home, ".cyber", "arsenal"), "user")
		user.Resolved = !harness.Resolved
		user.PathInjected = user.Resolved
		if harness.Resolved {
			user.Note = "harness 已改用 scan 工作目录下的 .cyber，这里不进 PATH"
		}
		roots = append(roots, user)
	}
	return roots
}

func (s *Server) arsenalTools(roots []toolRoot) ([]ArsenalTool, []string) {
	seen := map[string]bool{}
	byName := map[string][]ArsenalTool{}
	var dirs []string
	for _, root := range roots {
		bin := root.Bin
		st, err := os.Stat(bin)
		if err != nil || !st.IsDir() || seen[bin] {
			continue
		}
		seen[bin] = true
		dirs = append(dirs, bin)

		manifest := readArsenalManifest(filepath.Join(root.Path, "manifest.json"))
		ents, err := os.ReadDir(bin)
		if err != nil {
			continue
		}
		for _, ent := range ents {
			name := ent.Name()
			if ent.IsDir() || strings.HasPrefix(name, ".") {
				continue
			}
			name = platform.TrimExecutableSuffix(name)
			info, err := ent.Info()
			if err != nil {
				continue
			}
			row := ArsenalTool{Name: name, Size: info.Size(), Dirs: []string{bin}}
			if m, ok := manifest[name]; ok {
				row.Version = m.Version
				row.Source = m.Source
				row.ManagedBy = m.ManagedBy
				row.InstalledAt = m.InstalledAt
			}
			byName[name] = append(byName[name], row)
		}
	}

	out := make([]ArsenalTool, 0, len(byName))
	for _, rows := range byName {
		pick := rows[0]
		var where []string
		for _, row := range rows {
			where = append(where, row.Dirs[0])
			switch {
			case pick.Version == "" && row.Version != "":
				pick = row
			case row.Version == pick.Version && row.Size > pick.Size:
				pick = row
			}
		}
		for i, dir := range where {
			if dir == pick.Dirs[0] {
				where[0], where[i] = where[i], where[0]
				break
			}
		}
		pick.Dirs = where
		out = append(out, pick)
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out, dirs
}

type arsenalManifestEntry struct {
	Version     string `json:"version"`
	InstalledAt string `json:"installed_at"`
	Source      string `json:"source"`
	ManagedBy   string `json:"managed_by"`
}

func readArsenalManifest(path string) map[string]arsenalManifestEntry {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var m map[string]arsenalManifestEntry
	if json.Unmarshal(data, &m) != nil {
		return nil
	}
	return m
}

func topErrorKinds(counts map[string]int, n int) []ToolErrorKind {
	if len(counts) == 0 {
		return nil
	}
	out := make([]ToolErrorKind, 0, len(counts))
	for label, count := range counts {
		out = append(out, ToolErrorKind{Label: label, Count: count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Label < out[j].Label
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

func failed(ok *bool) bool {
	return ok != nil && !*ok
}

func failureLabel(text string, raw json.RawMessage) string {
	candidates := make([]string, 0, 4)
	if strings.TrimSpace(text) != "" {
		candidates = append(candidates, text)
	}
	candidates = append(candidates, resultTexts(raw)...)
	for _, candidate := range candidates {
		for _, line := range strings.Split(candidate, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if label := normalizeFailureLine(line); label != "" {
				return label
			}
		}
	}
	return "other failure"
}

func resultTexts(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return []string{plain}
	}
	var envelope struct {
		ToolResult struct {
			Output []json.RawMessage `json:"output"`
		} `json:"tool_result"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return nil
	}
	out := make([]string, 0, len(envelope.ToolResult.Output))
	for _, item := range envelope.ToolResult.Output {
		if text := outputText(item); text != "" {
			out = append(out, text)
		}
	}
	return out
}

func outputText(item json.RawMessage) string {
	var str string
	if json.Unmarshal(item, &str) == nil {
		return str
	}
	var probe struct {
		Text json.RawMessage `json:"text"`
	}
	if json.Unmarshal(item, &probe) != nil || len(probe.Text) == 0 {
		return ""
	}
	if json.Unmarshal(probe.Text, &str) == nil {
		return str
	}
	var nested struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(probe.Text, &nested) == nil {
		return nested.Text
	}
	return ""
}

func normalizeFailureLine(line string) string {
	for _, marker := range []string{"[exit code: ", "exit code: ", "exit status ", "exit code "} {
		if i := strings.Index(line, marker); i >= 0 {
			if code, err := strconv.ParseInt(leadingToken(line[i+len(marker):]), 10, 64); err == nil {
				return "exit code " + strconv.FormatInt(code, 10)
			}
		}
	}
	if strings.Contains(line, "unsupported flag ") {
		return "unsupported flag"
	}
	for _, known := range []struct{ needle, label string }{
		{"executable file not found", "executable file not found"},
		{"command not found", "command not found"},
		{"No such file or directory", "no such file or directory"},
		{"no such file or directory", "no such file or directory"},
		{"permission denied", "permission denied"},
		{"Permission denied", "permission denied"},
		{"Traceback (most recent call last)", "Traceback"},
		{"context deadline exceeded", "timeout"},
		{"timed out", "timeout"},
	} {
		if strings.Contains(line, known.needle) {
			return known.label
		}
	}
	return ""
}

func leadingToken(s string) string {
	s = strings.TrimLeft(s, " \t:=[(")
	var b strings.Builder
	for _, r := range s {
		if r == ' ' || r == '\t' || r == ']' || r == ')' || r == ',' || r == ':' {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}
