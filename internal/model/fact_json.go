package model

import (
	"encoding/json"
	"time"
)

func (f Fact) MarshalJSON() ([]byte, error) {
	if f.Withheld == nil {
		type factJSON Fact
		return json.Marshal(factJSON(f))
	}
	type withheldJSON struct {
		ID          string        `json:"id"`
		Kind        string        `json:"kind"`
		IntentID    string        `json:"intent_id,omitempty"`
		RetractedAt *time.Time    `json:"retracted_at,omitempty"`
		Withheld    *FactWithheld `json:"withheld"`
	}
	return json.Marshal(withheldJSON{
		ID:          f.ID,
		Kind:        f.Kind,
		IntentID:    f.IntentID,
		RetractedAt: f.RetractedAt,
		Withheld:    f.Withheld,
	})
}
