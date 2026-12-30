package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCLITimePrintsServerClockFields(t *testing.T) {
	fixed := time.Date(2026, 12, 30, 21, 30, 0, 0, time.FixedZone("CST", 8*3600))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/p/p1/api/time" {
			t.Errorf("path = %q, want /p/p1/api/time", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"now": fixed, "timezone": "CST", "zone": "CST",
			"unix_ms": fixed.UnixMilli(), "utc_offset_seconds": 8 * 3600,
		})
	}))
	defer srv.Close()
	env := func(key string) string {
		switch key {
		case "SAKER_BATTLE":
			return srv.URL + "/p/p1/api"
		case "SAKER_AUTH":
			return "Authorization: Bearer tok"
		}
		return ""
	}
	var stdout, stderr strings.Builder
	code := runCLIWithEnv([]string{"time"}, &stdout, &stderr, env)
	if code != 0 {
		t.Fatalf("cli time = %d stderr=%q", code, stderr.String())
	}
	var got struct {
		Now      time.Time `json:"now"`
		Timezone string    `json:"timezone"`
		UnixMS   int64     `json:"unix_ms"`
	}
	if err := json.Unmarshal([]byte(stdout.String()), &got); err != nil {
		t.Fatalf("stdout is not the server JSON: %v / %q", err, stdout.String())
	}
	if !got.Now.Equal(fixed) || got.Timezone != "CST" || got.UnixMS != fixed.UnixMilli() {
		t.Fatalf("cli time output = %+v, want the server's clock", got)
	}
}

func TestCLITimeNeedsSakerEnvironment(t *testing.T) {
	env := func(string) string { return "" }
	var stdout, stderr strings.Builder
	code := runCLIWithEnv([]string{"time"}, &stdout, &stderr, env)
	if code != 2 || !strings.Contains(stderr.String(), "error=config") {
		t.Fatalf("cli time without env = %d stderr=%q, want a config error", code, stderr.String())
	}
}

func TestCLITimeKeepsServerErrorText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "time unavailable", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	env := func(key string) string {
		switch key {
		case "SAKER_BATTLE":
			return srv.URL + "/p/p1/api"
		case "SAKER_AUTH":
			return "tok"
		}
		return ""
	}
	var stdout, stderr strings.Builder
	code := runCLIWithEnv([]string{"time"}, &stdout, &stderr, env)
	if code != 1 || !strings.Contains(stderr.String(), "503") || !strings.Contains(stderr.String(), "time unavailable") {
		t.Fatalf("cli time error = %d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}
