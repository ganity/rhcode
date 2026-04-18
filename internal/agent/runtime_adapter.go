package agent

import (
	"fmt"
	"strings"
	"sync"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/pty"
	runtimepkg "github.com/user/rhcode/internal/runtime"
)

// RuntimeAdapter adapts a structured runtime.Session to the legacy Agent interface.
// It exists as a compatibility bridge while SessionManager and API/websocket paths
// are migrated from PTY-driven agents to structured runtime sessions.
type RuntimeAdapter struct {
	mu            sync.RWMutex
	runtime       runtimepkg.Session
	sessionID     string
	agentType     core.AgentType
	currentStatus core.SessionStatus
	customHooks   HookScriptsConfig
	hookEndpoint  string
	baseCfg       BaseConfig
}

func NewRuntimeAdapter(rt runtimepkg.Session, cfg BaseConfig) *RuntimeAdapter {
	a := &RuntimeAdapter{
		runtime:       rt,
		sessionID:     cfg.SessionID,
		agentType:     cfg.AgentType,
		currentStatus: core.StatusStarting,
		hookEndpoint:  cfg.HookEndpoint,
		baseCfg:       cfg,
	}
	return a
}

func (a *RuntimeAdapter) Start(workspace string) error {
	return fmt.Errorf("runtime adapter session is already started")
}

func (a *RuntimeAdapter) StartResume(workspace string, agentSessionID string) error {
	return fmt.Errorf("runtime adapter does not support StartResume")
}

func (a *RuntimeAdapter) Stop() error {
	a.mu.Lock()
	a.currentStatus = core.StatusStopped
	a.mu.Unlock()
	return a.runtime.Close()
}

func (a *RuntimeAdapter) SendInput(input string) error {
	a.mu.Lock()
	a.currentStatus = core.StatusWorking
	a.mu.Unlock()
	if a.baseCfg.OnStatusChange != nil {
		go a.baseCfg.OnStatusChange(a.sessionID, core.StatusWorking)
	}
	return a.runtime.Send(strings.TrimRight(input, "\n"))
}

func (a *RuntimeAdapter) ReadOutput() <-chan []byte {
	return nil
}

func (a *RuntimeAdapter) GetStatus() core.SessionStatus {
	return a.runtime.CurrentStatus()
}

func (a *RuntimeAdapter) GetAgentSessionID() string {
	return a.runtime.AgentSessionID()
}

func (a *RuntimeAdapter) BuildResumeCommand(workspace string, sessionID string) []string {
	return nil
}

func (a *RuntimeAdapter) ConfigureHooks(workspace string, hookEndpoint string, approvalMode string) error {
	a.hookEndpoint = hookEndpoint
	return nil
}

func (a *RuntimeAdapter) SetCustomHooks(hooks HookScriptsConfig) {
	a.customHooks = hooks
}

func (a *RuntimeAdapter) IsAlive() bool {
	status := a.runtime.CurrentStatus()
	return status != core.StatusStopped && status != core.StatusError
}

func (a *RuntimeAdapter) Resize(rows, cols uint16) error {
	return nil
}

func (a *RuntimeAdapter) SubscribeOutput(sub *pty.Subscriber) {}

func (a *RuntimeAdapter) UnsubscribeOutput(id string) {}

// Ensure RuntimeAdapter satisfies Agent.
var _ Agent = (*RuntimeAdapter)(nil)
