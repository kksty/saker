package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

type ioaChangeSignal struct {
	mu   sync.Mutex
	next chan struct{}
}

func (s *ioaChangeSignal) watch() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.next == nil {
		s.next = make(chan struct{})
	}
	return s.next
}

func (s *ioaChangeSignal) notify() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.next != nil {
		close(s.next)
		s.next = nil
	}
}

const ioaStreamCoalesce = 150 * time.Millisecond

func waitForChangeQuiet(ctx context.Context, signal *ioaChangeSignal, shutdown <-chan struct{}, window time.Duration) bool {
	timer := time.NewTimer(window)
	defer timer.Stop()
	for {
		ch := signal.watch()
		select {
		case <-ctx.Done():
			return false
		case <-shutdown:
			return false
		case <-ch:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(window)
		case <-timer.C:
			return true
		}
	}
}

func (h *hub) serveProjectIOAStream(w http.ResponseWriter, r *http.Request, k *kit) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	out := http.NewResponseController(w)
	var shutdown <-chan struct{}
	if h.ctx != nil {
		shutdown = h.ctx.Done()
	}
	reconcile := time.NewTicker(15 * time.Second)
	defer reconcile.Stop()
	var previous []byte
	var previousEvent string
	for {
		if r.Context().Err() != nil || h.kit(k.proj.ID) != k {
			return
		}
		changed := h.ioaChanges.watch()
		event, payload := h.ioaStreamFrame(k)
		if event != previousEvent || !bytes.Equal(previous, payload) {
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, payload); err != nil {
				return
			}
			previousEvent, previous = event, payload
		} else if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
			return
		}
		if err := out.Flush(); err != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-shutdown:
			return
		case <-reconcile.C:
		case <-changed:
			if !waitForChangeQuiet(r.Context(), &h.ioaChanges, shutdown, ioaStreamCoalesce) {
				return
			}
		}
	}
}

func (h *hub) ioaStreamFrame(k *kit) (string, []byte) {
	records, err := h.nativeIOARecords()
	if err == nil {
		var data []byte
		data, err = json.Marshal(h.projectIOAConversation(k, records))
		if err == nil {
			return "snapshot", data
		}
	}
	message, _ := json.Marshal(err.Error())
	return "projection-error", message
}
