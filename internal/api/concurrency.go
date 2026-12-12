package api

import (
	"strconv"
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

// concurrentIntentsJSON renders the derivation for one fact over a snapshot.
func concurrentIntentsJSON(db store.DB, f model.Fact) *concurrentIntentsView {
	return concurrentIntentsViewOf(store.DeriveConcurrentIntents(db, f))
}

// concurrentIntentsViewOf renders one derivation. A fact without a declaring run
// is null, not an empty object: "cannot tell" and "nothing else was running" are
// different answers.
func concurrentIntentsViewOf(derived *store.ConcurrentIntents) *concurrentIntentsView {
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
// cannot be derived or nothing else was running. The task book carries the short
// form: one or two names, and at three or more the count plus the first two with
// a pointer to the full list. The complete list stays on the single-fact read;
// a task book repeats this line on nearly every fact, so it stays one short line.
// The caller passes the line into the renderer; the renderer never opens its own
// ledger snapshot.
func concurrentFactLine(db store.DB, f model.Fact) string {
	view := concurrentIntentsJSON(db, f)
	if view == nil || view.Total == 0 {
		return ""
	}
	names := make([]string, 0, len(view.Intents))
	for _, c := range view.Intents {
		// A title is free text too; fold it so it cannot add a line of its own.
		names = append(names, c.IntentID+"《"+singleLine(c.Title)+"》")
	}
	line := "落账时同时在跑的其他意图："
	switch {
	case view.Total == 1:
		line += names[0]
	case view.Total == 2:
		line += names[0] + "、" + names[1]
	default:
		line += "共 " + strconv.Itoa(view.Total) + " 条，先列 " + names[0] + "、" + names[1] +
			"，完整名单见 `GET /api/facts/" + f.ID + "`"
	}
	return line + "；只是时间重叠，不说明它们互相影响。"
}
