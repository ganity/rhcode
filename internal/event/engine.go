package event

import (
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/store"
)

// Engine manages event publishing, persistence, and subscription.
type Engine struct {
	mu         sync.RWMutex
	eventStore store.EventStore // pluggable event persistence backend
	subs       map[string]*Subscription
	buffer     []*core.Event
	bufSize    int
	bufCounter atomic.Int64
	idCounter  atomic.Int64
}

// Subscription represents an event stream subscriber.
type Subscription struct {
	ID      string
	Ch      chan *core.Event
	LastID  string
	filters []core.EventType
}

// Config holds event engine configuration.
type Config struct {
	EventStore store.EventStore // if nil, events are not persisted
	BufferSize int
}

// NewEngine creates a new event engine.
func NewEngine(cfg Config) *Engine {
	bufSize := cfg.BufferSize
	if bufSize <= 0 {
		bufSize = 1000
	}

	return &Engine{
		eventStore: cfg.EventStore,
		subs:       make(map[string]*Subscription),
		buffer:     make([]*core.Event, bufSize),
		bufSize:    bufSize,
	}
}

// Publish creates and publishes a new event.
func (e *Engine) Publish(eventType core.EventType, sessionID string, data any) *core.Event {
	evt := &core.Event{
		ID:        fmt.Sprintf("evt-%d-%d", time.Now().UnixNano(), e.idCounter.Add(1)),
		Type:      eventType,
		SessionID: sessionID,
		Data:      data,
		Timestamp: time.Now().Unix(),
	}

	// Add to ring buffer
	idx := int(e.bufCounter.Add(1)-1) % e.bufSize
	e.mu.Lock()
	e.buffer[idx] = evt
	e.mu.Unlock()

	// Persist non-output events to the event store (agent.output is too voluminous)
	if e.eventStore != nil && eventType != core.EventAgentOutput {
		if err := e.eventStore.SaveEvent(evt); err != nil {
			// Log but don't block — persistence failure shouldn't break event flow
			log.Printf("[EventEngine] Failed to persist event: %v", err)
		}
	}

	// Notify subscribers
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, sub := range e.subs {
		if len(sub.filters) > 0 && !matchesFilter(evt.Type, sub.filters) {
			continue
		}
		select {
		case sub.Ch <- evt:
		default:
			// Drop event if subscriber is slow (prevents blocking)
		}
	}

	return evt
}

// Subscribe registers a new event subscriber.
func (e *Engine) Subscribe(id string, filters []core.EventType) *Subscription {
	sub := &Subscription{
		ID:      id,
		Ch:      make(chan *core.Event, 64),
		filters: filters,
	}

	e.mu.Lock()
	e.subs[id] = sub
	e.mu.Unlock()

	return sub
}

// Unsubscribe removes a subscriber.
func (e *Engine) Unsubscribe(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if sub, ok := e.subs[id]; ok {
		close(sub.Ch)
		delete(e.subs, id)
	}
}

// ReplayFrom replays events from the given event ID to a subscriber.
// Useful for WebSocket reconnection scenarios.
func (e *Engine) ReplayFrom(sub *Subscription, afterID string) int {
	e.mu.RLock()
	defer e.mu.RUnlock()

	found := false
	count := 0
	for i := 0; i < e.bufSize; i++ {
		evt := e.buffer[i]
		if evt == nil {
			continue
		}

		if !found {
			if evt.ID == afterID {
				found = true
			}
			continue
		}

		if len(sub.filters) > 0 && !matchesFilter(evt.Type, sub.filters) {
			continue
		}

		select {
		case sub.Ch <- evt:
			count++
		default:
		}
	}

	return count
}

// SubscriberCount returns the number of active subscribers.
func (e *Engine) SubscriberCount() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return len(e.subs)
}

// matchesFilter checks if an event type matches any of the filter types.
func matchesFilter(eventType core.EventType, filters []core.EventType) bool {
	for _, f := range filters {
		if eventType == f {
			return true
		}
	}
	return false
}
