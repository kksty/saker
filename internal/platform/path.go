package platform

import (
	"path"
	"strings"
)

func NormalizePath(goos, p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if !IsWindows(goos) {
		return path.Clean(p)
	}
	return normalizeWindowsPath(p)
}

func PathKey(goos, p string) string {
	n := NormalizePath(goos, p)
	if IsWindows(goos) {
		return strings.ToLower(n)
	}
	return n
}

func SamePath(goos, a, b string) bool {
	ka, kb := PathKey(goos, a), PathKey(goos, b)
	return ka != "" && kb != "" && ka == kb
}

func IsAbsolute(goos, p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	if !IsWindows(goos) {
		return strings.HasPrefix(p, "/")
	}
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, `\`) || strings.HasPrefix(p, "/") {
		return true
	}
	return len(p) >= 3 && isDriveLetter(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

func SplitList(goos, value string) []string {
	if value == "" {
		return nil
	}
	sep := ":"
	if IsWindows(goos) {
		sep = ";"
	}
	return strings.Split(value, sep)
}

func IsPathBoundary(b byte) bool {
	switch b {
	case '\\', '/', '"', '\'', '=', ' ', '\t', '\r', '\n', ';', ',':
		return true
	}
	return false
}

func ContainsPathSegment(goos, haystack, needle string) bool {
	n := PathKey(goos, needle)
	if n == "" || n == "." {
		return false
	}
	hay := PathKey(goos, haystack)
	offset := 0
	for {
		i := strings.Index(hay[offset:], n)
		if i < 0 {
			return false
		}
		start := offset + i
		end := start + len(n)
		if (start == 0 || IsPathBoundary(hay[start-1])) &&
			(end == len(hay) || IsPathBoundary(hay[end])) {
			return true
		}
		offset = start + 1
	}
}

func normalizeWindowsPath(p string) string {
	p = strings.ReplaceAll(p, "/", `\`)
	prefix := ""
	rooted := false
	rest := p
	switch {
	case strings.HasPrefix(p, `\\`):
		parts := strings.SplitN(p[2:], `\`, 3)
		if len(parts) >= 2 {
			prefix = `\\` + parts[0] + `\` + parts[1]
			if len(parts) == 3 {
				rest = parts[2]
			} else {
				rest = ""
			}
		} else {
			prefix, rest = `\\`, p[2:]
		}
		rooted = true
	case len(p) >= 2 && isDriveLetter(p[0]) && p[1] == ':':
		prefix, rest = p[:2], p[2:]
		if strings.HasPrefix(rest, `\`) {
			rooted = true
			rest = rest[1:]
		}
	case strings.HasPrefix(p, `\`):
		prefix, rooted, rest = `\`, true, p[1:]
	}
	var out []string
	for _, seg := range strings.Split(rest, `\`) {
		switch seg {
		case "", ".":
			continue
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			} else if !rooted {
				out = append(out, "..")
			}
		default:
			out = append(out, seg)
		}
	}
	joined := strings.Join(out, `\`)
	switch {
	case prefix == `\`:
		return `\` + joined
	case prefix != "" && rooted:
		if joined == "" {
			if strings.HasPrefix(prefix, `\\`) {
				return prefix
			}
			return prefix + `\`
		}
		return prefix + `\` + joined
	case prefix != "":
		return prefix + joined
	default:
		if joined == "" {
			return "."
		}
		return joined
	}
}

func isDriveLetter(b byte) bool {
	return ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
}
