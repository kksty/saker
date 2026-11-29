package api

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/swarm"
)

// A new offset against the live ledger can skip or repeat rows when the
// selected status changes between pages. Both cursors must use the original
// membership and order.
func TestSwarmLedgerPagesKeepTheOriginalSnapshot(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	older := mustIntentForSwarm(t, f, "较早更新")
	newer := mustIntentForSwarm(t, f, "较晚更新")
	path := "/api/swarm/intents?status=pending&limit=1"
	first := readSwarmPage[swarm.Ledger](t, f, path)
	if len(first.Intents) != 1 || first.Intents[0].ID != newer.ID || first.NextCursor == "" || first.PreviousCursor != "" {
		t.Fatalf("first page = %+v", first)
	}

	if _, err := f.p.Store.UpdateIntent(older.ID, func(in *model.Intent) {
		in.Status = model.StatusParked
	}); err != nil {
		t.Fatal(err)
	}
	added := mustIntentForSwarm(t, f, "快照之后新增")
	second := readSwarmPage[swarm.Ledger](t, f, path+"&cursor="+url.QueryEscape(first.NextCursor))
	if second.Version != first.Version || second.Total != first.Total || len(second.Intents) != 1 ||
		second.Intents[0].ID != older.ID || second.Intents[0].Status != model.StatusPending || second.PreviousCursor == "" {
		t.Fatalf("second page = %+v", second)
	}
	back := readSwarmPage[swarm.Ledger](t, f, path+"&cursor="+url.QueryEscape(second.PreviousCursor))
	if back.Version != first.Version || len(back.Intents) != 1 || back.Intents[0] != first.Intents[0] {
		t.Fatalf("back to first page = %+v", back)
	}
	current := readSwarmPage[swarm.Ledger](t, f, path)
	if current.Version == first.Version || len(current.Intents) != 1 || current.Intents[0].ID != added.ID {
		t.Fatalf("refreshed page = %+v", current)
	}
	changedFilter := "/api/swarm/intents?status=parked&cursor=" + url.QueryEscape(first.NextCursor)
	if rec := call(t, f.srv, http.MethodGet, changedFilter, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("cursor accepted for a different filter = %d %s", rec.Code, rec.Body.String())
	}
}
