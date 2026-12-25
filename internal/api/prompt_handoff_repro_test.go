package api

import (
	"strings"
	"testing"
)

func TestHandoffRequiresVulnReproOrSourceMaterial(t *testing.T) {
	var b strings.Builder
	writeHandoff(&b, "")
	p := b.String()
	for _, want := range []string{"最小复现或验证步骤", "关键原始输出/源码片段/请求响应片段", "判据", "source", "file", "commit", "repo"} {
		if !strings.Contains(p, want) {
			t.Errorf("handoff prompt missing %q:\n%s", want, p)
		}
	}
	if n := strings.Count(p, "`vuln` 的 `doc`"); n != 1 {
		t.Errorf("expected exactly one vuln doc bullet, got %d:\n%s", n, p)
	}
}
