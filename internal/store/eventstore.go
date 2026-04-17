package store

import (
	"github.com/user/rhcode/internal/core"
)

// EventStore defines the interface for event persistence.
// Implementations can use SQLite, Redis Streams, or other backends.
type EventStore interface {
	// SaveEvent persists an event.
	SaveEvent(e *core.Event) error
	// ListEvents returns the most recent events, up to the given limit.
	ListEvents(limit int) ([]*core.Event, error)
}
