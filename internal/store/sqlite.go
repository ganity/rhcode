package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/user/rhcode/internal/audit"
	"github.com/user/rhcode/internal/core"

	_ "github.com/mattn/go-sqlite3"
)

// SQLiteStore implements Store using SQLite.
type SQLiteStore struct {
	db *sql.DB
}

// NewSQLiteStore creates a new SQLite store at the given path.
func NewSQLiteStore(dbPath string) (*SQLiteStore, error) {
	db, err := sql.Open("sqlite3", dbPath+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	s := &SQLiteStore{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to migrate database: %w", err)
	}

	return s, nil
}

// Close closes the database connection.
func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

// migrate creates the database tables.
func (s *SQLiteStore) migrate() error {
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			agent_type TEXT NOT NULL,
			workspace TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'starting',
			agent_session_id TEXT DEFAULT '',
			approval_mode TEXT DEFAULT '',
			created_at INTEGER NOT NULL,
			last_active_at INTEGER NOT NULL,
			paused_at INTEGER DEFAULT NULL
		);

		CREATE TABLE IF NOT EXISTS approvals (
			id TEXT PRIMARY KEY,
			session_id TEXT NOT NULL,
			agent_type TEXT NOT NULL,
			tool TEXT NOT NULL,
			description TEXT DEFAULT '',
			severity TEXT NOT NULL DEFAULT 'medium',
			status TEXT NOT NULL DEFAULT 'pending',
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL,
			resolved_at INTEGER DEFAULT NULL,
			resolved_via TEXT DEFAULT '',
			idempotency_key TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (session_id) REFERENCES sessions(id)
		);

		CREATE TABLE IF NOT EXISTS events (
			id TEXT PRIMARY KEY,
			type TEXT NOT NULL,
			session_id TEXT NOT NULL DEFAULT '',
			data TEXT DEFAULT '',
			timestamp INTEGER NOT NULL
		);

		CREATE INDEX IF NOT EXISTS idx_sessions_status ON sessions(status);
		CREATE INDEX IF NOT EXISTS idx_approvals_session_id ON approvals(session_id);
		CREATE INDEX IF NOT EXISTS idx_approvals_status ON approvals(status);
		CREATE INDEX IF NOT EXISTS idx_approvals_idempotency_key ON approvals(idempotency_key);
		CREATE INDEX IF NOT EXISTS idx_events_type ON events(type);
		CREATE INDEX IF NOT EXISTS idx_events_session_id ON events(session_id);
		CREATE INDEX IF NOT EXISTS idx_events_timestamp ON events(timestamp);

		CREATE TABLE IF NOT EXISTS audit_log (
			id TEXT PRIMARY KEY,
			action TEXT NOT NULL,
			session_id TEXT NOT NULL DEFAULT '',
			actor TEXT NOT NULL DEFAULT '',
			detail TEXT DEFAULT '',
			metadata TEXT DEFAULT '',
			timestamp INTEGER NOT NULL
		);

		CREATE INDEX IF NOT EXISTS idx_audit_action ON audit_log(action);
		CREATE INDEX IF NOT EXISTS idx_audit_session_id ON audit_log(session_id);
		CREATE INDEX IF NOT EXISTS idx_audit_timestamp ON audit_log(timestamp);

		CREATE TABLE IF NOT EXISTS schedules (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			cron_expr TEXT NOT NULL,
			agent_type TEXT NOT NULL,
			workspace TEXT NOT NULL,
			prompt TEXT DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			last_run_at INTEGER DEFAULT NULL,
			next_run_at INTEGER DEFAULT NULL,
			created_at INTEGER NOT NULL
		);

		CREATE INDEX IF NOT EXISTS idx_schedules_enabled ON schedules(enabled);
	`)
	return err
}

// SaveSession inserts or updates a session.
func (s *SQLiteStore) SaveSession(session *core.Session) error {
	_, err := s.db.Exec(`
		INSERT INTO sessions (id, name, agent_type, workspace, status, agent_session_id, approval_mode, created_at, last_active_at, paused_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			agent_type = excluded.agent_type,
			workspace = excluded.workspace,
			status = excluded.status,
			agent_session_id = excluded.agent_session_id,
			approval_mode = excluded.approval_mode,
			last_active_at = excluded.last_active_at,
			paused_at = excluded.paused_at
	`, session.ID, session.Name, session.AgentType, session.Workspace,
		session.Status, session.AgentSessionID, session.ApprovalMode,
		session.CreatedAt, session.LastActiveAt, session.PausedAt)
	return err
}

// GetSession retrieves a session by ID.
func (s *SQLiteStore) GetSession(id string) (*core.Session, error) {
	row := s.db.QueryRow(`
		SELECT id, name, agent_type, workspace, status, agent_session_id, approval_mode,
		       created_at, last_active_at, paused_at
		FROM sessions WHERE id = ?
	`, id)

	var session core.Session
	var pausedAt sql.NullInt64
	var agentSessionID sql.NullString
	var approvalMode sql.NullString

	err := row.Scan(&session.ID, &session.Name, &session.AgentType,
		&session.Workspace, &session.Status, &agentSessionID, &approvalMode,
		&session.CreatedAt, &session.LastActiveAt, &pausedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	if agentSessionID.Valid {
		session.AgentSessionID = agentSessionID.String
	}
	if approvalMode.Valid {
		session.ApprovalMode = approvalMode.String
	}
	if pausedAt.Valid {
		session.PausedAt = &pausedAt.Int64
	}

	return &session, nil
}

// ListSessions returns all sessions.
func (s *SQLiteStore) ListSessions() ([]*core.Session, error) {
	rows, err := s.db.Query(`
		SELECT id, name, agent_type, workspace, status, agent_session_id, approval_mode,
		       created_at, last_active_at, paused_at
		FROM sessions ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sessions []*core.Session
	for rows.Next() {
		var session core.Session
		var pausedAt sql.NullInt64
		var agentSessionID sql.NullString
		var approvalMode sql.NullString

		err := rows.Scan(&session.ID, &session.Name, &session.AgentType,
			&session.Workspace, &session.Status, &agentSessionID, &approvalMode,
			&session.CreatedAt, &session.LastActiveAt, &pausedAt)
		if err != nil {
			return nil, err
		}

		if agentSessionID.Valid {
			session.AgentSessionID = agentSessionID.String
		}
		if approvalMode.Valid {
			session.ApprovalMode = approvalMode.String
		}
		if pausedAt.Valid {
			session.PausedAt = &pausedAt.Int64
		}

		sessions = append(sessions, &session)
	}

	return sessions, rows.Err()
}

// DeleteSession removes a session by ID.
func (s *SQLiteStore) DeleteSession(id string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE id = ?`, id)
	return err
}

// SaveApproval inserts or updates an approval request.
func (s *SQLiteStore) SaveApproval(req *core.ApprovalRequest) error {
	_, err := s.db.Exec(`
		INSERT INTO approvals (id, session_id, agent_type, tool, description, severity,
		                       status, created_at, expires_at, resolved_at, resolved_via, idempotency_key)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			status = excluded.status,
			resolved_at = excluded.resolved_at,
			resolved_via = excluded.resolved_via
	`, req.ID, req.SessionID, req.AgentType, req.Tool, req.Description,
		req.Severity, req.Status, req.CreatedAt, req.ExpiresAt,
		req.ResolvedAt, req.ResolvedVia, req.IdempotencyKey)
	return err
}

// GetApproval retrieves an approval request by ID.
func (s *SQLiteStore) GetApproval(id string) (*core.ApprovalRequest, error) {
	row := s.db.QueryRow(`
		SELECT id, session_id, agent_type, tool, description, severity,
		       status, created_at, expires_at, resolved_at, resolved_via, idempotency_key
		FROM approvals WHERE id = ?
	`, id)

	var req core.ApprovalRequest
	var resolvedAt sql.NullInt64
	var resolvedVia sql.NullString

	err := row.Scan(&req.ID, &req.SessionID, &req.AgentType, &req.Tool,
		&req.Description, &req.Severity, &req.Status,
		&req.CreatedAt, &req.ExpiresAt, &resolvedAt, &resolvedVia,
		&req.IdempotencyKey)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	if resolvedAt.Valid {
		req.ResolvedAt = &resolvedAt.Int64
	}
	if resolvedVia.Valid {
		req.ResolvedVia = resolvedVia.String
	}

	return &req, nil
}

// ListApprovalsByStatus returns approval requests with the given status.
func (s *SQLiteStore) ListApprovalsByStatus(status core.ApprovalStatus) ([]*core.ApprovalRequest, error) {
	rows, err := s.db.Query(`
		SELECT id, session_id, agent_type, tool, description, severity,
		       status, created_at, expires_at, resolved_at, resolved_via, idempotency_key
		FROM approvals WHERE status = ? ORDER BY created_at DESC
	`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var approvals []*core.ApprovalRequest
	for rows.Next() {
		var req core.ApprovalRequest
		var resolvedAt sql.NullInt64
		var resolvedVia sql.NullString

		err := rows.Scan(&req.ID, &req.SessionID, &req.AgentType, &req.Tool,
			&req.Description, &req.Severity, &req.Status,
			&req.CreatedAt, &req.ExpiresAt, &resolvedAt, &resolvedVia,
			&req.IdempotencyKey)
		if err != nil {
			return nil, err
		}

		if resolvedAt.Valid {
			req.ResolvedAt = &resolvedAt.Int64
		}
		if resolvedVia.Valid {
			req.ResolvedVia = resolvedVia.String
		}

		approvals = append(approvals, &req)
	}

	return approvals, rows.Err()
}

// GetApprovalByIdempotencyKey finds an approval by its idempotency key.
func (s *SQLiteStore) GetApprovalByIdempotencyKey(key string) (*core.ApprovalRequest, error) {
	row := s.db.QueryRow(`
		SELECT id, session_id, agent_type, tool, description, severity,
		       status, created_at, expires_at, resolved_at, resolved_via, idempotency_key
		FROM approvals WHERE idempotency_key = ?
	`, key)

	var req core.ApprovalRequest
	var resolvedAt sql.NullInt64
	var resolvedVia sql.NullString

	err := row.Scan(&req.ID, &req.SessionID, &req.AgentType, &req.Tool,
		&req.Description, &req.Severity, &req.Status,
		&req.CreatedAt, &req.ExpiresAt, &resolvedAt, &resolvedVia,
		&req.IdempotencyKey)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	if resolvedAt.Valid {
		req.ResolvedAt = &resolvedAt.Int64
	}
	if resolvedVia.Valid {
		req.ResolvedVia = resolvedVia.String
	}

	return &req, nil
}

// DeleteExpiredApprovals removes expired approval requests.
func (s *SQLiteStore) DeleteExpiredApprovals() error {
	now := time.Now().Unix()
	_, err := s.db.Exec(`DELETE FROM approvals WHERE expires_at > 0 AND expires_at < ? AND status = 'pending'`, now)
	return err
}

// SaveEvent persists an event to the database.
func (s *SQLiteStore) SaveEvent(e *core.Event) error {
	data, err := json.Marshal(e.Data)
	if err != nil {
		data = []byte("{}")
	}
	_, err = s.db.Exec(`
		INSERT INTO events (id, type, session_id, data, timestamp)
		VALUES (?, ?, ?, ?, ?)
	`, e.ID, string(e.Type), e.SessionID, string(data), e.Timestamp)
	return err
}

// ListEvents returns the most recent events, up to the given limit.
func (s *SQLiteStore) ListEvents(limit int) ([]*core.Event, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.Query(`
		SELECT id, type, session_id, data, timestamp
		FROM events ORDER BY timestamp DESC LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []*core.Event
	for rows.Next() {
		var e core.Event
		var dataStr string
		if err := rows.Scan(&e.ID, &e.Type, &e.SessionID, &dataStr, &e.Timestamp); err != nil {
			return nil, err
		}
		var data any
		if json.Unmarshal([]byte(dataStr), &data) == nil {
			e.Data = data
		}
		events = append(events, &e)
	}
	return events, rows.Err()
}

// SaveAudit persists an audit entry to the database.
func (s *SQLiteStore) SaveAudit(entry *audit.Entry) error {
	_, err := s.db.Exec(`
		INSERT INTO audit_log (id, action, session_id, actor, detail, metadata, timestamp)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, entry.ID, string(entry.Action), entry.SessionID, entry.Actor,
		entry.Detail, entry.Metadata, entry.Timestamp)
	return err
}

// ListAudit retrieves audit entries matching the given filter.
func (s *SQLiteStore) ListAudit(filter audit.AuditFilter) ([]*audit.Entry, error) {
	var conditions []string
	var args []interface{}

	if filter.SessionID != "" {
		conditions = append(conditions, "session_id = ?")
		args = append(args, filter.SessionID)
	}
	if filter.Action != "" {
		conditions = append(conditions, "action = ?")
		args = append(args, string(filter.Action))
	}
	if filter.Actor != "" {
		conditions = append(conditions, "actor = ?")
		args = append(args, filter.Actor)
	}

	query := "SELECT id, action, session_id, actor, detail, metadata, timestamp FROM audit_log"
	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += " ORDER BY timestamp DESC LIMIT ? OFFSET ?"
	args = append(args, filter.Limit, filter.Offset)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []*audit.Entry
	for rows.Next() {
		var e audit.Entry
		if err := rows.Scan(&e.ID, &e.Action, &e.SessionID, &e.Actor,
			&e.Detail, &e.Metadata, &e.Timestamp); err != nil {
			return nil, err
		}
		entries = append(entries, &e)
	}
	return entries, rows.Err()
}

// SaveSchedule inserts or updates a schedule.
func (s *SQLiteStore) SaveSchedule(schedule *core.Schedule) error {
	enabled := 0
	if schedule.Enabled {
		enabled = 1
	}
	_, err := s.db.Exec(`
		INSERT INTO schedules (id, name, cron_expr, agent_type, workspace, prompt, enabled, last_run_at, next_run_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			cron_expr = excluded.cron_expr,
			agent_type = excluded.agent_type,
			workspace = excluded.workspace,
			prompt = excluded.prompt,
			enabled = excluded.enabled,
			last_run_at = excluded.last_run_at,
			next_run_at = excluded.next_run_at
	`, schedule.ID, schedule.Name, schedule.CronExpr, schedule.AgentType,
		schedule.Workspace, schedule.Prompt, enabled,
		schedule.LastRunAt, schedule.NextRunAt, schedule.CreatedAt)
	return err
}

// GetSchedule retrieves a schedule by ID.
func (s *SQLiteStore) GetSchedule(id string) (*core.Schedule, error) {
	row := s.db.QueryRow(`
		SELECT id, name, cron_expr, agent_type, workspace, prompt, enabled, last_run_at, next_run_at, created_at
		FROM schedules WHERE id = ?
	`, id)

	var sched core.Schedule
	var enabled int
	var lastRunAt, nextRunAt sql.NullInt64

	err := row.Scan(&sched.ID, &sched.Name, &sched.CronExpr, &sched.AgentType,
		&sched.Workspace, &sched.Prompt, &enabled, &lastRunAt, &nextRunAt, &sched.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	sched.Enabled = enabled == 1
	if lastRunAt.Valid {
		sched.LastRunAt = &lastRunAt.Int64
	}
	if nextRunAt.Valid {
		sched.NextRunAt = &nextRunAt.Int64
	}

	return &sched, nil
}

// ListSchedules returns all schedules.
func (s *SQLiteStore) ListSchedules() ([]*core.Schedule, error) {
	rows, err := s.db.Query(`
		SELECT id, name, cron_expr, agent_type, workspace, prompt, enabled, last_run_at, next_run_at, created_at
		FROM schedules ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var schedules []*core.Schedule
	for rows.Next() {
		var sched core.Schedule
		var enabled int
		var lastRunAt, nextRunAt sql.NullInt64

		err := rows.Scan(&sched.ID, &sched.Name, &sched.CronExpr, &sched.AgentType,
			&sched.Workspace, &sched.Prompt, &enabled, &lastRunAt, &nextRunAt, &sched.CreatedAt)
		if err != nil {
			return nil, err
		}

		sched.Enabled = enabled == 1
		if lastRunAt.Valid {
			sched.LastRunAt = &lastRunAt.Int64
		}
		if nextRunAt.Valid {
			sched.NextRunAt = &nextRunAt.Int64
		}

		schedules = append(schedules, &sched)
	}
	return schedules, rows.Err()
}

// DeleteSchedule removes a schedule by ID.
func (s *SQLiteStore) DeleteSchedule(id string) error {
	_, err := s.db.Exec(`DELETE FROM schedules WHERE id = ?`, id)
	return err
}

// UpdateScheduleLastRun updates the last_run_at and next_run_at for a schedule.
func (s *SQLiteStore) UpdateScheduleLastRun(id string, lastRun, nextRun int64) error {
	_, err := s.db.Exec(`
		UPDATE schedules SET last_run_at = ?, next_run_at = ? WHERE id = ?
	`, lastRun, nextRun, id)
	return err
}
