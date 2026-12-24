package platform

import (
	"runtime"
	"strings"
)

const (
	Windows = "windows"
	Linux   = "linux"
)

type Descriptor struct {
	GOOS                 string `json:"os"`
	GOARCH               string `json:"arch"`
	Family               string `json:"family"`
	EXESuffix            string `json:"exe_suffix"`
	PathSeparator        string `json:"path_separator"`
	PathListSeparator    string `json:"path_list_separator"`
	CaseInsensitivePaths bool   `json:"case_insensitive_paths"`
}

func Current() Descriptor { return Describe(runtime.GOOS, runtime.GOARCH) }

func Describe(goos, goarch string) Descriptor {
	if goos == Windows {
		return Descriptor{
			GOOS:                 goos,
			GOARCH:               goarch,
			Family:               "windows",
			EXESuffix:            ".exe",
			PathSeparator:        `\`,
			PathListSeparator:    ";",
			CaseInsensitivePaths: true,
		}
	}
	return Descriptor{
		GOOS:                 goos,
		GOARCH:               goarch,
		Family:               "posix",
		EXESuffix:            "",
		PathSeparator:        "/",
		PathListSeparator:    ":",
		CaseInsensitivePaths: false,
	}
}

func IsWindows(goos string) bool { return goos == Windows }

func TrimExecutableSuffix(name string) string {
	if len(name) >= 4 && strings.EqualFold(name[len(name)-4:], ".exe") {
		return name[:len(name)-4]
	}
	return name
}

func ExecutableName(goos, name string) string {
	name = strings.TrimSpace(name)
	if name == "" || !IsWindows(goos) {
		return name
	}
	if len(name) >= 4 && strings.EqualFold(name[len(name)-4:], ".exe") {
		return name
	}
	return name + ".exe"
}

func ExecutableCandidates(goos, name string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	if !IsWindows(goos) || (len(name) >= 4 && strings.EqualFold(name[len(name)-4:], ".exe")) {
		return []string{name}
	}
	return []string{name + ".exe", name}
}

func ExecutableBase(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	return name
}
