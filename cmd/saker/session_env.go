package main

import (
	"os"
	"path/filepath"
	"strings"
)

const sessionEnvScript = `# saker session environment (no secrets in this file).
SAKER_BIN=@SAKER_BIN@
export SAKER_BIN
_saker_dir=""
_saker_walk="$PWD"
while [ -n "$_saker_walk" ]; do
    if [ -f "$_saker_walk/.saker/identity.json" ]; then _saker_dir="$_saker_walk"; break; fi
    [ "$_saker_walk" = "/" ] && break
    _saker_walk=$(dirname "$_saker_walk")
done
if [ -n "$_saker_dir" ]; then
    _saker_id="$_saker_dir/.saker/identity.json"
    SAKER_API=$(sed -n 's/.*"api_base": *"\([^"]*\)".*/\1/p' "$_saker_id")
    SAKER_PROJECT=$(sed -n 's/.*"project_id": *"\([^"]*\)".*/\1/p' "$_saker_id")
    SAKER_SELF=$(sed -n 's/.*"intent_id": *"\([^"]*\)".*/\1/p' "$_saker_id")
    SAKER_AGENT="$SAKER_API/agent/$SAKER_PROJECT/api"
    SAKER_BATTLE="$SAKER_API/p/$SAKER_PROJECT/api"
    if [ -f "$_saker_dir/.saker/auth" ]; then
        SAKER_AUTH=$(cat "$_saker_dir/.saker/auth")
    else
        unset SAKER_AUTH
    fi
    API="$SAKER_AGENT"
    BATTLE="$SAKER_BATTLE"
    AUTH="${SAKER_AUTH:-}"
    SELF="$SAKER_SELF"
    export SAKER_API SAKER_PROJECT SAKER_SELF SAKER_AGENT SAKER_BATTLE SAKER_AUTH API BATTLE AUTH SELF
fi
unset _saker_dir _saker_walk _saker_id
`

const sakerBinPlaceholder = "@SAKER_BIN@"

func sessionEnvContent() string {
	bin := ""
	if p, err := os.Executable(); err == nil {
		if abs, absErr := filepath.Abs(p); absErr == nil {
			p = abs
		}
		bin = filepath.ToSlash(p)
	}
	return strings.Replace(sessionEnvScript, sakerBinPlaceholder, shellSingleQuote(bin), 1)
}

func shellSingleQuote(s string) string {
	if s == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func sessionEnvPath(dataDir string) string {
	return filepath.Join(dataDir, "harness", "session-env.sh")
}

func writeSessionEnv(dataDir string) (string, error) {
	path := sessionEnvPath(dataDir)
	content := sessionEnvContent()
	if cur, err := os.ReadFile(path); err == nil && string(cur) == content {
		return path, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", err
	}
	return path, nil
}
