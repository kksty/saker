package aopexec

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

func sessionToolEnv(caseDir string) map[string]string {
	if strings.TrimSpace(caseDir) == "" {
		return nil
	}
	handoffDir := filepath.Join(caseDir, ".saker")
	raw, err := os.ReadFile(filepath.Join(handoffDir, "identity.json"))
	if err != nil {
		return nil
	}
	var id struct {
		APIBase   string `json:"api_base"`
		ProjectID string `json:"project_id"`
		IntentID  string `json:"intent_id"`
	}
	if err := json.Unmarshal(raw, &id); err != nil {
		return nil
	}
	api := strings.TrimRight(strings.TrimSpace(id.APIBase), "/")
	project := strings.TrimSpace(id.ProjectID)
	if api == "" || project == "" {
		return nil
	}
	env := map[string]string{
		"SAKER_API":     api,
		"SAKER_PROJECT": project,
		"SAKER_SELF":    strings.TrimSpace(id.IntentID),
		"SAKER_AGENT":   api + "/agent/" + project + "/api",
		"SAKER_BATTLE":  api + "/p/" + project + "/api",
		"API":           api + "/agent/" + project + "/api",
		"BATTLE":        api + "/p/" + project + "/api",
		"SELF":          strings.TrimSpace(id.IntentID),
	}
	if auth, err := os.ReadFile(filepath.Join(handoffDir, "auth")); err == nil {
		if line := strings.TrimSpace(string(auth)); line != "" {
			env["SAKER_AUTH"] = line
			env["AUTH"] = line
		}
	}
	if bin := strings.TrimSpace(os.Getenv("SAKER_BIN")); bin != "" {
		env["SAKER_BIN"] = filepath.ToSlash(bin)
	} else if bin, err := os.Executable(); err == nil {
		if abs, absErr := filepath.Abs(bin); absErr == nil {
			bin = abs
		}
		env["SAKER_BIN"] = filepath.ToSlash(bin)
	}
	return env
}
