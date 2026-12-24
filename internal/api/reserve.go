package api

import "sync"

type intentReservations struct {
	mu  sync.Mutex
	ids map[string]int
}

func (r *intentReservations) reserve(id string) func() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ids == nil {
		r.ids = map[string]int{}
	}
	r.ids[id]++
	return func() { r.release(id) }
}

func (r *intentReservations) release(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n := r.ids[id]; n <= 1 {
		delete(r.ids, id)
	} else {
		r.ids[id] = n - 1
	}
}

func (r *intentReservations) reserved(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ids[id] > 0
}

func (r *intentReservations) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = map[string]int{}
}

func (s *Server) reserveIntent(id string) func() {
	return s.reserved.reserve(id)
}

func (s *Server) intentReserved(id string) bool {
	return s.reserved.reserved(id)
}

func (s *Server) clearIntentReservations() {
	s.reserved.clear()
}
