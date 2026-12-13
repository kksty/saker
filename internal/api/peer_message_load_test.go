package api

// Peer-message send load sample: executor-to-executor sends through the real
// participant HTTP handler, with the IOA write seam replaced by the in-memory
// fixture recorder. It measures Saker's control-plane cost per send (identity,
// peer policy, idempotency lookup, addressing, response) and writes nothing;
// it is not an IOA/Hub throughput measurement.
//
// Env-gated so the normal gate does not pay for it:
//
//	$env:SAKER_LOAD_MSG='1'; go test ./internal/api -run TestPeerMessageSendLoad -v -count=1

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
)

func TestPeerMessageSendLoad(t *testing.T) {
	if os.Getenv("SAKER_LOAD_MSG") == "" {
		t.Skip("set SAKER_LOAD_MSG=1 to run the peer-message send load sample")
	}
	const sends = 1000
	f := newAgentFixture(t)
	to := collab.ParticipantID(f.target.ID)
	start := time.Now()
	for i := 0; i < sends; i++ {
		raw, err := json.Marshal(sendBody(to, "load-"+strconv.Itoa(i), "合成消息 "+strconv.Itoa(i)))
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/messages", bytes.NewReader(raw))
		req = req.WithContext(WithIdentity(req.Context(), f.srcID))
		rec := httptest.NewRecorder()
		f.srv.AgentHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("send %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	elapsed := time.Since(start)
	if len(f.posts) != sends {
		t.Fatalf("IOA writes = %d, want %d", len(f.posts), sends)
	}
	t.Logf("peer sends=%d elapsed=%s avg=%s/send writes=%d", sends, elapsed, elapsed/time.Duration(sends), len(f.posts))
}
