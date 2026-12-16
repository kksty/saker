package verifier

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// An omitted proof mode or a legacy "dynamic" whose provenance is unrecorded
// must not fall into the live re-attack brief. Only an explicitly declared
// dynamic/static value keeps the old branch; the unrecorded brief asks the
// reviewer to choose the minimal read from doc/evidence and state the basis.
func TestProofStateChoosesTheReviewBrief(t *testing.T) {
	base := model.Fact{Kind: "vuln", Title: "读订单", Doc: "GET /admin"}
	cases := []struct {
		name      string
		fact      model.Fact
		want      []string
		forbidden []string
	}{
		{
			name:      "omitted proof",
			fact:      base,
			want:      []string{"复现方式未记录", "不能默认", "不能默认 dynamic 或 static", "判断不了就写明缺口"},
			forbidden: []string{"**重新跑一次最小只读证明**", "静态分析", "证明方式：动态", "不要复用原证据里的结论"},
		},
		{
			name:      "legacy dynamic default",
			fact:      func() model.Fact { f := base; f.Proof = "dynamic"; return f }(),
			want:      []string{"复现方式未记录", "历史兼容默认", `存储值 "dynamic"`, "不能默认 dynamic 或 static"},
			forbidden: []string{"**重新跑一次最小只读证明**", "静态分析", "证明方式：动态"},
		},
		{
			name: "declared dynamic",
			fact: func() model.Fact {
				f := base
				f.Proof, f.ProofSource = "dynamic", model.ValueSourceDeclared
				return f
			}(),
			want:      []string{"**重新跑一次最小只读证明**", "证明方式：动态（重跑攻击）", "不要复用原证据里的结论"},
			forbidden: []string{"复现方式未记录", "静态分析"},
		},
		{
			name: "declared static",
			fact: func() model.Fact {
				f := base
				f.Proof, f.ProofSource = "static", model.ValueSourceDeclared
				return f
			}(),
			want:      []string{"静态分析", "证明方式：静态（重放命令，不重跑攻击）", "重放一次"},
			forbidden: []string{"复现方式未记录", "**重新跑一次最小只读证明**"},
		},
		{
			name: "old static is necessarily explicit",
			fact: func() model.Fact { f := base; f.Proof = "static"; return f }(),
			want: []string{"静态分析", "证明方式：静态（重放命令，不重跑攻击）"},
		},
	}
	for _, tc := range cases {
		p := BuildPrompt(tc.fact, []string{"raw/log.txt"}, "10.0.0.0/24", nil)
		for _, want := range tc.want {
			if !strings.Contains(p, want) {
				t.Fatalf("%s: brief missing %q:\n%s", tc.name, want, p)
			}
		}
		for _, forbidden := range tc.forbidden {
			if strings.Contains(p, forbidden) {
				t.Fatalf("%s: brief unexpectedly contains %q:\n%s", tc.name, forbidden, p)
			}
		}
	}
}
