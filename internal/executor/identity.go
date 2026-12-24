package executor

import "strings"

func EventIdentity(sessionID, eventID string) string {
	sessionID, eventID = strings.TrimSpace(sessionID), strings.TrimSpace(eventID)
	if sessionID == "" || eventID == "" {
		return ""
	}
	return sessionID + "/" + eventID
}
