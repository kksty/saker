package api

import (
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// concurrentIntentsNote is the fixed explanation attached to every derived
// list: the label is time overlap and nothing more.
const concurrentIntentsNote = "按 run 的起止时间派生：声明这条事实的 run 从起跑到这条事实落账之间，这些意图也有 run 在跑。只是时间重叠，不说明它们互相影响。"

type concurrentIntentView struct {
	IntentID string `json:"intent_id"`
	Title    string `json:"title"`
}

// concurrentIntentsView is the wire shape of store.ConcurrentIntents. It hangs
// off the single-fact read and each readiness premise, never off fact lists.
type concurrentIntentsView struct {
	WindowFrom time.Time              `json:"window_from"`
	WindowTo   time.Time              `json:"window_to"`
	Intents    []concurrentIntentView `json:"intents"`
	Total      int                    `json:"total"`
	Note       string                 `json:"note"`
}

// concurrentIntentsJSON renders the derivation for one fact. A fact whose
// declaring run is not in the ledger is null, not an empty object: "cannot tell"
// and "nothing else was running" are different answers.
func concurrentIntentsJSON(db store.DB, f model.Fact) *concurrentIntentsView {
	derived := store.DeriveConcurrentIntents(db, f)
	if derived == nil {
		return nil
	}
	out := &concurrentIntentsView{
		WindowFrom: derived.WindowFrom,
		WindowTo:   derived.WindowTo,
		Intents:    make([]concurrentIntentView, 0, len(derived.Intents)),
		Total:      derived.Total,
		Note:       concurrentIntentsNote,
	}
	for _, c := range derived.Intents {
		out.Intents = append(out.Intents, concurrentIntentView{IntentID: c.IntentID, Title: clipRunes(c.Title, 40)})
	}
	return out
}

// concurrentFactLine is the task-book line for one fact, or "" when the window
// cannot be derived or nothing else was running. The caller passes the line into
// the renderer; the renderer never opens its own ledger snapshot.
func concurrentFactLine(db store.DB, f model.Fact) string {
	view := concurrentIntentsJSON(db, f)
	if view == nil || view.Total == 0 {
		return ""
	}
	names := make([]string, 0, len(view.Intents))
	for _, c := range view.Intents {
		names = append(names, c.IntentID+"《"+c.Title+"》")
	}
	line := "落账时同时在跑的其他意图：" + strings.Join(names, "、")
	if view.Total > len(view.Intents) {
		line += "（共 " + strconv.Itoa(view.Total) + " 条，只列前 " + strconv.Itoa(len(view.Intents)) + " 条）"
	}
	return line + "；只是时间重叠，不说明它们互相影响。"
}
