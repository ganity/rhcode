package session

import (
	"bytes"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/user/rhcode/internal/agent"
	"github.com/user/rhcode/internal/audit"
	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/pty"
	"github.com/user/rhcode/internal/store"
)

// Manager manages the lifecycle of coding sessions.
type Manager struct {
	mu       sync.RWMutex
	store    store.Store
	ptyMgr   *pty.Manager
	agents   map[string]agent.Agent
	sessions map[string]*core.Session
	hookBase string
	idleTime time.Duration
	zombieTime time.Duration
	// onCrash is called when an agent process exits unexpectedly.
	// It receives the session ID and the exit error.
	onCrash func(sessionID string, exitErr error)
	// onOutput is called when an agent produces output (for Event Engine persistence).
	onOutput func(sessionID string, data []byte)
	// onStatusChange is called when a session's status changes (for Event Engine).
	onStatusChange func(sessionID string, newStatus core.SessionStatus)
	// auditLogger records auditable actions.
	auditLogger *audit.Logger
	// customHooks holds paths to custom hook scripts from config.
	customHooks agent.HookScriptsConfig
}

// Config holds session manager configuration.
type Config struct {
	Store          store.Store
	PTyMgr         *pty.Manager
	HookBase       string
	IdleTimeout    time.Duration
	ZombieTimeout  time.Duration
	OnCrash        func(sessionID string, exitErr error)
	OnOutput       func(sessionID string, data []byte)
	OnStatusChange func(sessionID string, newStatus core.SessionStatus)
	AuditLogger   *audit.Logger
	CustomHooks   agent.HookScriptsConfig
}

// NewManager creates a new session manager.
func NewManager(cfg Config) *Manager {
	return &Manager{
		store:          cfg.Store,
		ptyMgr:         cfg.PTyMgr,
		agents:         make(map[string]agent.Agent),
		sessions:       make(map[string]*core.Session),
		hookBase:       cfg.HookBase,
		idleTime:       cfg.IdleTimeout,
		zombieTime:     cfg.ZombieTimeout,
		onCrash:        cfg.OnCrash,
		onOutput:       cfg.OnOutput,
		onStatusChange: cfg.OnStatusChange,
		auditLogger:    cfg.AuditLogger,
		customHooks:    cfg.CustomHooks,
	}
}

// CreateSession creates and starts a new coding session.
func (m *Manager) CreateSession(name string, agentType core.AgentType, workspace string) (*core.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	id := generateID()
	now := time.Now().Unix()

	// Check for workspace conflict
	for _, existing := range m.sessions {
		if existing.Workspace == workspace && existing.Status != core.StatusStopped {
			log.Printf("Warning: workspace %s is already in use by session %s (%s)",
				workspace, existing.ID, existing.Name)
		}
	}

	sess := &core.Session{
		ID:           id,
		Name:         name,
		AgentType:    agentType,
		Workspace:    workspace,
		Status:       core.StatusStarting,
		CreatedAt:    now,
		LastActiveAt: now,
	}

	// Create agent adapter
	hookEndpoint := fmt.Sprintf("%s/api/hooks", m.hookBase)
	baseCfg := m.buildBaseConfig(id, agentType, hookEndpoint)

	var ag agent.Agent
	switch agentType {
	case core.AgentClaude:
		ag = agent.NewClaudeCodeAdapter(agent.ClaudeCodeConfig{
			BaseConfig: baseCfg,
			Workspace:  workspace,
		})
	case core.AgentCodex:
		ag = agent.NewCodexAdapter(agent.CodexConfig{
			BaseConfig: baseCfg,
			Workspace:  workspace,
			YoloMode:   false, // Will use --full-auto; hooks/execpolicy manage approvals
		})
	default:
		return nil, fmt.Errorf("unsupported agent type: %s", agentType)
	}

	// Apply custom hook scripts from config
	ag.SetCustomHooks(m.customHooks)

	// Configure hooks before starting
	effectiveMode := sess.ApprovalMode
	if effectiveMode == "" {
		effectiveMode = "moderate"
	}
	if err := ag.ConfigureHooks(workspace, hookEndpoint, effectiveMode); err != nil {
		return nil, fmt.Errorf("failed to configure hooks: %w", err)
	}

	// Start the agent
	if err := ag.Start(workspace); err != nil {
		return nil, fmt.Errorf("failed to start agent: %w", err)
	}

	sess.Status = core.StatusIdle

	// Persist
	if err := m.store.SaveSession(sess); err != nil {
		ag.Stop()
		return nil, fmt.Errorf("failed to persist session: %w", err)
	}

	m.sessions[id] = sess
	m.agents[id] = ag

	// Audit log
	if m.auditLogger != nil {
		m.auditLogger.Log(audit.ActionSessionCreate, id, "system",
			fmt.Sprintf("Created %s session '%s' in %s", agentType, name, workspace), "")
	}

	return sess, nil
}

// GetSession retrieves a session by ID.
func (m *Manager) GetSession(id string) (*core.Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	sess, ok := m.sessions[id]
	if !ok {
		return nil, fmt.Errorf("session %s not found", id)
	}
	return sess, nil
}

// ListSessions returns all sessions.
func (m *Manager) ListSessions() []*core.Session {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]*core.Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		result = append(result, s)
	}
	return result
}

// PauseSession pauses a running session.
func (m *Manager) PauseSession(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	sess, ok := m.sessions[id]
	if !ok {
		return fmt.Errorf("session %s not found", id)
	}

	ag, ok := m.agents[id]
	if !ok {
		return fmt.Errorf("agent for session %s not found", id)
	}

	// Save agent session ID for resume
	agentSessionID := ag.GetAgentSessionID()
	sess.AgentSessionID = agentSessionID

	now := time.Now().Unix()
	sess.PausedAt = &now
	sess.Status = core.StatusPaused

	// Stop the agent process
	if err := ag.Stop(); err != nil {
		return fmt.Errorf("failed to stop agent: %w", err)
	}

	// Persist state
	if err := m.store.SaveSession(sess); err != nil {
		return fmt.Errorf("failed to persist session: %w", err)
	}

	// Audit log
	if m.auditLogger != nil {
		m.auditLogger.Log(audit.ActionSessionPause, id, "system",
			fmt.Sprintf("Paused session '%s'", sess.Name), "")
	}

	return nil
}

// ResumeSession resumes a paused session.
func (m *Manager) ResumeSession(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	sess, ok := m.sessions[id]
	if !ok {
		return fmt.Errorf("session %s not found", id)
	}

	if sess.Status != core.StatusPaused {
		return fmt.Errorf("session %s is not paused (status: %s)", id, sess.Status)
	}

	// Build resume command based on agent type
	hookEndpoint := fmt.Sprintf("%s/api/hooks", m.hookBase)
	baseCfg := m.buildBaseConfig(id, sess.AgentType, hookEndpoint)

	var ag agent.Agent
	switch sess.AgentType {
	case core.AgentClaude:
		ag = agent.NewClaudeCodeAdapter(agent.ClaudeCodeConfig{
			BaseConfig: baseCfg,
			Workspace:  sess.Workspace,
		})
	case core.AgentCodex:
		ag = agent.NewCodexAdapter(agent.CodexConfig{
			BaseConfig: baseCfg,
			Workspace:  sess.Workspace,
			YoloMode:   sess.ApprovalMode == "permissive",
		})
	}

	// Apply custom hook scripts from config
	ag.SetCustomHooks(m.customHooks)

	// Configure hooks
	resumeMode := sess.ApprovalMode
	if resumeMode == "" {
		resumeMode = "moderate"
	}
	if err := ag.ConfigureHooks(sess.Workspace, hookEndpoint, resumeMode); err != nil {
		return fmt.Errorf("failed to configure hooks: %w", err)
	}

	// Start with resume command if we have an AgentSessionID
	if sess.AgentSessionID != "" {
		var resumeErr error
		const maxRetries = 2
		for attempt := 0; attempt <= maxRetries; attempt++ {
			if attempt > 0 {
				log.Printf("Resume retry %d/%d for session %s (agentSID: %s)",
					attempt, maxRetries, id, sess.AgentSessionID)
				time.Sleep(3 * time.Second)
			}
			resumeErr = ag.StartResume(sess.Workspace, sess.AgentSessionID)
			if resumeErr == nil {
				break
			}
			log.Printf("Resume attempt %d failed for session %s: %v", attempt+1, id, resumeErr)
		}
		if resumeErr != nil {
			log.Printf("All resume attempts failed for session %s, falling back to fresh start: %v", id, resumeErr)
			sess.AgentSessionID = ""
			if freshErr := ag.Start(sess.Workspace); freshErr != nil {
				return fmt.Errorf("failed to start fresh session after resume failure: %w (original: %v)", freshErr, resumeErr)
			}
		}
	} else {
		// No agent session ID, start fresh
		if err := ag.Start(sess.Workspace); err != nil {
			return fmt.Errorf("failed to start agent: %w", err)
		}
	}

	// Update session state
	sess.Status = core.StatusIdle
	sess.PausedAt = nil
	sess.LastActiveAt = time.Now().Unix()

	if err := m.store.SaveSession(sess); err != nil {
		return fmt.Errorf("failed to persist session: %w", err)
	}

	m.agents[id] = ag

	// Audit log
	if m.auditLogger != nil {
		m.auditLogger.Log(audit.ActionSessionResume, id, "system",
			fmt.Sprintf("Resumed session '%s'", sess.Name), "")
	}

	return nil
}

// StopSession stops and removes a session.
func (m *Manager) StopSession(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	ag, ok := m.agents[id]
	if ok {
		ag.Stop()
		delete(m.agents, id)
	}

	sess, ok := m.sessions[id]
	if ok {
		sess.Status = core.StatusStopped
		m.store.SaveSession(sess)
		delete(m.sessions, id)
	}

	if err := m.store.DeleteSession(id); err != nil {
		return fmt.Errorf("failed to delete session from store: %w", err)
	}

	// Audit log
	if m.auditLogger != nil {
		m.auditLogger.Log(audit.ActionSessionStop, id, "system",
			fmt.Sprintf("Stopped session '%s'", sess.Name), "")
	}

	return nil
}

// SendInput sends user input to a session's agent.
// If the session is paused (idle auto-pause), it auto-resumes first.
func (m *Manager) SendInput(id string, input string) error {
	m.mu.RLock()
	sess, sessOk := m.sessions[id]
	ag, agOk := m.agents[id]
	m.mu.RUnlock()

	if !sessOk {
		return fmt.Errorf("session %s not found", id)
	}

	// Auto-resume if session is paused
	if sess.Status == core.StatusPaused {
		if err := m.ResumeSession(id); err != nil {
			return fmt.Errorf("failed to auto-resume session: %w", err)
		}
		m.mu.RLock()
		ag, agOk = m.agents[id]
		m.mu.RUnlock()
	}

	if !agOk || ag == nil {
		return fmt.Errorf("agent for session %s not available", id)
	}

	return ag.SendInput(input)
}

// GetAgent returns the agent for a session.
func (m *Manager) GetAgent(id string) (agent.Agent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	ag, ok := m.agents[id]
	if !ok {
		return nil, fmt.Errorf("agent for session %s not found", id)
	}
	return ag, nil
}

// Store returns the underlying store for direct access (e.g., schedules).
func (m *Manager) Store() store.Store {
	return m.store
}

// SetApprovalMode sets the per-session approval mode override.
func (m *Manager) SetApprovalMode(id string, mode string) error {
	if mode != "strict" && mode != "moderate" && mode != "permissive" {
		return fmt.Errorf("invalid approval mode: %s (must be strict/moderate/permissive)", mode)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	sess, ok := m.sessions[id]
	if !ok {
		return fmt.Errorf("session %s not found", id)
	}

	sess.ApprovalMode = mode

	// Re-configure hooks if agent is active to reflect the new mode
	ag, agOk := m.agents[id]
	if agOk && sess.Status != core.StatusStopped && sess.Status != core.StatusPaused {
		hookEndpoint := fmt.Sprintf("%s/api/hooks", m.hookBase)
		ag.ConfigureHooks(sess.Workspace, hookEndpoint, mode)
	}

	// Audit log
	if m.auditLogger != nil {
		m.auditLogger.Log(audit.ActionModeChange, id, "system",
			fmt.Sprintf("Set approval mode to %s", mode), "")
	}

	return m.store.SaveSession(sess)
}

// ReviewCode launches a temporary review agent in the same workspace to review
// code changes, then injects the review result back into the original session.
// reviewerAgentType specifies which engine to use for review; if empty, defaults
// to the other engine type (e.g., if original is Claude, reviewer is Codex).
// Review agents are read-only — the hook handler auto-rejects write/bash operations
// for sessions whose ID starts with "review-".
func (m *Manager) ReviewCode(sessionID string, reviewerAgentType core.AgentType) (string, error) {
	m.mu.RLock()
	sess, sessOk := m.sessions[sessionID]
	m.mu.RUnlock()

	if !sessOk {
		return "", fmt.Errorf("session %s not found", sessionID)
	}

	// Auto-resume if paused
	if sess.Status == core.StatusPaused {
		if err := m.ResumeSession(sessionID); err != nil {
			return "", fmt.Errorf("failed to auto-resume session for review: %w", err)
		}
		m.mu.RLock()
		sess, _ = m.sessions[sessionID]
		m.mu.RUnlock()
	}

	// Default to the other engine type
	if reviewerAgentType == "" {
		if sess.AgentType == core.AgentClaude {
			reviewerAgentType = core.AgentCodex
		} else {
			reviewerAgentType = core.AgentClaude
		}
	}

	// Create a temporary review session
	reviewID := "review-" + generateID()
	hookEndpoint := fmt.Sprintf("%s/api/hooks", m.hookBase)

	// Output collection via OnOutput callback (uses dispatcher fan-out, no channel competition)
	var reviewBuf bytes.Buffer
	var reviewMu sync.Mutex
	reviewDone := make(chan struct{})
	started := false // track whether the agent has transitioned to working

	// Build review agent with output collection callbacks
	reviewCfg := agent.BaseConfig{
		SessionID:     reviewID,
		AgentType:     reviewerAgentType,
		PTyMgr:        m.ptyMgr,
		HookEndpoint:  hookEndpoint,
		IdleTimeout:   0, // no idle timeout for review
		ZombieTimeout: 5 * time.Minute,
		OnOutput: func(sid string, data []byte) {
			reviewMu.Lock()
			reviewBuf.Write(data)
			reviewMu.Unlock()
		},
		OnStatusChange: func(sid string, newStatus core.SessionStatus) {
			if newStatus == core.StatusWorking {
				started = true
			}
			// Signal completion when agent returns to idle after having worked
			if started && newStatus == core.StatusIdle {
				select {
				case reviewDone <- struct{}{}:
				default:
				}
			}
		},
		OnProcessExit: func(sid string, exitErr error) {
			// If the process exits, signal completion regardless
			select {
			case reviewDone <- struct{}{}:
			default:
			}
		},
	}

	var reviewAg agent.Agent
	switch reviewerAgentType {
	case core.AgentClaude:
		reviewAg = agent.NewClaudeCodeAdapter(agent.ClaudeCodeConfig{
			BaseConfig: reviewCfg,
			Workspace:  sess.Workspace,
		})
	case core.AgentCodex:
		reviewAg = agent.NewCodexAdapter(agent.CodexConfig{
			BaseConfig: reviewCfg,
			Workspace:  sess.Workspace,
			YoloMode:   false, // Don't yolo — hook handler enforces read-only via "review-" prefix
		})
	default:
		return "", fmt.Errorf("unsupported reviewer agent type: %s", reviewerAgentType)
	}

	// Configure hooks (standard hooks — the hook handler checks "review-" prefix for read-only enforcement)
	if err := reviewAg.ConfigureHooks(sess.Workspace, hookEndpoint, "strict"); err != nil {
		return "", fmt.Errorf("failed to configure hooks: %w", err)
	}

	// Set the review session mode so the hook handler auto-rejects write operations
	// Note: this requires the hook handler to have SetSessionMode; the caller (API/bot)
	// should call hookMgr.SetSessionMode(reviewID, "review") after this method returns the reviewID.
	// For now, the hook handler checks the "review-" prefix directly.

	// Start the review agent
	if err := reviewAg.Start(sess.Workspace); err != nil {
		return "", fmt.Errorf("failed to start review agent: %w", err)
	}
	defer reviewAg.Stop()

	// Send the review prompt
	reviewPrompt := "Review the recent code changes in this workspace. Focus on bugs, security issues, and code quality. Be concise.\n"
	if err := reviewAg.SendInput(reviewPrompt); err != nil {
		return "", fmt.Errorf("failed to send review prompt: %w", err)
	}

	// Wait for completion or timeout
	select {
	case <-reviewDone:
		// Review completed
	case <-time.After(5 * time.Minute):
		log.Printf("[Review] Timeout for session %s review", sessionID)
	}

	// Collect output
	reviewMu.Lock()
	reviewOutput := strings.TrimSpace(reviewBuf.String())
	reviewMu.Unlock()

	if reviewOutput == "" {
		return "", fmt.Errorf("review agent produced no output")
	}

	// Clean ANSI escape codes from output
	reviewOutput = stripANSICodes(reviewOutput)

	// Truncate if too long
	maxLen := 4000
	if len(reviewOutput) > maxLen {
		reviewOutput = reviewOutput[:maxLen] + "\n... (review truncated)"
	}

	// Inject review result into the original session
	injection := fmt.Sprintf("\n[Code Review from %s]:\n%s\n[End Review]\n",
		reviewerAgentType, reviewOutput)

	m.mu.RLock()
	origAg, agOk := m.agents[sessionID]
	m.mu.RUnlock()

	if !agOk || origAg == nil {
		return reviewOutput, nil // Return the review but can't inject
	}

	if err := origAg.SendInput(injection); err != nil {
		log.Printf("[Review] Failed to inject review into session %s: %v", sessionID, err)
	}

	return reviewOutput, nil
}

// stripANSICodes removes ANSI escape sequences from a string.
func stripANSICodes(s string) string {
	var buf bytes.Buffer
	esc := false
	for i := 0; i < len(s); i++ {
		if s[i] == '\x1b' {
			esc = true
			continue
		}
		if esc {
			if (s[i] >= 'a' && s[i] <= 'z') || (s[i] >= 'A' && s[i] <= 'Z') {
				esc = false
			}
			continue
		}
		buf.WriteByte(s[i])
	}
	return buf.String()
}
func (m *Manager) RestoreSessions() error {
	sessions, err := m.store.ListSessions()
	if err != nil {
		return fmt.Errorf("failed to list sessions: %w", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	for _, sess := range sessions {
		// Mark non-stopped sessions as paused (they lost their process)
		if sess.Status != core.StatusStopped && sess.Status != core.StatusPaused {
			now := time.Now().Unix()
			sess.Status = core.StatusPaused
			sess.PausedAt = &now
			m.store.SaveSession(sess)
		}
		m.sessions[sess.ID] = sess
	}

	return nil
}

// buildBaseConfig creates a BaseConfig with all callbacks wired up.
// This is shared between CreateSession and ResumeSession to ensure
// both paths have consistent OnStatusChange, OnProcessExit, and OnOutput.
func (m *Manager) buildBaseConfig(id string, agentType core.AgentType, hookEndpoint string) agent.BaseConfig {
	return agent.BaseConfig{
		SessionID:     id,
		AgentType:     agentType,
		PTyMgr:        m.ptyMgr,
		HookEndpoint:  hookEndpoint,
		IdleTimeout:   m.idleTime,
		ZombieTimeout: m.zombieTime,
		OnOutput:      m.onOutput,
		OnStatusChange: func(sid string, newStatus core.SessionStatus) {
			m.mu.RLock()
			s, ok := m.sessions[sid]
			m.mu.RUnlock()
			if !ok {
				return
			}
			s.Status = newStatus
			if newStatus == core.StatusPaused {
				now := time.Now().Unix()
				s.PausedAt = &now
			} else if newStatus == core.StatusIdle {
				s.PausedAt = nil
				s.LastActiveAt = time.Now().Unix()
			}
			m.store.SaveSession(s)

			// Notify external listener (e.g., Event Engine)
			if m.onStatusChange != nil {
				go m.onStatusChange(sid, newStatus)
			}
		},
		OnProcessExit: func(sid string, exitErr error) {
			m.mu.RLock()
			s, ok := m.sessions[sid]
			m.mu.RUnlock()
			if !ok {
				return
			}
			if s.Status == core.StatusPaused || s.Status == core.StatusStopped {
				return
			}
			s.Status = core.StatusError
			now := time.Now().Unix()
			s.PausedAt = &now
			m.store.SaveSession(s)

			m.mu.Lock()
			delete(m.agents, sid)
			m.mu.Unlock()

			if m.onCrash != nil {
				go m.onCrash(sid, exitErr)
			}
		},
	}
}

// generateID creates a unique session ID.
func generateID() string {
	return fmt.Sprintf("sess-%d", time.Now().UnixNano())
}

// getWorkspacePath resolves a workspace path.
func getWorkspacePath(baseDir, name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(baseDir, name)
}
