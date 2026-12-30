package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestServerTimeReturnsAuthoritativeClockWithTimezone(t *testing.T) {
	s, _ := newBindingServer(t)
	before := time.Now()
	rec := call(t, s, http.MethodGet, "/api/time", nil)
	after := time.Now()
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("/api/time = %d cache=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	var got struct {
		Now              time.Time `json:"now"`
		Timezone         string    `json:"timezone"`
		Zone             string    `json:"zone"`
		UnixMS           int64     `json:"unix_ms"`
		UTCOffsetSeconds int       `json:"utc_offset_seconds"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	_, offset := got.Now.Zone()
	if got.Now.IsZero() || got.Now.Before(before.Add(-time.Second)) || got.Now.After(after.Add(time.Second)) {
		t.Fatalf("now = %v, want the server instant between %v and %v", got.Now, before, after)
	}
	if strings.TrimSpace(got.Timezone) == "" {
		t.Fatalf("timezone is empty: %s", rec.Body.String())
	}
	if got.UnixMS != got.Now.UnixMilli() {
		t.Fatalf("unix_ms = %d, want %d (same instant as now)", got.UnixMS, got.Now.UnixMilli())
	}
	if got.UTCOffsetSeconds != offset {
		t.Fatalf("utc_offset_seconds = %d, want %d from now", got.UTCOffsetSeconds, offset)
	}
	if _, err := time.Parse(time.RFC3339, got.Now.Format(time.RFC3339)); err != nil {
		t.Fatalf("now is not RFC3339 with offset: %v", got.Now)
	}
}

func TestAgentTimeRouteServesCommanderAndExecutorIdentities(t *testing.T) {
	s, _ := newBindingServer(t)
	cases := []struct {
		name string
		id   collab.Identity
	}{
		{"commander", collab.Identity{ProjectID: "p1", ParticipantID: collab.CommanderID, IntentID: "in_1", RunID: "r_cmd"}},
		{"executor", collab.Identity{ProjectID: "p1", ParticipantID: collab.ParticipantID("in_1"), IntentID: "in_1", RunID: "r_1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/time", nil)
			req = req.WithContext(WithIdentity(req.Context(), tc.id))
			rec := httptest.NewRecorder()
			s.AgentHandler().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s GET /api/time = %d %s", tc.name, rec.Code, rec.Body.String())
			}
			var got struct {
				Now      time.Time `json:"now"`
				Timezone string    `json:"timezone"`
				UnixMS   int64     `json:"unix_ms"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Now.IsZero() || strings.TrimSpace(got.Timezone) == "" || got.UnixMS != got.Now.UnixMilli() {
				t.Fatalf("%s time response = %+v / %s", tc.name, got, rec.Body.String())
			}
		})
	}
}

func TestTaskBriefAndCommanderHeaderPointToSakerTimeOnDemand(t *testing.T) {
	db := store.DB{Intents: []model.Intent{{ID: "in_time", Title: "确认当前时间"}}}
	p := BuildPrompt(db, db.Intents[0], "", "", "", time.Minute, false)
	for _, want := range []string{"saker_time", "按需调用，不要求每轮调用", "当前时间可用 `saker_time` 查询"} {
		if !strings.Contains(p, want) {
			t.Fatalf("task brief missing %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "没有计时器给你看") {
		t.Fatalf("task brief still claims no clock is available:\n%s", p)
	}
	header := (&Server{}).CommanderHeader()
	if !strings.Contains(header, "saker_time") {
		t.Fatalf("commander header does not expose saker_time:\n%s", header)
	}
}
