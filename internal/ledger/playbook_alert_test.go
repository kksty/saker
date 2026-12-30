package ledger

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestPlaybookSourceAlertWarnsOnlyOnMissingEvidenceOrBadSource(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/ledger.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ev, err := st.AddEvidence(model.Evidence{URI: "in_task/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	backed, err := st.AddFact(model.Fact{Title: "有证据的未核验观察", Kind: "vuln", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	bare, err := st.AddFact(model.Fact{Title: "没有证据的未核验观察", Kind: "vuln"})
	if err != nil {
		t.Fatal(err)
	}
	ing := &Ingestor{Store: st}

	declare := func(title, source string) []string {
		t.Helper()
		run, err := st.AddRun(model.Run{IntentID: "in_task"})
		if err != nil {
			t.Fatal(err)
		}
		_, warnings, _, err := ing.DeclareStructured(run.ID, "in_task", "", "", DeclaredFact{
			Kind: "playbook", Title: title, Summary: "参数可控时先用字典探边界",
			Doc: "字典命中后换标记值确认", FromFactIDs: []string{source},
		})
		if err != nil {
			t.Fatalf("structured playbook declare: %v", err)
		}
		got, ok := st.GetRun(run.ID)
		if !ok {
			t.Fatal("run missing")
		}
		return append(append([]string(nil), warnings...), got.Warnings...)
	}

	if joined := strings.Join(declare("有证据未核验打法", backed.ID), "\n"); strings.Contains(joined, "已落库") {
		t.Fatalf("backed unverified source warned:\n%s", joined)
	}
	if joined := strings.Join(declare("无证据打法", bare.ID), "\n"); !strings.Contains(joined, "需引用符合条件的来源事实重新确认") {
		t.Fatalf("evidence-free source no longer warns:\n%s", joined)
	}
}
