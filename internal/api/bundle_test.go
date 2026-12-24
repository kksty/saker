package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExportBundleReturnsDistinctDownloads(t *testing.T) {
	st, mux, _ := newEvidenceTestMux(t)
	t.Cleanup(func() { _ = st.Close() })
	names := make(map[string]bool)
	for range 4 {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/bundles/export", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("export status = %d: %s", rec.Code, rec.Body.String())
		}
		var res struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Name == "" || names[res.Name] {
			t.Fatalf("download name reused: %q", res.Name)
		}
		names[res.Name] = true
	}
	for name := range names {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/bundles/"+name, nil))
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("download %q: status %d, bytes %d", name, rec.Code, rec.Body.Len())
		}
	}
}
