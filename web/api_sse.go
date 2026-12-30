package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/otuschhoff/okuri/carrierbridge"
)

const (
	defaultMaxSSEClients   = 128
	defaultSSEClientBuffer = 32
	defaultEventHistoryCap = 128
	sseFrameOverhead       = 24
	sseHeartbeatInterval   = 25 * time.Second
)

// SSEHub implements [carrierbridge.EventSink] and fans out carrier job updates
// to connected browser clients over Server-Sent Events without ever blocking producers.
// It also retains a bounded ring buffer of recent events for initial dashboard hydration.
type SSEHub struct {
	maxClients int
	bufSize    int

	mu      sync.Mutex
	clients map[chan []byte]struct{}
	history []carrierbridge.CarrierEvent
	dropped int64
}

// NewSSEHub constructs a bounded [SSEHub].
func NewSSEHub(maxClients, bufSize int) *SSEHub {
	if maxClients <= 0 {
		maxClients = defaultMaxSSEClients
	}
	if bufSize <= 0 {
		bufSize = defaultSSEClientBuffer
	}
	return &SSEHub{
		maxClients: maxClients,
		bufSize:    bufSize,
		clients:    make(map[chan []byte]struct{}),
		history:    make([]carrierbridge.CarrierEvent, 0, defaultEventHistoryCap),
	}
}

// Publish serializes ev, records it in the bounded history ring, and dispatches it
// non-blockingly to all connected SSE clients. Slow clients whose buffers are full
// have events dropped rather than blocking workers.
func (h *SSEHub) Publish(ev carrierbridge.CarrierEvent) {
	payload, err := json.Marshal(ev)
	if err != nil {
		return
	}
	frame := make([]byte, 0, len(payload)+sseFrameOverhead)
	frame = append(frame, "event: carrier\ndata: "...)
	frame = append(frame, payload...)
	frame = append(frame, '\n', '\n')

	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.history) >= defaultEventHistoryCap {
		copy(h.history, h.history[1:])
		h.history[len(h.history)-1] = ev
	} else {
		h.history = append(h.history, ev)
	}
	for ch := range h.clients {
		select {
		case ch <- frame:
		default:
			h.dropped++
		}
	}
}

// RecentEvents returns up to limit most recent carrier events, newest first.
func (h *SSEHub) RecentEvents(limit int) []carrierbridge.CarrierEvent {
	if limit <= 0 || limit > defaultEventHistoryCap {
		limit = defaultEventHistoryCap
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	n := min(limit, len(h.history))
	out := make([]carrierbridge.CarrierEvent, n)
	for i := range n {
		out[i] = h.history[len(h.history)-1-i]
	}
	return out
}

// Subscribe registers a bounded subscriber channel (returns nil, false when at capacity).
func (h *SSEHub) Subscribe() (chan []byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.clients) >= h.maxClients {
		return nil, false
	}
	ch := make(chan []byte, h.bufSize)
	h.clients[ch] = struct{}{}
	return ch, true
}

// Unsubscribe removes ch from the hub and closes it.
func (h *SSEHub) Unsubscribe(ch chan []byte) {
	h.mu.Lock()
	if _, ok := h.clients[ch]; ok {
		delete(h.clients, ch)
		close(ch)
	}
	h.mu.Unlock()
}

// DroppedCount returns the cumulative count of frames dropped for slow consumers.
func (h *SSEHub) DroppedCount() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.dropped
}

// ServeHTTP streams Server-Sent Events to an authenticated client until disconnect.
func (h *SSEHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	ch, subscribed := h.Subscribe()
	if !subscribed {
		writeJSONError(w, http.StatusServiceUnavailable, "sse client limit reached")
		return
	}
	defer h.Unsubscribe(ch)

	// Clear the server's per-request WriteTimeout for this long-lived SSE stream
	// while keeping WriteTimeout active on all regular REST endpoints.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	ticker := time.NewTicker(sseHeartbeatInterval)
	defer ticker.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case frame, open := <-ch:
			if !open {
				return
			}
			if _, err := w.Write(frame); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
