package agent

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/pty"
)

// Agent defines the interface that all coding agents must implement.
type Agent interface {
	Start(workspace string) error
	// StartResume starts the agent with a resume command, restoring a previous session.
	// If the resume fails, the implementation should fall back to a fresh start.
	StartResume(workspace string, agentSessionID string) error
	Stop() error
	SendInput(input string) error
	ReadOutput() <-chan []byte
	GetStatus() core.SessionStatus
	GetAgentSessionID() string
	BuildResumeCommand(workspace string, sessionID string) []string
	ConfigureHooks(workspace string, hookEndpoint string, approvalMode string) error
	// SetCustomHooks configures custom hook scripts for the agent.
	SetCustomHooks(hooks HookScriptsConfig)
	IsAlive() bool
	Resize(rows, cols uint16) error
	// SubscribeOutput registers a WebSocket subscriber for PTY output fan-out.
	SubscribeOutput(sub *pty.Subscriber)
	// UnsubscribeOutput removes a WebSocket subscriber.
	UnsubscribeOutput(id string)
}

// BaseAgent provides common functionality for all agent implementations.
type BaseAgent struct {
	mu             sync.RWMutex
	sessionID      string
	agentType      core.AgentType
	ptyMgr         *pty.Manager
	proc           *pty.Process
	dispatcher     *pty.OutputDispatcher
	statusDetector *pty.StatusDetector
	statusCh       chan []byte
	sessionIDCh    chan []byte
	eventCh        chan []byte // fan-out channel for Event Engine
	resultCh       chan pty.StatusResult
	currentStatus  core.SessionStatus
	hookEndpoint   string
	agentSessionID string
	idleTimer      *time.Timer
	idleTimeout    time.Duration
	lastActiveAt   time.Time
	zombieTimer    *time.Timer
	zombieTimeout  time.Duration
	// onStatusChange is called when the agent status changes (e.g., idle timeout).
	onStatusChange func(sessionID string, newStatus core.SessionStatus)
	// onProcessExit is called when the agent process exits.
	onProcessExit func(sessionID string, exitErr error)
	// onOutput is called when the agent produces output (for Event Engine persistence).
	onOutput func(sessionID string, data []byte)
	// customHooks holds paths to custom hook scripts.
	customHooks HookScriptsConfig
}

// BaseConfig holds configuration shared across agent types.
type BaseConfig struct {
	SessionID      string
	AgentType      core.AgentType
	PTyMgr         *pty.Manager
	HookEndpoint   string
	IdleTimeout    time.Duration
	ZombieTimeout  time.Duration
	OnStatusChange func(sessionID string, newStatus core.SessionStatus)
	OnProcessExit  func(sessionID string, exitErr error)
	OnOutput       func(sessionID string, data []byte)
}

// NewBaseAgent creates a BaseAgent with common wiring.
func NewBaseAgent(cfg BaseConfig) *BaseAgent {
	agentType := pty.AgentClaudeCode
	if cfg.AgentType == core.AgentCodex {
		agentType = pty.AgentCodex
	}

	ba := &BaseAgent{
		sessionID:      cfg.SessionID,
		agentType:      cfg.AgentType,
		ptyMgr:         cfg.PTyMgr,
		hookEndpoint:   cfg.HookEndpoint,
		currentStatus:  core.StatusStarting,
		idleTimeout:    cfg.IdleTimeout,
		zombieTimeout:  cfg.ZombieTimeout,
		onStatusChange: cfg.OnStatusChange,
		onProcessExit:  cfg.OnProcessExit,
		onOutput:       cfg.OnOutput,
	}

	// Create dispatcher first (no channels yet, will be added when process starts)
	ba.dispatcher = pty.NewOutputDispatcher()

	// Create dedicated channels for status detection and session ID extraction
	// Each gets its own copy of PTY output via the dispatcher fan-out
	ba.resultCh = make(chan pty.StatusResult, 16)

	// Add output channels to the dispatcher — each is an independent fan-out
	statusOutCh := ba.dispatcher.AddOutputChannel(64)
	sessionIDOutCh := ba.dispatcher.AddOutputChannel(64)
	eventOutCh := ba.dispatcher.AddOutputChannel(128)

	ba.statusCh = statusOutCh
	ba.sessionIDCh = sessionIDOutCh
	ba.eventCh = eventOutCh

	// Start status detector
	ba.statusDetector = pty.NewStatusDetector(agentType, ba.statusCh, ba.resultCh)

	// Start status update listener
	go ba.listenStatusUpdates()

	// Start session ID extractor
	go ba.extractSessionIDFromOutput()

	// Start output forwarder to Event Engine
	go ba.forwardOutputToCallback()

	return ba
}

// SetCustomHooks sets custom hook scripts for the agent.
func (ba *BaseAgent) SetCustomHooks(hooks HookScriptsConfig) {
	ba.customHooks = hooks
}

// GetStatus returns the current agent status.
func (ba *BaseAgent) GetStatus() core.SessionStatus {
	ba.mu.RLock()
	defer ba.mu.RUnlock()
	return ba.currentStatus
}

// GetAgentSessionID returns the agent's internal session ID.
func (ba *BaseAgent) GetAgentSessionID() string {
	ba.mu.RLock()
	defer ba.mu.RUnlock()
	return ba.agentSessionID
}

// IsAlive returns whether the agent process is running.
func (ba *BaseAgent) IsAlive() bool {
	if ba.proc == nil {
		return false
	}
	return ba.proc.IsAlive()
}

// SendInput writes user input to the agent's stdin.
func (ba *BaseAgent) SendInput(input string) error {
	if ba.proc == nil {
		return fmt.Errorf("agent process not started")
	}
	err := ba.proc.WriteInput([]byte(input))
	if err != nil {
		return err
	}

	ba.mu.Lock()
	ba.lastActiveAt = time.Now()
	ba.resetIdleTimer()
	ba.mu.Unlock()

	return nil
}

// ReadOutput returns the output channel from the dispatcher's subscribers.
// Callers should use the dispatcher's Broadcast/Subscribe mechanism directly
// for WebSocket fan-out. This method provides the raw PTY output channel.
func (ba *BaseAgent) ReadOutput() <-chan []byte {
	if ba.proc == nil {
		return nil
	}
	return ba.proc.StdoutCh
}

// Stop terminates the agent process.
func (ba *BaseAgent) Stop() error {
	if ba.proc == nil {
		return nil
	}

	ba.dispatcher.Stop()
	ba.stopIdleTimer()
	ba.mu.Lock()
	ba.stopZombieTimer()
	ba.mu.Unlock()

	err := ba.ptyMgr.Kill(ba.sessionID)
	ba.proc = nil

	ba.mu.Lock()
	ba.currentStatus = core.StatusStopped
	ba.mu.Unlock()

	return err
}

// StartResume provides a default implementation that falls back to a fresh start.
// Agent-specific adapters override this to use --resume flags.
func (ba *BaseAgent) StartResume(workspace string, agentSessionID string) error {
	// Default: no resume support, start fresh
	return nil
}

// Resize changes the terminal dimensions.
func (ba *BaseAgent) Resize(rows, cols uint16) error {
	if ba.proc == nil {
		return fmt.Errorf("agent process not started")
	}
	return ba.proc.Resize(rows, cols)
}

// SetAgentSessionID stores the agent's session ID (extracted from output or hooks).
func (ba *BaseAgent) SetAgentSessionID(id string) {
	ba.mu.Lock()
	defer ba.mu.Unlock()
	ba.agentSessionID = id
}

// setStatus updates the current status and notifies the callback.
func (ba *BaseAgent) setStatus(status core.SessionStatus) {
	ba.mu.Lock()
	oldStatus := ba.currentStatus
	ba.currentStatus = status
	callback := ba.onStatusChange
	sid := ba.sessionID
	ba.mu.Unlock()

	if oldStatus != status && callback != nil {
		go callback(sid, status)
	}
}

// startProcess creates and starts the PTY process.
func (ba *BaseAgent) startProcess(cmdStr string, args []string, workspace string, env []string) error {
	log.Printf("[Agent] starting session=%s agent=%s cmd=%s args=%v workspace=%s", ba.sessionID, ba.agentType, cmdStr, args, workspace)
	proc, err := ba.ptyMgr.Create(ba.sessionID, cmdStr, args, workspace, env)
	if err != nil {
		return fmt.Errorf("failed to start agent process: %w", err)
	}

	ba.proc = proc

	// Single goroutine reads from PTY StdoutCh and fans out via dispatcher.
	// This is the ONLY consumer of proc.StdoutCh to avoid data races.
	go func() {
		for data := range proc.StdoutCh {
			ba.dispatcher.Broadcast(data)
		}
	}()

	// Watch for process exit
	go func() {
		exitErr := <-proc.DoneCh
		log.Printf("[Agent] process exited session=%s agent=%s err=%v", ba.sessionID, ba.agentType, exitErr)
		if ba.onProcessExit != nil {
			ba.onProcessExit(ba.sessionID, exitErr)
		}
	}()

	ba.mu.Lock()
	ba.currentStatus = core.StatusIdle
	ba.lastActiveAt = time.Now()
	ba.resetIdleTimer()
	ba.mu.Unlock()

	return nil
}

// extractSessionIDFromOutput watches the status channel (which receives
// a copy of all PTY output via the dispatcher) for an agent session ID.
// This runs as part of the dispatcher fan-out, NOT directly from StdoutCh.
func (ba *BaseAgent) extractSessionIDFromOutput() {
	timeout := time.After(60 * time.Second)
	buf := make([]byte, 0, 4096)

	for {
		select {
		case <-timeout:
			return
		case data, ok := <-ba.sessionIDCh:
			if !ok {
				return
			}
			if ba.GetAgentSessionID() != "" {
				return
			}
			buf = append(buf, data...)
			if len(buf) > 4096 {
				buf = buf[len(buf)-2048:]
			}
			if id := ExtractSessionID(ba.agentTypePty(), string(buf)); id != "" {
				ba.SetAgentSessionID(id)
				return
			}
		}
	}
}

// agentTypePty returns the pty.AgentType for this agent.
func (ba *BaseAgent) agentTypePty() pty.AgentType {
	if ba.agentType == core.AgentCodex {
		return pty.AgentCodex
	}
	return pty.AgentClaudeCode
}

// forwardOutputToCallback reads from the event fan-out channel and calls
// the onOutput callback for each chunk, allowing the Event Engine to
// persist agent output. Also resets the zombie timer on each output.
func (ba *BaseAgent) forwardOutputToCallback() {
	if ba.onOutput == nil {
		// Drain the channel to prevent blocking the dispatcher
		for range ba.eventCh {
			ba.mu.Lock()
			if ba.currentStatus == core.StatusWorking {
				ba.resetZombieTimer()
			}
			ba.mu.Unlock()
		}
		return
	}
	for data := range ba.eventCh {
		ba.onOutput(ba.sessionID, data)
		// Reset zombie timer on output activity
		ba.mu.Lock()
		if ba.currentStatus == core.StatusWorking {
			ba.resetZombieTimer()
		}
		ba.mu.Unlock()
	}
}

// SubscribeOutput registers a subscriber for PTY output fan-out.
func (ba *BaseAgent) SubscribeOutput(sub *pty.Subscriber) {
	if ba.dispatcher != nil {
		ba.dispatcher.Subscribe(sub)
	}
}

// UnsubscribeOutput removes a subscriber.
func (ba *BaseAgent) UnsubscribeOutput(id string) {
	if ba.dispatcher != nil {
		ba.dispatcher.Unsubscribe(id)
	}
}

// listenStatusUpdates processes status detection results.
func (ba *BaseAgent) listenStatusUpdates() {
	for result := range ba.resultCh {
		var newStatus core.SessionStatus
		switch result.Status {
		case pty.StatusIdle:
			newStatus = core.StatusIdle
		case pty.StatusThinking, pty.StatusExecuting:
			newStatus = core.StatusWorking
		case pty.StatusWaiting:
			newStatus = core.StatusWaitingApproval
		case pty.StatusDone:
			newStatus = core.StatusIdle
		case pty.StatusError:
			newStatus = core.StatusError
		default:
			continue
		}
		ba.setStatus(newStatus)

		ba.mu.Lock()
		ba.lastActiveAt = time.Now()
		ba.resetIdleTimer()
		// Manage zombie timer based on new status
		if newStatus == core.StatusWorking {
			ba.resetZombieTimer()
		} else {
			ba.stopZombieTimer()
		}
		ba.mu.Unlock()
	}
}

// resetIdleTimer resets the idle timeout timer.
func (ba *BaseAgent) resetIdleTimer() {
	if ba.idleTimeout <= 0 {
		return
	}
	if ba.idleTimer != nil {
		ba.idleTimer.Stop()
	}
	ba.idleTimer = time.AfterFunc(ba.idleTimeout, func() {
		ba.setStatus(core.StatusPaused)
	})
}

// stopIdleTimer stops the idle timeout timer.
func (ba *BaseAgent) stopIdleTimer() {
	if ba.idleTimer != nil {
		ba.idleTimer.Stop()
	}
}

// resetZombieTimer resets the zombie detection timer.
// When the agent is in "working" status and produces no output for zombieTimeout,
// it is considered stuck (zombie). The timer fires and kills the process.
// Must be called with ba.mu held.
func (ba *BaseAgent) resetZombieTimer() {
	if ba.zombieTimeout <= 0 {
		return
	}
	if ba.zombieTimer != nil {
		ba.zombieTimer.Stop()
	}
	ba.zombieTimer = time.AfterFunc(ba.zombieTimeout, func() {
		log.Printf("[Agent] Zombie detected for session %s: no output for %v while working", ba.sessionID, ba.zombieTimeout)
		ba.setStatus(core.StatusError)
		if ba.proc != nil {
			ba.ptyMgr.Kill(ba.sessionID)
		}
		if ba.onProcessExit != nil {
			ba.onProcessExit(ba.sessionID, fmt.Errorf("agent zombie: no output for %v", ba.zombieTimeout))
		}
	})
}

// stopZombieTimer stops the zombie detection timer.
// Must be called with ba.mu held.
func (ba *BaseAgent) stopZombieTimer() {
	if ba.zombieTimer != nil {
		ba.zombieTimer.Stop()
	}
}

// HookScriptsConfig holds paths to custom hook scripts.
type HookScriptsConfig struct {
	PreToolUse   string
	PostToolUse  string
	Notification string
}

// writeHookConfig writes Claude Code hook configuration to the workspace.
func writeClaudeHookConfig(workspace string, hookEndpoint string, customHooks HookScriptsConfig) error {
	claudeDir := filepath.Join(workspace, ".claude")
	if err := os.MkdirAll(claudeDir, 0755); err != nil {
		return fmt.Errorf("failed to create .claude directory: %w", err)
	}

	settingsPath := filepath.Join(claudeDir, "settings.json")

	// Read existing settings if present
	settings := make(map[string]interface{})
	if data, err := os.ReadFile(settingsPath); err == nil {
		json.Unmarshal(data, &settings)
	}

	// Set hooks — the curl command passes session_id as a query parameter
	// so the hook handler can correlate the event with the right session.
	preToolUseURL := fmt.Sprintf("%s/pre-tool-use", hookEndpoint)
	notificationURL := fmt.Sprintf("%s/notification", hookEndpoint)

	preToolUseHooks := []map[string]interface{}{
		{
			"matcher": "Bash|Write|Edit|MultiEdit|Delete",
			"command": fmt.Sprintf("curl -s -X POST '%s?session_id=$RHCODE_SESSION_ID' -d \"$CLAUDE_TOOL_INPUT\"", preToolUseURL),
		},
	}
	// Append custom PreToolUse hook if configured
	if customHooks.PreToolUse != "" {
		preToolUseHooks = append(preToolUseHooks, map[string]interface{}{
			"command": customHooks.PreToolUse,
		})
	}

	notificationHooks := []map[string]interface{}{
		{
			"command": fmt.Sprintf("curl -s -X POST '%s?session_id=$RHCODE_SESSION_ID' -d \"$CLAUDE_NOTIFICATION\"", notificationURL),
		},
	}
	// Append custom Notification hook if configured
	if customHooks.Notification != "" {
		notificationHooks = append(notificationHooks, map[string]interface{}{
			"command": customHooks.Notification,
		})
	}

	hooksMap := map[string]interface{}{
		"hooks": map[string]interface{}{
			"PreToolUse":   preToolUseHooks,
			"Notification": notificationHooks,
		},
	}

	// Append custom PostToolUse hook if configured
	if customHooks.PostToolUse != "" {
		hooksMap["hooks"].(map[string]interface{})["PostToolUse"] = []map[string]interface{}{
			{
				"command": customHooks.PostToolUse,
			},
		}
	}

	for k, v := range hooksMap {
		settings[k] = v
	}

	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal settings: %w", err)
	}

	return os.WriteFile(settingsPath, data, 0644)
}
