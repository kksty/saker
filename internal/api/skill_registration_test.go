package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/skills"
)

// Registration used to store any skill name. A participant that named a
// harness-provided skill (cyber) got a pending intent whose every dispatch
// failed within milliseconds with "准备技能失败", and retrying could never
// succeed. The participant face shares createIntent, so the rejection has to
// happen there, before the row exists.
func TestParticipantCreateIntentRejectsUnresolvableSkill(t *testing.T) {
	s, p := newBindingServer(t)
	if _, err := skills.Ensure(s.SkillsDir); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.registerAgent(mux)
	before := len(p.Store.ListIntents())

	req := httptest.NewRequest(http.MethodPost, "/api/intents",
		strings.NewReader(`{"title":"下一步","skills":["cyber"]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("unknown skill: %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "skill_unknown" {
		t.Fatalf("code = %q, want skill_unknown", body.Code)
	}
	if !strings.Contains(body.Error, "cyber") {
		t.Fatalf("rejection does not name the entry: %q", body.Error)
	}
	// The list comes from SkillsDir, the same directory dispatch resolves
	// against; Ensure materialised the embedded skills there.
	if !strings.Contains(body.Error, skills.Collaborate) {
		t.Fatalf("rejection does not list available skills: %q", body.Error)
	}
	// The commander skill is for the commander session; listing it here made an
	// executor select it into the next intent, so the hint must not name it.
	if strings.Contains(body.Error, skills.Commander) {
		t.Fatalf("rejection lists the commander-only skill: %q", body.Error)
	}
	if got := len(p.Store.ListIntents()); got != before {
		t.Fatalf("rejected selection was recorded: %d intents, want %d", got, before)
	}
}

// A resolvable selection, an empty array and an absent field are all legal:
// the check must reject only what dispatch would reject.
func TestParticipantCreateIntentAcceptsResolvableSkills(t *testing.T) {
	s, p := newBindingServer(t)
	if _, err := skills.Ensure(s.SkillsDir); err != nil {
		t.Fatal(err)
	}
	custom := filepath.Join(s.SkillsDir, "custom")
	if err := os.MkdirAll(custom, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(custom, "SKILL.md"), []byte("# custom\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.registerAgent(mux)

	for _, body := range []string{
		`{"title":"registered","skills":["collaborate"]}`,
		`{"title":"custom","skills":["custom"]}`,
		`{"title":"empty","skills":[]}`,
		`{"title":"absent"}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/intents", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	if got := len(p.Store.ListIntents()); got != 4 {
		t.Fatalf("accepted selections recorded %d intents, want 4", got)
	}
}
