package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
)

func TestChangesRejectsInvalidSinceAndFutureWatermarkDoesNotReplayHistory(t *testing.T) {
	st, mux, _ := newEvidenceTestMux(t)
	for i := 0; i < 3; i++ {
		if _, err := st.AddFact(model.Fact{Kind: "note", Title: fmt.Sprintf("fact %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	live := st.Watermark()

	for _, target := range []string{"/api/changes?since=abc", "/api/changes?since=-1", "/api/changes?since=1.5"} {
		res := evidenceGET(t, mux, target)
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "since") {
			t.Fatalf("GET %s = %d %s, want 400 naming since", target, res.StatusCode, body)
		}
	}

	for _, since := range []uint64{live.Seq + 1, live.Seq + 50} {
		res := evidenceGET(t, mux, fmt.Sprintf("/api/changes?since=%d", since))
		var page retrieval.ChangePage
		err := json.NewDecoder(res.Body).Decode(&page)
		res.Body.Close()
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/changes?since=%d = %d err=%v", since, res.StatusCode, err)
		}
		if len(page.Changes) != 0 || page.Pending != 0 || page.HasMore || page.HighWatermark != live {
			t.Fatalf("future since %d replayed history: %+v (live=%+v)", since, page, live)
		}
	}
}
