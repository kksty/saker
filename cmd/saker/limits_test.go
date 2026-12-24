package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBodyLimitAllowsOnlyArchiveUploadThroughTheLargeCap(t *testing.T) {
	seen := ""
	h := withBodyLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		seen = string(body)
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodPost, "/api/projects/import", strings.NewReader("archive"))
	req.Header.Set("Content-Type", "application/zip")
	req.ContentLength = maxRequestBody + 1
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || seen != "archive" {
		t.Fatalf("archive upload = %d, seen %q", res.Code, seen)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/projects/import", strings.NewReader(`{"path":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	req.ContentLength = maxRequestBody + 1
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized JSON import = %d, want 413", res.Code)
	}
}

func TestBodyLimitRejectsOversizedRequests(t *testing.T) {
	seen := ""
	h := withBodyLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		seen = string(body)
		w.WriteHeader(http.StatusOK)
	}))

	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader("ok")))
	if res.Code != http.StatusOK || seen != "ok" {
		t.Fatalf("small body = %d, seen %q", res.Code, seen)
	}

	res = httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(strings.Repeat("x", maxRequestBody+1))))
	if res.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized declared body = %d, want 413", res.Code)
	}

	res = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(strings.Repeat("x", maxRequestBody+1)))
	req.ContentLength = -1
	h.ServeHTTP(res, req)
	if res.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized chunked body = %d, want 413", res.Code)
	}
}
