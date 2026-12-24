package api

func (s *Server) notifyDispatchFailure(intentID, detail string) {
	if s.Decider == nil || intentID == "" {
		return
	}
	s.dispatchWakeMu.Lock()
	if s.dispatchWake == nil {
		s.dispatchWake = map[string]string{}
	}
	if s.dispatchWake[intentID] == detail {
		s.dispatchWakeMu.Unlock()
		return
	}
	s.dispatchWake[intentID] = detail
	s.dispatchWakeMu.Unlock()
	s.Decider.Wake("dispatch_failed")
}

func (s *Server) clearDispatchFailure(intentID string) {
	s.dispatchWakeMu.Lock()
	delete(s.dispatchWake, intentID)
	s.dispatchWakeMu.Unlock()
}
