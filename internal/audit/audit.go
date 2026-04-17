package audit

import (
	"time"

	"github.com/user/rhcode/internal/core"
)

// Action represents the type of auditable action.
type Action string

const (
	ActionSessionCreate  Action = "session.create"
	ActionSessionPause   Action = "session.pause"
	ActionSessionResume  Action = "session.resume"
	ActionSessionStop    Action = "session.stop"
	ActionApprovalRequest Action = "approval.request"
	ActionApprovalResolve Action = "approval.resolve"
	ActionModeChange     Action = "mode.change"
	ActionReviewStart    Action = "review.start"
	ActionReviewComplete Action = "review.complete"
)

// Entry represents a single audit log entry.
type Entry struct {
	ID        string    `json:"id"`
	Action    Action    `json:"action"`
	SessionID string    `json:"session_id"`
	Actor     string    `json:"actor"`      // who performed the action (e.g., "telegram:12345", "web", "system")
	Detail    string    `json:"detail"`     // human-readable description
	Metadata  string    `json:"metadata"`   // optional JSON blob with extra context
	Timestamp int64     `json:"timestamp"`
}

// Logger provides audit logging functionality.
type Logger struct {
	store AuditStore
}

// AuditStore defines the persistence interface for audit entries.
type AuditStore interface {
	SaveAudit(entry *Entry) error
	ListAudit(filter AuditFilter) ([]*Entry, error)
}

// AuditFilter defines filtering criteria for listing audit entries.
type AuditFilter struct {
	SessionID string `json:"session_id"`
	Action    Action `json:"action"`
	Actor     string `json:"actor"`
	Limit     int    `json:"limit"`
	Offset    int    `json:"offset"`
}

// NewLogger creates a new audit logger.
func NewLogger(store AuditStore) *Logger {
	return &Logger{store: store}
}

// Log records an audit entry.
func (l *Logger) Log(action Action, sessionID string, actor string, detail string, metadata string) {
	if l.store == nil {
		return
	}

	entry := &Entry{
		ID:        core.GenerateID("aud"),
		Action:    action,
		SessionID: sessionID,
		Actor:     actor,
		Detail:    detail,
		Metadata:  metadata,
		Timestamp: time.Now().Unix(),
	}

	if err := l.store.SaveAudit(entry); err != nil {
		// Audit logging is best-effort — don't block operations on failure
		_ = err
	}
}

// List retrieves audit entries matching the given filter.
func (l *Logger) List(filter AuditFilter) ([]*Entry, error) {
	if l.store == nil {
		return nil, nil
	}
	if filter.Limit <= 0 {
		filter.Limit = 100
	}
	return l.store.ListAudit(filter)
}
