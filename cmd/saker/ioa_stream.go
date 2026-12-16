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

// The observer publishes a wakeup after the record is durable. Readers always
// rebuild from the projection so reconnects also recover delivery and reply edges.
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

// ioaStreamCoalesce is the quiet window that turns an observer burst into one
// frame. The observer publishes a wakeup per ingested page; a batch of records
// otherwise makes this loop serialize the full message projection once per
// wakeup. A burst of 100 messages was measured at 22 frames × ~360 KiB each in
// the isolated stress sample; one frame after the window is enough for the
// console, and it adds at most this window to a 5s observer cadence.
const ioaStreamCoalesce = 150 * time.Millisecond

// waitForChangeQuiet waits until the coalesce window passes without another
// observer wakeup. It returns false when the caller must stop (request ended or
// the instance is shutting down).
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
			// Another page was observed while waiting: restart the window so the
			// burst is folded into one frame.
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
	// Reconcile initial IOA backfills and newly associated sessions, which can
	// change the projection without an incremental message notification.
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
			// Fold the observer's page-by-page wakeups into one frame. Without
			// this a burst of N pages serialized the same projection N times.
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
