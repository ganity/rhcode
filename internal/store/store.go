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

	// Console event persistence
	SaveConsoleEvent(e *core.ConsoleEvent) error
	ListConsoleEvents(sessionID string, afterSeq int64, limit int) ([]*core.ConsoleEvent, error)
	NextConsoleSeq(sessionID string) (int64, error)

	// Audit log
	SaveAudit(entry *audit.Entry) error
	ListAudit(filter audit.AuditFilter) ([]*audit.Entry, error)

	// Schedule CRUD
	SaveSchedule(s *core.Schedule) error
	GetSchedule(id string) (*core.Schedule, error)
	ListSchedules() ([]*core.Schedule, error)
	DeleteSchedule(id string) error
	UpdateScheduleLastRun(id string, lastRun, nextRun int64) error

	// Project CRUD
	SaveProject(p *core.Project) error
	GetProject(id string) (*core.Project, error)
	ListProjects() ([]*core.Project, error)
	DeleteProject(id string) error

	// Workspace CRUD
	SaveWorkspace(w *core.Workspace) error
	GetWorkspace(id string) (*core.Workspace, error)
	ListWorkspaces(projectID string) ([]*core.Workspace, error)
	DeleteWorkspace(id string) error

	// Runtime node CRUD
	SaveRuntimeNode(n *core.RuntimeNode) error
	GetRuntimeNode(id string) (*core.RuntimeNode, error)
	ListRuntimeNodes() ([]*core.RuntimeNode, error)
	DeleteRuntimeNode(id string) error

	// Skill CRUD
	SaveSkill(s *core.Skill) error
	GetSkill(id string) (*core.Skill, error)
	ListSkills() ([]*core.Skill, error)
	DeleteSkill(id string) error

	// Task CRUD
	SaveTask(t *core.Task) error
	GetTask(id string) (*core.Task, error)
	ListTasks(projectID string) ([]*core.Task, error)
	DeleteTask(id string) error

	// Session binding CRUD
	SetSessionBinding(platform string, userID string, sessionID string) error
	GetSessionBinding(platform string, userID string) (string, error)
	DeleteSessionBinding(platform string, userID string) error
}
