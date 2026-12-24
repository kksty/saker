package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProjectWallRoutes(t *testing.T) {
	h, _ := createOptionsHub(t, hubConfig{})
	t.Cleanup(func() { shutdownKits(h) })
	code, project := postProject(t, h, `{"name":"Wall","scope":"example.invalid","goal":"示例目标","start":false}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, project)
	}
	prefix := "/p/" + project["id"].(string)
	for _, path := range []string{"/wall", "/wall/"} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, prefix+path, nil))
			if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-cache" ||
				!strings.Contains(rec.Body.String(), "/static/assets/wall-") {
				t.Fatalf("status = %d, headers = %v, body = %s", rec.Code, rec.Header(), rec.Body.String())
			}
		})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, prefix+"/wall/extra", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("subpath status = %d", rec.Code)
	}
}
