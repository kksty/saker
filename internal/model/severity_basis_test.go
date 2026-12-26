package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizeSeverityBasisTrimsAndCapsAtRuneLimit(t *testing.T) {
	valid := []struct{ in, want string }{
		{"", ""},
		{"   \t\n ", ""},
		{"  scanner: nuclei template #42  ", "scanner: nuclei template #42"},
		{"判不出：只有版本号，没有可利用证据", "判不出：只有版本号，没有可利用证据"},
		{strings.Repeat("等", MaxSeverityBasisRunes), strings.Repeat("等", MaxSeverityBasisRunes)},
	}
	for _, tc := range valid {
		got, ok := NormalizeSeverityBasis(tc.in)
		if !ok || got != tc.want {
			t.Fatalf("NormalizeSeverityBasis(%q) = %q, %v; want %q, true", tc.in, got, ok, tc.want)
		}
	}
	over := " " + strings.Repeat("等", MaxSeverityBasisRunes+1) + " "
	if got, ok := NormalizeSeverityBasis(over); ok || got != "" {
		t.Fatalf("over-limit basis = %q, %v; want rejected without truncation", got, ok)
	}
}

func TestSeverityBasisJSONRoundTripAndWithheldOmission(t *testing.T) {
	f := Fact{ID: "f_1", Kind: "vuln", Title: "越权读订单", SeverityBasis: "scanner: template #42"}
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"severity_basis":"scanner: template #42"`) {
		t.Fatalf("fact JSON lost severity_basis: %s", raw)
	}
	if strings.Contains(string(raw), `"severity"`) {
		t.Fatalf("a basis alone invented a grade: %s", raw)
	}
	var decoded Fact
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.SeverityBasis != f.SeverityBasis || decoded.Severity != "" {
		t.Fatalf("round trip = %+v", decoded)
	}
	var legacy Fact
	if err := json.Unmarshal([]byte(`{"id":"f_old","kind":"vuln","title":"历史行","severity":"high"}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.Severity != SeverityHigh || legacy.SeverityBasis != "" {
		t.Fatalf("legacy row without basis = %+v", legacy)
	}

	plain, err := json.Marshal(Fact{ID: "f_2", Kind: "vuln", Title: "未记录依据"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "severity_basis") {
		t.Fatalf("empty basis was serialized: %s", plain)
	}

	hidden := f
	hidden.Withheld = &FactWithheld{Reason: WithheldWithdrawn, Note: "本次读取未展示正文：该记录已撤回"}
	raw, err = json.Marshal(hidden)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "severity_basis") || strings.Contains(string(raw), "template #42") {
		t.Fatalf("withheld fact leaked severity_basis: %s", raw)
	}
}
