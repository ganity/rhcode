package store

import (
	"github.com/user/rhcode/internal/audit"
	"github.com/user/rhcode/internal/core"
)

// Store defines the persistence interface.
type Store interface {
	// Session CRUD
	SaveSession(s *core.Session) error
	GetSession(id string) (*core.Session, error)
	ListSessions() ([]*core.Session, error)
	DeleteSession(id string) error

	// Approval CRUD
	SaveApproval(a *core.ApprovalRequest) error
	GetApproval(id string) (*core.ApprovalRequest, error)
	ListApprovalsByStatus(status core.ApprovalStatus) ([]*core.ApprovalRequest, error)
	GetApprovalByIdempotencyKey(key string) (*core.ApprovalRequest, error)
	DeleteExpiredApprovals() error

	// Event persistence
	SaveEvent(e *core.Event) error
	ListEvents(limit int) ([]*core.Event, error)

	// Audit log
	SaveAudit(entry *audit.Entry) error
	ListAudit(filter audit.AuditFilter) ([]*audit.Entry, error)

	// Schedule CRUD
	SaveSchedule(s *core.Schedule) error
	GetSchedule(id string) (*core.Schedule, error)
	ListSchedules() ([]*core.Schedule, error)
	DeleteSchedule(id string) error
	UpdateScheduleLastRun(id string, lastRun, nextRun int64) error
}
