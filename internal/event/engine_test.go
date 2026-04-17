package event

import (
	"testing"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/store"
)

func TestPublishAndSubscribe(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	engine := NewEngine(Config{EventStore: s, BufferSize: 100})

	sub := engine.Subscribe("sub-1", nil)
	defer engine.Unsubscribe("sub-1")

	evt := engine.Publish(core.EventSessionCreated, "sess-1", map[string]string{"name": "test"})

	if evt.ID == "" {
		t.Error("Event ID should not be empty")
	}
	if evt.Type != core.EventSessionCreated {
		t.Errorf("Expected type %s, got %s", core.EventSessionCreated, evt.Type)
	}

	// Subscriber should receive the event
	select {
	case received := <-sub.Ch:
		if received.ID != evt.ID {
			t.Errorf("Expected event ID %s, got %s", evt.ID, received.ID)
		}
	case <-time.After(1 * time.Second):
		t.Error("Timeout waiting for event")
	}
}

func TestFilteredSubscription(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	engine := NewEngine(Config{EventStore: s, BufferSize: 100})

	// Subscribe only to approval events
	sub := engine.Subscribe("sub-2", []core.EventType{core.EventApprovalRequested, core.EventApprovalResolved})
	defer engine.Unsubscribe("sub-2")

	// Publish a session event (should be filtered out)
	engine.Publish(core.EventSessionCreated, "sess-1", nil)

	// Publish an approval event (should pass filter)
	approvalEvt := engine.Publish(core.EventApprovalRequested, "sess-1", map[string]string{"tool": "bash"})

	select {
	case received := <-sub.Ch:
		if received.ID != approvalEvt.ID {
			t.Errorf("Expected approval event, got different event")
		}
	case <-time.After(1 * time.Second):
		t.Error("Timeout waiting for filtered event")
	}

	// The session event should not be received
	select {
	case <-sub.Ch:
		t.Error("Should not receive filtered event")
	case <-time.After(100 * time.Millisecond):
		// Expected - no event
	}
}

func TestReplayFrom(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	engine := NewEngine(Config{EventStore: s, BufferSize: 100})

	// Publish several events
	evt1 := engine.Publish(core.EventSessionCreated, "sess-1", nil)
	engine.Publish(core.EventSessionStatusChanged, "sess-1", nil)
	evt3 := engine.Publish(core.EventSessionPaused, "sess-1", nil)

	// Subscribe and replay from evt1
	sub := engine.Subscribe("sub-3", nil)
	defer engine.Unsubscribe("sub-3")

	count := engine.ReplayFrom(sub, evt1.ID)
	if count != 2 {
		t.Errorf("Expected 2 replayed events (after evt1), got %d", count)
	}

	// Verify replayed events
	received := 0
	timeout := time.After(1 * time.Second)
	for received < 2 {
		select {
		case evt := <-sub.Ch:
			if evt.ID == evt3.ID {
				received++
			} else {
				received++
			}
		case <-timeout:
			t.Errorf("Timeout, only received %d events", received)
			return
		}
	}
}

func TestMultipleSubscribers(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	engine := NewEngine(Config{EventStore: s, BufferSize: 100})

	sub1 := engine.Subscribe("sub-4a", nil)
	sub2 := engine.Subscribe("sub-4b", nil)
	defer engine.Unsubscribe("sub-4a")
	defer engine.Unsubscribe("sub-4b")

	engine.Publish(core.EventSessionCreated, "sess-1", nil)

	// Both subscribers should receive the event
	select {
	case <-sub1.Ch:
	default:
		t.Error("Subscriber 1 should receive event")
	}
	select {
	case <-sub2.Ch:
	default:
		t.Error("Subscriber 2 should receive event")
	}
}

func TestUnsubscribe(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	engine := NewEngine(Config{EventStore: s, BufferSize: 100})

	engine.Subscribe("sub-5", nil)
	if engine.SubscriberCount() != 1 {
		t.Errorf("Expected 1 subscriber, got %d", engine.SubscriberCount())
	}

	engine.Unsubscribe("sub-5")
	if engine.SubscriberCount() != 0 {
		t.Errorf("Expected 0 subscribers after unsubscribe, got %d", engine.SubscriberCount())
	}
}
