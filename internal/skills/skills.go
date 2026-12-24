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

const Report = "saker-report"

const Collaborate = "collaborate"

const Commander = "commander"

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

func Install(name, dir string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("skill 名为空")
	}
	base := "assets/" + name
	skillPath := ""
	err := fs.WalkDir(assets, base, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(p, base+"/")
		data, err := assets.ReadFile(p)
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, name, filepath.FromSlash(rel))
		if rel == "SKILL.md" {
			skillPath = dst
		}
		if cur, err := os.ReadFile(dst); err == nil && string(cur) == string(data) {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		return "", fmt.Errorf("内置 skill %s：%w", name, err)
	}
	if skillPath == "" {
		return "", fmt.Errorf("内置 skill %s 缺少 SKILL.md", name)
	}
	return skillPath, nil
}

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
			continue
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
