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
			model TEXT DEFAULT '',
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

		CREATE TABLE IF NOT EXISTS session_console_events (
			id TEXT PRIMARY KEY,
			session_id TEXT NOT NULL,
			seq INTEGER NOT NULL,
			type TEXT NOT NULL,
			source TEXT NOT NULL DEFAULT '',
			role TEXT DEFAULT '',
			text TEXT DEFAULT '',
			tool_name TEXT DEFAULT '',
			status TEXT DEFAULT '',
			metadata TEXT DEFAULT '',
			created_at INTEGER NOT NULL,
			UNIQUE(session_id, seq)
		);

		CREATE INDEX IF NOT EXISTS idx_sessions_status ON sessions(status);
		CREATE INDEX IF NOT EXISTS idx_approvals_session_id ON approvals(session_id);
		CREATE INDEX IF NOT EXISTS idx_approvals_status ON approvals(status);
		CREATE INDEX IF NOT EXISTS idx_approvals_idempotency_key ON approvals(idempotency_key);
		CREATE INDEX IF NOT EXISTS idx_events_type ON events(type);
		CREATE INDEX IF NOT EXISTS idx_events_session_id ON events(session_id);
		CREATE INDEX IF NOT EXISTS idx_events_timestamp ON events(timestamp);
		CREATE INDEX IF NOT EXISTS idx_console_events_session_seq ON session_console_events(session_id, seq);
		CREATE INDEX IF NOT EXISTS idx_console_events_session_time ON session_console_events(session_id, created_at);
		CREATE INDEX IF NOT EXISTS idx_console_events_type ON session_console_events(type);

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

			CREATE TABLE IF NOT EXISTS projects (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				description TEXT DEFAULT '',
				created_at INTEGER NOT NULL
			);

			CREATE TABLE IF NOT EXISTS workspaces (
				id TEXT PRIMARY KEY,
				project_id TEXT NOT NULL,
				name TEXT NOT NULL,
				path TEXT NOT NULL,
				description TEXT DEFAULT '',
				created_at INTEGER NOT NULL,
				FOREIGN KEY (project_id) REFERENCES projects(id)
			);

			CREATE INDEX IF NOT EXISTS idx_workspaces_project_id ON workspaces(project_id);

			CREATE TABLE IF NOT EXISTS runtime_nodes (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				address TEXT DEFAULT '',
				capabilities TEXT DEFAULT '',
				status TEXT NOT NULL DEFAULT 'online',
				created_at INTEGER NOT NULL
			);

			CREATE TABLE IF NOT EXISTS session_bindings (
				platform TEXT NOT NULL,
				user_id TEXT NOT NULL,
				session_id TEXT NOT NULL,
				created_at INTEGER NOT NULL,
				PRIMARY KEY (platform, user_id)
			);

			CREATE TABLE IF NOT EXISTS skills (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				type TEXT NOT NULL DEFAULT 'prompt',
				description TEXT DEFAULT '',
				content TEXT NOT NULL,
				created_at INTEGER NOT NULL
			);

			CREATE TABLE IF NOT EXISTS tasks (
				id TEXT PRIMARY KEY,
				project_id TEXT NOT NULL,
				workspace_id TEXT DEFAULT '',
				runtime_id TEXT DEFAULT '',
				title TEXT NOT NULL,
				description TEXT DEFAULT '',
				kind TEXT NOT NULL DEFAULT 'prompt',
				skill_id TEXT DEFAULT '',
				input TEXT DEFAULT '',
				status TEXT NOT NULL DEFAULT 'pending',
				agent_type TEXT DEFAULT '',
				session_id TEXT DEFAULT '',
				result TEXT DEFAULT '',
				error TEXT DEFAULT '',
				created_at INTEGER NOT NULL,
				updated_at INTEGER NOT NULL,
				started_at INTEGER DEFAULT NULL,
				completed_at INTEGER DEFAULT NULL,
				FOREIGN KEY (project_id) REFERENCES projects(id),
				FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
				FOREIGN KEY (runtime_id) REFERENCES runtime_nodes(id)
			);

			CREATE INDEX IF NOT EXISTS idx_tasks_project_id ON tasks(project_id);
			CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);
	`)
	if err != nil {
		return err
	}

	// Best-effort additive migrations for existing databases.
	migrations := []string{
		`ALTER TABLE sessions ADD COLUMN model TEXT DEFAULT ''`,
		`ALTER TABLE skills ADD COLUMN type TEXT NOT NULL DEFAULT 'prompt'`,
		`ALTER TABLE tasks ADD COLUMN kind TEXT NOT NULL DEFAULT 'prompt'`,
		`ALTER TABLE tasks ADD COLUMN skill_id TEXT DEFAULT ''`,
		`ALTER TABLE tasks ADD COLUMN input TEXT DEFAULT ''`,
		`ALTER TABLE tasks ADD COLUMN result TEXT DEFAULT ''`,
		`ALTER TABLE tasks ADD COLUMN error TEXT DEFAULT ''`,
		`ALTER TABLE tasks ADD COLUMN started_at INTEGER DEFAULT NULL`,
		`ALTER TABLE tasks ADD COLUMN completed_at INTEGER DEFAULT NULL`,
	}
	for _, stmt := range migrations {
		if _, migErr := s.db.Exec(stmt); migErr != nil && !strings.Contains(strings.ToLower(migErr.Error()), "duplicate column name") {
			return migErr
		}
	}
	return nil
}

// SaveSession inserts or updates a session.
func (s *SQLiteStore) SaveSession(session *core.Session) error {
	_, err := s.db.Exec(`
		INSERT INTO sessions (id, name, agent_type, workspace, model, status, agent_session_id, approval_mode, created_at, last_active_at, paused_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			agent_type = excluded.agent_type,
			workspace = excluded.workspace,
			model = excluded.model,
			status = excluded.status,
			agent_session_id = excluded.agent_session_id,
			approval_mode = excluded.approval_mode,
			last_active_at = excluded.last_active_at,
			paused_at = excluded.paused_at
	`, session.ID, session.Name, session.AgentType, session.Workspace, session.Model,
		session.Status, session.AgentSessionID, session.ApprovalMode,
		session.CreatedAt, session.LastActiveAt, session.PausedAt)
	return err
}

// GetSession retrieves a session by ID.
func (s *SQLiteStore) GetSession(id string) (*core.Session, error) {
	row := s.db.QueryRow(`
		SELECT id, name, agent_type, workspace, model, status, agent_session_id, approval_mode,
		       created_at, last_active_at, paused_at
		FROM sessions WHERE id = ?
	`, id)

	var session core.Session
	var pausedAt sql.NullInt64
	var agentSessionID sql.NullString
	var approvalMode sql.NullString

	err := row.Scan(&session.ID, &session.Name, &session.AgentType,
		&session.Workspace, &session.Model, &session.Status, &agentSessionID, &approvalMode,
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
		SELECT id, name, agent_type, workspace, model, status, agent_session_id, approval_mode,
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
			&session.Workspace, &session.Model, &session.Status, &agentSessionID, &approvalMode,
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

// NextConsoleSeq returns the next sequence number for a session console event.
func (s *SQLiteStore) NextConsoleSeq(sessionID string) (int64, error) {
	var maxSeq sql.NullInt64
	err := s.db.QueryRow(`SELECT MAX(seq) FROM session_console_events WHERE session_id = ?`, sessionID).Scan(&maxSeq)
	if err != nil {
		return 0, err
	}
	if !maxSeq.Valid {
		return 1, nil
	}
	return maxSeq.Int64 + 1, nil
}

// SaveConsoleEvent persists a console event.
func (s *SQLiteStore) SaveConsoleEvent(e *core.ConsoleEvent) error {
	metadata := "{}"
	if e.Metadata != nil {
		if b, err := json.Marshal(e.Metadata); err == nil {
			metadata = string(b)
		}
	}
	_, err := s.db.Exec(`
		INSERT INTO session_console_events
			(id, session_id, seq, type, source, role, text, tool_name, status, metadata, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, e.ID, e.SessionID, e.Seq, e.Type, e.Source, e.Role, e.Text, e.ToolName, e.Status, metadata, e.CreatedAt)
	return err
}

// ListConsoleEvents lists console events for a session after the given sequence.
func (s *SQLiteStore) ListConsoleEvents(sessionID string, afterSeq int64, limit int) ([]*core.ConsoleEvent, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	rows, err := s.db.Query(`
		SELECT id, session_id, seq, type, source, role, text, tool_name, status, metadata, created_at
		FROM session_console_events
		WHERE session_id = ? AND seq > ?
		ORDER BY seq ASC
		LIMIT ?
	`, sessionID, afterSeq, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []*core.ConsoleEvent
	for rows.Next() {
		var e core.ConsoleEvent
		var metadata string
		if err := rows.Scan(&e.ID, &e.SessionID, &e.Seq, &e.Type, &e.Source, &e.Role, &e.Text, &e.ToolName, &e.Status, &metadata, &e.CreatedAt); err != nil {
			return nil, err
		}
		if metadata != "" {
			_ = json.Unmarshal([]byte(metadata), &e.Metadata)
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

// SaveProject inserts or updates a project.
func (s *SQLiteStore) SaveProject(project *core.Project) error {
	_, err := s.db.Exec(`
		INSERT INTO projects (id, name, description, created_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			description = excluded.description
	`, project.ID, project.Name, project.Description, project.CreatedAt)
	return err
}

// GetProject retrieves a project by ID.
func (s *SQLiteStore) GetProject(id string) (*core.Project, error) {
	row := s.db.QueryRow(`SELECT id, name, description, created_at FROM projects WHERE id = ?`, id)
	var p core.Project
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// ListProjects returns all projects.
func (s *SQLiteStore) ListProjects() ([]*core.Project, error) {
	rows, err := s.db.Query(`SELECT id, name, description, created_at FROM projects ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*core.Project
	for rows.Next() {
		var p core.Project
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

// DeleteProject removes a project by ID.
func (s *SQLiteStore) DeleteProject(id string) error {
	_, err := s.db.Exec(`DELETE FROM projects WHERE id = ?`, id)
	return err
}

// SaveWorkspace inserts or updates a workspace.
func (s *SQLiteStore) SaveWorkspace(workspace *core.Workspace) error {
	_, err := s.db.Exec(`
		INSERT INTO workspaces (id, project_id, name, path, description, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			project_id = excluded.project_id,
			name = excluded.name,
			path = excluded.path,
			description = excluded.description
	`, workspace.ID, workspace.ProjectID, workspace.Name, workspace.Path, workspace.Description, workspace.CreatedAt)
	return err
}

// GetWorkspace retrieves a workspace by ID.
func (s *SQLiteStore) GetWorkspace(id string) (*core.Workspace, error) {
	row := s.db.QueryRow(`SELECT id, project_id, name, path, description, created_at FROM workspaces WHERE id = ?`, id)
	var w core.Workspace
	err := row.Scan(&w.ID, &w.ProjectID, &w.Name, &w.Path, &w.Description, &w.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &w, nil
}

// ListWorkspaces returns workspaces, optionally filtered by project ID.
func (s *SQLiteStore) ListWorkspaces(projectID string) ([]*core.Workspace, error) {
	query := `SELECT id, project_id, name, path, description, created_at FROM workspaces`
	var rows *sql.Rows
	var err error
	if projectID != "" {
		query += ` WHERE project_id = ? ORDER BY created_at DESC`
		rows, err = s.db.Query(query, projectID)
	} else {
		query += ` ORDER BY created_at DESC`
		rows, err = s.db.Query(query)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*core.Workspace
	for rows.Next() {
		var w core.Workspace
		if err := rows.Scan(&w.ID, &w.ProjectID, &w.Name, &w.Path, &w.Description, &w.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &w)
	}
	return out, rows.Err()
}

// DeleteWorkspace removes a workspace by ID.
func (s *SQLiteStore) DeleteWorkspace(id string) error {
	_, err := s.db.Exec(`DELETE FROM workspaces WHERE id = ?`, id)
	return err
}

// SaveRuntimeNode inserts or updates a runtime node.
func (s *SQLiteStore) SaveRuntimeNode(node *core.RuntimeNode) error {
	_, err := s.db.Exec(`
		INSERT INTO runtime_nodes (id, name, address, capabilities, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			address = excluded.address,
			capabilities = excluded.capabilities,
			status = excluded.status
	`, node.ID, node.Name, node.Address, node.Capabilities, node.Status, node.CreatedAt)
	return err
}

// GetRuntimeNode retrieves a runtime node by ID.
func (s *SQLiteStore) GetRuntimeNode(id string) (*core.RuntimeNode, error) {
	row := s.db.QueryRow(`SELECT id, name, address, capabilities, status, created_at FROM runtime_nodes WHERE id = ?`, id)
	var n core.RuntimeNode
	err := row.Scan(&n.ID, &n.Name, &n.Address, &n.Capabilities, &n.Status, &n.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// ListRuntimeNodes returns all runtime nodes.
func (s *SQLiteStore) ListRuntimeNodes() ([]*core.RuntimeNode, error) {
	rows, err := s.db.Query(`SELECT id, name, address, capabilities, status, created_at FROM runtime_nodes ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*core.RuntimeNode
	for rows.Next() {
		var n core.RuntimeNode
		if err := rows.Scan(&n.ID, &n.Name, &n.Address, &n.Capabilities, &n.Status, &n.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &n)
	}
	return out, rows.Err()
}

// DeleteRuntimeNode removes a runtime node by ID.
func (s *SQLiteStore) DeleteRuntimeNode(id string) error {
	_, err := s.db.Exec(`DELETE FROM runtime_nodes WHERE id = ?`, id)
	return err
}

// SaveSkill inserts or updates a skill.
func (s *SQLiteStore) SaveSkill(skill *core.Skill) error {
	_, err := s.db.Exec(`
		INSERT INTO skills (id, name, type, description, content, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			type = excluded.type,
			description = excluded.description,
			content = excluded.content
	`, skill.ID, skill.Name, skill.Type, skill.Description, skill.Content, skill.CreatedAt)
	return err
}

// GetSkill retrieves a skill by ID.
func (s *SQLiteStore) GetSkill(id string) (*core.Skill, error) {
	row := s.db.QueryRow(`SELECT id, name, type, description, content, created_at FROM skills WHERE id = ?`, id)
	var sk core.Skill
	err := row.Scan(&sk.ID, &sk.Name, &sk.Type, &sk.Description, &sk.Content, &sk.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sk, nil
}

// ListSkills returns all skills.
func (s *SQLiteStore) ListSkills() ([]*core.Skill, error) {
	rows, err := s.db.Query(`SELECT id, name, type, description, content, created_at FROM skills ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*core.Skill
	for rows.Next() {
		var sk core.Skill
		if err := rows.Scan(&sk.ID, &sk.Name, &sk.Type, &sk.Description, &sk.Content, &sk.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &sk)
	}
	return out, rows.Err()
}

// DeleteSkill removes a skill by ID.
func (s *SQLiteStore) DeleteSkill(id string) error {
	_, err := s.db.Exec(`DELETE FROM skills WHERE id = ?`, id)
	return err
}

// SaveTask inserts or updates a task.
func (s *SQLiteStore) SaveTask(task *core.Task) error {
	_, err := s.db.Exec(`
		INSERT INTO tasks (id, project_id, workspace_id, runtime_id, title, description, kind, skill_id, input, status, agent_type, session_id, result, error, created_at, updated_at, started_at, completed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			project_id = excluded.project_id,
			workspace_id = excluded.workspace_id,
			runtime_id = excluded.runtime_id,
			title = excluded.title,
			description = excluded.description,
			kind = excluded.kind,
			skill_id = excluded.skill_id,
			input = excluded.input,
			status = excluded.status,
			agent_type = excluded.agent_type,
			session_id = excluded.session_id,
			result = excluded.result,
			error = excluded.error,
			updated_at = excluded.updated_at,
			started_at = excluded.started_at,
			completed_at = excluded.completed_at
	`, task.ID, task.ProjectID, task.WorkspaceID, task.RuntimeID, task.Title, task.Description, task.Kind, task.SkillID, task.Input, task.Status, task.AgentType, task.SessionID, task.Result, task.Error, task.CreatedAt, task.UpdatedAt, task.StartedAt, task.CompletedAt)
	return err
}

// GetTask retrieves a task by ID.
func (s *SQLiteStore) GetTask(id string) (*core.Task, error) {
	row := s.db.QueryRow(`SELECT id, project_id, workspace_id, runtime_id, title, description, kind, skill_id, input, status, agent_type, session_id, result, error, created_at, updated_at, started_at, completed_at FROM tasks WHERE id = ?`, id)
	var t core.Task
	var startedAt, completedAt sql.NullInt64
	err := row.Scan(&t.ID, &t.ProjectID, &t.WorkspaceID, &t.RuntimeID, &t.Title, &t.Description, &t.Kind, &t.SkillID, &t.Input, &t.Status, &t.AgentType, &t.SessionID, &t.Result, &t.Error, &t.CreatedAt, &t.UpdatedAt, &startedAt, &completedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if startedAt.Valid {
		t.StartedAt = &startedAt.Int64
	}
	if completedAt.Valid {
		t.CompletedAt = &completedAt.Int64
	}
	return &t, nil
}

// ListTasks returns tasks, optionally filtered by project ID.
func (s *SQLiteStore) ListTasks(projectID string) ([]*core.Task, error) {
	query := `SELECT id, project_id, workspace_id, runtime_id, title, description, kind, skill_id, input, status, agent_type, session_id, result, error, created_at, updated_at, started_at, completed_at FROM tasks`
	var rows *sql.Rows
	var err error
	if projectID != "" {
		query += ` WHERE project_id = ? ORDER BY created_at DESC`
		rows, err = s.db.Query(query, projectID)
	} else {
		query += ` ORDER BY created_at DESC`
		rows, err = s.db.Query(query)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*core.Task
	for rows.Next() {
		var t core.Task
		var startedAt, completedAt sql.NullInt64
		if err := rows.Scan(&t.ID, &t.ProjectID, &t.WorkspaceID, &t.RuntimeID, &t.Title, &t.Description, &t.Kind, &t.SkillID, &t.Input, &t.Status, &t.AgentType, &t.SessionID, &t.Result, &t.Error, &t.CreatedAt, &t.UpdatedAt, &startedAt, &completedAt); err != nil {
			return nil, err
		}
		if startedAt.Valid {
			t.StartedAt = &startedAt.Int64
		}
		if completedAt.Valid {
			t.CompletedAt = &completedAt.Int64
		}
		out = append(out, &t)
	}
	return out, rows.Err()
}

// DeleteTask removes a task by ID.
func (s *SQLiteStore) DeleteTask(id string) error {
	_, err := s.db.Exec(`DELETE FROM tasks WHERE id = ?`, id)
	return err
}

// SetSessionBinding upserts a platform/user -> session binding.
func (s *SQLiteStore) SetSessionBinding(platform string, userID string, sessionID string) error {
	_, err := s.db.Exec(`
		INSERT INTO session_bindings (platform, user_id, session_id, created_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(platform, user_id) DO UPDATE SET
			session_id = excluded.session_id
	`, platform, userID, sessionID, time.Now().Unix())
	return err
}

// GetSessionBinding retrieves a platform/user -> session binding.
func (s *SQLiteStore) GetSessionBinding(platform string, userID string) (string, error) {
	row := s.db.QueryRow(`SELECT session_id FROM session_bindings WHERE platform = ? AND user_id = ?`, platform, userID)
	var sessionID string
	err := row.Scan(&sessionID)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return sessionID, nil
}

// DeleteSessionBinding removes a platform/user -> session binding.
func (s *SQLiteStore) DeleteSessionBinding(platform string, userID string) error {
	_, err := s.db.Exec(`DELETE FROM session_bindings WHERE platform = ? AND user_id = ?`, platform, userID)
	return err
}
