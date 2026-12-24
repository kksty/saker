package buildinfo

import (
	"strings"
	"testing"
)

func TestVendoredRawStringContentsAreCompared(t *testing.T) {
	const source = "package original\n\nconst message = `line one\n\n// original text\nline four`\n"
	pair := vendoredFilePair{VendoredPackage: "copy"}
	vendor := "// local header\npackage copy\nconst message = `line one\n\n// original text\nline four`\n"
	if mismatch := compareVendoredFiles([]byte(vendor), []byte(source), pair); mismatch != nil {
		t.Fatalf("header and formatting read as drift: %+v", mismatch)
	}
	for _, change := range []string{
		strings.Replace(vendor, "// original text", "// changed text", 1),
		strings.Replace(vendor, "line one\n\n", "line one\n", 1),
		strings.Replace(vendor, "// original text\n", "// original text \n", 1),
	} {
		if mismatch := compareVendoredFiles([]byte(change), []byte(source), pair); mismatch == nil {
			t.Errorf("accepted changed raw string in %q", change)
		}
	}
}

func TestVendoredRawDescriptorKeepsHarnessPath(t *testing.T) {
	pair := vendoredFilePair{
		Name:         "aop/traffic",
		HarnessPath:  "aop/traffic/protocol.pb.go",
		VendoredPath: "internal/aop/traffic/protocol.pb.go",
		Rewrites: []AOPProtoRewrite{
			{Harness: "github.com/chainreactors/cyber/aop", Vendored: "github.com/kksty/saker/internal/aop/pb"},
		},
	}
	harness := []byte("package traffic\n\nimport (\n\toperation \"github.com/chainreactors/cyber/aop\"\n)\n\n" +
		"const rawDesc = \"\\x12ROUTING_MODE_CLEAR\\x10\\x06B4Z2github.com/chainreactors/cyber/aop;trafficb\\x06proto3\"\n")
	vendored := vendoredContent(harness, pair.rules())
	if !strings.Contains(string(vendored), "operation \"github.com/kksty/saker/internal/aop/pb\"") {
		t.Fatalf("import not rewritten:\n%s", vendored)
	}
	if !strings.Contains(string(vendored), "github.com/chainreactors/cyber/aop;traffic") {
		t.Fatalf("raw descriptor was rewritten:\n%s", vendored)
	}
	if mismatch := compareVendoredFiles(vendored, harness, pair); mismatch != nil {
		t.Fatalf("consistent copy read as drift: %+v", mismatch)
	}

	broken := []byte(strings.ReplaceAll(string(harness), "github.com/chainreactors/cyber/aop;traffic", "github.com/kksty/saker/internal/aop/pb;traffic"))
	if mismatch := compareVendoredFiles(broken, harness, pair); mismatch == nil {
		t.Fatal("a rewritten raw descriptor was accepted as drift-free")
	}
}

func TestVendoredImportOrderAfterRewriteIsNotDrift(t *testing.T) {
	pair := vendoredFilePair{
		Name:         "guardrail",
		HarnessPath:  "exts/guardrail/guardrail.pb.go",
		VendoredPath: "internal/aop/guardrail/guardrail.pb.go",
		Rewrites: []AOPProtoRewrite{
			{Harness: "github.com/chainreactors/cyber/aop", Vendored: "github.com/kksty/saker/internal/aop/pb"},
			{Harness: "github.com/chainreactors/cyber/aop/operation", Vendored: "github.com/kksty/saker/internal/aop/operation"},
		},
	}
	harness := []byte(`package guardrail

import (
	aop "github.com/chainreactors/cyber/aop"
	operation "github.com/chainreactors/cyber/aop/operation"

	protoreflect "google.golang.org/protobuf/reflect/protoreflect"
)
`)
	vendored := []byte(`package guardrail

import (
	operation "github.com/kksty/saker/internal/aop/operation"
	aop "github.com/kksty/saker/internal/aop/pb"
	protoreflect "google.golang.org/protobuf/reflect/protoreflect"
)
`)
	if mismatch := compareVendoredFiles(vendored, harness, pair); mismatch != nil {
		t.Fatalf("rewritten import order read as drift: %+v", mismatch)
	}

	drifted := []byte(strings.Replace(string(vendored), "protoreflect", "protoreflect2", 1))
	if mismatch := compareVendoredFiles(drifted, harness, pair); mismatch == nil {
		t.Fatal("a changed import name was accepted as drift-free")
	}
}
