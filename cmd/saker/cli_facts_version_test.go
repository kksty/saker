package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
	"github.com/kksty/saker/internal/testutil"
)

type cliFactsVersionFixture struct {
	Store           *store.Store
	Server          *httptest.Server
	Fact            model.Fact
	Evidence1       string
	Evidence2       string
	V1Record        uint64
	V1TitleRecord   uint64
	V2Record        uint64
	WithdrawnRecord uint64
}

func newCLIFactsVersionFixture(t *testing.T) *cliFactsVersionFixture {
	t.Helper()
	dir := t.TempDir()
	st, err := store.OpenSQLite(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := api.New(st, nil, dir, dir)
	mux := http.NewServeMux()
	s.Register(mux)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Model the harness session surface: the real gate marks the request;
		// this fixture talks to the project face without the auth middleware.
		r = r.WithContext(api.WithAgentSurface(r.Context()))
		if strings.HasPrefix(r.URL.Path, "/p/p1/") {
			scoped := r.Clone(r.Context())
			scoped.URL.Path = strings.TrimPrefix(r.URL.Path, "/p/p1")
			mux.ServeHTTP(w, scoped)
			return
		}
		mux.ServeHTTP(w, r)
	})
	srv := testutil.NewServer(t, handler)
	t.Cleanup(srv.Close)
	e1, err := st.AddEvidence(model.Evidence{URI: "in_1/old.txt", Name: "old.txt"})
	if err != nil {
		t.Fatal(err)
	}
	e2, err := st.AddEvidence(model.Evidence{URI: "in_1/new.txt", Name: "new.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{
		Kind: "vuln", Title: "v1 title", Summary: "old summary", Doc: "old doc", EvidenceIDs: []string{e1.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, v1, _ := st.FactVersion(f.ID)
	if _, err := st.UpdateFact(f.ID, func(cur *model.Fact) { cur.Title = "v1 title edited" }); err != nil {
		t.Fatal(err)
	}
	_, v1Title, _ := st.FactVersion(f.ID)
	if _, err := st.UpdateFact(f.ID, func(cur *model.Fact) {
		cur.Title, cur.Summary, cur.Doc, cur.EvidenceIDs = "v2 title", "new summary", "new doc", []string{e2.ID}
	}); err != nil {
		t.Fatal(err)
	}
	_, v2, _ := st.FactVersion(f.ID)
	if _, err := st.WithdrawFact(f.ID, "operator", "", "wrong observation"); err != nil {
		t.Fatal(err)
	}
	_, withdrawn, _ := st.FactVersion(f.ID)
	if v1 == 0 || v1Title <= v1 || v2 <= v1Title || withdrawn <= v2 {
		t.Fatalf("fixture record versions unexpected: v1=%d title=%d v2=%d withdrawn=%d", v1, v1Title, v2, withdrawn)
	}
	return &cliFactsVersionFixture{
		Store: st, Server: srv, Fact: f, Evidence1: e1.ID, Evidence2: e2.ID,
		V1Record: v1, V1TitleRecord: v1Title, V2Record: v2, WithdrawnRecord: withdrawn,
	}
}

func uintStr(v uint64) string { return strconv.FormatUint(v, 10) }

// Explicit version flags reach the HTTP selector and print the selection row
// before the selected fact/evidence; the default read (no flags) still prints
// no selection row.
func TestCLIFactsExplicitVersionRead(t *testing.T) {
	fx := newCLIFactsVersionFixture(t)
	env := cliTestEnv(fx.Server.URL + "/p/p1/api")

	out, errOut, code := runCLITestEnv(t, fx.Server, env, "facts", "--ids", fx.Fact.ID, "--claim-version", "1")
	if code != 0 {
		t.Fatalf("claim v1 exit=%d stderr=%s", code, errOut)
	}
	version := cliFindLine(t, out, "type=fact_version\tfact="+fx.Fact.ID)
	for key, want := range map[string]string{
		"historical": "true", "selection": "claim_version", "claim_version": "1",
		"record_version": uintStr(fx.V1TitleRecord), "current_claim_version": "2",
		"current_record_version": uintStr(fx.WithdrawnRecord), "requested_claim_version": "1",
	} {
		if got := cliFieldValue(version, key); got != want {
			t.Fatalf("fact_version %s = %q, want %q: %q", key, got, want, version)
		}
	}
	head := cliFindLine(t, out, "type=fact\tid="+fx.Fact.ID+"\t")
	if got := cliFieldValue(head, "title"); got != "v1 title edited" {
		t.Fatalf("claim v1 head title = %q: %q", got, head)
	}
	if got := cliFieldValue(head, "claim_version"); got != "1" {
		t.Fatalf("claim v1 head claim_version = %q", got)
	}
	doc := cliFindLine(t, out, "type=fact_doc\tfact="+fx.Fact.ID)
	if !strings.Contains(doc, "old doc") {
		t.Fatalf("claim v1 doc = %q, want old doc", doc)
	}
	ev := cliFindLine(t, out, "type=fact_evidence\tfact="+fx.Fact.ID)
	if !strings.Contains(ev, fx.Evidence1) || strings.Contains(ev, fx.Evidence2) {
		t.Fatalf("claim v1 evidence = %q, want only %s", ev, fx.Evidence1)
	}
	if strings.Contains(out, "new doc") {
		t.Fatalf("claim v1 output leaked the current body:\n%s", out)
	}

	out, errOut, code = runCLITestEnv(t, fx.Server, env, "facts", "--ids", fx.Fact.ID, "--record-version", uintStr(fx.V2Record))
	if code != 0 {
		t.Fatalf("record v2 exit=%d stderr=%s", code, errOut)
	}
	version = cliFindLine(t, out, "type=fact_version\tfact="+fx.Fact.ID)
	for key, want := range map[string]string{
		"historical": "true", "selection": "record_version", "claim_version": "2",
		"record_version": uintStr(fx.V2Record), "current_claim_version": "2",
		"current_record_version": uintStr(fx.WithdrawnRecord), "requested_record_version": uintStr(fx.V2Record),
	} {
		if got := cliFieldValue(version, key); got != want {
			t.Fatalf("fact_version %s = %q, want %q: %q", key, got, want, version)
		}
	}
	head = cliFindLine(t, out, "type=fact\tid="+fx.Fact.ID+"\t")
	if got := cliFieldValue(head, "title"); got != "v2 title" || cliFieldValue(head, "withdrawn") != "false" {
		t.Fatalf("pre-withdrawal head = %q", head)
	}
	if doc := cliFindLine(t, out, "type=fact_doc\tfact="+fx.Fact.ID); !strings.Contains(doc, "new doc") {
		t.Fatalf("record v2 doc = %q, want new doc", doc)
	}
	ev = cliFindLine(t, out, "type=fact_evidence\tfact="+fx.Fact.ID)
	if !strings.Contains(ev, fx.Evidence2) || strings.Contains(ev, fx.Evidence1) {
		t.Fatalf("record v2 evidence = %q, want only %s", ev, fx.Evidence2)
	}

	// Default current read keeps its old output: no fact_version row, and the
	// current withdrawn row is withheld by the server (session surface).
	out, errOut, code = runCLITestEnv(t, fx.Server, env, "facts", "--ids", fx.Fact.ID)
	if code != 0 {
		t.Fatalf("current exit=%d stderr=%s", code, errOut)
	}
	if strings.Contains(out, "type=fact_version") {
		t.Fatalf("default read gained a selection row:\n%s", out)
	}
	if !strings.Contains(out, "withheld=true") || strings.Contains(out, "old doc") || strings.Contains(out, "new doc") {
		t.Fatalf("default read leaked current withdrawn body or lost withheld:\n%s", out)
	}

	// Selecting the current claim is still the current projection: the
	// selection row appears, but the withdrawn body stays withheld.
	out, errOut, code = runCLITestEnv(t, fx.Server, env, "facts", "--ids", fx.Fact.ID, "--claim-version", "2")
	if code != 0 {
		t.Fatalf("current claim exit=%d stderr=%s", code, errOut)
	}
	version = cliFindLine(t, out, "type=fact_version\tfact="+fx.Fact.ID)
	for key, want := range map[string]string{
		"historical": "false", "selection": "claim_version", "claim_version": "2",
		"record_version": uintStr(fx.WithdrawnRecord), "current_claim_version": "2",
		"current_record_version": uintStr(fx.WithdrawnRecord), "requested_claim_version": "2",
	} {
		if got := cliFieldValue(version, key); got != want {
			t.Fatalf("current-claim fact_version %s = %q, want %q: %q", key, got, want, version)
		}
	}
	if !strings.Contains(out, "withheld=true") || strings.Contains(out, "old doc") || strings.Contains(out, "new doc") {
		t.Fatalf("current-claim selector bypassed the current mask:\n%s", out)
	}

	// Unknown versions fail without falling back to current.
	_, errOut, code = runCLITestEnv(t, fx.Server, env, "facts", "--ids", fx.Fact.ID, "--claim-version", "9")
	if code == 0 || !strings.Contains(errOut, "读取事实 "+fx.Fact.ID+" 失败") {
		t.Fatalf("unknown version exit=%d stderr=%q", code, errOut)
	}
}

func TestCLIFactsVersionFlagsInvalid(t *testing.T) {
	ts, srv := newCLITestServer(t, cliFullRoutes(t))
	for _, args := range [][]string{
		{"facts", "--ids", "f_1", "--claim-version", "0"},
		{"facts", "--ids", "f_1", "--record-version", "0"},
		{"facts", "--ids", "f_1", "--claim-version", "-1"},
		{"facts", "--ids", "f_1", "--record-version", "abc"},
		{"facts", "--ids", "f_1", "--claim-version", "1", "--record-version", "1"},
		{"facts", "--ids", "f_1,f_2", "--claim-version", "1"},
		{"facts", "--claim-version", "1"},
		{"facts", "--record-version", "1"},
	} {
		_, errOut, code := runCLITest(t, srv, args...)
		if code != 2 || !strings.Contains(errOut, "error=invalid_args") {
			t.Fatalf("%v: code=%d stderr=%q", args, code, errOut)
		}
	}
	if requests := ts.snapshot(); len(requests) != 0 {
		t.Fatalf("invalid version flags made %d request(s): %+v", len(requests), requests)
	}
}
