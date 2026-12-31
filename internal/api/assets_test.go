package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
	"github.com/kksty/saker/internal/testutil"
)

func TestListAssetsUsesRawServiceAndHostValues(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	add := func(f model.Fact) model.Fact {
		t.Helper()
		f.ClaimForm = model.ClaimFormObservation
		out, err := st.AddFact(f)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	add(model.Fact{Kind: "service", Title: "10.0.0.5:443 TLS 指纹", Summary: "TLS"})
	add(model.Fact{Kind: "service", Title: "10.0.0.5:8443 管理后台", Summary: "后台"})
	add(model.Fact{Kind: "host", Title: "10.0.0.10 开放 22"})
	add(model.Fact{
		Kind: "service", Title: "10.0.0.6:443 根路径统一拒绝", EntityRef: "host:10.0.0.6",
		AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/"},
	})
	add(model.Fact{
		Kind: "service", Title: "10.0.0.7:443 /.git/HEAD Balk 拦截",
		AppliesTo: &model.FactScope{Kind: model.ScopePrefix, Value: "/.git"},
	})
	add(model.Fact{Kind: "service", Title: "10.0.0.8:notaport 描述"})
	add(model.Fact{Kind: "service", Title: "10.0.0.8:70000 越界"})
	add(model.Fact{Kind: "host", Title: "写接口需 X-Studio-Client"})
	add(model.Fact{Kind: "host", Title: "评论 javascript"})
	gone := add(model.Fact{Kind: "service", Title: "10.0.0.9:443"})
	if _, err := st.WithdrawFact(gone.ID, "operator", "", "fixture 撤回"); err != nil {
		t.Fatal(err)
	}

	s := New(st, nil, t.TempDir(), t.TempDir())
	mux := http.NewServeMux()
	s.Register(mux)
	srv := testutil.NewServer(t, mux)
	defer srv.Close()

	res, err := http.Get(srv.URL + "/api/assets")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	var got struct {
		Hosts []struct {
			Host  string `json:"host"`
			Ports []struct {
				Port    string `json:"port"`
				Summary string `json:"summary"`
			} `json:"ports"`
		} `json:"hosts"`
	}
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.Hosts) != 2 || got.Hosts[0].Host != "10.0.0.10" || got.Hosts[1].Host != "10.0.0.5" {
		t.Fatalf("hosts = %+v, want sorted 10.0.0.10 and 10.0.0.5 only", got.Hosts)
	}
	if len(got.Hosts[0].Ports) != 0 {
		t.Fatalf("10.0.0.10 ports = %+v, want none", got.Hosts[0].Ports)
	}
	ports := got.Hosts[1].Ports
	if len(ports) != 2 || ports[0].Port != "443" || ports[1].Port != "8443" {
		t.Fatalf("10.0.0.5 ports = %+v, want sorted 443 and 8443", ports)
	}
	if ports[0].Summary != "TLS" || ports[1].Summary != "后台" {
		t.Fatalf("port summaries = %+v, want TLS and 后台", ports)
	}
}
