package turns

import "sync"

// Hub notifies subscribers that a chat changed. Notifications carry no data and
// coalesce: a slow subscriber sees at most one pending notification.
type Hub struct {
	mu   sync.Mutex
	subs map[string]map[chan struct{}]struct{}
}

func NewHub() *Hub {
	return &Hub{subs: map[string]map[chan struct{}]struct{}{}}
}

func (h *Hub) Subscribe(chatID string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs[chatID] == nil {
		h.subs[chatID] = map[chan struct{}]struct{}{}
	}
	h.subs[chatID][ch] = struct{}{}
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.subs[chatID], ch)
		if len(h.subs[chatID]) == 0 {
			delete(h.subs, chatID)
		}
	}
}

// Watched is whether the chat has subscribers.
func (h *Hub) Watched(chatID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs[chatID]) > 0
}

func (h *Hub) Publish(chatID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[chatID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
