package pty

import (
	"sync"

	"github.com/gorilla/websocket"
)

// Subscriber represents a consumer of PTY output (e.g., a WebSocket connection).
type Subscriber struct {
	ID   string
	Conn *websocket.Conn
}

// OutputDispatcher fans out PTY output to multiple subscribers and output channels.
type OutputDispatcher struct {
	mu          sync.RWMutex
	subscribers map[string]*Subscriber
	// outputChs is a list of channels that each receive a copy of all output.
	// This allows multiple consumers (status detector, session ID extractor, etc.)
	// to each get their own copy without competing.
	outputChs   []chan []byte
	broadcastCh chan []byte
	done        chan struct{}
	stopped     bool
}

// NewOutputDispatcher creates a new output dispatcher.
// Output channels can be added via AddOutputChannel after creation.
func NewOutputDispatcher() *OutputDispatcher {
	d := &OutputDispatcher{
		subscribers: make(map[string]*Subscriber),
		outputChs:   nil,
		broadcastCh: make(chan []byte, 256),
		done:        make(chan struct{}),
	}
	go d.run()
	return d
}

// AddOutputChannel adds a channel that will receive a copy of all PTY output.
// Returns the channel for convenience. Each call creates a new independent channel.
func (d *OutputDispatcher) AddOutputChannel(bufSize int) chan []byte {
	ch := make(chan []byte, bufSize)
	d.mu.Lock()
	d.outputChs = append(d.outputChs, ch)
	d.mu.Unlock()
	return ch
}

// Subscribe registers a subscriber for PTY output.
func (d *OutputDispatcher) Subscribe(sub *Subscriber) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.subscribers[sub.ID] = sub
}

// Unsubscribe removes a subscriber.
func (d *OutputDispatcher) Unsubscribe(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.subscribers, id)
}

// Broadcast sends PTY output to all subscribers and output channels.
func (d *OutputDispatcher) Broadcast(data []byte) {
	d.mu.RLock()
	if d.stopped {
		d.mu.RUnlock()
		return
	}
	d.mu.RUnlock()

	select {
	case d.broadcastCh <- data:
	default:
		// Drop output if broadcast channel is full (prevents blocking PTY read)
	}
}

// Stop shuts down the dispatcher and closes all output channels
// so consumers (goroutines reading from them) can exit cleanly.
func (d *OutputDispatcher) Stop() {
	d.mu.Lock()
	if d.stopped {
		d.mu.Unlock()
		return
	}
	d.stopped = true
	d.mu.Unlock()

	close(d.done)

	// Close all output channels to unblock consumers
	d.mu.Lock()
	for _, ch := range d.outputChs {
		close(ch)
	}
	d.outputChs = nil

	// Close broadcast channel
	close(d.broadcastCh)
	d.mu.Unlock()
}

// run is the main dispatch loop.
func (d *OutputDispatcher) run() {
	for {
		select {
		case <-d.done:
			return
		case data := <-d.broadcastCh:
			// Send to all output channels (non-blocking)
			d.mu.RLock()
			for _, ch := range d.outputChs {
				select {
				case ch <- data:
				default:
				}
			}
			d.mu.RUnlock()

			// Send to all WebSocket subscribers
			d.mu.RLock()
			for _, sub := range d.subscribers {
				err := sub.Conn.WriteMessage(websocket.TextMessage, data)
				if err != nil {
					// Subscriber will be cleaned up when its connection closes
				}
			}
			d.mu.RUnlock()
		}
	}
}

// SubscriberCount returns the number of active subscribers.
func (d *OutputDispatcher) SubscriberCount() int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.subscribers)
}
