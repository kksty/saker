package ledger

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestReadDeclaredAcceptsSourceAndArtifactKindsWithSourceScopes(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), `
{"kind":"source","title":"登录处的 SQL 拼接","entity_ref":"repo:app","applies_to":{"kind":"file","value":"src/auth.go"},"proof":"static"}
{"kind":"artifact","title":"Dockerfile 以 root 运行","entity_ref":"repo:app","applies_to":{"kind":"file","value":"Dockerfile"}}
{"kind":"source","title":"修复提交","entity_ref":"repo:app","applies_to":{"kind":"commit","value":"abc1234"}}
{"kind":"artifact","title":"版本归档","entity_ref":"repo:app","applies_to":{"kind":"commit","value":"abc1234"}}
{"kind":"access","title":"SSH 以 root 登录","entity_ref":"host:10.0.0.5","applies_to":{"kind":"service","value":"22"}}
`)
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 5 || d.Bad != 0 {
		t.Fatalf("kept %d facts, bad %d; want 5 source/artifact/access facts: %+v %v", len(d.Facts), d.Bad, d.Facts, d.Warnings)
	}
	if d.Facts[0].Kind != "source" || d.Facts[0].AppliesTo == nil || d.Facts[0].AppliesTo.Kind != model.ScopeFile || d.Facts[0].AppliesTo.Value != "src/auth.go" {
		t.Fatalf("source fact = %+v", d.Facts[0])
	}
	if d.Facts[1].Kind != "artifact" || d.Facts[1].AppliesTo == nil || d.Facts[1].AppliesTo.Kind != model.ScopeFile {
		t.Fatalf("file-scoped artifact fact = %+v", d.Facts[1])
	}
	if d.Facts[2].AppliesTo == nil || d.Facts[2].AppliesTo.Kind != model.ScopeCommit || d.Facts[3].AppliesTo == nil || d.Facts[3].AppliesTo.Kind != model.ScopeCommit {
		t.Fatalf("commit-scoped facts = %+v / %+v", d.Facts[2], d.Facts[3])
	}
	if d.Facts[4].Kind != "access" || d.Facts[4].AppliesTo == nil || d.Facts[4].AppliesTo.Kind != model.ScopeService || d.Facts[4].AppliesTo.Value != "22" {
		t.Fatalf("access/service fact = %+v", d.Facts[4])
	}
}

func TestReadDeclaredRejectsRetiredFileAndCommitKinds(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), `
{"kind":"source","title":"保留的源码事实","applies_to":{"kind":"file","value":"src/auth.go"}}
{"kind":"file","title":"Dockerfile 以 root 运行","applies_to":{"kind":"file","value":"Dockerfile"}}
{"kind":"commit","title":"修复提交","applies_to":{"kind":"commit","value":"abc1234"}}
`)
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 1 || d.Facts[0].Kind != "source" {
		t.Fatalf("retired file/commit kinds entered the ledger: %+v", d.Facts)
	}
	if d.Bad != 2 || len(d.Warnings) < 2 {
		t.Fatalf("bad/warnings = %d/%v; want both retired kinds rejected by name", d.Bad, d.Warnings)
	}
}

func TestStructuredDeclarationsRejectRetiredKindsAndAcceptAccess(t *testing.T) {
	for _, kind := range []string{"file", "commit"} {
		df := DeclaredFact{Kind: kind, Title: "旧分类", DeclarationID: "d_retired_" + kind}
		if _, err := NormalizeStructured(&df, "", ""); !errors.Is(err, ErrInvalidDeclaration) {
			t.Fatalf("structured kind %q err = %v, want ErrInvalidDeclaration", kind, err)
		}
	}
	df := DeclaredFact{Kind: "access", Title: "获得 SSH 登录", DeclarationID: "d_access"}
	if _, err := NormalizeStructured(&df, "", ""); err != nil {
		t.Fatalf("access declaration rejected: %v", err)
	}
}
