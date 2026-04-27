package session

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/user/rhcode/internal/agent"
	"github.com/user/rhcode/internal/approval"
	"github.com/user/rhcode/internal/audit"
	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/hook"
	runtimepkg "github.com/user/rhcode/internal/runtime"
	clauderuntime "github.com/user/rhcode/internal/runtime/claude"
	codexruntime "github.com/user/rhcode/internal/runtime/codex"
	"github.com/user/rhcode/internal/store"
)

const (
	shellCommandTimeout = 30 * time.Second
	shellOutputLimit    = 64 * 1024
)

// Manager manages the lifecycle of coding sessions.
type Manager struct {
	mu          sync.RWMutex
	claudeCfgMu sync.RWMutex
	store       store.Store
	agents      map[string]agent.Agent
	runtimes    map[string]runtimepkg.Session
	eventSubs   map[string][]chan runtimepkg.Event
	eventBufs   map[string][]runtimepkg.Event
	consoleSubs map[string][]chan *core.ConsoleEvent
	sessions    map[string]*core.Session
	hookBase    string
	idleTime    time.Duration
	zombieTime  time.Duration
	// onCrash is called when an agent process exits unexpectedly.
	onCrash func(sessionID string, exitErr error)
	// onOutput is called when an agent produces output (for Event Engine persistence).
	onOutput func(sessionID string, data []byte)
	// onStatusChange is called when a session's status changes (for Event Engine).
	onStatusChange func(sessionID string, newStatus core.SessionStatus)
	// auditLogger records auditable actions.
	auditLogger *audit.Logger
	// customHooks holds paths to custom hook scripts from config.
	customHooks         agent.HookScriptsConfig
	defaultClaudeModel  string
	defaultCodexModel   string
	defaultApprovalMode string
	claudeRuntimeCfg    core.ClaudeRuntimeConfig
	codexRuntimeCfg     codexruntime.Config
	approvalBroker      *approval.Broker
	onApprovalResolved  func(sessionID string, idempotencyKey string, approved bool)
}

// RuntimeDiagnostics describes ephemeral runtime-side details that are useful for
// observability but should not be persisted as part of the core session record.
type RuntimeDiagnostics struct {
	Backend        string         `json:"backend,omitempty"`
	AgentSessionID string         `json:"agent_session_id,omitempty"`
	ContextUsage   map[string]any `json:"context_usage,omitempty"`
	RateLimits     map[string]any `json:"rate_limits,omitempty"`
}

// Config holds session manager configuration.
type Config struct {
	Store               store.Store
	PTyMgr              any
	HookBase            string
	IdleTimeout         time.Duration
	ZombieTimeout       time.Duration
	OnCrash             func(sessionID string, exitErr error)
	OnOutput            func(sessionID string, data []byte)
	OnStatusChange      func(sessionID string, newStatus core.SessionStatus)
	AuditLogger         *audit.Logger
	CustomHooks         agent.HookScriptsConfig
	DefaultClaudeModel  string
	DefaultCodexModel   string
	DefaultApprovalMode string
	ClaudeRuntimeConfig core.ClaudeRuntimeConfig
	CodexRuntimeConfig  codexruntime.Config
	ApprovalBroker      *approval.Broker
	OnApprovalResolved  func(sessionID string, idempotencyKey string, approved bool)
}

// NewManager creates a new session manager.
func NewManager(cfg Config) *Manager {
	return &Manager{
		store:               cfg.Store,
		agents:              make(map[string]agent.Agent),
		runtimes:            make(map[string]runtimepkg.Session),
		eventSubs:           make(map[string][]chan runtimepkg.Event),
		eventBufs:           make(map[string][]runtimepkg.Event),
		consoleSubs:         make(map[string][]chan *core.ConsoleEvent),
		sessions:            make(map[string]*core.Session),
		hookBase:            cfg.HookBase,
		idleTime:            cfg.IdleTimeout,
		zombieTime:          cfg.ZombieTimeout,
		onCrash:             cfg.OnCrash,
		onOutput:            cfg.OnOutput,
		onStatusChange:      cfg.OnStatusChange,
		auditLogger:         cfg.AuditLogger,
		customHooks:         cfg.CustomHooks,
		defaultClaudeModel:  cfg.DefaultClaudeModel,
		defaultCodexModel:   cfg.DefaultCodexModel,
		defaultApprovalMode: defaultApprovalMode(cfg.DefaultApprovalMode),
		claudeRuntimeCfg:    cfg.ClaudeRuntimeConfig,
		codexRuntimeCfg:     cfg.CodexRuntimeConfig,
		approvalBroker:      cfg.ApprovalBroker,
		onApprovalResolved:  cfg.OnApprovalResolved,
	}
}

// CreateSession creates and starts a new coding session.
func (m *Manager) CreateSession(name string, agentType core.AgentType, workspace string) (*core.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	workspace = expandTilde(workspace)

	id := generateID()
	now := time.Now().Unix()

	for _, existing := range m.sessions {
		if existing.Workspace == workspace && existing.Status != core.StatusStopped {
			if existing.Status != core.StatusPaused {
				return nil, fmt.Errorf("workspace %s is already active in session %s (%s)", workspace, existing.ID, existing.Name)
			}
			log.Printf("Warning: workspace %s is already in use by paused session %s (%s)", workspace, existing.ID, existing.Name)
		}
	}

	sess := &core.Session{
		ID:           id,
		Name:         name,
		AgentType:    agentType,
		Workspace:    workspace,
		ApprovalMode: m.defaultApprovalMode,
		Model:        m.defaultModelForAgent(agentType),
		Status:       core.StatusStarting,
		CreatedAt:    now,
		LastActiveAt: now,
	}

	rt, ag, err := m.newSessionRuntime(id, agentType, workspace, sess.Model, sess.ApprovalMode, sess.AgentSessionID)
	if err != nil {
		return nil, err
	}

	sess.Status = core.StatusIdle
	if err := m.store.SaveSession(sess); err != nil {
		_ = rt.Close()
		return nil, fmt.Errorf("failed to persist session: %w", err)
	}

	m.sessions[id] = sess
	m.runtimes[id] = rt
	m.agents[id] = ag

	if m.auditLogger != nil {
		m.auditLogger.Log(audit.ActionSessionCreate, id, "system", fmt.Sprintf("Created %s session '%s' in %s", agentType, name, workspace), "")
	}

	return sess, nil
}

func defaultApprovalMode(mode string) string {
	switch mode {
	case "strict", "moderate", "permissive":
		return mode
	default:
		return "permissive"
	}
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

// GetRuntimeDiagnostics returns best-effort runtime-side diagnostics for a session.
func (m *Manager) GetRuntimeDiagnostics(id string) RuntimeDiagnostics {
	m.mu.RLock()
	defer m.mu.RUnlock()

	diag := RuntimeDiagnostics{}
	sess, ok := m.sessions[id]
	if ok && strings.TrimSpace(sess.AgentSessionID) != "" {
		diag.AgentSessionID = strings.TrimSpace(sess.AgentSessionID)
	}

	rt, ok := m.runtimes[id]
	if !ok || rt == nil {
		return diag
	}
	if agentSessionID := strings.TrimSpace(rt.AgentSessionID()); agentSessionID != "" {
		diag.AgentSessionID = agentSessionID
	}
	switch typed := rt.(type) {
	case *codexruntime.Session:
		diag.Backend = strings.TrimSpace(typed.BackendName())
		if usage := typed.ContextUsage(); len(usage) > 0 {
			diag.ContextUsage = usage
		}
		if limits := typed.RateLimits(); len(limits) > 0 {
			diag.RateLimits = limits
		}
	}
	return diag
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

	sess.AgentSessionID = ag.GetAgentSessionID()
	now := time.Now().Unix()
	sess.PausedAt = &now
	sess.Status = core.StatusPaused

	if err := ag.Stop(); err != nil {
		return fmt.Errorf("failed to stop agent: %w", err)
	}
	delete(m.agents, id)
	delete(m.runtimes, id)

	if err := m.store.SaveSession(sess); err != nil {
		return fmt.Errorf("failed to persist session: %w", err)
	}

	if m.auditLogger != nil {
		m.auditLogger.Log(audit.ActionSessionPause, id, "system", fmt.Sprintf("Paused session '%s'", sess.Name), "")
	}
	go m.PublishConsoleEvent(&core.ConsoleEvent{
		SessionID: id,
		Type:      "session.control",
		Source:    "system",
		Role:      "system",
		Text:      "Session paused",
	})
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

	rt, ag, err := m.newSessionRuntime(id, sess.AgentType, sess.Workspace, sess.Model, sess.ApprovalMode, sess.AgentSessionID)
	if err != nil {
		return err
	}

	sess.Status = core.StatusIdle
	sess.PausedAt = nil
	sess.LastActiveAt = time.Now().Unix()
	if err := m.store.SaveSession(sess); err != nil {
		_ = rt.Close()
		return fmt.Errorf("failed to persist session: %w", err)
	}

	m.runtimes[id] = rt
	m.agents[id] = ag

	if m.auditLogger != nil {
		m.auditLogger.Log(audit.ActionSessionResume, id, "system", fmt.Sprintf("Resumed session '%s'", sess.Name), "")
	}
	go m.PublishConsoleEvent(&core.ConsoleEvent{
		SessionID: id,
		Type:      "session.control",
		Source:    "system",
		Role:      "system",
		Text:      "Session resumed",
	})
	return nil
}

// StopSession stops and removes a session.
func (m *Manager) StopSession(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if ag, ok := m.agents[id]; ok {
		_ = ag.Stop()
		delete(m.agents, id)
	}
	if rt, ok := m.runtimes[id]; ok {
		_ = rt.Close()
		delete(m.runtimes, id)
	}
	for _, sub := range m.eventSubs[id] {
		close(sub)
	}
	delete(m.eventSubs, id)
	delete(m.eventBufs, id)

	sess, ok := m.sessions[id]
	if ok {
		sess.Status = core.StatusStopped
		_ = m.store.SaveSession(sess)
		delete(m.sessions, id)
	}

	if err := m.store.DeleteSession(id); err != nil {
		return fmt.Errorf("failed to delete session from store: %w", err)
	}

	if m.auditLogger != nil && sess != nil {
		m.auditLogger.Log(audit.ActionSessionStop, id, "system", fmt.Sprintf("Stopped session '%s'", sess.Name), "")
	}
	if sess != nil {
		go m.PublishConsoleEvent(&core.ConsoleEvent{
			SessionID: id,
			Type:      "session.control",
			Source:    "system",
			Role:      "system",
			Text:      "Session stopped",
		})
	}
	return nil
}

// SendInput sends user input to a session runtime.
func (m *Manager) SendInput(id string, input string) error {
	return m.SendInputWithSource(id, input, "unknown")
}

// SendInputWithSource sends user input and records the visible input source.
func (m *Manager) SendInputWithSource(id string, input string, source string) error {
	return m.SendInputWithAttachmentsAndSource(id, input, nil, source)
}

// SendInputWithAttachments sends user input and optional attachments to a session runtime.
func (m *Manager) SendInputWithAttachments(id string, input string, attachments []core.Attachment) error {
	return m.SendInputWithAttachmentsAndSource(id, input, attachments, "unknown")
}

// SendInputWithAttachmentsAndSource sends user input and optional attachments with a visible source.
func (m *Manager) SendInputWithAttachmentsAndSource(id string, input string, attachments []core.Attachment, source string) error {
	m.mu.RLock()
	sess, sessOk := m.sessions[id]
	ag, agOk := m.agents[id]
	rt, rtOk := m.runtimes[id]
	m.mu.RUnlock()

	if !sessOk {
		return fmt.Errorf("session %s not found", id)
	}
	if sess.Status == core.StatusPaused {
		if err := m.ResumeSession(id); err != nil {
			return fmt.Errorf("failed to auto-resume session: %w", err)
		}
		m.mu.RLock()
		ag, agOk = m.agents[id]
		rt, rtOk = m.runtimes[id]
		m.mu.RUnlock()
	}
	if len(attachments) == 0 {
		if shellCmd, ok := parseShellCommand(input); ok {
			return m.runShellCommand(sess, shellCmd, source)
		}
	}
	if len(attachments) > 0 {
		if !rtOk || rt == nil {
			return fmt.Errorf("runtime for session %s not available", id)
		}
		if err := rt.SendWithAttachments(strings.TrimRight(input, "\n"), attachments); err != nil {
			return err
		}
		m.publishUserInputConsoleEvent(id, input, source, len(attachments))
		return nil
	}
	if !agOk || ag == nil {
		return fmt.Errorf("agent for session %s not available", id)
	}
	if err := ag.SendInput(input); err != nil {
		return err
	}
	m.publishUserInputConsoleEvent(id, input, source, 0)
	return nil
}

func parseShellCommand(input string) (string, bool) {
	trimmed := strings.TrimSpace(input)
	if !strings.HasPrefix(trimmed, "!") {
		return "", false
	}
	cmd := strings.TrimSpace(strings.TrimPrefix(trimmed, "!"))
	if cmd == "" {
		return "", false
	}
	return cmd, true
}

func (m *Manager) runShellCommand(sess *core.Session, command string, source string) error {
	if sess == nil {
		return fmt.Errorf("session is nil")
	}

	m.publishUserInputConsoleEvent(sess.ID, "!"+command+"\n", source, 0)
	toolUse := runtimepkg.Event{
		SessionID: sess.ID,
		Type:      runtimepkg.EventToolUse,
		Timestamp: time.Now(),
		ToolName:  "shell",
		ToolInput: command,
		Metadata:  map[string]any{"source": source, "workspace": sess.Workspace},
	}
	m.publishSyntheticRuntimeEvent(toolUse)
	if consoleEvt := consoleEventFromRuntimeEvent(toolUse); consoleEvt != nil {
		if _, err := m.PublishConsoleEvent(consoleEvt); err != nil {
			return err
		}
	}

	result, exitCode, execErr := executeShellCommand(sess.Workspace, command)
	success := execErr == nil
	status := "completed"
	if !success {
		status = "failed"
	}

	toolResult := runtimepkg.Event{
		SessionID:    sess.ID,
		Type:         runtimepkg.EventToolResult,
		Timestamp:    time.Now(),
		ToolName:     "shell",
		ToolResult:   truncateConsoleText(result, shellOutputLimit),
		ToolStatus:   status,
		ToolExitCode: &exitCode,
		ToolSuccess:  &success,
		Metadata:     map[string]any{"source": source, "workspace": sess.Workspace},
	}
	m.publishSyntheticRuntimeEvent(toolResult)
	if consoleEvt := consoleEventFromRuntimeEvent(toolResult); consoleEvt != nil {
		if _, err := m.PublishConsoleEvent(consoleEvt); err != nil {
			return err
		}
	}

	if execErr != nil {
		m.publishSyntheticRuntimeEvent(runtimepkg.Event{
			SessionID: sess.ID,
			Type:      runtimepkg.EventSessionError,
			Timestamp: time.Now(),
			Err:       fmt.Errorf("shell command failed: %w", execErr),
			Metadata:  map[string]any{"source": source, "workspace": sess.Workspace, "shell_command": command},
		})
		return nil
	}
	m.publishSyntheticRuntimeEvent(runtimepkg.Event{
		SessionID: sess.ID,
		Type:      runtimepkg.EventSessionDone,
		Timestamp: time.Now(),
		Metadata:  map[string]any{"source": source, "workspace": sess.Workspace, "shell_command": command},
	})
	return nil
}

func executeShellCommand(workspace string, command string) (string, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), shellCommandTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "bash", "-lc", command)
	cmd.Dir = workspace
	out, err := cmd.CombinedOutput()
	output := string(out)
	if ctx.Err() == context.DeadlineExceeded {
		return appendShellMessage(output, fmt.Sprintf("command timed out after %s", shellCommandTimeout)), -1, ctx.Err()
	}

	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
		return appendShellMessage(output, fmt.Sprintf("exit code: %d", exitCode)), exitCode, err
	}
	return output, exitCode, nil
}

func appendShellMessage(output string, message string) string {
	message = strings.TrimSpace(message)
	if message == "" {
		return output
	}
	output = strings.TrimRight(output, "\n")
	if output == "" {
		return message
	}
	return output + "\n" + message
}

func (m *Manager) publishSyntheticRuntimeEvent(evt runtimepkg.Event) {
	if evt.SessionID == "" {
		return
	}
	if evt.Timestamp.IsZero() {
		evt.Timestamp = time.Now()
	}
	m.publishRuntimeEvent(evt)
}

func (m *Manager) publishUserInputConsoleEvent(sessionID string, input string, source string, attachments int) {
	source = strings.TrimSpace(source)
	if source == "" {
		source = "unknown"
	}
	meta := map[string]any{}
	if attachments > 0 {
		meta["attachments"] = attachments
	}
	_, _ = m.PublishConsoleEvent(&core.ConsoleEvent{
		SessionID: sessionID,
		Type:      "user.input",
		Source:    source,
		Role:      "user",
		Text:      strings.TrimRight(input, "\n"),
		Metadata:  meta,
	})
}

// GetAgent returns the compatibility adapter for a session.
func (m *Manager) GetAgent(id string) (agent.Agent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ag, ok := m.agents[id]
	if !ok {
		return nil, fmt.Errorf("agent for session %s not found", id)
	}
	return ag, nil
}

// GetRuntime returns the runtime session for a session.
func (m *Manager) GetRuntime(id string) (runtimepkg.Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rt, ok := m.runtimes[id]
	if !ok {
		return nil, fmt.Errorf("runtime for session %s not found", id)
	}
	return rt, nil
}

// SubscribeRuntimeEvents subscribes to structured runtime events for a session.
func (m *Manager) SubscribeRuntimeEvents(id string, bufSize int) (<-chan runtimepkg.Event, func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.runtimes[id]; !ok {
		return nil, nil, fmt.Errorf("runtime for session %s not found", id)
	}
	if bufSize <= 0 {
		bufSize = 32
	}
	ch := make(chan runtimepkg.Event, bufSize)
	m.eventSubs[id] = append(m.eventSubs[id], ch)
	buffered := append([]runtimepkg.Event(nil), m.eventBufs[id]...)
	for _, evt := range buffered {
		ch <- evt
	}

	unsubscribe := func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		subs := m.eventSubs[id]
		for i, sub := range subs {
			if sub == ch {
				m.eventSubs[id] = append(subs[:i], subs[i+1:]...)
				close(ch)
				break
			}
		}
		if len(m.eventSubs[id]) == 0 {
			delete(m.eventSubs, id)
		}
	}
	return ch, unsubscribe, nil
}

// RecentRuntimeEvents returns a copy of the buffered structured runtime events for a session.
func (m *Manager) RecentRuntimeEvents(id string) []runtimepkg.Event {
	m.mu.RLock()
	defer m.mu.RUnlock()
	buf := m.eventBufs[id]
	if len(buf) == 0 {
		return nil
	}
	return append([]runtimepkg.Event(nil), buf...)
}

// ListConsoleEvents returns durable console events for a session.
func (m *Manager) ListConsoleEvents(id string, afterSeq int64, limit int) ([]*core.ConsoleEvent, error) {
	return m.store.ListConsoleEvents(id, afterSeq, limit)
}

// SubscribeConsoleEvents subscribes to user-visible console events for a session.
func (m *Manager) SubscribeConsoleEvents(id string, bufSize int) (<-chan *core.ConsoleEvent, func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[id]; !ok {
		return nil, nil, fmt.Errorf("session %s not found", id)
	}
	if bufSize <= 0 {
		bufSize = 64
	}
	ch := make(chan *core.ConsoleEvent, bufSize)
	m.consoleSubs[id] = append(m.consoleSubs[id], ch)
	unsubscribe := func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		subs := m.consoleSubs[id]
		for i, sub := range subs {
			if sub == ch {
				m.consoleSubs[id] = append(subs[:i], subs[i+1:]...)
				close(ch)
				break
			}
		}
		if len(m.consoleSubs[id]) == 0 {
			delete(m.consoleSubs, id)
		}
	}
	return ch, unsubscribe, nil
}

// PublishConsoleEvent persists and broadcasts a console event.
func (m *Manager) PublishConsoleEvent(evt *core.ConsoleEvent) (*core.ConsoleEvent, error) {
	if evt == nil {
		return nil, fmt.Errorf("console event is nil")
	}
	if evt.SessionID == "" {
		return nil, fmt.Errorf("console event session id is empty")
	}
	if evt.ID == "" {
		evt.ID = core.GenerateID("cev")
	}
	if evt.CreatedAt == 0 {
		evt.CreatedAt = time.Now().Unix()
	}
	if evt.Seq <= 0 {
		seq, err := m.store.NextConsoleSeq(evt.SessionID)
		if err != nil {
			return nil, err
		}
		evt.Seq = seq
	}
	if err := m.store.SaveConsoleEvent(evt); err != nil {
		return nil, err
	}

	m.mu.RLock()
	subs := append([]chan *core.ConsoleEvent(nil), m.consoleSubs[evt.SessionID]...)
	m.mu.RUnlock()
	for _, sub := range subs {
		select {
		case sub <- evt:
		default:
			log.Printf("[SessionManager] console subscriber channel full, dropped event session=%s type=%s", evt.SessionID, evt.Type)
		}
	}
	return evt, nil
}

// SeedRuntimeEventsForTest injects buffered runtime events for tests.
func (m *Manager) SeedRuntimeEventsForTest(id string, events []runtimepkg.Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.eventBufs[id] = append([]runtimepkg.Event(nil), events...)
}

// Store returns the underlying store for direct access (e.g., schedules).
func (m *Manager) Store() store.Store {
	return m.store
}

// SetPlatformActiveSession persists the active session binding for a platform user.
func (m *Manager) SetPlatformActiveSession(platform string, userID string, sessionID string) error {
	if sessionID == "" {
		return m.store.DeleteSessionBinding(platform, userID)
	}
	return m.store.SetSessionBinding(platform, userID, sessionID)
}

// GetPlatformActiveSession retrieves the persisted active session binding for a platform user.
func (m *Manager) GetPlatformActiveSession(platform string, userID string) (string, error) {
	return m.store.GetSessionBinding(platform, userID)
}

func (m *Manager) GetClaudeRuntimeConfig() core.ClaudeRuntimeConfig {
	m.claudeCfgMu.RLock()
	defer m.claudeCfgMu.RUnlock()
	return m.claudeRuntimeCfg
}

func (m *Manager) SetClaudeRuntimeConfig(cfg core.ClaudeRuntimeConfig) {
	m.claudeCfgMu.Lock()
	defer m.claudeCfgMu.Unlock()
	m.claudeRuntimeCfg = cfg
}

// SetApprovalMode sets the per-session approval mode override.
func (m *Manager) SetApprovalMode(id string, mode string) error {
	if mode != "strict" && mode != "moderate" && mode != "permissive" {
		return fmt.Errorf("invalid approval mode: %s (must be strict/moderate/permissive)", mode)
	}

	m.mu.Lock()
	sess, ok := m.sessions[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("session %s not found", id)
	}
	prevMode := sess.ApprovalMode
	sess.ApprovalMode = mode
	requiresRestart := approvalModeAffectsRuntime(sess.AgentType, prevMode, mode) &&
		sess.Status != core.StatusPaused && sess.Status != core.StatusStopped
	oldAg := m.agents[id]
	oldRt := m.runtimes[id]
	if requiresRestart {
		delete(m.agents, id)
		delete(m.runtimes, id)
	}
	if m.auditLogger != nil {
		m.auditLogger.Log(audit.ActionModeChange, id, "system", fmt.Sprintf("Set approval mode to %s", mode), "")
	}
	if err := m.store.SaveSession(sess); err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()

	if !requiresRestart {
		_, _ = m.PublishConsoleEvent(&core.ConsoleEvent{
			SessionID: id,
			Type:      "session.control",
			Source:    "system",
			Role:      "system",
			Text:      fmt.Sprintf("Approval mode changed to %s", mode),
			Metadata:  map[string]any{"mode": mode},
		})
		return nil
	}
	if oldAg != nil {
		_ = oldAg.Stop()
	}
	if oldRt != nil {
		_ = oldRt.Close()
	}
	rt, ag, err := m.newSessionRuntime(id, sess.AgentType, sess.Workspace, sess.Model, sess.ApprovalMode, sess.AgentSessionID)
	if err != nil {
		return err
	}
	m.mu.Lock()
	sess.Status = core.StatusIdle
	sess.LastActiveAt = time.Now().Unix()
	m.runtimes[id] = rt
	m.agents[id] = ag
	if err := m.store.SaveSession(sess); err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()
	_, _ = m.PublishConsoleEvent(&core.ConsoleEvent{
		SessionID: id,
		Type:      "session.control",
		Source:    "system",
		Role:      "system",
		Text:      fmt.Sprintf("Approval mode changed to %s; runtime restarted", mode),
		Metadata: map[string]any{
			"mode":              mode,
			"runtime_restarted": true,
			"resume_attempted":  strings.TrimSpace(sess.AgentSessionID) != "",
			"agent_session_id":  sess.AgentSessionID,
		},
	})
	return nil
}

func approvalModeAffectsRuntime(agentType core.AgentType, prevMode string, nextMode string) bool {
	switch agentType {
	case core.AgentClaude, core.AgentCodex:
		return (prevMode == "permissive") != (nextMode == "permissive")
	default:
		return false
	}
}

// ReviewCode runs a temporary structured runtime review session.
func (m *Manager) ReviewCode(sessionID string, reviewerAgentType core.AgentType) (string, error) {
	m.mu.RLock()
	sess, sessOk := m.sessions[sessionID]
	m.mu.RUnlock()
	if !sessOk {
		return "", fmt.Errorf("session %s not found", sessionID)
	}

	if sess.Status == core.StatusPaused {
		if err := m.ResumeSession(sessionID); err != nil {
			return "", fmt.Errorf("failed to auto-resume session for review: %w", err)
		}
	}

	if reviewerAgentType == "" {
		if sess.AgentType == core.AgentClaude {
			reviewerAgentType = core.AgentCodex
		} else {
			reviewerAgentType = core.AgentClaude
		}
	}

	reviewID := "review-" + generateID()
	rt, _, err := m.newSessionRuntime(reviewID, reviewerAgentType, sess.Workspace, m.defaultModelForAgent(reviewerAgentType), "strict", "")
	if err != nil {
		return "", err
	}
	defer rt.Close()

	reviewPrompt := "Review the recent code changes in this workspace. Focus on bugs, security issues, and code quality. Be concise."
	if err := rt.Send(reviewPrompt); err != nil {
		return "", fmt.Errorf("failed to send review prompt: %w", err)
	}

	var reviewBuf bytes.Buffer
	deadline := time.After(2 * time.Minute)
	for {
		select {
		case evt, ok := <-rt.Events():
			if !ok {
				return strings.TrimSpace(reviewBuf.String()), nil
			}
			switch evt.Type {
			case runtimepkg.EventAssistantText, runtimepkg.EventAssistantThinking:
				if evt.Text != "" {
					if reviewBuf.Len() > 0 {
						reviewBuf.WriteString("\n")
					}
					reviewBuf.WriteString(evt.Text)
				}
			case runtimepkg.EventSessionDone:
				result := strings.TrimSpace(reviewBuf.String())
				if result == "" {
					return "", fmt.Errorf("review agent produced no output")
				}
				m.mu.RLock()
				origAg := m.agents[sessionID]
				m.mu.RUnlock()
				if origAg != nil {
					_ = origAg.SendInput(fmt.Sprintf("\n[Code Review from %s]:\n%s\n[End Review]\n", reviewerAgentType, result))
				}
				return result, nil
			case runtimepkg.EventSessionError:
				if evt.Err != nil {
					return "", evt.Err
				}
				return "", fmt.Errorf("review agent failed")
			}
		case <-deadline:
			result := strings.TrimSpace(reviewBuf.String())
			if result == "" {
				return "", fmt.Errorf("review timed out with no output")
			}
			return result, nil
		}
	}
}

// RestoreSessions reloads persisted sessions and marks active ones as paused.
func (m *Manager) RestoreSessions() error {
	sessions, err := m.store.ListSessions()
	if err != nil {
		return fmt.Errorf("failed to list sessions: %w", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	for _, sess := range sessions {
		if sess.Status != core.StatusStopped && sess.Status != core.StatusPaused {
			now := time.Now().Unix()
			sess.Status = core.StatusPaused
			sess.PausedAt = &now
			_ = m.store.SaveSession(sess)
		}
		m.sessions[sess.ID] = sess
	}
	return nil
}

func (m *Manager) newSessionRuntime(id string, agentType core.AgentType, workspace string, model string, approvalMode string, resumeID string) (runtimepkg.Session, agent.Agent, error) {
	var rt runtimepkg.Session
	switch agentType {
	case core.AgentClaude:
		cfg := m.GetClaudeRuntimeConfig()
		cfg.DangerouslySkipPermissions = approvalMode == "permissive"
		rt = clauderuntime.New(workspace, model, id, cfg, resumeID)
	case core.AgentCodex:
		rt = codexruntime.New(workspace, model, id, approvalMode == "permissive", m.codexRuntimeCfg, resumeID)
	default:
		return nil, nil, fmt.Errorf("unsupported agent type: %s", agentType)
	}

	if err := rt.Start(context.Background()); err != nil {
		return nil, nil, fmt.Errorf("failed to start runtime: %w", err)
	}

	go m.forwardRuntimeEvents(rt)

	ag := agent.NewRuntimeAdapter(rt, agent.BaseConfig{
		SessionID:     id,
		AgentType:     agentType,
		HookEndpoint:  fmt.Sprintf("%s/api/hooks", m.hookBase),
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
			_ = m.store.SaveSession(s)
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
			_ = m.store.SaveSession(s)

			m.mu.Lock()
			delete(m.agents, sid)
			delete(m.runtimes, sid)
			m.mu.Unlock()

			if m.onCrash != nil {
				go m.onCrash(sid, exitErr)
			}
		},
	})
	ag.SetCustomHooks(m.customHooks)
	return rt, ag, nil
}

func (m *Manager) defaultModelForAgent(agentType core.AgentType) string {
	switch agentType {
	case core.AgentClaude:
		return m.defaultClaudeModel
	case core.AgentCodex:
		return m.defaultCodexModel
	default:
		return ""
	}
}

func (m *Manager) SetSessionModel(id string, model string) error {
	m.mu.Lock()
	sess, ok := m.sessions[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("session %s not found", id)
	}
	sess.Model = strings.TrimSpace(model)
	active := sess.Status != core.StatusPaused && sess.Status != core.StatusStopped
	oldAg := m.agents[id]
	oldRt := m.runtimes[id]
	if active {
		delete(m.agents, id)
		delete(m.runtimes, id)
	}
	if err := m.store.SaveSession(sess); err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()

	if !active {
		return nil
	}
	if oldAg != nil {
		_ = oldAg.Stop()
	}
	if oldRt != nil {
		_ = oldRt.Close()
	}

	rt, ag, err := m.newSessionRuntime(id, sess.AgentType, sess.Workspace, sess.Model, sess.ApprovalMode, sess.AgentSessionID)
	if err != nil {
		return err
	}

	m.mu.Lock()
	sess.Status = core.StatusIdle
	sess.LastActiveAt = time.Now().Unix()
	m.runtimes[id] = rt
	m.agents[id] = ag
	if err := m.store.SaveSession(sess); err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()
	_, _ = m.PublishConsoleEvent(&core.ConsoleEvent{
		SessionID: id,
		Type:      "session.control",
		Source:    "system",
		Role:      "system",
		Text:      fmt.Sprintf("Model changed to %s; runtime restarted", sess.Model),
		Metadata: map[string]any{
			"model":             sess.Model,
			"runtime_restarted": true,
			"resume_attempted":  strings.TrimSpace(sess.AgentSessionID) != "",
			"agent_session_id":  sess.AgentSessionID,
		},
	})
	return nil
}

func (m *Manager) GetDefaultModelForAgent(agentType core.AgentType) string {
	return m.defaultModelForAgent(agentType)
}

func (m *Manager) forwardRuntimeEvents(rt runtimepkg.Session) {
	for evt := range rt.Events() {
		log.Printf("[SessionManager] runtime event session=%s type=%s text=%q", evt.SessionID, evt.Type, truncateForSessionLog(evt.Text, 200))
		m.syncRuntimeSessionIdentity(evt.SessionID, rt)
		m.mu.RLock()
		ag := m.agents[evt.SessionID]
		m.mu.RUnlock()
		if ra, ok := ag.(*agent.RuntimeAdapter); ok {
			ra.HandleRuntimeEvent(evt)
		}
		if consoleEvt := consoleEventFromRuntimeEvent(evt); consoleEvt != nil {
			if _, err := m.PublishConsoleEvent(consoleEvt); err != nil {
				log.Printf("[SessionManager] save console event failed session=%s type=%s err=%v", evt.SessionID, evt.Type, err)
			}
		}
		m.publishRuntimeEvent(evt)
		m.applyRuntimeStatus(evt)
		if evt.Type == runtimepkg.EventPermissionRequest {
			m.handleRuntimePermissionRequest(rt, evt)
		}
		switch evt.Type {
		case runtimepkg.EventAssistantText:
			if m.onOutput != nil {
				m.onOutput(evt.SessionID, []byte(evt.Text))
			}
		case runtimepkg.EventAssistantThinking:
			if m.onOutput != nil {
				m.onOutput(evt.SessionID, []byte("[thinking] "+evt.Text))
			}
		case runtimepkg.EventToolUse:
			if m.onOutput != nil {
				m.onOutput(evt.SessionID, []byte(fmt.Sprintf("[tool:%s] %s", evt.ToolName, evt.ToolInput)))
			}
		case runtimepkg.EventToolResult:
			if m.onOutput != nil {
				m.onOutput(evt.SessionID, []byte(fmt.Sprintf("[tool-result:%s] %s", evt.ToolName, evt.ToolResult)))
			}
		case runtimepkg.EventSessionError:
			if evt.Err != nil && m.onCrash != nil {
				m.onCrash(evt.SessionID, evt.Err)
			}
		}
	}
}

func (m *Manager) syncRuntimeSessionIdentity(sessionID string, rt runtimepkg.Session) {
	agentSessionID := strings.TrimSpace(rt.AgentSessionID())
	if agentSessionID == "" {
		return
	}
	m.mu.RLock()
	sess := m.sessions[sessionID]
	m.mu.RUnlock()
	if sess == nil || strings.TrimSpace(sess.AgentSessionID) == agentSessionID {
		return
	}
	sess.AgentSessionID = agentSessionID
	if err := m.store.SaveSession(sess); err != nil {
		log.Printf("[SessionManager] failed to persist agent session id session=%s agent_session_id=%s err=%v", sessionID, agentSessionID, err)
	}
}

func (m *Manager) handleRuntimePermissionRequest(rt runtimepkg.Session, evt runtimepkg.Event) {
	if m.approvalBroker == nil {
		log.Printf("[SessionManager] runtime permission request dropped: approval broker not configured session=%s permission_id=%s", evt.SessionID, evt.PermissionID)
		return
	}

	description := strings.TrimSpace(evt.PermissionText)
	if description == "" {
		description = summarizeRuntimePermissionDescription(evt)
	}
	idempotencyKey := strings.TrimSpace(evt.PermissionID)
	if idempotencyKey == "" {
		idempotencyKey = fmt.Sprintf("runtime:%s:%s:%d", evt.SessionID, evt.ToolName, evt.Timestamp.UnixNano())
	}

	req, err := m.approvalBroker.RequestApproval(hook.ApprovalEvent{
		SessionID:      evt.SessionID,
		Tool:           evt.ToolName,
		Description:    description,
		Severity:       classifyRuntimePermissionSeverity(evt),
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		log.Printf("[SessionManager] failed to create approval from runtime permission request session=%s permission_id=%s err=%v", evt.SessionID, evt.PermissionID, err)
		return
	}
	if m.onApprovalResolved == nil {
		log.Printf("[SessionManager] runtime approval created without resolver session=%s approval=%s", evt.SessionID, req.ID)
		return
	}

	go m.waitForRuntimeApprovalResolution(rt, req, evt.PermissionID)
}

func (m *Manager) waitForRuntimeApprovalResolution(rt runtimepkg.Session, req *core.ApprovalRequest, requestID string) {
	for {
		time.Sleep(200 * time.Millisecond)
		current, err := m.approvalBroker.GetApproval(req.ID)
		if err != nil || current == nil {
			return
		}
		switch current.Status {
		case core.ApprovalPending:
			continue
		case core.ApprovalApproved, core.ApprovalRejected, core.ApprovalExpired:
			approved := current.Status == core.ApprovalApproved
			if err := rt.ResolvePermissionRequest(requestID, approved); err != nil {
				log.Printf("[SessionManager] failed to resolve runtime permission request session=%s approval=%s request_id=%s err=%v", req.SessionID, req.ID, requestID, err)
			}
			if m.onApprovalResolved != nil {
				m.onApprovalResolved(req.SessionID, req.IdempotencyKey, approved)
			}
			return
		default:
			return
		}
	}
}

func summarizeRuntimePermissionDescription(evt runtimepkg.Event) string {
	if strings.TrimSpace(evt.ToolName) == "" {
		return strings.TrimSpace(evt.ToolInput)
	}
	if strings.TrimSpace(evt.ToolInput) == "" {
		return strings.TrimSpace(evt.ToolName)
	}
	return strings.TrimSpace(evt.ToolName) + ": " + strings.TrimSpace(evt.ToolInput)
}

func classifyRuntimePermissionSeverity(evt runtimepkg.Event) core.Severity {
	tool := strings.ToLower(strings.TrimSpace(evt.ToolName))
	input := strings.ToLower(strings.TrimSpace(evt.ToolInput))
	switch {
	case tool == "bash" && (strings.Contains(input, "rm -rf") || strings.Contains(input, "mkfs") || strings.Contains(input, "dd ")):
		return core.SeverityHigh
	case tool == "bash":
		return core.SeverityMedium
	default:
		return core.SeverityMedium
	}
}

func consoleEventFromRuntimeEvent(evt runtimepkg.Event) *core.ConsoleEvent {
	ce := &core.ConsoleEvent{
		SessionID: evt.SessionID,
		Source:    "runtime",
		CreatedAt: evt.Timestamp.Unix(),
		Metadata:  evt.Metadata,
	}
	if ce.CreatedAt == 0 {
		ce.CreatedAt = time.Now().Unix()
	}
	switch evt.Type {
	case runtimepkg.EventAssistantText:
		ce.Type = "assistant.text"
		ce.Role = "assistant"
		ce.Text = evt.Text
	case runtimepkg.EventAssistantThinking:
		ce.Type = "assistant.thinking"
		ce.Role = "assistant"
		ce.Text = evt.Text
	case runtimepkg.EventToolUse:
		ce.Type = "tool.use"
		ce.Role = "tool"
		ce.ToolName = evt.ToolName
		ce.Text = evt.ToolInput
	case runtimepkg.EventToolResult:
		ce.Type = "tool.result"
		ce.Role = "tool"
		ce.ToolName = evt.ToolName
		ce.Text = truncateConsoleText(evt.ToolResult, 64*1024)
		ce.Status = evt.ToolStatus
		if ce.Metadata == nil {
			ce.Metadata = make(map[string]any)
		}
		if evt.ToolExitCode != nil {
			ce.Metadata["exit_code"] = *evt.ToolExitCode
		}
		if evt.ToolSuccess != nil {
			ce.Metadata["success"] = *evt.ToolSuccess
		}
	case runtimepkg.EventPermissionRequest:
		ce.Type = "permission.request"
		ce.Role = "system"
		ce.ToolName = evt.ToolName
		ce.Text = evt.PermissionText
		if ce.Metadata == nil {
			ce.Metadata = make(map[string]any)
		}
		ce.Metadata["permission_id"] = evt.PermissionID
	case runtimepkg.EventPermissionResolved:
		ce.Type = "permission.resolved"
		ce.Role = "system"
		ce.Text = evt.PermissionText
	case runtimepkg.EventSessionDone:
		ce.Type = "session.done"
		ce.Role = "system"
	case runtimepkg.EventSessionError:
		ce.Type = "session.error"
		ce.Role = "system"
		if evt.Err != nil {
			ce.Text = evt.Err.Error()
		}
	default:
		return nil
	}
	return ce
}

func truncateConsoleText(text string, max int) string {
	if max <= 0 || len(text) <= max {
		return text
	}
	return text[:max] + "\n... (truncated)"
}

func truncateForSessionLog(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "...(truncated)"
}

func (m *Manager) applyRuntimeStatus(evt runtimepkg.Event) {
	m.mu.RLock()
	sess := m.sessions[evt.SessionID]
	m.mu.RUnlock()
	if sess == nil {
		return
	}

	var newStatus core.SessionStatus
	changed := true
	switch evt.Type {
	case runtimepkg.EventSessionStarted, runtimepkg.EventSessionReady:
		newStatus = core.StatusIdle
	case runtimepkg.EventAssistantThinking, runtimepkg.EventToolUse, runtimepkg.EventAssistantText, runtimepkg.EventToolResult:
		newStatus = core.StatusWorking
	case runtimepkg.EventPermissionRequest:
		newStatus = core.StatusWaitingApproval
	case runtimepkg.EventSessionDone:
		newStatus = core.StatusIdle
	case runtimepkg.EventSessionError:
		newStatus = core.StatusError
	default:
		changed = false
	}

	if !changed || sess.Status == newStatus {
		return
	}

	sess.Status = newStatus
	if newStatus == core.StatusPaused {
		now := time.Now().Unix()
		sess.PausedAt = &now
	} else if newStatus == core.StatusIdle || newStatus == core.StatusWorking {
		sess.PausedAt = nil
		sess.LastActiveAt = time.Now().Unix()
	}
	_ = m.store.SaveSession(sess)
	if m.onStatusChange != nil {
		go m.onStatusChange(evt.SessionID, newStatus)
	}
}

func (m *Manager) publishRuntimeEvent(evt runtimepkg.Event) {
	m.mu.Lock()
	buf := append(m.eventBufs[evt.SessionID], evt)
	if len(buf) > 128 {
		buf = buf[len(buf)-128:]
	}
	m.eventBufs[evt.SessionID] = buf
	subs := append([]chan runtimepkg.Event(nil), m.eventSubs[evt.SessionID]...)
	m.mu.Unlock()
	for _, sub := range subs {
		if evt.Type == runtimepkg.EventSessionDone || evt.Type == runtimepkg.EventSessionError {
			select {
			case sub <- evt:
			case <-time.After(250 * time.Millisecond):
				log.Printf("[SessionManager] subscriber channel full, dropped event session=%s type=%s", evt.SessionID, evt.Type)
			}
			continue
		}
		// All other events use a short blocking send to avoid silent drops.
		select {
		case sub <- evt:
		case <-time.After(50 * time.Millisecond):
			log.Printf("[SessionManager] subscriber channel full, dropped event session=%s type=%s", evt.SessionID, evt.Type)
		}
	}
}

func generateID() string {
	return fmt.Sprintf("sess-%d", time.Now().UnixNano())
}

func getWorkspacePath(baseDir, name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(baseDir, name)
}

// expandTilde replaces a leading ~/ with the user's home directory.
func expandTilde(path string) string {
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
	}
	return path
}
