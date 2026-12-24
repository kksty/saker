package model

func CancelStopsIntent(cause string) bool {
	switch cause {
	case CancelCauseOperator, CancelCausePark, CancelCauseWorkerKill:
		return true
	default:
		return false
	}
}
