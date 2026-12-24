package pocs

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportHTTPAcceptsPathsAndUploads(t *testing.T) {
	root := t.TempDir()
	s := New(filepath.Join(root, "pocs"))
	write(t, root, "incoming/first.yml", "id: sample-first\ninfo: {name: First, severity: low}\n")
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/pocs/import", strings.NewReader(`{"path":"incoming"}`))
	s.ServeImport(w, r, root)
	if w.Code != http.StatusOK {
		t.Fatalf("path status = %d, body = %s", w.Code, w.Body)
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, file := range []struct{ name, content string }{
		{"second.yaml", "id: sample-second\ninfo: {name: Second, severity: high}\n"},
		{"broken.yaml", "id: broken\ninfo: [\n"},
	} {
		part, err := writer.CreateFormFile("files", file.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(file.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	r = httptest.NewRequest(http.MethodPost, "/api/pocs/import", &body)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	w = httptest.NewRecorder()
	s.ServeImport(w, r, root)
	var res ImportResult
	if err := json.NewDecoder(w.Body).Decode(&res); err != nil || w.Code != http.StatusOK || res.Imported != 1 || res.Skipped != 1 || len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "broken.yaml") {
		t.Fatalf("upload status = %d, result = %+v, decode = %v", w.Code, res, err)
	}

	w = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodGet, "/api/pocs?q=sample&severity=high&limit=1", nil)
	s.ServeCatalog(w, r)
	var page struct {
		Pocs       []Poc          `json:"pocs"`
		Total      int            `json:"total"`
		Matched    int            `json:"matched"`
		Severities map[string]int `json:"severities"`
	}
	if err := json.NewDecoder(w.Body).Decode(&page); err != nil || w.Code != http.StatusOK || page.Total != 2 || page.Matched != 1 || page.Severities["low"] != 1 || len(page.Pocs) != 1 || page.Pocs[0].ID != "sample-second" || !page.Pocs[0].MetadataOnly {
		t.Fatalf("list status = %d, page = %+v, decode = %v", w.Code, page, err)
	}
}
