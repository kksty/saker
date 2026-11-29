package executor

import "strings"

// EventIdentity is the durable identity of one observed event: the session that
// produced it plus the host's event id. The projection dedupes on this key, so a
// replay of the same event (a stale cursor, a crash between the journal append
// and the ledger commit) applies it once. An event without an id has no identity
// and is rejected by the caller instead of being trusted positionally.
func EventIdentity(sessionID, eventID string) string {
	sessionID, eventID = strings.TrimSpace(sessionID), strings.TrimSpace(eventID)
	if sessionID == "" || eventID == "" {
		return ""
	}
	return sessionID + "/" + eventID
}
