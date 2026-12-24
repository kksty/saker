package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEgressProberCachesUntilForced(t *testing.T) {
	runs := 0
	p := &egressProber{doc: func() ([]byte, error) { return []byte("cyberhub: {}\n"), nil }}
	p.run = func(context.Context, []byte) (egressProbe, error) {
		runs++
		return egressProbe{OK: true, HTTPCode: 200, DurationMS: 42}, nil
	}

	first, err := p.Probe(context.Background(), false, "direct")
	if err != nil || !first.OK {
		t.Fatalf("first probe = %+v, %v", first, err)
	}
	if _, err := p.Probe(context.Background(), false, "direct"); err != nil {
		t.Fatalf("cached probe: %v", err)
	}
	if runs != 1 {
		t.Fatalf("cached read ran the probe %d times, want 1", runs)
	}
	if _, err := p.Probe(context.Background(), true, "direct"); err != nil {
		t.Fatalf("forced probe: %v", err)
	}
	if runs != 2 {
		t.Fatalf("forced read ran the probe %d times, want 2", runs)
	}

	if p.ttl("subscription") <= p.ttl("single") {
		t.Fatalf("subscription TTL %s must exceed single-URL TTL %s", p.ttl("subscription"), p.ttl("single"))
	}
}

func TestEgressProberReportsUnavailableDocument(t *testing.T) {
	p := &egressProber{}
	if _, err := p.Probe(context.Background(), false, "direct"); err == nil {
		t.Fatal("probe without a document must fail")
	}
	broken := &egressProber{doc: func() ([]byte, error) { return nil, errors.New("no document") }}
	if _, err := broken.Probe(context.Background(), false, "direct"); err == nil {
		t.Fatal("document error must surface")
	}
}

func TestEgressRouteStaysOperatorOnly(t *testing.T) {
	if !agentRouteHidden("/api/egress") {
		t.Fatal("/api/egress is visible to harness sessions")
	}
}

func TestEgressProbeIsSkippedForAConfigTheScanRefuses(t *testing.T) {
	h := settingsHubWith(t, "gateway:\n  a:\n    kind: clash\n    url: https://a.example/sub\n  b:\n    kind: clash\n    url: https://b.example/sub\n")
	runs := 0
	p := newEgressProber("", func() ([]byte, error) { return []byte("cyberhub: {}\n"), nil })
	p.run = func(context.Context, []byte) (egressProbe, error) {
		runs++
		return egressProbe{OK: true, HTTPCode: 200}, nil
	}
	h.egress = p

	rec := httptest.NewRecorder()
	h.serveEgress(rec, httptest.NewRequest(http.MethodGet, "/api/egress?probe=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/egress = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Mode       string       `json:"mode"`
		Refused    bool         `json:"refused"`
		Probe      *egressProbe `json:"probe"`
		ProbeError string       `json:"probe_error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	if !out.Refused || out.Probe != nil {
		t.Fatalf("report = %+v, want refused with no probe", out)
	}
	if !strings.Contains(out.ProbeError, "先修正") || !strings.Contains(out.ProbeError, "clash") {
		t.Fatalf("probe_error = %q, want the refusal reason", out.ProbeError)
	}
	if runs != 0 {
		t.Fatalf("a refused config started %d probe processes", runs)
	}
}

func TestEgressProbeRunsForAnAcceptedConfig(t *testing.T) {
	h := settingsHubWith(t, "cyberhub:\n  proxy: http://127.0.0.1:7890\n")
	runs := 0
	p := newEgressProber("", func() ([]byte, error) { return []byte("cyberhub: {}\n"), nil })
	p.run = func(context.Context, []byte) (egressProbe, error) {
		runs++
		return egressProbe{OK: true, HTTPCode: 200, DurationMS: 12, Target: egressProbeTarget}, nil
	}
	h.egress = p

	rec := httptest.NewRecorder()
	h.serveEgress(rec, httptest.NewRequest(http.MethodGet, "/api/egress?probe=1", nil))
	var out struct {
		Refused bool         `json:"refused"`
		Probe   *egressProbe `json:"probe"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	if out.Refused || out.Probe == nil || !out.Probe.OK {
		t.Fatalf("report = %+v, want a measured probe", out)
	}
	if runs != 1 {
		t.Fatalf("probe runs = %d, want 1", runs)
	}

	rec = httptest.NewRecorder()
	h.serveEgress(rec, httptest.NewRequest(http.MethodGet, "/api/egress", nil))
	if runs != 1 {
		t.Fatalf("cached read started another probe (%d runs)", runs)
	}
}

func TestEgressProberWithoutDocumentOrBinaryFails(t *testing.T) {
	p := newEgressProber("", nil)
	if _, err := p.Probe(context.Background(), true, "direct"); err == nil {
		t.Fatal("prober without a document must fail")
	}
	probe, err := p.runProcess(context.Background(), []byte("cyberhub: {}\n"))
	if err == nil {
		t.Fatalf("expected a missing-binary error, got %+v", probe)
	}
}

func TestEgressProberCachedDoesNotRun(t *testing.T) {
	runs := 0
	p := &egressProber{doc: func() ([]byte, error) { return []byte("cyberhub: {}\n"), nil }}
	p.run = func(context.Context, []byte) (egressProbe, error) {
		runs++
		return egressProbe{OK: true, HTTPCode: 200}, nil
	}
	if p.Cached() != nil {
		t.Fatal("cache must start empty")
	}
	if runs != 0 {
		t.Fatal("Cached() ran the probe")
	}
	if _, err := p.Probe(context.Background(), true, "direct"); err != nil {
		t.Fatalf("forced probe: %v", err)
	}
	if p.Cached() == nil {
		t.Fatal("cache missing after a forced probe")
	}
	if runs != 1 {
		t.Fatalf("runs = %d, want 1", runs)
	}
}

func TestEgressCachedDoesNotWaitForAnInFlightProbe(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	p := &egressProber{doc: func() ([]byte, error) { return []byte("cyberhub: {}\n"), nil }}
	p.run = func(context.Context, []byte) (egressProbe, error) {
		close(started)
		<-release
		return egressProbe{OK: true, HTTPCode: 200}, nil
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := p.Probe(context.Background(), true, "direct"); err != nil {
			t.Errorf("forced probe: %v", err)
		}
	}()
	<-started

	got := make(chan *egressProbe, 1)
	go func() { got <- p.Cached() }()
	select {
	case cached := <-got:
		if cached != nil {
			t.Fatalf("cache was populated before the probe finished: %+v", cached)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Cached blocked behind an in-flight probe")
	}
	close(release)
	<-done
	if probe := p.Cached(); probe == nil || !probe.OK {
		t.Fatalf("cache missing after the probe finished: %+v", probe)
	}
}
