package api

import "net/http"

func (s *Server) wakeCommanderIfNeeded(reason string) {
	if s.Decider == nil || s.Store == nil {
		return
	}
	a := s.Store.CommanderAttention()
	if pending := s.autoResumePendingIntents(); len(pending) > 0 {
		kept := a.Reasons[:0]
		for _, r := range a.Reasons {
			if r.Code == "unowned_result" && r.Kind == "intent" && pending[r.IntentID] {
				continue
			}
			kept = append(kept, r)
		}
		a.Reasons = kept
	}
	if a.More || reason == "watchdog" {
		s.Decider.Wake(reason)
		return
	}
	for _, r := range a.Reasons {
		if r.Code != "context_unacknowledged" {
			s.Decider.Wake(reason)
			return
		}
	}
}

func (s *Server) wakeAfterOperatorWrite(r *http.Request, reason string) {
	if s.Decider == nil || harnessSession(r) {
		return
	}
	s.Decider.Wake(reason)
}
