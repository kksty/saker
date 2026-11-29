package api

// B has no commander. Two A-mode buttons still exist on the project face; in B
// they must say why they cannot work instead of telling the operator to configure
// a model or to pass --no-decider, neither of which is the reason.

import (
	"net/http"
	"strings"
	"testing"
)

func TestSwarmDecideSaysThereIsNoCommander(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	rec := call(t, f.srv, http.MethodPost, "/api/decide", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "B 模式没有指挥官") {
		t.Fatalf("decide in B = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "--no-decider") {
		t.Fatalf("B answer points at the A-mode flag: %s", rec.Body.String())
	}
}

func TestSwarmCloseoutSaysThereIsNoCommander(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	if rec := call(t, f.srv, http.MethodPost, "/api/project/pause", nil); rec.Code != http.StatusOK {
		t.Fatalf("pause = %d %s", rec.Code, rec.Body.String())
	}
	rec := call(t, f.srv, http.MethodPost, "/api/project/closeout", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "B 模式没有指挥官收口轮") {
		t.Fatalf("closeout in B = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "请先配置模型") {
		t.Fatalf("B answer blames the model configuration: %s", rec.Body.String())
	}
}
