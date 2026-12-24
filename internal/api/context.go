package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	contextPromptMax = 512 << 10
	contextGraphMax  = 2 << 20
	contextLinesMax  = 300
)

type contextFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func (s *Server) runContext(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	run, ok := s.Store.GetRun(id)
	if !ok || (harnessSession(r) && supportPurpose(run.Purpose)) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这条运行"})
		return
	}
	in, ok := s.Store.GetIntent(run.IntentID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "运行对应的意图不存在"})
		return
	}
	if id, ok := identityOf(r); ok && id.IntentID != run.IntentID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "只能读取自己意图的运行上下文；其他意图通过事实与证据读取"})
		return
	}
	if strings.ContainsAny(in.ID, `/\`) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "意图 id 不合法"})
		return
	}
	out := map[string]any{
		"run_id": run.ID, "intent_id": in.ID, "intent_title": in.Title, "intent_status": in.Status,
		"status": run.Status, "stop_reason": run.StopReason, "tokens": run.Tokens,
	}
	if harnessSession(r) {
		writeJSON(w, http.StatusOK, out)
		return
	}
	dir := filepath.Join(s.CaseRoot, in.ID)
	sakerDir := filepath.Join(dir, ".saker")

	prompt := readCapped(filepath.Join(sakerDir, "prompt.txt"), contextPromptMax)
	steer := []string{}
	if files, _ := filepath.Glob(filepath.Join(sakerDir, "steer-*.txt")); len(files) > 0 {
		sort.Strings(files)
		for _, p := range files {
			if text := readCapped(p, contextPromptMax); text != "" {
				steer = append(steer, text)
			}
		}
	}

	out["prompt"] = prompt
	out["steer"] = steer
	out["graph"] = readRunGraph(dir, run.ID)
	out["declared"] = readJSONLines(filepath.Join(sakerDir, "facts.jsonl"), contextLinesMax, contextGraphMax)
	out["asks"] = readJSONLines(filepath.Join(sakerDir, "ask.jsonl"), contextLinesMax, 256<<10)
	out["files"] = listCaseFiles(dir)
	writeJSON(w, http.StatusOK, out)
}

func readRunGraph(dir, runID string) json.RawMessage {
	if runID == "." || !filepath.IsLocal(runID) || filepath.Base(runID) != runID {
		return nil
	}
	graph := readCapped(filepath.Join(dir, ".saker", "inputs", runID, filepath.FromSlash(graphFile)), contextGraphMax)
	if graph == "" {
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(runInputFile))); os.IsNotExist(err) {
			graph = readCapped(filepath.Join(dir, filepath.FromSlash(graphFile)), contextGraphMax)
		}
	}
	if json.Valid([]byte(graph)) {
		return json.RawMessage(graph)
	}
	return nil
}

func readCapped(path string, max int64) string {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() || st.Size() > max {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func readJSONLines(path string, maxLines int, maxBytes int64) []json.RawMessage {
	text := readCapped(path, maxBytes)
	if text == "" {
		return nil
	}
	out := make([]json.RawMessage, 0, 8)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !json.Valid([]byte(line)) {
			continue
		}
		out = append(out, json.RawMessage(line))
		if len(out) >= maxLines {
			break
		}
	}
	return out
}

func listCaseFiles(dir string) []contextFile {
	out := []contextFile{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	add := func(prefix, name string, size int64) {
		out = append(out, contextFile{Name: prefix + name, Size: size})
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if info, err := e.Info(); err == nil {
			add("", e.Name(), info.Size())
		}
	}
	if sakerDir, err := os.ReadDir(filepath.Join(dir, ".saker")); err == nil {
		for _, e := range sakerDir {
			if e.IsDir() {
				continue
			}
			if info, err := e.Info(); err == nil {
				add(".saker/", e.Name(), info.Size())
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
