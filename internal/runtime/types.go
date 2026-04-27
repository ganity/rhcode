package runtime

import (
	"context"
	"time"

	"github.com/user/rhcode/internal/core"
)

// EventType represents a structured agent runtime event.
type EventType string

const (
	EventSessionStarted     EventType = "session.started"
	EventSessionReady       EventType = "session.ready"
	EventAssistantText      EventType = "assistant.text"
	EventAssistantThinking  EventType = "assistant.thinking"
	EventToolUse            EventType = "tool.use"
	EventToolResult         EventType = "tool.result"
	EventPermissionRequest  EventType = "permission.request"
	EventPermissionResolved EventType = "permission.resolved"
	EventSessionDone        EventType = "session.done"
	EventSessionError       EventType = "session.error"
)

// Event is the normalized structured event produced by agent runtimes.
type Event struct {
	SessionID      string
	Type           EventType
	Timestamp      time.Time
	Text           string
	ToolName       string
	ToolInput      string
	ToolResult     string
	ToolStatus     string
	ToolExitCode   *int
	ToolSuccess    *bool
	PermissionID   string
	PermissionText string
	Err            error
	Metadata       map[string]any
}

// Session defines the runtime contract for a structured agent session.
type Session interface {
	Start(ctx context.Context) error
	Send(prompt string) error
	SendWithAttachments(prompt string, attachments []core.Attachment) error
	ResolvePermissionRequest(requestID string, approved bool) error
	Close() error
	Interrupt() error
	Events() <-chan Event
	SessionID() string
	AgentSessionID() string
	CurrentStatus() core.SessionStatus
}
