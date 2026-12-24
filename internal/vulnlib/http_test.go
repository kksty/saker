package vulnlib

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServeList(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Upsert(Entry{ProjectID: "acme", SourceID: "f1", Title: "XSS", Severity: "medium"}); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	l.ServeList(rec, httptest.NewRequest(http.MethodPost, "/api/vulns", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}

	rec = httptest.NewRecorder()
	l.ServeList(rec, httptest.NewRequest(http.MethodGet, "/api/vulns?label=bogus", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad label status = %d, want 400", rec.Code)
	}
	var errBody map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["code"] != "bad_label" {
		t.Fatalf("error code = %q, want bad_label", errBody["code"])
	}

	rec = httptest.NewRecorder()
	l.ServeList(rec, httptest.NewRequest(http.MethodGet, "/api/vulns?page=1&page_size=10", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", rec.Code)
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"vulns", "total", "matched", "by_label", "by_severity", "page", "page_size"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("ServeList response missing key %q", key)
		}
	}

	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("ServeList huge page panicked: %v", r)
			}
		}()
		rec := httptest.NewRecorder()
		l.ServeList(rec, httptest.NewRequest(http.MethodGet, "/api/vulns?page=9223372036854775807", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("huge page status = %d, want 200", rec.Code)
		}
		var page ListPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if page.Vulns == nil || len(page.Vulns) != 0 || page.Matched != 1 {
			t.Fatalf("huge page body = %+v", page)
		}
	}()
}

func TestServeLabel(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e, err := l.Upsert(Entry{ProjectID: "acme", SourceID: "f_1", Title: "越权"})
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	l.ServeLabel(rec, httptest.NewRequest(http.MethodGet, "/api/vulns/label", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", rec.Code)
	}

	rec = httptest.NewRecorder()
	l.ServeLabel(rec, httptest.NewRequest(http.MethodPost, "/api/vulns/label", strings.NewReader("{bad")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON status = %d, want 400", rec.Code)
	}
	var errBody map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &errBody)
	if errBody["code"] != "bad_request" {
		t.Fatalf("bad JSON code = %v, want bad_request", errBody["code"])
	}

	rec = httptest.NewRecorder()
	l.ServeLabel(rec, httptest.NewRequest(http.MethodPost, "/api/vulns/label", strings.NewReader(`{"ids":"`+e.ID+`","label":"confirmed"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong ids type status = %d, want 400", rec.Code)
	}
	errBody = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &errBody)
	if errBody["code"] != "bad_request" {
		t.Fatalf("wrong ids type code = %v, want bad_request", errBody["code"])
	}

	rec = httptest.NewRecorder()
	l.ServeLabel(rec, httptest.NewRequest(http.MethodPost, "/api/vulns/label", strings.NewReader(`{"ids":[],"label":"confirmed"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty ids status = %d, want 400", rec.Code)
	}
	errBody = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &errBody)
	if errBody["code"] != "bad_ids" {
		t.Fatalf("empty ids code = %v, want bad_ids", errBody["code"])
	}

	rec = httptest.NewRecorder()
	l.ServeLabel(rec, httptest.NewRequest(http.MethodPost, "/api/vulns/label", strings.NewReader(`{"ids":["`+e.ID+`"],"label":"confirm"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad label status = %d, want 400", rec.Code)
	}
	errBody = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &errBody)
	if errBody["code"] != "bad_label" {
		t.Fatalf("bad label code = %v", errBody["code"])
	}
	msg, _ := errBody["error"].(string)
	for _, lbl := range Labels {
		if !strings.Contains(msg, lbl) {
			t.Errorf("bad_label error message missing %q: %s", lbl, msg)
		}
	}

	rec = httptest.NewRecorder()
	l.ServeLabel(rec, httptest.NewRequest(http.MethodPost, "/api/vulns/label", strings.NewReader(`{"ids":["`+e.ID+`","gv_nope"],"label":"confirmed"}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown id status = %d, want 404", rec.Code)
	}
	errBody = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &errBody)
	if errBody["code"] != "vuln_not_found" {
		t.Fatalf("unknown id code = %v", errBody["code"])
	}
	if _, ok := errBody["unknown_ids"]; !ok {
		t.Fatalf("404 body missing unknown_ids: %+v", errBody)
	}
	if got := l.List("", "", 0)[0]; got.Label != LabelPending {
		t.Fatalf("entry mutated on 404: %q", got.Label)
	}

	rec = httptest.NewRecorder()
	l.ServeLabel(rec, httptest.NewRequest(http.MethodPost, "/api/vulns/label", strings.NewReader(`{"ids":["f_1"],"label":"confirmed","project":"acme"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("valid POST status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var res LabelResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Changed != 1 || len(res.Labeled) != 1 || res.Labeled[0].Label != LabelConfirmed {
		t.Fatalf("LabelResult = %+v", res)
	}
}

func TestServeExport(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Upsert(Entry{ProjectID: "acme", SourceID: "f_1", Title: "SQL 注入"}); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	l.ServeExport(rec, httptest.NewRequest(http.MethodPost, "/api/vulns/export?format=json", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}

	rec = httptest.NewRecorder()
	l.ServeExport(rec, httptest.NewRequest(http.MethodGet, "/api/vulns/export?format=xml", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad format status = %d, want 400", rec.Code)
	}
	var errBody map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &errBody)
	if errBody["code"] != "bad_format" {
		t.Fatalf("bad format code = %q", errBody["code"])
	}

	rec = httptest.NewRecorder()
	l.ServeExport(rec, httptest.NewRequest(http.MethodGet, "/api/vulns/export?format=json&label=zzz", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad export filter status = %d, want 400", rec.Code)
	}
	errBody = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &errBody)
	if errBody["code"] != "bad_label" {
		t.Fatalf("bad export filter code = %q, want bad_label", errBody["code"])
	}

	cases := []struct {
		format string
		wantCT string
		ext    string
	}{
		{"md", "text/markdown; charset=utf-8", ".md"},
		{"csv", "text/csv; charset=utf-8", ".csv"},
		{"json", "application/json; charset=utf-8", ".json"},
	}
	for _, tc := range cases {
		t.Run(tc.format, func(t *testing.T) {
			rec := httptest.NewRecorder()
			l.ServeExport(rec, httptest.NewRequest(http.MethodGet, "/api/vulns/export?format="+tc.format, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Content-Type"); got != tc.wantCT {
				t.Fatalf("Content-Type = %q, want %q", got, tc.wantCT)
			}
			cd := rec.Header().Get("Content-Disposition")
			if !strings.HasPrefix(cd, "attachment;") || !strings.Contains(cd, tc.ext) {
				t.Fatalf("Content-Disposition = %q, want attachment with %s", cd, tc.ext)
			}
			if rec.Body.Len() == 0 {
				t.Fatal("empty export body")
			}
		})
	}
}
