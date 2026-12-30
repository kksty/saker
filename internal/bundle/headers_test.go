package bundle

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/access"
)

func TestProjectExportOmitsHeaderCredentials(t *testing.T) {
	dir, st, _ := seedProject(t)
	caseRoot := filepath.Join(dir, "cases")
	entry, err := access.Create(caseRoot, access.Input{
		Name: "不可默认导出", Kind: access.HeadersKind, Origin: "https://app.example.test",
		Sharing:  &access.SharingPolicy{Mode: access.SharingProject},
		Material: json.RawMessage(`{"schema_version":1,"headers":[{"name":"X-Api-Key","value":"header-export-secret-value"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "p-test.sakerproj")
	m, err := ExportProject(dir, st, archive, "test")
	if err != nil {
		t.Fatal(err)
	}
	foundLegacy := false
	for _, file := range m.Files {
		if strings.Contains(file.Path, ".access/"+entry.ID+"/") {
			t.Fatalf("headers credential was exported: %+v", file)
		}
		if file.Path == "cases/.access/ac_1/entry.json" {
			foundLegacy = true
		}
	}
	if !foundLegacy {
		t.Fatal("legacy request accession was skipped along with headers credentials")
	}
	zr, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, file := range zr.File {
		rc, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		if strings.Contains(string(raw), "header-export-secret-value") {
			t.Fatalf("exported archive kept header secret in %s", file.Name)
		}
	}
}

func TestImportResetsHeaderSharingToOperator(t *testing.T) {
	root := t.TempDir()
	write := func(id, body string) string {
		dir := filepath.Join(root, ".access", id)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "entry.json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	headerPath := write("ac_h", `{"id":"ac_h","kind":"headers","name":"H","origin":"https://app.example.test","custom":"kept","sharing":{"mode":"project","intents":["in_x"]}}`)
	requestPath := write("ac_r", `{"id":"ac_r","kind":"request","name":"R","sharing":{"mode":"project"}}`)
	if err := resetImportedHeaderSharing(root); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(headerPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	sharing, _ := doc["sharing"].(map[string]any)
	if sharing["mode"] != "operator" || sharing["intents"] != nil {
		t.Fatalf("imported headers sharing was not reset to operator: %s", raw)
	}
	if doc["custom"] != "kept" || doc["name"] != "H" {
		t.Fatalf("import reset rewrote unrelated fields: %s", raw)
	}
	legacy, err := os.ReadFile(requestPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(legacy), `"mode":"project"`) {
		t.Fatalf("legacy request sharing was changed: %s", legacy)
	}
}
