package model

import "strings"

const (
	TagAttempt     = "attempt"
	ResultBlocked  = "result:blocked"
	ResultDenied   = "result:denied"
	ResultNotFound = "result:not-found"

	resultPrefix = "result:"

	ResultPrefix = resultPrefix
)

func AttemptResult(f Fact) (string, bool) {
	if f.Kind != "note" || f.Withdrawn() {
		return "", false
	}
	attempt, result := false, ""
	for _, tag := range f.Tags {
		tag = strings.TrimSpace(tag)
		lower := strings.ToLower(tag)
		switch {
		case lower == TagAttempt:
			attempt = true
		case strings.HasPrefix(lower, resultPrefix):
			if v := strings.TrimSpace(tag[len(resultPrefix):]); v != "" {
				result = v
			}
		}
	}
	return result, attempt
}
