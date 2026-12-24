package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kksty/saker/internal/host"
	"github.com/kksty/saker/internal/settings"
)

const (
	egressProbeTTL    = 20 * time.Second
	egressProbeSubTTL = 2 * time.Minute
	egressProbeBudget = 15 * time.Second
	egressProbeLimit  = "10"
	egressProbeTarget = "https://example.com/"
)

type egressProbe struct {
	OK         bool      `json:"ok"`
	HTTPCode   int       `json:"http_code,omitempty"`
	DurationMS int64     `json:"duration_ms"`
	Error      string    `json:"error,omitempty"`
	At         time.Time `json:"at"`
	Target     string    `json:"target"`
}

type egressReport struct {
	settings.EgressView
	Probe      *egressProbe `json:"probe,omitempty"`
	ProbeError string       `json:"probe_error,omitempty"`
}

type egressProber struct {
	mu      sync.Mutex
	runMu   sync.Mutex
	scanBin string
	doc     func() ([]byte, error)
	run     func(ctx context.Context, doc []byte) (egressProbe, error)
	cache   *egressProbe
	at      time.Time
}

func newEgressProber(scanBin string, doc func() ([]byte, error)) *egressProber {
	p := &egressProber{scanBin: scanBin, doc: doc}
	p.run = p.runProcess
	return p
}

func egressBinary(local *host.Host) string {
	if local == nil {
		return ""
	}
	return local.NodeBinary()
}

func (p *egressProber) ttl(mode string) time.Duration {
	if mode == "subscription" {
		return egressProbeSubTTL
	}
	return egressProbeTTL
}

func (p *egressProber) Cached() *egressProbe {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cache == nil {
		return nil
	}
	cached := *p.cache
	return &cached
}

func (p *egressProber) Probe(ctx context.Context, force bool, mode string) (*egressProbe, error) {
	if p == nil || p.doc == nil {
		return nil, errors.New("没有可用的探测配置")
	}
	if !force {
		if cached, ok := p.fresh(mode); ok {
			return cached, nil
		}
	}
	p.runMu.Lock()
	defer p.runMu.Unlock()
	if !force {
		if cached, ok := p.fresh(mode); ok {
			return cached, nil
		}
	}
	doc, err := p.doc()
	if err != nil {
		return nil, err
	}
	probe, err := p.run(ctx, doc)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.cache, p.at = &probe, time.Now()
	p.mu.Unlock()
	return &probe, nil
}

func (p *egressProber) fresh(mode string) (*egressProbe, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cache == nil || time.Since(p.at) >= p.ttl(mode) {
		return nil, false
	}
	cached := *p.cache
	return &cached, true
}

func (p *egressProber) runProcess(ctx context.Context, doc []byte) (egressProbe, error) {
	if p.scanBin == "" {
		return egressProbe{}, errors.New("本机宿主没有可用的 scan 二进制")
	}
	dir, err := os.MkdirTemp("", "saker-egress-*")
	if err != nil {
		return egressProbe{}, errors.New("无法建立探测临时目录")
	}
	defer os.RemoveAll(dir)
	config := filepath.Join(dir, "egress.yaml")
	if err := os.WriteFile(config, doc, 0o600); err != nil {
		return egressProbe{}, errors.New("无法写入探测配置")
	}
	ctx, cancel := context.WithTimeout(ctx, egressProbeBudget)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.scanBin, "--config", config,
		"curl", "-s", "-o", os.DevNull, "-m", egressProbeLimit,
		"-w", "%{http_code}", egressProbeTarget)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	start := time.Now()
	runErr := cmd.Run()
	probe := egressProbe{
		DurationMS: time.Since(start).Milliseconds(),
		At:         time.Now(),
		Target:     egressProbeTarget,
	}
	if code, convErr := strconv.Atoi(strings.TrimSpace(stdout.String())); convErr == nil {
		probe.HTTPCode = code
	}
	if runErr != nil {
		probe.Error = firstLine(stderr.String())
		if probe.Error == "" {
			probe.Error = firstLine(runErr.Error())
		}
		return probe, nil
	}
	probe.OK = probe.HTTPCode >= 200 && probe.HTTPCode < 400
	if !probe.OK {
		probe.Error = fmt.Sprintf("探测目标返回 HTTP %d", probe.HTTPCode)
	}
	return probe, nil
}

func firstLine(text string) string {
	text = strings.TrimSpace(text)
	if line, _, ok := strings.Cut(text, "\n"); ok {
		text = strings.TrimSpace(line)
	}
	if len(text) > 240 {
		text = text[:240] + "…"
	}
	return text
}

func (h *hub) serveEgress(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "只支持 GET"})
		return
	}
	if h.settings == nil {
		writeJSON(w, http.StatusOK, egressReport{
			EgressView: settings.EgressView{Mode: "unknown"},
			ProbeError: "本实例没有可读的设置存储",
		})
		return
	}
	view := h.settings.EgressView()
	report := egressReport{EgressView: view}
	var probe *egressProbe
	var err error
	switch {
	case r.URL.Query().Get("probe") != "1":
		probe = h.egress.Cached()
	case view.Refused:
		report.ProbeError = "配置会被 scan 拒绝（" + view.Invalid + "），先修正后再检测"
	default:
		probe, err = h.egress.Probe(r.Context(), true, view.Mode)
	}
	switch {
	case err != nil:
		report.ProbeError = h.redactEgress(err.Error())
	case probe != nil:
		safe := *probe
		safe.Error = h.redactEgress(safe.Error)
		report.Probe = &safe
	}
	writeJSON(w, http.StatusOK, report)
}

func (h *hub) redactEgress(text string) string {
	if text == "" || h.settings == nil {
		return text
	}
	for _, secret := range h.settings.SecretValues() {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "***")
		}
	}
	return text
}
