// Package skills ships the harness Skills that Saker hands to every executor.
//
// cyber-harness loads a Skill by name or by file path (`-s`), and resolves
// `.cyber/skills/<name>/SKILL.md` relative to the working directory. Saker
// embeds its own skills in the binary, writes them to the data dir at startup,
// and passes absolute paths — so the contract travels with the version instead
// of being re-pasted into every prompt (docs/06, D23).
package skills

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed assets
var assets embed.FS

// Report is the skill the report run receives. Executors get no mandatory
// skill: their handoff contract lives in the dispatch prompt, where it cannot
// fail to load (D32). Like Commander it is role material: its frontmatter marks
// it internal, so the harness hides it from the executor-facing skill list and
// Resolve refuses to select it for an executor. Collaborate is different: it is
// discoverable content installed under .cyber/skills and read only when the
// executor needs it.
const Report = "saker-report"

// Collaborate documents the per-run participant API. Harness lists it in the
// system prompt by name/description; the body is read on demand, not pasted into
// every dispatch.
const Collaborate = "collaborate"

// Commander is the skill the commander session receives (D78). It documents the
// control-plane API the commander calls with its own tools; saker drops the
// file into the data dir and lets harness expand `/skill:commander` inside the
// session instead of pasting the body into every prompt.
const Commander = "commander"

// Ensure materialises the embedded skills under dir/<name>/SKILL.md and returns
// their absolute paths. It rewrites a file only when the content differs, so
// restarting the control plane does not churn the disk.
func Ensure(dir string) ([]string, error) {
	var out []string
	err := fs.WalkDir(assets, "assets", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(filepath.ToSlash(p), "assets/")
		data, err := assets.ReadFile(p)
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if cur, err := os.ReadFile(dst); err == nil && string(cur) == string(data) {
			if filepath.Base(dst) == "SKILL.md" {
				out = append(out, dst)
			}
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return err
		}
		if filepath.Base(dst) == "SKILL.md" {
			out = append(out, dst)
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// Install exposes one embedded skill in a harness discovery directory
// (<dir>/<name>/SKILL.md). Harness loads `.cyber/skills` relative to its
// working directory, so a host started in <data> finds a skill dropped under
// <data>/.cyber/skills and a session can expand `/skill:<name>` itself — saker
// does not paste the body into the prompt (D78). Rewrites only on change.
func Install(name, dir string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("skill 名为空")
	}
	data, err := assets.ReadFile("assets/" + name + "/SKILL.md")
	if err != nil {
		return "", fmt.Errorf("内置 skill %s：%w", name, err)
	}
	dst := filepath.Join(dir, name, "SKILL.md")
	if cur, err := os.ReadFile(dst); err == nil && string(cur) == string(data) {
		return dst, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return dst, err
	}
	return dst, os.WriteFile(dst, data, 0o644)
}

// Body returns the embedded body of one skill, with its frontmatter removed.
// A role-only skill (the report outline) is injected into that role's turn
// instead of being installed in the harness discovery directory, where every
// session on the host would share it.
func Body(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("skill 名为空")
	}
	data, err := assets.ReadFile("assets/" + name + "/SKILL.md")
	if err != nil {
		return "", fmt.Errorf("内置 skill %s：%w", name, err)
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if strings.HasPrefix(text, "---\n") {
		if end := strings.Index(text[4:], "\n---"); end >= 0 {
			text = text[4+end+4:]
		}
	}
	return strings.TrimSpace(text), nil
}

// Stage copies resolved skills into the run workspace and returns their paths
// relative to workDir. The harness's file tools resolve relative paths inside
// the session workspace and reject an absolute path outside it; passing a
// control-plane path therefore made the model rely on a shell to read the
// contract. A skill directory is copied whole so adjacent assets keep working;
// a standalone file is copied under a directory of its own. One source file is
// copied once even if the caller lists it twice: the same asset under two names
// reads as two contracts. Same-named skills from different directories keep
// both copies, suffixed.
func Stage(workDir string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	base := filepath.Join(workDir, ".saker", "skills")
	if err := os.RemoveAll(base); err != nil {
		return nil, fmt.Errorf("清理技能目录：%w", err)
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return nil, fmt.Errorf("创建技能目录：%w", err)
	}
	var out []string
	used := make(map[string]bool, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, fmt.Errorf("读取技能 %s：%w", p, err)
		}
		if seen[abs] {
			continue // the same source staged twice is one file, not two contracts
		}
		seen[abs] = true
		info, err := os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("读取技能 %s：%w", p, err)
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return nil, fmt.Errorf("技能文件为空或不是普通文件：%s", p)
		}
		name := stageSkillName(abs)
		unique := name
		for n := 2; used[unique]; n++ {
			unique = fmt.Sprintf("%s-%d", name, n)
		}
		used[unique] = true
		var rel string
		if filepath.Base(abs) == "SKILL.md" {
			dst := filepath.Join(base, unique)
			if err := os.CopyFS(dst, os.DirFS(filepath.Dir(abs))); err != nil {
				return nil, fmt.Errorf("复制技能 %s：%w", p, err)
			}
			rel = filepath.Join(".saker", "skills", unique, "SKILL.md")
		} else {
			dst := filepath.Join(base, unique, filepath.Base(abs))
			data, err := os.ReadFile(abs)
			if err != nil {
				return nil, fmt.Errorf("读取技能 %s：%w", p, err)
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return nil, fmt.Errorf("创建技能目录：%w", err)
			}
			if err := os.WriteFile(dst, data, 0o644); err != nil {
				return nil, fmt.Errorf("复制技能 %s：%w", p, err)
			}
			rel = filepath.Join(".saker", "skills", unique, filepath.Base(abs))
		}
		out = append(out, filepath.ToSlash(rel))
	}
	return out, nil
}

// stageSkillName turns a resolved file into a stable, path-safe directory name.
// SKILL.md uses its parent directory (the skill name); a standalone file uses
// its basename without the extension.
func stageSkillName(abs string) string {
	name := strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs))
	if filepath.Base(abs) == "SKILL.md" {
		name = filepath.Base(filepath.Dir(abs))
	}
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		name = "skill"
	}
	var b strings.Builder
	for _, r := range name {
		switch r {
		case '/', '\\', ':', 0:
			b.WriteRune('-')
		default:
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "skill"
	}
	return b.String()
}

// Resolve turns a list of names or paths into absolute SKILL.md paths.
//
// A bare name is looked up under base/<name>/SKILL.md (the extracted copy); a
// path is used as given. An explicit selection must resolve completely: a
// partial list would silently discard part of the operator's run contract.
// Role-only material (frontmatter internal: true) is refused: the commander
// skill and the report outline belong to their own roles, and the marker that
// hides them from the harness list must mean the same thing here.
func Resolve(list []string, base string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		p, err := ResolveOne(item, base)
		if err != nil {
			return nil, err
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out, nil
}

// ResolveOne applies Resolve's rules to one entry. Callers that must report
// which entry of a selection failed use it instead of parsing Resolve's error:
// the same rejection can come from an instance-level default or from the intent
// itself, and the way out differs.
func ResolveOne(item, base string) (string, error) {
	item = strings.TrimSpace(item)
	if item == "" {
		return "", fmt.Errorf("技能名为空")
	}
	p := item
	if !strings.ContainsAny(item, `/\\`) && !strings.HasSuffix(strings.ToLower(item), ".md") {
		p = filepath.Join(base, item, "SKILL.md")
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	st, err := os.Stat(p)
	if err != nil {
		return "", fmt.Errorf("读取技能 %s：%w", item, err)
	}
	if !st.Mode().IsRegular() || st.Size() == 0 {
		return "", fmt.Errorf("技能文件为空或不是普通文件：%s", item)
	}
	if isRoleOnlyFile(p) {
		return "", fmt.Errorf("技能 %s 是角色专用材料（internal: true），不作为执行者候选", item)
	}
	return p, nil
}

// isRoleOnlyFile reports whether a skill file declares itself role material.
// The marker is the same one the harness reads, so display and selection cannot
// drift apart: a file hidden from the executor skill list is also refused here.
// A file that cannot be read is left to the caller's stat/read error.
func isRoleOnlyFile(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return false
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return false
	}
	for _, line := range strings.Split(text[4:4+end], "\n") {
		if strings.TrimSpace(line) == "internal: true" {
			return true
		}
	}
	return false
}

// Installed lists the skill names a dispatch can resolve from base: a
// directory holding a non-empty SKILL.md that is not role material, sorted. It
// performs the same lookup Resolve does for a bare name, so a name in this list
// is selectable and every other name would fail dispatch after the intent was
// already recorded.
func Installed(base string) []string {
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(base, e.Name(), "SKILL.md")
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			continue
		}
		if isRoleOnlyFile(p) {
			continue
		}
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// Names lists the embedded skill names, for help text and diagnostics.
func Names() []string {
	var out []string
	entries, err := assets.ReadDir("assets")
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}
