package api

import (
	"strings"
	"testing"
)

func TestHandoffRequiresVulnReproMaterial(t *testing.T) {
	var b strings.Builder
	writeHandoff(&b, "")
	p := b.String()
	for _, want := range []string{"最小复现命令", "请求报文", "响应报文", "判据"} {
		if !strings.Contains(p, want) {
			t.Errorf("handoff prompt missing %q:\n%s", want, p)
		}
	}
	if n := strings.Count(p, "`vuln` 的 `doc`"); n != 1 {
		t.Errorf("expected exactly one vuln doc bullet, got %d:\n%s", n, p)
	}
}
