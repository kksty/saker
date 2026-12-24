package api

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestDispatchPromptRendersSameEntityAttempts(t *testing.T) {
	backfilled := time.Date(2026, 11, 24, 17, 0, 0, 0, time.UTC)
	created := time.Date(2026, 11, 24, 19, 28, 0, 0, time.UTC)
	db := store.DB{
		Intents: []model.Intent{{
			ID:          "in_followup",
			Title:       "接着打 10.0.0.5 的文件服务",
			FromFactIDs: []string{"f_host"},
		}},
		Facts: []model.Fact{
			{ID: "f_host", Kind: "host", Title: "10.0.0.5", EntityRef: "host:10.0.0.5"},
			{
				ID: "f_ftp", Kind: "note", Title: "FTP 匿名登录被拒", EntityRef: "host:10.0.0.5",
				AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/ftp/login"},
				Tags:      []string{model.TagAttempt, model.ResultDenied},
				Doc:       "vsftpd 2.3.4；530 Login incorrect；证据 ev_ftp", CreatedAt: created, ObservedAt: &backfilled,
			},
			{
				ID: "f_ssh", Kind: "note", Title: "SSH 常见口令被限速", EntityRef: "host:10.0.0.5",
				Tags: []string{model.TagAttempt, model.ResultBlocked},
				Doc:  "OpenSSH 7.4，MaxStartups 触发；证据 ev_ssh", CreatedAt: created.Add(-time.Hour),
			},
			{
				ID: "f_other", Kind: "note", Title: "另一台机器的死路", EntityRef: "host:10.0.0.9",
				Tags: []string{model.TagAttempt, model.ResultDenied}, CreatedAt: created,
			},
			{
				ID: "f_clue", Kind: "note", Title: "同实体但只是线索", EntityRef: "host:10.0.0.5", CreatedAt: created,
			},
		},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, want := range []string{"## 本目标已试", "FTP 匿名登录被拒", "[endpoint:/ftp/login]", "530 Login incorrect", "SSH 常见口令被限速", "（blocked）"} {
		if !strings.Contains(p, want) {
			t.Fatalf("attempt section is missing %q:\n%s", want, p)
		}
	}
	for _, unwanted := range []string{"另一台机器的死路", "同实体但只是线索"} {
		if strings.Contains(p, unwanted) {
			t.Fatalf("attempt section leaked %q:\n%s", unwanted, p)
		}
	}
	if !strings.Contains(p, "记于 2026-11-24 19:28") {
		t.Fatalf("attempt row is not dated by created_at:\n%s", p)
	}
	if strings.Contains(p, "记于 2026-11-24 17:00") {
		t.Fatalf("attempt row was dated by the backfillable observed_at:\n%s", p)
	}
}

func TestDispatchPromptRendersAttemptsOfInterestEntity(t *testing.T) {
	db := store.DB{
		Intents: []model.Intent{{
			ID:                 "in_first_touch",
			Title:              "首触 10.0.0.5",
			InterestEntityRefs: []string{"host:10.0.0.5"},
		}},
		Facts: []model.Fact{{
			ID: "f_ftp", Kind: "note", Title: "FTP 匿名被拒", EntityRef: "host:10.0.0.5",
			Tags: []string{model.TagAttempt, model.ResultDenied}, Doc: "530",
		}},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(p, "## 本目标已试") || !strings.Contains(p, "FTP 匿名被拒") {
		t.Fatalf("interest entity did not surface the attempt:\n%s", p)
	}
}

func TestWithdrawnAttemptIsNotRendered(t *testing.T) {
	withdrawnAt := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	db := store.DB{
		Intents: []model.Intent{{
			ID: "in_followup", Title: "续做", FromFactIDs: []string{"f_host"},
		}},
		Facts: []model.Fact{
			{ID: "f_host", Kind: "host", Title: "10.0.0.5", EntityRef: "host:10.0.0.5"},
			{
				ID: "f_ftp", Kind: "note", Title: "已撤回的死路", EntityRef: "host:10.0.0.5",
				Tags: []string{model.TagAttempt, model.ResultDenied}, RetractedAt: &withdrawnAt,
			},
		},
	}
	if p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false); strings.Contains(p, "## 本目标已试") {
		t.Fatalf("a withdrawn attempt was rendered as a tried path:\n%s", p)
	}
}
