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
// It bridges runtime events to the PTY dispatcher system so that WebSocket
// subscribers (terminal I/O) receive formatted output.
type RuntimeAdapter struct {
	mu            sync.RWMutex
	runtime       runtimepkg.Session
	sessionID     string
	agentType     core.AgentType
	currentStatus core.SessionStatus
	customHooks   HookScriptsConfig
	hookEndpoint  string
	baseCfg       BaseConfig
	dispatcher    *pty.OutputDispatcher
}

func NewRuntimeAdapter(rt runtimepkg.Session, cfg BaseConfig) *RuntimeAdapter {
	a := &RuntimeAdapter{
		runtime:       rt,
		sessionID:     cfg.SessionID,
		agentType:     cfg.AgentType,
		currentStatus: core.StatusStarting,
		hookEndpoint:  cfg.HookEndpoint,
		baseCfg:       cfg,
		dispatcher:    pty.NewOutputDispatcher(),
	}
	// Start bridging runtime events to the dispatcher
	go a.bridgeEvents()
	return a
}

// bridgeEvents reads structured runtime events and converts them to
// formatted text output that gets broadcast to PTY subscribers (WebSocket).
func (a *RuntimeAdapter) bridgeEvents() {
	for evt := range a.runtime.Events() {
		var output string
		switch evt.Type {
		case runtimepkg.EventAssistantText:
			output = evt.Text
		case runtimepkg.EventAssistantThinking:
			output = "[thinking] " + evt.Text
		case runtimepkg.EventToolUse:
			output = fmt.Sprintf("[tool:%s] %s", evt.ToolName, evt.ToolInput)
		case runtimepkg.EventToolResult:
			status := ""
			if evt.ToolSuccess != nil {
				if *evt.ToolSuccess {
					status = " ✓"
				} else {
					status = " ✗"
				}
			}
			output = fmt.Sprintf("[tool-result:%s]%s %s", evt.ToolName, status, evt.ToolResult)
		case runtimepkg.EventPermissionRequest:
			output = fmt.Sprintf("[permission] %s", evt.PermissionText)
		case runtimepkg.EventSessionDone:
			output = "[session done]"
		case runtimepkg.EventSessionError:
			if evt.Err != nil {
				output = fmt.Sprintf("[error] %s", evt.Err.Error())
			}
		}
		if output != "" {
			a.dispatcher.Broadcast([]byte(output + "\n"))
		}
	}
	a.dispatcher.Stop()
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

func (a *RuntimeAdapter) SubscribeOutput(sub *pty.Subscriber) {
	a.dispatcher.Subscribe(sub)
}

func (a *RuntimeAdapter) UnsubscribeOutput(id string) {
	a.dispatcher.Unsubscribe(id)
}

// Ensure RuntimeAdapter satisfies Agent.
var _ Agent = (*RuntimeAdapter)(nil)
