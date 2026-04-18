package runtime

import "time"

func newEvent(sessionID string, eventType EventType) Event {
	return Event{
		SessionID: sessionID,
		Type:      eventType,
		Timestamp: time.Now(),
	}
}
