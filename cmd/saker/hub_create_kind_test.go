package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/project"
)

func TestCreateProjectKindDefaultsToPentestAndRoundTrips(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{NoDecider: true})
	code, out := postProject(t, h, `{"name":"Acme","scope":"acme.example"}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, out)
	}
	if out["kind"] != project.KindPentest {
		t.Fatalf("created project kind = %v, want %q", out["kind"], project.KindPentest)
	}
	id, _ := out["id"].(string)
	p := mgr.Get(id)
	if p == nil || p.Kind != project.KindPentest {
		t.Fatalf("stored project kind = %+v, want %q", p, project.KindPentest)
	}
	if got := readManifest(t, p).Kind; got != project.KindPentest {
		t.Fatalf("manifest kind = %q, want %q", got, project.KindPentest)
	}

	code, out = postProject(t, h, `{"name":"Explicit","scope":"acme.example","kind":"pentest"}`)
	if code != http.StatusCreated {
		t.Fatalf("explicit pentest create = %d %v", code, out)
	}
	if out["kind"] != project.KindPentest {
		t.Fatalf("explicit create kind = %v, want %q", out["kind"], project.KindPentest)
	}
}

func TestCreateProjectRejectsUnknownKindWithoutCreating(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{NoDecider: true})
	before := len(mgr.All())
	for _, body := range []string{
		`{"name":"Audit","scope":"acme.example","kind":"audit"}`,
		`{"name":"Code audit","scope":"acme.example","kind":"code-audit"}`,
	} {
		code, out := postProject(t, h, body)
		if code != http.StatusBadRequest {
			t.Fatalf("create %s = %d %v; want 400", body, code, out)
		}
		if out["code"] != "project_kind_invalid" {
			t.Fatalf("create %s code = %v; want project_kind_invalid", body, out["code"])
		}
		msg, _ := out["error"].(string)
		if !strings.Contains(msg, "项目类型") || !strings.Contains(msg, project.KindPentest) {
			t.Fatalf("create %s error = %q; want invalid project kind naming the only supported type", body, msg)
		}
		if got := len(mgr.All()); got != before {
			t.Fatalf("create %s changed projects %d → %d; rejected kind left a project behind", body, before, got)
		}
		if len(h.kits) != 0 {
			t.Fatalf("create %s attached a runtime for a refused project", body)
		}
	}
}
