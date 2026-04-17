package core

import (
	"fmt"
	"time"
)

// SessionStatus represents the current state of a session.
type SessionStatus string

const (
	StatusStarting        SessionStatus = "starting"
	StatusIdle            SessionStatus = "idle"
	StatusWorking         SessionStatus = "working"
	StatusWaitingApproval SessionStatus = "waiting_approval"
	StatusPaused          SessionStatus = "paused"
	StatusStopped         SessionStatus = "stopped"
	StatusError           SessionStatus = "error"
)

// AgentType represents the type of AI coding agent.
type AgentType string

const (
	AgentClaude AgentType = "claude"
	AgentCodex  AgentType = "codex"
)

// Session represents a managed coding session.
type Session struct {
	ID             string        `json:"id"`
	Name           string        `json:"name"`
	AgentType      AgentType     `json:"agent_type"`
	Workspace      string        `json:"workspace"`
	Status         SessionStatus `json:"status"`
	AgentSessionID string        `json:"agent_session_id,omitempty"`
	ApprovalMode   string        `json:"approval_mode,omitempty"` // per-session override: "strict"/"moderate"/"permissive"
	CreatedAt      int64         `json:"created_at"`
	LastActiveAt   int64         `json:"last_active_at"`
	PausedAt       *int64        `json:"paused_at,omitempty"`
}

// ApprovalStatus represents the status of an approval request.
type ApprovalStatus string

const (
	ApprovalPending  ApprovalStatus = "pending"
	ApprovalApproved ApprovalStatus = "approved"
	ApprovalRejected ApprovalStatus = "rejected"
	ApprovalExpired  ApprovalStatus = "expired"
)

// Severity represents the severity level of an approval request.
type Severity string

const (
	SeverityLow    Severity = "low"
	SeverityMedium Severity = "medium"
	SeverityHigh   Severity = "high"
)

// ApprovalRequest represents a pending approval request.
type ApprovalRequest struct {
	ID          string         `json:"id"`
	SessionID   string         `json:"session_id"`
	AgentType   AgentType      `json:"agent_type"`
	Tool        string         `json:"tool"`
	Description string         `json:"description"`
	Severity    Severity       `json:"severity"`
	Status      ApprovalStatus `json:"status"`
	CreatedAt   int64          `json:"created_at"`
	ExpiresAt   int64          `json:"expires_at"`
	ResolvedAt  *int64         `json:"resolved_at,omitempty"`
	ResolvedVia string         `json:"resolved_via,omitempty"`
	IdempotencyKey string      `json:"idempotency_key"`
}

// EventType represents the type of an event.
type EventType string

const (
	EventSessionCreated      EventType = "session.created"
	EventSessionStatusChanged EventType = "session.status_changed"
	EventSessionPaused       EventType = "session.paused"
	EventSessionResumed      EventType = "session.resumed"
	EventSessionStopped      EventType = "session.stopped"
	EventApprovalRequested   EventType = "approval.requested"
	EventApprovalResolved    EventType = "approval.resolved"
	EventAgentOutput         EventType = "agent.output"
	EventAgentNotification   EventType = "agent.notification"
	EventAgentCrashed        EventType = "agent.crashed"
)

// Event represents a system event.
type Event struct {
	ID        string    `json:"id"`
	Type      EventType `json:"type"`
	SessionID string    `json:"session_id"`
	Data      any       `json:"data"`
	Timestamp int64     `json:"timestamp"`
}

// GenerateID creates a unique ID with the given prefix.
func GenerateID(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
}

// Schedule represents a scheduled (cron) task.
type Schedule struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	CronExpr    string    `json:"cron_expr"`    // e.g., "0 9 * * 1-5" (weekdays at 9am)
	AgentType   AgentType `json:"agent_type"`   // "claude" or "codex"
	Workspace   string    `json:"workspace"`    // workspace directory
	Prompt      string    `json:"prompt"`       // prompt to send to the agent
	Enabled     bool      `json:"enabled"`      // whether the schedule is active
	LastRunAt   *int64    `json:"last_run_at,omitempty"`
	NextRunAt   *int64    `json:"next_run_at,omitempty"`
	CreatedAt   int64     `json:"created_at"`
}
