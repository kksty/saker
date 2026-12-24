package model

const NoticeSenderID = "ledger"

const NoticeKindFact = "fact_notice"

type RouteCheckpoint struct {
	ID       string `json:"id"`
	IntentID string `json:"intent_id"`
	Cursor   uint64 `json:"cursor"`
	Deferred bool   `json:"deferred"`
}
