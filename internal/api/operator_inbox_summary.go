package api

import (
	"github.com/kksty/saker/internal/model"
)

const (
	inboxStateOK           = "ok"
	inboxStateNone         = "none"
	inboxStateNeverChecked = "never_checked"
	inboxStateUnavailable  = "unavailable"
)

type operatorInboxItem struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

type operatorInboxCategory struct {
	Kind   string              `json:"kind"`
	State  string              `json:"state"`
	Reason string              `json:"reason,omitempty"`
	Count  int                 `json:"count"`
	Items  []operatorInboxItem `json:"items"`
}

type operatorInboxSummary struct {
	Categories []operatorInboxCategory `json:"categories"`
	Total      int                     `json:"total"`
	Countable  bool                    `json:"countable"`
}

func inboxSummary(
	auth []model.OperatorRequest,
	handoff []operatorInboxHandoff,
	acceptance []operatorInboxAcceptance,
	warnings []boardRunWarnings,
	guardrail operatorInboxGuardrail,
) operatorInboxSummary {
	authItems := make([]operatorInboxItem, 0, len(auth))
	for _, req := range auth {
		authItems = append(authItems, operatorInboxItem{Kind: "authorization", ID: req.ID, Title: req.Action})
	}
	handoffItems := make([]operatorInboxItem, 0, len(handoff))
	for _, h := range handoff {
		handoffItems = append(handoffItems, operatorInboxItem{Kind: "handoff", ID: h.IntentID, Title: h.Title})
	}
	acceptanceItems := make([]operatorInboxItem, 0, len(acceptance))
	for _, a := range acceptance {
		acceptanceItems = append(acceptanceItems, operatorInboxItem{Kind: "acceptance", ID: a.GoalID, Title: a.Statement})
	}
	warningItems := make([]operatorInboxItem, 0, len(warnings))
	for _, w := range warnings {
		title := w.Run
		if len(w.Warnings) > 0 {
			title = w.Warnings[0]
		}
		warningItems = append(warningItems, operatorInboxItem{Kind: "warning", ID: w.Run, Title: title})
	}

	categories := []operatorInboxCategory{
		localInboxCategory("authorization", authItems),
		localInboxCategory("handoff", handoffItems),
		localInboxCategory("acceptance", acceptanceItems),
		localInboxCategory("warning", warningItems),
		guardrailInboxCategory(guardrail),
	}

	out := operatorInboxSummary{Categories: categories, Countable: true}
	for _, category := range categories {
		switch category.State {
		case inboxStateNeverChecked, inboxStateUnavailable:
			out.Countable = false
		}
		out.Total += category.Count
	}
	return out
}

func localInboxCategory(kind string, items []operatorInboxItem) operatorInboxCategory {
	state := inboxStateNone
	if len(items) > 0 {
		state = inboxStateOK
	}
	if items == nil {
		items = []operatorInboxItem{}
	}
	return operatorInboxCategory{Kind: kind, State: state, Count: len(items), Items: items}
}

func guardrailInboxCategory(view operatorInboxGuardrail) operatorInboxCategory {
	category := operatorInboxCategory{Kind: "guardrail", Items: []operatorInboxItem{}}
	switch view.State {
	case inboxStateNeverChecked, "":
		category.State = inboxStateNeverChecked
		category.Reason = view.Reason
	case inboxStateUnavailable:
		category.State = inboxStateUnavailable
		category.Reason = view.Reason
	default:
		category.Count = view.Count
		if view.Count > 0 {
			category.State = inboxStateOK
			category.Items = guardrailItems(view)
		} else {
			category.State = inboxStateNone
		}
	}
	return category
}

func guardrailItems(view operatorInboxGuardrail) []operatorInboxItem {
	items := make([]operatorInboxItem, 0, len(view.Sessions))
	for sessionID, count := range view.Sessions {
		if count <= 0 {
			continue
		}
		items = append(items, operatorInboxItem{Kind: "guardrail", ID: sessionID})
	}
	return items
}
