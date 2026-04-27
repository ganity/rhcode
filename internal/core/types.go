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
	Model          string        `json:"model,omitempty"`
	Status         SessionStatus `json:"status"`
	AgentSessionID string        `json:"agent_session_id,omitempty"`
	ApprovalMode   string        `json:"approval_mode,omitempty"` // per-session override: "strict"/"moderate"/"permissive"
	CreatedAt      int64         `json:"created_at"`
	LastActiveAt   int64         `json:"last_active_at"`
	PausedAt       *int64        `json:"paused_at,omitempty"`
}

// ClaudeRuntimeConfig holds server-side default startup options for Claude sessions.
type ClaudeRuntimeConfig struct {
	BaseURL                    string `json:"base_url,omitempty"`
	AuthToken                  string `json:"auth_token,omitempty"`
	DisableNonessentialTraffic bool   `json:"disable_nonessential_traffic,omitempty"`
	DangerouslySkipPermissions bool   `json:"dangerously_skip_permissions,omitempty"`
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
	ID             string         `json:"id"`
	SessionID      string         `json:"session_id"`
	AgentType      AgentType      `json:"agent_type"`
	Tool           string         `json:"tool"`
	Description    string         `json:"description"`
	Severity       Severity       `json:"severity"`
	Status         ApprovalStatus `json:"status"`
	CreatedAt      int64          `json:"created_at"`
	ExpiresAt      int64          `json:"expires_at"`
	ResolvedAt     *int64         `json:"resolved_at,omitempty"`
	ResolvedVia    string         `json:"resolved_via,omitempty"`
	IdempotencyKey string         `json:"idempotency_key"`
}

// EventType represents the type of an event.
type EventType string

const (
	EventSessionCreated       EventType = "session.created"
	EventSessionStatusChanged EventType = "session.status_changed"
	EventSessionPaused        EventType = "session.paused"
	EventSessionResumed       EventType = "session.resumed"
	EventSessionStopped       EventType = "session.stopped"
	EventApprovalRequested    EventType = "approval.requested"
	EventApprovalResolved     EventType = "approval.resolved"
	EventAgentOutput          EventType = "agent.output"
	EventAgentNotification    EventType = "agent.notification"
	EventAgentCrashed         EventType = "agent.crashed"
)

// Event represents a system event.
type Event struct {
	ID        string    `json:"id"`
	Type      EventType `json:"type"`
	SessionID string    `json:"session_id"`
	Data      any       `json:"data"`
	Timestamp int64     `json:"timestamp"`
}

// ConsoleEvent is the durable, user-visible event stream for a session.
type ConsoleEvent struct {
	ID        string         `json:"id"`
	SessionID string         `json:"session_id"`
	Seq       int64          `json:"seq"`
	Type      string         `json:"type"`
	Source    string         `json:"source"`
	Role      string         `json:"role,omitempty"`
	Text      string         `json:"text,omitempty"`
	ToolName  string         `json:"tool_name,omitempty"`
	Status    string         `json:"status,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt int64          `json:"created_at"`
}

// GenerateID creates a unique ID with the given prefix.
func GenerateID(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
}

// Schedule represents a scheduled (cron) task.
type Schedule struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CronExpr  string    `json:"cron_expr"`  // e.g., "0 9 * * 1-5" (weekdays at 9am)
	AgentType AgentType `json:"agent_type"` // "claude" or "codex"
	Workspace string    `json:"workspace"`  // workspace directory
	Prompt    string    `json:"prompt"`     // prompt to send to the agent
	Enabled   bool      `json:"enabled"`    // whether the schedule is active
	LastRunAt *int64    `json:"last_run_at,omitempty"`
	NextRunAt *int64    `json:"next_run_at,omitempty"`
	CreatedAt int64     `json:"created_at"`
}

// TaskStatus represents the lifecycle state of a task.
type TaskStatus string

const (
	TaskPending   TaskStatus = "pending"
	TaskRunning   TaskStatus = "running"
	TaskCompleted TaskStatus = "completed"
	TaskFailed    TaskStatus = "failed"
	TaskCancelled TaskStatus = "cancelled"
)

// Project groups workspaces, tasks, and runtimes.
type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	CreatedAt   int64  `json:"created_at"`
}

// Workspace represents a working directory under a project.
type Workspace struct {
	ID          string `json:"id"`
	ProjectID   string `json:"project_id"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	Description string `json:"description,omitempty"`
	CreatedAt   int64  `json:"created_at"`
}

// RuntimeNode represents a local or remote execution runtime.
type RuntimeNode struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Address      string `json:"address,omitempty"`
	Capabilities string `json:"capabilities,omitempty"`
	Status       string `json:"status"`
	CreatedAt    int64  `json:"created_at"`
}

// Skill represents a reusable capability or prompt bundle.
type Skill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
	Content     string `json:"content"`
	CreatedAt   int64  `json:"created_at"`
}

// Task is a project-scoped unit of work assigned to a workspace/runtime.
type Task struct {
	ID          string     `json:"id"`
	ProjectID   string     `json:"project_id"`
	WorkspaceID string     `json:"workspace_id,omitempty"`
	RuntimeID   string     `json:"runtime_id,omitempty"`
	Title       string     `json:"title"`
	Description string     `json:"description,omitempty"`
	Kind        string     `json:"kind,omitempty"` // prompt | skill
	SkillID     string     `json:"skill_id,omitempty"`
	Input       string     `json:"input,omitempty"`
	Status      TaskStatus `json:"status"`
	AgentType   AgentType  `json:"agent_type,omitempty"`
	SessionID   string     `json:"session_id,omitempty"`
	Result      string     `json:"result,omitempty"`
	Error       string     `json:"error,omitempty"`
	CreatedAt   int64      `json:"created_at"`
	UpdatedAt   int64      `json:"updated_at"`
	StartedAt   *int64     `json:"started_at,omitempty"`
	CompletedAt *int64     `json:"completed_at,omitempty"`
}
