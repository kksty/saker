package api

// The run row separates creation-time configuration from session observations:
// ConfiguredModel is what the control plane was set to, SessionModel is what the
// harness reported, and Model remains the compatibility display field. A node
// may declare the model it runs; with no saved configuration that node name is a
// display value, not "the configured model". Recording it as configured made the
// console show a model the operator never chose.

import (
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

// nodeModelExec is nodeExec with a model declared on the local node.
type nodeModelExec struct{ nodeExec }

func (nodeModelExec) Nodes() []executor.NodeInfo {
	nodes := nodeExec{}.Nodes()
	for i := range nodes {
		if nodes[i].ID == "local" {
			nodes[i].Model = "node-declared"
		}
	}
	return nodes
}

// unconfiguredModelServer is a project whose model settings say nothing at all.
func unconfiguredModelServer(t *testing.T) *Server {
	t.Helper()
	s, _ := newBindingServer(t)
	s.Exec = nodeModelExec{}
	s.ModelSettings = func() (string, string, int) { return "", "", 0 }
	return s
}

func TestUnconfiguredRunDoesNotRecordNodeModelAsConfigured(t *testing.T) {
	s := unconfiguredModelServer(t)
	in, err := s.Store.CreateIntent(model.Intent{Title: "无配置模型的运行"})
	if err != nil {
		t.Fatal(err)
	}
	planned, node, err := s.planRun(in, "")
	if err != nil {
		t.Fatal(err)
	}
	if node != "local" {
		t.Fatalf("node = %q", node)
	}
	if planned.ConfiguredModel != "" {
		t.Fatalf("planned configured model = %q, want empty", planned.ConfiguredModel)
	}
	// The node name stays on the display field.
	if planned.Model != "node-declared" {
		t.Fatalf("planned display model = %q, want the node-declared value", planned.Model)
	}
	// The claim persists the provenance: the node name must not become configured.
	_, saved, err := s.Store.StartIntentRun(in.ID, node, "", planned)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ConfiguredModel != "" {
		t.Fatalf("configured model = %q, want empty (nothing was configured)", saved.ConfiguredModel)
	}
	if saved.Model != "node-declared" {
		t.Fatalf("display model = %q, want the node-declared value", saved.Model)
	}
}

// With a configured model the node's declared name still only overrides the
// display field: the configured name stays on the row as the startup binding.
func TestConfiguredRunKeepsConfiguredNameWhenNodeDeclaresAnother(t *testing.T) {
	s, _ := newBindingServer(t)
	s.Exec = nodeModelExec{}
	s.ModelSettings = func() (string, string, int) { return "openai", "gateway-model", 32000 }
	in, err := s.Store.CreateIntent(model.Intent{Title: "有配置模型的运行"})
	if err != nil {
		t.Fatal(err)
	}
	planned, node, err := s.planRun(in, "")
	if err != nil {
		t.Fatal(err)
	}
	if planned.Provider != "openai" || planned.ConfiguredModel != "gateway-model" {
		t.Fatalf("configured binding = %q/%q", planned.Provider, planned.ConfiguredModel)
	}
	if planned.Model != "node-declared" {
		t.Fatalf("display model = %q, want the node-declared value", planned.Model)
	}
	_, saved, err := s.Store.StartIntentRun(in.ID, node, "", planned)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ConfiguredModel != "gateway-model" || saved.Provider != "openai" {
		t.Fatalf("stored configured binding = %q/%q", saved.Provider, saved.ConfiguredModel)
	}
}
