package api

import "net/http"

func (s *Server) consoleWorkers(w http.ResponseWriter, r *http.Request) {
	s.workersRoster(w, workerCaller{participant: actorOf(r), operator: true})
}

func (s *Server) consoleKillWorker(w http.ResponseWriter, r *http.Request) {
	s.killWorker(w, r, workerCaller{participant: actorOf(r), operator: true})
}
