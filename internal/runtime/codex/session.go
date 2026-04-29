package codex

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/runtime"
)

// Session is the public Codex runtime facade. Phase 1 keeps the existing
// exec-json implementation behind a backend interface so app-server can be
// introduced later without changing callers.
type Session struct {
	backend backend
}

type Config struct {
	Backend             string
	AppServerURL        string
	CodexHome           string
	AppServerWorkspaces []string
}

func New(workDir, model, sessionID string, yoloMode bool, cfg Config, resumeID ...string) *Session {
	backendName := strings.ToLower(strings.TrimSpace(cfg.Backend))
	if shouldUseAppServerForWorkspace(workDir, cfg) {
		backendName = "app_server"
	}
	if backendName == "" {
		backendName = "app_server"
	}
	var b backend
	switch backendName {
	case "app_server", "app-server", "appserver":
		b = newAppServerBackend(workDir, model, sessionID, yoloMode, cfg, resumeID...)
	default:
		b = newExecBackendSession(workDir, model, sessionID, yoloMode, resumeID...)
	}
	return &Session{
		backend: b,
	}
}

func (s *Session) Start(ctx context.Context) error {
	return s.backend.Start(ctx)
}

func (s *Session) Send(prompt string) error {
	return s.backend.Send(prompt)
}

func (s *Session) SendWithAttachments(prompt string, attachments []core.Attachment) error {
	return s.backend.SendWithAttachments(prompt, attachments)
}

func (s *Session) ResolvePermissionRequest(requestID string, approved bool) error {
	return s.backend.ResolvePermissionRequest(requestID, approved)
}

func (s *Session) Close() error {
	return s.backend.Close()
}

func (s *Session) Interrupt() error {
	return s.backend.Interrupt()
}

func (s *Session) Events() <-chan runtime.Event {
	return s.backend.Events()
}

func (s *Session) SessionID() string {
	return s.backend.SessionID()
}

func (s *Session) AgentSessionID() string {
	return s.backend.AgentSessionID()
}

func (s *Session) CurrentStatus() core.SessionStatus {
	return s.backend.CurrentStatus()
}

func (s *Session) BackendName() string {
	switch s.backend.(type) {
	case *appServerBackend:
		return "app_server"
	case *execBackendSession:
		return "exec_json"
	default:
		return ""
	}
}

func (s *Session) ContextUsage() map[string]any {
	if b, ok := s.backend.(*appServerBackend); ok {
		return b.ContextUsage()
	}
	return nil
}

func (s *Session) RateLimits() map[string]any {
	if b, ok := s.backend.(*appServerBackend); ok {
		return b.RateLimits()
	}
	return nil
}

// exec returns the concrete exec backend when the session is using the legacy
// exec-json implementation. This keeps package-internal tests stable while the
// runtime is migrated to a backend abstraction.
func (s *Session) exec() *execBackendSession {
	b, _ := s.backend.(*execBackendSession)
	return b
}

func (s *Session) buildExecArgs(imagePaths []string) []string {
	if b := s.exec(); b != nil {
		return b.buildExecArgs(imagePaths)
	}
	return nil
}

func (s *Session) handleEvent(raw map[string]any) {
	if b := s.exec(); b != nil {
		b.handleEvent(raw)
	}
}

func (s *Session) setStatus(status core.SessionStatus) {
	if b := s.exec(); b != nil {
		b.setStatus(status)
	}
}

func cloneAnyMap(src map[string]any) map[string]any {
	if len(src) == 0 {
		return nil
	}
	data, err := json.Marshal(src)
	if err != nil {
		dst := make(map[string]any, len(src))
		for k, v := range src {
			dst[k] = v
		}
		return dst
	}
	var dst map[string]any
	if err := json.Unmarshal(data, &dst); err != nil {
		dst = make(map[string]any, len(src))
		for k, v := range src {
			dst[k] = v
		}
	}
	return dst
}

func shouldUseAppServerForWorkspace(workDir string, cfg Config) bool {
	if len(cfg.AppServerWorkspaces) == 0 {
		return false
	}
	normalizedWorkDir := strings.TrimSpace(workDir)
	for _, workspace := range cfg.AppServerWorkspaces {
		if strings.TrimSpace(workspace) == normalizedWorkDir {
			return true
		}
	}
	return false
}
