package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
	"github.com/kksty/saker/internal/swarm"
)

// The same detail route serves the console and participant sessions. A source
// reference previously copied restricted document text into both responses.
func TestSwarmIntentDocumentSourcesRespectParticipantVisibility(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	docs := []struct {
		kind string
		text string
	}{
		{store.DocumentScope, "项目起点示例"},
		{store.DocumentGoal, "项目终点示例"},
		{store.DocumentConstraints, "项目内置约束示例"},
	}
	sources := make([]model.IntentSource, 0, len(docs))
	for _, doc := range docs {
		if _, err := f.p.Store.SaveDocument(0, doc.kind, doc.text, "operator"); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, model.IntentSource{Kind: model.IntentSourceDocument, Document: doc.kind})
	}
	in, err := f.p.Store.CreateIntent(model.Intent{Title: "引用项目文档", Sources: sources})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/swarm/intents/" + in.ID
	console := readSwarmPage[swarm.Detail](t, f, path)
	rec := f.call(t, f.srcID, http.MethodGet, path, nil)
	var participant swarm.Detail
	if rec.Code != http.StatusOK {
		t.Fatalf("participant detail = %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &participant); err != nil {
		t.Fatal(err)
	}
	consoleByKind := make(map[string]swarm.Source, len(docs))
	participantByKind := make(map[string]swarm.Source, len(docs))
	for _, src := range console.Sources {
		consoleByKind[src.Document] = src
	}
	for _, src := range participant.Sources {
		participantByKind[src.Document] = src
	}
	for _, doc := range docs {
		if got := consoleByKind[doc.kind]; got.Excerpt != doc.text || got.Revision != 1 {
			t.Errorf("console %s source = %+v", doc.kind, got)
		}
		wantExcerpt := ""
		if doc.kind == store.DocumentConstraints {
			wantExcerpt = doc.text
		}
		if got := participantByKind[doc.kind]; got.Excerpt != wantExcerpt || got.Revision != 1 || got.Missing {
			t.Errorf("participant %s source = %+v", doc.kind, got)
		}
	}
}
