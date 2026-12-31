package ledger

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestNormalizeStructuredAcceptsContractShapes(t *testing.T) {
	cases := []struct {
		name       string
		df         DeclaredFact
		wantScope  *model.FactScope
		wantForm   string
		wantWarn   int
		wantWarnIn string
	}{
		{
			name: "service with normalized service scope and claim form",
			df: DeclaredFact{
				Kind: "service", Title: "10.0.0.5:443 TLS 描述", DeclarationID: "d_svc",
				AppliesTo: &model.FactScope{Kind: " Service ", Value: " 443 "},
				ClaimForm: " Observation ",
			},
			wantScope: &model.FactScope{Kind: model.ScopeService, Value: "443"},
			wantForm:  model.ClaimFormObservation,
		},
		{
			name: "service with host scope",
			df: DeclaredFact{
				Kind: "service", Title: "10.0.0.5:443 描述", DeclarationID: "d_svc_host",
				AppliesTo: &model.FactScope{Kind: model.ScopeHost, Value: "10.0.0.5"},
			},
			wantScope: &model.FactScope{Kind: model.ScopeHost, Value: "10.0.0.5"},
		},
		{
			name: "service with omitted scope warns but is kept",
			df: DeclaredFact{
				Kind: "service", Title: "10.0.0.5:443 描述", DeclarationID: "d_svc_noscope",
			},
			wantWarn:   1,
			wantWarnIn: "applies_to.kind=service（端口/服务级 selector）",
		},
		{
			name: "host with host scope",
			df: DeclaredFact{
				Kind: "host", Title: "10.0.0.5 开放 22", DeclarationID: "d_host",
				AppliesTo: &model.FactScope{Kind: model.ScopeHost, Value: "10.0.0.5"},
			},
			wantScope: &model.FactScope{Kind: model.ScopeHost, Value: "10.0.0.5"},
		},
		{
			name: "host with omitted scope and bracketed IPv6 port",
			df: DeclaredFact{
				Kind: "host", Title: "[2001:db8::1]:443 描述", DeclarationID: "d_host_v6",
			},
		},
		{
			name: "note keeps endpoint scope",
			df: DeclaredFact{
				Kind: "note", Title: "/admin 未认证 401", DeclarationID: "d_note",
				AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
			},
			wantScope: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
		},
		{
			name: "access keeps service scope",
			df: DeclaredFact{
				Kind: "access", Title: "SSH 以 root 登录", DeclarationID: "d_access",
				AppliesTo: &model.FactScope{Kind: model.ScopeService, Value: "22"},
			},
			wantScope: &model.FactScope{Kind: model.ScopeService, Value: "22"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			df := tc.df
			warnings, err := NormalizeStructured(&df, "", "")
			if err != nil {
				t.Fatalf("NormalizeStructured err = %v", err)
			}
			if len(warnings) != tc.wantWarn {
				t.Fatalf("warnings = %v, want %d", warnings, tc.wantWarn)
			}
			if tc.wantWarnIn != "" && (len(warnings) == 0 || !strings.Contains(strings.Join(warnings, " "), tc.wantWarnIn)) {
				t.Fatalf("warnings = %v, want %q", warnings, tc.wantWarnIn)
			}
			if (df.AppliesTo == nil) != (tc.wantScope == nil) {
				t.Fatalf("scope = %+v, want %+v", df.AppliesTo, tc.wantScope)
			}
			if tc.wantScope != nil && (df.AppliesTo.Kind != tc.wantScope.Kind || df.AppliesTo.Value != tc.wantScope.Value) {
				t.Fatalf("scope = %+v, want %+v", df.AppliesTo, tc.wantScope)
			}
			if df.ClaimForm != tc.wantForm {
				t.Fatalf("claim_form = %q, want %q", df.ClaimForm, tc.wantForm)
			}
		})
	}
}

func TestNormalizeStructuredRejectsFactShapeViolations(t *testing.T) {
	cases := []struct {
		name       string
		df         DeclaredFact
		wantErrIn  []string
		wantWarn   int
		wantWarnIn string
	}{
		{
			name: "service with endpoint scope",
			df: DeclaredFact{
				Kind: "service", Title: "10.0.0.5:443 端点行为", DeclarationID: "d_svc_ep",
				AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/api/v1/ops"},
			},
			wantErrIn: []string{"端点行为/否定观察改用 kind=note，保留 applies_to、result:* 与原件", "kind=endpoint"},
		},
		{
			name: "service with prefix scope",
			df: DeclaredFact{
				Kind: "service", Title: "10.0.0.5:443 前缀行为", DeclarationID: "d_svc_prefix",
				AppliesTo: &model.FactScope{Kind: model.ScopePrefix, Value: "/api/v1"},
			},
			wantErrIn: []string{"端点行为/否定观察改用 kind=note，保留 applies_to、result:* 与原件", "kind=prefix"},
		},
		{
			name: "service scope checked after normalization",
			df: DeclaredFact{
				Kind: "service", Title: "10.0.0.5:443 端点行为", DeclarationID: "d_svc_norm_ep",
				AppliesTo: &model.FactScope{Kind: " ENDPOINT ", Value: " /api "},
			},
			wantErrIn: []string{"kind=endpoint"},
		},
		{
			name: "service with invalid title warns about scope and rejects",
			df: DeclaredFact{
				Kind: "service", Title: "根路径统一拒绝", DeclarationID: "d_svc_title",
			},
			wantErrIn:  []string{"host:port"},
			wantWarn:   1,
			wantWarnIn: "applies_to.kind=service（端口/服务级 selector）",
		},
		{
			name: "host with service scope",
			df: DeclaredFact{
				Kind: "host", Title: "10.0.0.5 开放 22", DeclarationID: "d_host_svc_scope",
				AppliesTo: &model.FactScope{Kind: model.ScopeService, Value: "22"},
			},
			wantErrIn: []string{"只允许省略或 host", "端点行为/否定观察改用 kind=note，保留 applies_to、result:* 与原件"},
		},
		{
			name: "host with invalid title",
			df: DeclaredFact{
				Kind: "host", Title: "10.0.0.5:70000 描述", DeclarationID: "d_host_title",
			},
			wantErrIn: []string{"合法 host"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			df := tc.df
			warnings, err := NormalizeStructured(&df, "", "")
			if err == nil || !errors.Is(err, ErrInvalidDeclaration) {
				t.Fatalf("err = %v, want ErrInvalidDeclaration", err)
			}
			if !strings.Contains(err.Error(), ErrInvalidDeclaration.Error()+"：") {
				t.Fatalf("err = %q, want wrapped ErrInvalidDeclaration message", err)
			}
			for _, want := range tc.wantErrIn {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("err = %q, want %q", err, want)
				}
			}
			if len(warnings) != tc.wantWarn {
				t.Fatalf("warnings = %v, want %d", warnings, tc.wantWarn)
			}
			if tc.wantWarnIn != "" && (len(warnings) == 0 || !strings.Contains(strings.Join(warnings, " "), tc.wantWarnIn)) {
				t.Fatalf("warnings = %v, want %q", warnings, tc.wantWarnIn)
			}
		})
	}
}

func TestReadDeclaredSkipsInvalidShapeLinesAndKeepsValidOnes(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	lines := []string{
		`{"kind":"service","declaration_id":"svc-ok","title":"10.0.0.5:443 TLS 描述","applies_to":{"kind":"service","value":"443"}}`,
		`{"kind":"service","declaration_id":"svc-endpoint","title":"10.0.0.5:443 端点行为","applies_to":{"kind":"endpoint","value":"/api/v1/ops"}}`,
		`{"kind":"service","declaration_id":"svc-title","title":"根路径统一拒绝"}`,
		`{"kind":"service","declaration_id":"svc-prefix","title":"10.0.0.5:443 前缀行为","applies_to":{"kind":"prefix","value":"/api/v1"}}`,
		`{"kind":"note","declaration_id":"note-endpoint","title":"/admin 未认证 401","applies_to":{"kind":"endpoint","value":"/admin"},"tags":["result:unauthorized"]}`,
		`{"kind":"host","declaration_id":"host-ok","title":"10.0.0.5 开放 22","applies_to":{"kind":"host","value":"10.0.0.5"}}`,
		`{"kind":"host","declaration_id":"host-noscope","title":"10.0.0.8 描述"}`,
		`{"kind":"host","declaration_id":"host-bad","title":"10.0.0.5:70000 描述"}`,
		`{"kind":"service","declaration_id":"svc-noscope","title":"10.0.0.6:8443 描述"}`,
		`{"kind":"service","declaration_id":"svc-hostscope","title":"10.0.0.7:22 SSH","applies_to":{"kind":"host","value":"10.0.0.7"}}`,
	}
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), strings.Join(lines, "\n")+"\n")

	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatalf("ReadDeclared: %v", err)
	}
	kept := map[string]DeclaredFact{}
	for _, f := range d.Facts {
		kept[f.DeclarationID] = f
	}
	wantKept := []string{"svc-ok", "note-endpoint", "host-ok", "host-noscope", "svc-noscope", "svc-hostscope"}
	if len(d.Facts) != len(wantKept) {
		t.Fatalf("kept %d facts, want %d: %+v", len(d.Facts), len(wantKept), d.Facts)
	}
	for _, id := range wantKept {
		if _, ok := kept[id]; !ok {
			t.Fatalf("valid declaration %q was dropped; kept=%v", id, kept)
		}
	}
	for _, id := range []string{"svc-endpoint", "svc-title", "svc-prefix", "host-bad"} {
		if _, ok := kept[id]; ok {
			t.Fatalf("invalid declaration %q entered the ledger", id)
		}
	}
	if d.Bad != 4 {
		t.Fatalf("bad = %d, want 4: %v", d.Bad, d.Warnings)
	}
	if d.Facts[0].DeclarationID != "svc-ok" || d.Facts[0].AppliesTo == nil || d.Facts[0].AppliesTo.Kind != model.ScopeService {
		t.Fatalf("valid service fact = %+v", d.Facts[0])
	}
	if note := kept["note-endpoint"]; note.Kind != "note" || note.AppliesTo == nil || note.AppliesTo.Kind != model.ScopeEndpoint {
		t.Fatalf("note+endpoint fact = %+v", note)
	}
	if host := kept["host-noscope"]; host.AppliesTo != nil {
		t.Fatalf("scopeless host fact gained scope %+v", host.AppliesTo)
	}
	if svc := kept["svc-hostscope"]; svc.AppliesTo == nil || svc.AppliesTo.Kind != model.ScopeHost || svc.AppliesTo.Value != "10.0.0.7" {
		t.Fatalf("service+host scope fact = %+v", svc)
	}

	hasWarning := func(parts ...string) bool {
		for _, w := range d.Warnings {
			matched := true
			for _, part := range parts {
				if !strings.Contains(w, part) {
					matched = false
					break
				}
			}
			if matched {
				return true
			}
		}
		return false
	}
	if !hasWarning("facts.jsonl 第 2 行", "端点行为/否定观察改用 kind=note，保留 applies_to、result:* 与原件") {
		t.Fatalf("line 2 endpoint warning missing: %v", d.Warnings)
	}
	if !hasWarning("facts.jsonl 第 3 行", "host:port") {
		t.Fatalf("line 3 title warning missing: %v", d.Warnings)
	}
	if !hasWarning("facts.jsonl 第 4 行", "端点行为/否定观察改用 kind=note") {
		t.Fatalf("line 4 prefix warning missing: %v", d.Warnings)
	}
	if !hasWarning("facts.jsonl 第 8 行", "合法 host") {
		t.Fatalf("line 8 host warning missing: %v", d.Warnings)
	}
	joined := strings.Join(d.Warnings, "\n")
	if got := strings.Count(joined, "applies_to.kind=service（端口/服务级 selector）"); got != 2 {
		t.Fatalf("scope suggestion warnings = %d, want 2 (bad title line and valid scopeless service): %v", got, d.Warnings)
	}
	for _, line := range []string{"facts.jsonl 第 1 行", "facts.jsonl 第 5 行", "facts.jsonl 第 6 行", "facts.jsonl 第 7 行", "facts.jsonl 第 9 行", "facts.jsonl 第 10 行"} {
		if strings.Contains(joined, line) {
			t.Fatalf("valid line reported as rejected (%s): %v", line, d.Warnings)
		}
	}
}

func TestReadDeclaredNormalizesScopeBeforeShapeCheck(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile),
		`{"kind":"service","declaration_id":"svc-norm","title":"10.0.0.5:443 描述","applies_to":{"kind":" Service ","value":" 443 "},"claim_form":" Observation "}`+"\n"+
			`{"kind":"service","declaration_id":"svc-norm-bad","title":"10.0.0.5:443 描述","applies_to":{"kind":" ENDPOINT ","value":" /api "}}`+"\n")

	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatalf("ReadDeclared: %v", err)
	}
	if len(d.Facts) != 1 || d.Bad != 1 {
		t.Fatalf("kept %d facts, bad %d; want 1/1: %+v %v", len(d.Facts), d.Bad, d.Facts, d.Warnings)
	}
	kept := d.Facts[0]
	if kept.DeclarationID != "svc-norm" || kept.AppliesTo == nil || kept.AppliesTo.Kind != model.ScopeService || kept.AppliesTo.Value != "443" {
		t.Fatalf("normalized service fact = %+v", kept)
	}
	if kept.ClaimForm != model.ClaimFormObservation {
		t.Fatalf("claim_form = %q, want observation", kept.ClaimForm)
	}
	joined := strings.Join(d.Warnings, "\n")
	if !strings.Contains(joined, "facts.jsonl 第 2 行") || !strings.Contains(joined, "kind=endpoint") {
		t.Fatalf("normalized endpoint scope was not rejected by line: %v", d.Warnings)
	}
}
