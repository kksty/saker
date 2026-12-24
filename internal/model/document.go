package model

import "time"

type Document struct {
	Kind      string    `json:"kind"`
	Revision  uint64    `json:"revision"`
	Text      string    `json:"text"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	GoalID    string    `json:"goal_id,omitempty"`
}
