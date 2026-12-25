package node

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/executor"
)

func TestNewValidates(t *testing.T) {
	cases := []struct {
		name  string
		specs []Spec
		def   string
		want  string
	}{
		{"empty", nil, "", "一个节点都没有"},
		{"no id", []Spec{{AOP: "http://h"}}, "", "缺 id"},
		{"no aop", []Spec{{ID: "a"}}, "", "缺 aop"},
		{"duplicate", []Spec{{ID: "a", AOP: "http://h"}, {ID: "a", AOP: "http://h2"}}, "", "重复"},
		{"unknown default", []Spec{{ID: "a", AOP: "http://h"}}, "b", "默认节点"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := New(c.specs, c.def)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error containing %q, got %v", c.want, err)
			}
		})
	}
}

func TestResolveFallsBackToDefault(t *testing.T) {
	r, err := New([]Spec{
		{ID: "local", AOP: "http://127.0.0.1:18766"},
		{ID: "lab", AOP: "http://10.0.0.5:18766"},
	}, "local")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ in, want string }{
		{"", "local"},
		{"lab", "lab"},
		{"  lab  ", "lab"},
		{"gone", "gone"},
	} {
		if got := r.Resolve(c.in); got != c.want {
			t.Fatalf("Resolve(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestDefaultIsFirstWhenUnset(t *testing.T) {
	r, err := New([]Spec{
		{ID: "a", AOP: "http://a"},
		{ID: "b", AOP: "http://b"},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Default() != "a" {
		t.Fatalf("default = %q, want a", r.Default())
	}
	if ids := r.IDs(); len(ids) != 2 || ids[0] != "a" || ids[1] != "b" {
		t.Fatalf("ids = %v", ids)
	}
}

func TestLoadAndInfos(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nodes.json")
	body := `{
	  "default": "lab",
	  "nodes": [
	    {"id": "lab", "aop": "http://10.0.0.5:18766", "token": "t", "agent": "gpu",
	     "note": "另一台机器的宿主"}
	  ]
	}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if r.Default() != "lab" || r.Path() != path {
		t.Fatalf("default=%q path=%q", r.Default(), r.Path())
	}
	infos := r.Infos()
	if len(infos) != 1 || infos[0].ID != "lab" || !infos[0].Default {
		t.Fatalf("infos = %+v", infos)
	}
	if infos[0].Transport != "aop" || infos[0].Endpoint != "http://10.0.0.5:18766" || infos[0].Bin != "" {
		t.Fatalf("aop info = %+v", infos[0])
	}
}

func TestInjectLocalHostNextToFileNodes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nodes.json")
	if err := os.WriteFile(path, []byte(`{"nodes":[{"id":"lab","aop":"http://lab"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	specs := append([]Spec{{ID: "local", AOP: "http://127.0.0.1:18766", Agent: "local"}}, f.Nodes...)
	r, err := New(specs, f.Default)
	if err != nil {
		t.Fatal(err)
	}
	if r.Default() != "local" {
		t.Fatalf("default = %q, want the injected local host", r.Default())
	}

	if _, err := New(append(specs, Spec{ID: "local", AOP: "http://other"}), ""); err == nil ||
		!strings.Contains(err.Error(), "重复") {
		t.Fatalf("a file that redefines local must fail loudly, got %v", err)
	}
}

func TestRouterNamesTheNodeWhenItFails(t *testing.T) {
	r, err := New([]Spec{
		{ID: "local", AOP: "http://127.0.0.1:1"},
		{ID: "lab", AOP: "http://127.0.0.1:2"},
	}, "local")
	if err != nil {
		t.Fatal(err)
	}
	_, runErr := r.Executor(0).Run(context.Background(), executor.Request{Node: "lab"}, func(executor.Event) {})
	if runErr == nil || !strings.Contains(runErr.Error(), "lab") || !strings.Contains(runErr.Error(), "AOP") {
		t.Fatalf("a broken node must name itself and its transport, got %v", runErr)
	}
}

func TestRouterIsNodeAware(t *testing.T) {
	r, err := New([]Spec{
		{ID: "local", AOP: "http://a"},
		{ID: "lab", AOP: "http://b"},
	}, "local")
	if err != nil {
		t.Fatal(err)
	}
	ex := r.Executor(0)
	na, ok := ex.(executor.NodeAware)
	if !ok {
		t.Fatal("router must expose its nodes to the API")
	}
	if got := na.ResolveNode("lab"); got != "lab" {
		t.Fatalf("ResolveNode = %q", got)
	}
	if got := executor.ResolveNode(ex, ""); got != "local" {
		t.Fatalf("ResolveNode(\"\") = %q", got)
	}
	if name := ex.Name(); !strings.Contains(name, "local") || !strings.Contains(name, "lab") {
		t.Fatalf("Name = %q", name)
	}
}

func TestRouterRoutesToAOPHost(t *testing.T) {
	r, err := New([]Spec{
		{ID: "local", AOP: "http://127.0.0.1:1"},
		{ID: "hub", AOP: "http://127.0.0.1:1", Token: "t"},
	}, "local")
	if err != nil {
		t.Fatal(err)
	}
	_, runErr := r.Executor(0).Run(context.Background(), executor.Request{Node: "hub"}, func(executor.Event) {})
	if runErr == nil || !strings.Contains(runErr.Error(), "hub") || !strings.Contains(runErr.Error(), "AOP") {
		t.Fatalf("want an AOP dial error naming the node, got %v", runErr)
	}
}

func TestRouterCanResumePerHost(t *testing.T) {
	r, err := New([]Spec{{ID: "hub", AOP: "http://127.0.0.1:1"}}, "hub")
	if err != nil {
		t.Fatal(err)
	}
	ex := r.Executor(0)
	work := t.TempDir()

	if executor.CanResume(ex, "hub", work) {
		t.Fatal("empty case must not be resumable")
	}
	if err := os.MkdirAll(filepath.Join(work, ".saker"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, ".saker", "aop-session.json"), []byte(`{"url":"http://127.0.0.1:1","session":"s1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !executor.CanResume(ex, "hub", work) {
		t.Fatal("an AOP session marker must be resumable")
	}
	if err := os.WriteFile(filepath.Join(work, ".saker", "aop-session.json"), []byte(`{"url":"http://old-host","session":"s1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if executor.CanResume(ex, "hub", work) {
		t.Fatal("a session from another host must not be resumed")
	}
}
