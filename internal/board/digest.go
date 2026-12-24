package board

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

func Digest(v View) string { return digest(v, true) }

func ContentDigest(v View) string {
	if v.ContentHash != "" {
		return v.ContentHash
	}
	return digest(v, false)
}

func digest(v View, withRuns bool) string {
	h := sha256.New()
	fmt.Fprintf(h, "i:%d,%d,%d,%d,%d,%d,%d|f:%d,%d,%d,%d,%d|e:%d|g:%d,%d",
		v.Intents.Total, v.Intents.Pending, v.Intents.Stopped, v.Intents.Running,
		v.Intents.Done, v.Intents.Parked, v.Intents.Waiting,
		v.Facts.Total, v.Facts.WithEvidence, v.Facts.WithRefs, v.Facts.Withdrawn,
		v.Facts.Notes,
		v.Evidence,
		v.Goals.Total, v.Goals.Met)
	fmt.Fprintf(h, "|closed:%d", v.Goals.Closed)
	if withRuns {
		fmt.Fprintf(h, "|r:%d,%d,%d,%d|w:%d",
			v.Runs.Total, v.Runs.Running, v.Runs.Done, v.Runs.Canceled, v.Revision)
	}
	for _, it := range v.Open {
		fmt.Fprintf(h, "|o:%s", it.ID)
	}
	for _, it := range v.Running {
		fmt.Fprintf(h, "|r:%s", it.ID)
	}
	for _, it := range v.RecentFindings {
		fmt.Fprintf(h, "|f:%s:%d", it.ID, it.Evidence)
	}
	for _, it := range v.RecentNotes {
		fmt.Fprintf(h, "|n:%s:%d", it.ID, it.Evidence)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
