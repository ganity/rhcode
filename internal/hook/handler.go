package hook

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/user/rhcode/internal/audit"
	"github.com/user/rhcode/internal/core"
)

// PreToolUsePayload represents the payload from Claude Code's PreToolUse hook.
type PreToolUsePayload struct {
	ToolName  string                 `json:"tool_name"`
	ToolInput map[string]interface{} `json:"tool_input"`
	SessionID string                 `json:"session_id"`
}

// NotificationPayload represents the payload from Claude Code's Notification hook.
type NotificationPayload struct {
	Title     string `json:"title"`
	Message   string `json:"message"`
	Level     string `json:"level"`
	SessionID string `json:"session_id"`
}

// Handler processes hook events from coding agents.
type Handler struct {
	approvalCh   chan<- ApprovalEvent
	notifyCh     chan<- NotificationEvent
	approvalMode string // global default: "strict", "moderate", "permissive"
	// sessionModes stores per-session approval mode overrides.
	// If a session has an entry here, it takes precedence over the global mode.
	sessionModes map[string]string
	sessModeMu   sync.RWMutex
	// pending tracks in-flight approvals that are waiting for user resolution.
	mu      sync.Mutex
	pending map[string]chan ResolutionResult
	// auditLogger records auditable actions.
	auditLogger *audit.Logger
}

// ResolutionResult carries the user's decision back to the blocking Hook handler.
type ResolutionResult struct {
	Approved bool
}

// ApprovalEvent is emitted when an agent requests approval for an operation.
type ApprovalEvent struct {
	SessionID      string
	Tool           string
	Description    string
	Severity       core.Severity
	IdempotencyKey string
	RawPayload     []byte
	// ResolutionCh is the channel that the Hook handler blocks on.
	// When the broker resolves the approval, it sends the result here.
	ResolutionCh chan ResolutionResult
}

// NotificationEvent is emitted when an agent sends a notification.
type NotificationEvent struct {
	SessionID string
	Title     string
	Message   string
	Level     string
}

// NewHandler creates a new Hook handler.
// approvalMode controls which operations require human approval:
//   - "strict": all write/bash operations require approval
//   - "moderate" (default): only dangerous bash commands require approval
//   - "permissive": auto-approve everything
func NewHandler(approvalCh chan<- ApprovalEvent, notifyCh chan<- NotificationEvent, approvalMode string) *Handler {
	if approvalMode == "" {
		approvalMode = "permissive"
	}
	return &Handler{
		approvalCh:   approvalCh,
		notifyCh:     notifyCh,
		approvalMode: approvalMode,
		sessionModes: make(map[string]string),
		pending:      make(map[string]chan ResolutionResult),
	}
}

// SetAuditLogger sets the audit logger for the handler.
func (h *Handler) SetAuditLogger(l *audit.Logger) {
	h.auditLogger = l
}

// HandlePreToolUse processes a PreToolUse hook request.
// For dangerous operations, this method BLOCKS until the user approves or rejects
// the operation via the approval broker. The HTTP response is only sent after
// the user makes a decision, allowing the agent to proceed or be blocked accordingly.
func (h *Handler) HandlePreToolUse(sessionID string, r *http.Request) (*HookResponse, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read request body: %w", err)
	}
	defer r.Body.Close()

	var payload PreToolUsePayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("failed to parse PreToolUse payload: %w", err)
	}

	if sessionID != "" {
		payload.SessionID = sessionID
	}

	// Determine severity based on tool and operation
	severity := classifySeverity(payload.ToolName, payload.ToolInput)

	// Build description
	description := buildDescription(payload.ToolName, payload.ToolInput)

	// Generate idempotency key
	idempotencyKey := generateIdempotencyKey(sessionID, payload.ToolName, payload.ToolInput)

	// Review sessions: auto-reject write/bash operations (read-only enforcement)
	if strings.HasPrefix(payload.SessionID, "review-") {
		switch payload.ToolName {
		case "bash", "write", "edit", "multiedit", "delete":
			return &HookResponse{
				Decision: "block",
				Reason:   "Review agent: write operations are not allowed",
				ExitCode: 2,
			}, nil
		default:
			// Read-only tools are allowed
			return &HookResponse{
				Decision: "allow",
				ExitCode: 0,
			}, nil
		}
	}

	// Check if this operation needs approval (using session-specific mode if set)
	effectiveMode := h.GetSessionMode(payload.SessionID)
	if h.needsApprovalWithMode(payload.ToolName, payload.ToolInput, effectiveMode) {
		// Create a per-approval resolution channel that the Hook handler will block on.
		resolutionCh := make(chan ResolutionResult, 1)

		event := ApprovalEvent{
			SessionID:      payload.SessionID,
			Tool:           payload.ToolName,
			Description:    description,
			Severity:       severity,
			IdempotencyKey: idempotencyKey,
			RawPayload:     body,
			ResolutionCh:   resolutionCh,
		}

		// Register the resolution channel so the broker can signal it
		approvalID := generateApprovalKey(payload.SessionID, idempotencyKey)
		h.mu.Lock()
		h.pending[approvalID] = resolutionCh
		h.mu.Unlock()

		// Send the approval event to the broker
		select {
		case h.approvalCh <- event:
		default:
			// Channel full — clean up and reject
			h.mu.Lock()
			delete(h.pending, approvalID)
			h.mu.Unlock()
			return &HookResponse{
				Decision: "block",
				Reason:   "Approval system overloaded",
				ExitCode: 2,
			}, nil
		}

		// Audit log: approval requested
		if h.auditLogger != nil {
			h.auditLogger.Log(audit.ActionApprovalRequest, payload.SessionID, "agent",
				fmt.Sprintf("Approval requested: %s - %s", payload.ToolName, description), "")
		}

		// BLOCK until the user resolves the approval
		result, ok := <-resolutionCh
		if !ok {
			// Channel closed (e.g., approval expired)
			return &HookResponse{
				Decision: "block",
				Reason:   "Approval request expired",
				ExitCode: 2,
			}, nil
		}

		// Clean up the pending entry
		h.mu.Lock()
		delete(h.pending, approvalID)
		h.mu.Unlock()

		if result.Approved {
			// Audit log: approval resolved (approved)
			if h.auditLogger != nil {
				h.auditLogger.Log(audit.ActionApprovalResolve, payload.SessionID, "user",
					fmt.Sprintf("Approved: %s - %s", payload.ToolName, description), "")
			}
			return &HookResponse{
				Decision: "allow",
				Reason:   "User approved the operation",
				ExitCode: 0,
			}, nil
		}

		// Audit log: approval resolved (rejected)
		if h.auditLogger != nil {
			h.auditLogger.Log(audit.ActionApprovalResolve, payload.SessionID, "user",
				fmt.Sprintf("Rejected: %s - %s", payload.ToolName, description), "")
		}
		return &HookResponse{
			Decision: "block",
			Reason:   "User rejected the operation",
			ExitCode: 2,
		}, nil
	}

	// Auto-approve safe operations
	return &HookResponse{
		Decision: "allow",
		ExitCode: 0,
	}, nil
}

// ResolveApproval is called by the approval broker when the user makes a decision.
// It finds the pending resolution channel and signals the blocked Hook handler.
func (h *Handler) ResolveApproval(sessionID, idempotencyKey string, approved bool) {
	key := generateApprovalKey(sessionID, idempotencyKey)
	h.mu.Lock()
	ch, ok := h.pending[key]
	if ok {
		delete(h.pending, key)
	}
	h.mu.Unlock()

	if ok {
		ch <- ResolutionResult{Approved: approved}
	}
}

// SetSessionMode sets a per-session approval mode override.
func (h *Handler) SetSessionMode(sessionID string, mode string) {
	h.sessModeMu.Lock()
	defer h.sessModeMu.Unlock()
	if mode == "" {
		delete(h.sessionModes, sessionID)
	} else {
		h.sessionModes[sessionID] = mode
	}
}

// GetSessionMode returns the effective approval mode for a session.
// Per-session override takes precedence over global default.
func (h *Handler) GetSessionMode(sessionID string) string {
	h.sessModeMu.RLock()
	defer h.sessModeMu.RUnlock()
	if mode, ok := h.sessionModes[sessionID]; ok {
		return mode
	}
	return h.approvalMode
}

// generateApprovalKey creates a unique key for tracking pending approvals.
func generateApprovalKey(sessionID, idempotencyKey string) string {
	return sessionID + ":" + idempotencyKey
}

// HandleNotification processes a Notification hook request.
func (h *Handler) HandleNotification(sessionID string, r *http.Request) error {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return fmt.Errorf("failed to read request body: %w", err)
	}
	defer r.Body.Close()

	var payload NotificationPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return fmt.Errorf("failed to parse Notification payload: %w", err)
	}

	if sessionID != "" {
		payload.SessionID = sessionID
	}

	event := NotificationEvent{
		SessionID: payload.SessionID,
		Title:     payload.Title,
		Message:   payload.Message,
		Level:     payload.Level,
	}

	select {
	case h.notifyCh <- event:
	default:
	}

	return nil
}

// HookResponse is the response returned to the agent's hook system.
type HookResponse struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
	ExitCode int    `json:"exit_code"`
}

// needsApproval determines if a tool operation requires human approval,
// using the handler's global approvalMode.
func (h *Handler) needsApproval(toolName string, toolInput map[string]interface{}) bool {
	return h.needsApprovalWithMode(toolName, toolInput, h.approvalMode)
}

// needsApprovalWithMode determines if a tool operation requires human approval
// using the specified mode.
//   - "strict": all write/bash operations require approval
//   - "moderate": only dangerous bash commands require approval (default)
//   - "permissive": auto-approve everything
func (h *Handler) needsApprovalWithMode(toolName string, toolInput map[string]interface{}, mode string) bool {
	// Permissive mode: auto-approve everything
	if mode == "permissive" {
		return false
	}

	// Known tools that may need approval
	switch toolName {
	case "bash":
		if mode == "strict" {
			return true // All bash commands need approval in strict mode
		}
		// Moderate: only dangerous bash commands
		cmd, _ := toolInput["command"].(string)
		return isDangerousBashCommand(cmd)
	case "write", "edit", "multiedit":
		return mode == "strict"
	default:
		return false
	}
}

// isDangerousBashCommand checks if a bash command is potentially dangerous.
func isDangerousBashCommand(cmd string) bool {
	dangerousPatterns := []string{
		"rm -rf",
		"rm -r",
		"rmdir",
		"dd if=",
		"mkfs",
		"format",
		"shutdown",
		"reboot",
		"kill -9",
		"chmod 777",
		"chown",
		":(){:|:&};:", // fork bomb
		"> /dev/sd",
		"| sh",
		"| bash",
	}

	lowerCmd := strings.ToLower(cmd)
	for _, pattern := range dangerousPatterns {
		if strings.Contains(lowerCmd, pattern) {
			return true
		}
	}
	return false
}

// classifySeverity determines the severity level of an operation.
func classifySeverity(toolName string, toolInput map[string]interface{}) core.Severity {
	if toolName == "bash" {
		cmd, _ := toolInput["command"].(string)
		if isDangerousBashCommand(cmd) {
			return core.SeverityHigh
		}
		return core.SeverityMedium
	}

	// File modifications are medium severity
	if toolName == "write" || toolName == "edit" {
		return core.SeverityMedium
	}

	return core.SeverityLow
}

// buildDescription creates a human-readable description of the operation.
func buildDescription(toolName string, toolInput map[string]interface{}) string {
	switch toolName {
	case "bash":
		cmd, _ := toolInput["command"].(string)
		return fmt.Sprintf("Execute command: %s", cmd)
	case "write":
		file, _ := toolInput["file_path"].(string)
		return fmt.Sprintf("Write file: %s", file)
	case "edit":
		file, _ := toolInput["file_path"].(string)
		return fmt.Sprintf("Edit file: %s", file)
	default:
		desc, _ := json.Marshal(toolInput)
		text := fmt.Sprintf("%s: %s", toolName, string(desc))
		if len([]rune(text)) > 500 {
			runes := []rune(text)
			text = string(runes[:470]) + fmt.Sprintf("... (已截断，完整内容共 %d 字)", len(runes))
		}
		return text
	}
}

// generateIdempotencyKey creates a unique key for deduplication.
func generateIdempotencyKey(sessionID, toolName string, toolInput map[string]interface{}) string {
	input, _ := json.Marshal(toolInput)
	raw := fmt.Sprintf("%s:%s:%s:%d", sessionID, toolName, string(input), time.Now().Unix()/60)
	hash := sha256.Sum256([]byte(raw))
	return fmt.Sprintf("%x", hash[:16])
}
