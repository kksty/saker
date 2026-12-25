package ledger

import (
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestReadDeclaredAcceptsSourceFileCommitKindsAndScopes(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), `
{"kind":"source","title":"登录处的 SQL 拼接","entity_ref":"repo:app","applies_to":{"kind":"file","value":"src/auth.go"},"proof":"static"}
{"kind":"file","title":"Dockerfile 以 root 运行","entity_ref":"repo:app","applies_to":{"kind":"file","value":"Dockerfile"}}
{"kind":"commit","title":"修复提交","entity_ref":"repo:app","applies_to":{"kind":"commit","value":"abc1234"}}
`)
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 3 {
		t.Fatalf("kept %d source/file/commit facts, want 3: %+v", len(d.Facts), d.Facts)
	}
	if d.Facts[0].Kind != "source" || d.Facts[0].AppliesTo == nil || d.Facts[0].AppliesTo.Kind != model.ScopeFile || d.Facts[0].AppliesTo.Value != "src/auth.go" {
		t.Fatalf("source fact = %+v", d.Facts[0])
	}
	if d.Facts[1].Kind != "file" || d.Facts[2].Kind != "commit" {
		t.Fatalf("new kinds = %q/%q", d.Facts[1].Kind, d.Facts[2].Kind)
	}
}
