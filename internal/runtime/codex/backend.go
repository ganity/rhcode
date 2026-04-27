package codex

import (
	"context"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/runtime"
)

type backend interface {
	Start(ctx context.Context) error
	Send(prompt string) error
	SendWithAttachments(prompt string, attachments []core.Attachment) error
	ResolvePermissionRequest(requestID string, approved bool) error
	Close() error
	Interrupt() error
	Events() <-chan runtime.Event
	SessionID() string
	AgentSessionID() string
	CurrentStatus() core.SessionStatus
}

