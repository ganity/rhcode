package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/user/rhcode/internal/approval"
	"github.com/user/rhcode/internal/audit"
	"github.com/user/rhcode/internal/config"
	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/event"
	"github.com/user/rhcode/internal/hook"
	"github.com/user/rhcode/internal/pty"
	"github.com/user/rhcode/internal/session"
	"github.com/user/rhcode/internal/web"
)

// Server is the HTTP + WebSocket API server.
type Server struct {
	addr       string
	sessMgr    *session.Manager
	broker     *approval.Broker
	hookMgr    *hook.Handler
	eventEng   *event.Engine
	auditLog   *audit.Logger
	authToken  string
	configPath string
	mux        *http.ServeMux
}

type sessionDetailResponse struct {
	*core.Session
	Runtime *session.RuntimeDiagnostics `json:"runtime,omitempty"`
}

// Config holds server configuration.
type Config struct {
	Addr       string
	SessMgr    *session.Manager
	Broker     *approval.Broker
	HookMgr    *hook.Handler
	EventEng   *event.Engine
	AuditLog   *audit.Logger
	AuthToken  string
	ConfigPath string
}

// NewServer creates a new API server.
func NewServer(cfg Config) *Server {
	s := &Server{
		addr:       cfg.Addr,
		sessMgr:    cfg.SessMgr,
		broker:     cfg.Broker,
		hookMgr:    cfg.HookMgr,
		eventEng:   cfg.EventEng,
		auditLog:   cfg.AuditLog,
		authToken:  cfg.AuthToken,
		configPath: cfg.ConfigPath,
		mux:        http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

// Start starts the HTTP server.
func (s *Server) Start() error {
	log.Printf("API server starting on %s", s.addr)
	return http.ListenAndServe(s.addr, s.mux)
}

// registerRoutes sets up all API routes.
func (s *Server) registerRoutes() {
	// Session management
	s.mux.HandleFunc("POST /api/sessions", s.auth(s.handleCreateSession))
	s.mux.HandleFunc("GET /api/sessions", s.auth(s.handleListSessions))
	s.mux.HandleFunc("GET /api/sessions/{id}", s.auth(s.handleGetSession))
	s.mux.HandleFunc("DELETE /api/sessions/{id}", s.auth(s.handleDeleteSession))

	// Session operations
	s.mux.HandleFunc("POST /api/sessions/{id}/pause", s.auth(s.handlePauseSession))
	s.mux.HandleFunc("POST /api/sessions/{id}/resume", s.auth(s.handleResumeSession))
	s.mux.HandleFunc("POST /api/sessions/{id}/input", s.auth(s.handleSendInput))
	s.mux.HandleFunc("POST /api/sessions/{id}/stop", s.auth(s.handleStopSession))
	s.mux.HandleFunc("PUT /api/sessions/{id}/mode", s.auth(s.handleSetMode))
	s.mux.HandleFunc("POST /api/sessions/{id}/review", s.auth(s.handleReview))
	s.mux.HandleFunc("GET /api/sessions/{id}/events", s.auth(s.handleSessionEvents))
	s.mux.HandleFunc("GET /api/sessions/{id}/console-events", s.auth(s.handleSessionConsoleEvents))

	// Approval management
	s.mux.HandleFunc("GET /api/approvals", s.auth(s.handleListApprovals))
	s.mux.HandleFunc("POST /api/approvals/{id}/approve", s.auth(s.handleApprove))
	s.mux.HandleFunc("POST /api/approvals/{id}/reject", s.auth(s.handleReject))

	// Audit log
	s.mux.HandleFunc("GET /api/audit", s.auth(s.handleListAudit))
	s.mux.HandleFunc("GET /api/settings/claude", s.auth(s.handleGetClaudeSettings))
	s.mux.HandleFunc("PUT /api/settings/claude", s.auth(s.handleSetClaudeSettings))

	// Schedule management
	s.mux.HandleFunc("POST /api/schedules", s.auth(s.handleCreateSchedule))
	s.mux.HandleFunc("GET /api/schedules", s.auth(s.handleListSchedules))
	s.mux.HandleFunc("GET /api/schedules/{id}", s.auth(s.handleGetSchedule))
	s.mux.HandleFunc("DELETE /api/schedules/{id}", s.auth(s.handleDeleteSchedule))

	// Project / workspace / task platform management
	s.mux.HandleFunc("POST /api/projects", s.auth(s.handleCreateProject))
	s.mux.HandleFunc("GET /api/projects", s.auth(s.handleListProjects))
	s.mux.HandleFunc("GET /api/projects/{id}", s.auth(s.handleGetProject))
	s.mux.HandleFunc("DELETE /api/projects/{id}", s.auth(s.handleDeleteProject))

	s.mux.HandleFunc("POST /api/workspaces", s.auth(s.handleCreateWorkspace))
	s.mux.HandleFunc("GET /api/workspaces", s.auth(s.handleListWorkspaces))
	s.mux.HandleFunc("GET /api/workspaces/{id}", s.auth(s.handleGetWorkspace))
	s.mux.HandleFunc("DELETE /api/workspaces/{id}", s.auth(s.handleDeleteWorkspace))

	s.mux.HandleFunc("POST /api/runtime-nodes", s.auth(s.handleCreateRuntimeNode))
	s.mux.HandleFunc("GET /api/runtime-nodes", s.auth(s.handleListRuntimeNodes))
	s.mux.HandleFunc("GET /api/runtime-nodes/{id}", s.auth(s.handleGetRuntimeNode))
	s.mux.HandleFunc("DELETE /api/runtime-nodes/{id}", s.auth(s.handleDeleteRuntimeNode))

	s.mux.HandleFunc("POST /api/skills", s.auth(s.handleCreateSkill))
	s.mux.HandleFunc("GET /api/skills", s.auth(s.handleListSkills))
	s.mux.HandleFunc("GET /api/skills/{id}", s.auth(s.handleGetSkill))
	s.mux.HandleFunc("DELETE /api/skills/{id}", s.auth(s.handleDeleteSkill))

	s.mux.HandleFunc("POST /api/tasks", s.auth(s.handleCreateTask))
	s.mux.HandleFunc("GET /api/tasks", s.auth(s.handleListTasks))
	s.mux.HandleFunc("GET /api/tasks/{id}", s.auth(s.handleGetTask))
	s.mux.HandleFunc("DELETE /api/tasks/{id}", s.auth(s.handleDeleteTask))
	s.mux.HandleFunc("POST /api/tasks/{id}/retry", s.auth(s.handleRetryTask))
	s.mux.HandleFunc("POST /api/tasks/{id}/cancel", s.auth(s.handleCancelTask))

	// Hook endpoints (called by agent CLI hooks)
	s.mux.HandleFunc("POST /api/hooks/pre-tool-use", s.handlePreToolUse)
	s.mux.HandleFunc("POST /api/hooks/notification", s.handleNotification)

	// WebSocket
	s.mux.HandleFunc("GET /ws/session/{id}", s.auth(s.handleSessionWS))
	s.mux.HandleFunc("GET /ws/session-events/{id}", s.auth(s.handleSessionEventsWS))
	s.mux.HandleFunc("GET /ws/session-console/{id}", s.auth(s.handleSessionConsoleWS))
	s.mux.HandleFunc("GET /ws/events", s.auth(s.handleEventsWS))

	// Embedded Web UI (serve at root, must be last so API routes take priority)
	s.mux.Handle("GET /", web.Handler())
}

// auth is middleware that validates Bearer token.
func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.authToken == "" {
			next(w, r)
			return
		}

		token := r.Header.Get("Authorization")
		if token == "" {
			token = r.URL.Query().Get("token")
		} else {
			// Strip "Bearer " prefix
			if len(token) > 7 && token[:7] == "Bearer " {
				token = token[7:]
			}
		}

		if token != s.authToken {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		next(w, r)
	}
}

// handleCreateSession handles POST /api/sessions
func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name      string         `json:"name"`
		AgentType core.AgentType `json:"agent_type"`
		Workspace string         `json:"workspace"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	sess, err := s.sessMgr.CreateSession(req.Name, req.AgentType, req.Workspace)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.eventEng.Publish(core.EventSessionCreated, sess.ID, sess)
	writeJSON(w, http.StatusCreated, sess)
}

// handleListSessions handles GET /api/sessions
func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	sessions := s.sessMgr.ListSessions()
	writeJSON(w, http.StatusOK, sessions)
}

// handleGetSession handles GET /api/sessions/{id}
func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := s.sessMgr.GetSession(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sessionDetailResponse{
		Session: sess,
		Runtime: ptrDiagnostics(s.sessMgr.GetRuntimeDiagnostics(id)),
	})
}

func ptrDiagnostics(diag session.RuntimeDiagnostics) *session.RuntimeDiagnostics {
	if diag.Backend == "" && diag.AgentSessionID == "" && len(diag.ContextUsage) == 0 {
		return nil
	}
	return &diag
}

// handleDeleteSession handles DELETE /api/sessions/{id}
func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.sessMgr.StopSession(id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.eventEng.Publish(core.EventSessionStopped, id, nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
}

// handlePauseSession handles POST /api/sessions/{id}/pause
func (s *Server) handlePauseSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.sessMgr.PauseSession(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.eventEng.Publish(core.EventSessionPaused, id, nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "paused"})
}

// handleResumeSession handles POST /api/sessions/{id}/resume
func (s *Server) handleResumeSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.sessMgr.ResumeSession(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.eventEng.Publish(core.EventSessionResumed, id, nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "resumed"})
}

// handleSendInput handles POST /api/sessions/{id}/input
func (s *Server) handleSendInput(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Input       string                   `json:"input"`
		Attachments []core.AttachmentPayload `json:"attachments,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	attachments := make([]core.Attachment, 0, len(req.Attachments))
	for _, payload := range req.Attachments {
		attachment, err := payload.Decode()
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		attachments = append(attachments, attachment)
	}
	if err := s.sessMgr.SendInputWithAttachmentsAndSource(id, req.Input, attachments, "web"); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "sent"})
}

// handleSetMode handles PUT /api/sessions/{id}/mode
func (s *Server) handleSetMode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Mode string `json:"mode"` // "strict", "moderate", "permissive"
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if err := s.sessMgr.SetApprovalMode(id, req.Mode); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Update hook handler's per-session mode override
	s.hookMgr.SetSessionMode(id, req.Mode)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "mode": req.Mode})
}

func (s *Server) handleGetClaudeSettings(w http.ResponseWriter, r *http.Request) {
	cfg := s.sessMgr.GetClaudeRuntimeConfig()
	writeJSON(w, http.StatusOK, map[string]any{
		"base_url":                     cfg.BaseURL,
		"auth_token_masked":            maskSecret(cfg.AuthToken),
		"has_auth_token":               strings.TrimSpace(cfg.AuthToken) != "",
		"disable_nonessential_traffic": cfg.DisableNonessentialTraffic,
		"dangerously_skip_permissions": cfg.DangerouslySkipPermissions,
	})
}

func (s *Server) handleSetClaudeSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BaseURL                    string `json:"base_url"`
		AuthToken                  string `json:"auth_token"`
		UpdateAuthToken            bool   `json:"update_auth_token"`
		DisableNonessentialTraffic bool   `json:"disable_nonessential_traffic"`
		DangerouslySkipPermissions bool   `json:"dangerously_skip_permissions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	current := s.sessMgr.GetClaudeRuntimeConfig()
	current.BaseURL = strings.TrimSpace(req.BaseURL)
	current.DisableNonessentialTraffic = req.DisableNonessentialTraffic
	current.DangerouslySkipPermissions = req.DangerouslySkipPermissions
	if req.UpdateAuthToken {
		current.AuthToken = strings.TrimSpace(req.AuthToken)
	}
	s.sessMgr.SetClaudeRuntimeConfig(current)

	if err := s.persistClaudeSettings(current); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":                       "ok",
		"base_url":                     current.BaseURL,
		"auth_token_masked":            maskSecret(current.AuthToken),
		"has_auth_token":               strings.TrimSpace(current.AuthToken) != "",
		"disable_nonessential_traffic": current.DisableNonessentialTraffic,
		"dangerously_skip_permissions": current.DangerouslySkipPermissions,
	})
}

func (s *Server) persistClaudeSettings(runtimeCfg core.ClaudeRuntimeConfig) error {
	if strings.TrimSpace(s.configPath) == "" {
		return fmt.Errorf("server config path is not configured")
	}
	cfg, err := config.Load(s.configPath)
	if err != nil {
		return err
	}
	cfg.Claude.BaseURL = runtimeCfg.BaseURL
	cfg.Claude.AuthToken = runtimeCfg.AuthToken
	cfg.Claude.DisableNonessentialTraffic = runtimeCfg.DisableNonessentialTraffic
	cfg.Claude.DangerouslySkipPermissions = runtimeCfg.DangerouslySkipPermissions
	if err := os.MkdirAll(filepathDir(s.configPath), 0755); err != nil {
		return err
	}
	return config.Save(s.configPath, cfg)
}

func filepathDir(path string) string {
	return filepath.Dir(path)
}

func maskSecret(secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ""
	}
	if len(secret) <= 8 {
		return "********"
	}
	return secret[:4] + "..." + secret[len(secret)-4:]
}

// handleReview handles POST /api/sessions/{id}/review
// Launches a temporary review agent in the same workspace.
func (s *Server) handleReview(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		AgentType core.AgentType `json:"agent_type"` // optional: override reviewer engine
	}
	// Body is optional — defaults to empty (auto-selects the other engine)
	if r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "Invalid request body")
			return
		}
	}

	output, err := s.sessMgr.ReviewCode(id, req.AgentType)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.eventEng.Publish(core.EventType("session.review"), id, map[string]string{
		"reviewer": string(req.AgentType),
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "review": output})
}

// handleStopSession handles POST /api/sessions/{id}/stop
func (s *Server) handleStopSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.sessMgr.StopSession(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.eventEng.Publish(core.EventSessionStopped, id, nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
}

// handleListApprovals handles GET /api/approvals
func (s *Server) handleListApprovals(w http.ResponseWriter, r *http.Request) {
	pending := s.broker.GetPending()
	writeJSON(w, http.StatusOK, pending)
}

// handleApprove handles POST /api/approvals/{id}/approve
func (s *Server) handleApprove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	req, err := s.broker.ResolveApproval(id, true, "web")
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.eventEng.Publish(core.EventApprovalResolved, req.SessionID, req)
	writeJSON(w, http.StatusOK, req)
}

// handleReject handles POST /api/approvals/{id}/reject
func (s *Server) handleReject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	req, err := s.broker.ResolveApproval(id, false, "web")
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.eventEng.Publish(core.EventApprovalResolved, req.SessionID, req)
	writeJSON(w, http.StatusOK, req)
}

// handleListAudit handles GET /api/audit
// Query params: session_id, action, actor, limit, offset
func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	if s.auditLog == nil {
		writeJSON(w, http.StatusOK, []*audit.Entry{})
		return
	}

	filter := audit.AuditFilter{
		SessionID: r.URL.Query().Get("session_id"),
		Action:    audit.Action(r.URL.Query().Get("action")),
		Actor:     r.URL.Query().Get("actor"),
		Limit:     parseIntParam(r, "limit", 100),
		Offset:    parseIntParam(r, "offset", 0),
	}

	entries, err := s.auditLog.List(filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if entries == nil {
		entries = []*audit.Entry{}
	}
	writeJSON(w, http.StatusOK, entries)
}

// handleCreateSchedule handles POST /api/schedules
func (s *Server) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name      string         `json:"name"`
		CronExpr  string         `json:"cron_expr"`
		AgentType core.AgentType `json:"agent_type"`
		Workspace string         `json:"workspace"`
		Prompt    string         `json:"prompt"`
		Enabled   bool           `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	if req.Name == "" || req.CronExpr == "" || req.Workspace == "" {
		writeError(w, http.StatusBadRequest, "name, cron_expr, and workspace are required")
		return
	}
	if req.AgentType != core.AgentClaude && req.AgentType != core.AgentCodex {
		writeError(w, http.StatusBadRequest, "agent_type must be 'claude' or 'codex'")
		return
	}

	sched := &core.Schedule{
		ID:        core.GenerateID("sch"),
		Name:      req.Name,
		CronExpr:  req.CronExpr,
		AgentType: req.AgentType,
		Workspace: req.Workspace,
		Prompt:    req.Prompt,
		Enabled:   req.Enabled,
		CreatedAt: time.Now().Unix(),
	}

	// Compute next run time
	nextRun := computeNextRunSimple(sched.CronExpr)
	if nextRun != nil {
		nr := nextRun.Unix()
		sched.NextRunAt = &nr
	}

	if err := s.sessMgr.Store().SaveSchedule(sched); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.eventEng.Publish(core.EventType("schedule.created"), sched.ID, sched)
	writeJSON(w, http.StatusCreated, sched)
}

// handleListSchedules handles GET /api/schedules
func (s *Server) handleListSchedules(w http.ResponseWriter, r *http.Request) {
	schedules, err := s.sessMgr.Store().ListSchedules()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if schedules == nil {
		schedules = []*core.Schedule{}
	}
	writeJSON(w, http.StatusOK, schedules)
}

// handleGetSchedule handles GET /api/schedules/{id}
func (s *Server) handleGetSchedule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sched, err := s.sessMgr.Store().GetSchedule(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if sched == nil {
		writeError(w, http.StatusNotFound, "Schedule not found")
		return
	}
	writeJSON(w, http.StatusOK, sched)
}

// handleDeleteSchedule handles DELETE /api/schedules/{id}
func (s *Server) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.sessMgr.Store().DeleteSchedule(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.eventEng.Publish(core.EventType("schedule.deleted"), id, nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// computeNextRunSimple is a thin wrapper that doesn't import scheduler package directly.
func computeNextRunSimple(cronExpr string) *time.Time {
	// Inline simplified next-run computation for the API handler
	// The scheduler package has the full implementation
	return nil // Will be computed by the scheduler on its next tick
}

// handlePreToolUse handles POST /api/hooks/pre-tool-use
func (s *Server) handlePreToolUse(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session_id")
	resp, err := s.hookMgr.HandlePreToolUse(sessionID, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleNotification handles POST /api/hooks/notification
func (s *Server) handleNotification(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session_id")
	if err := s.hookMgr.HandleNotification(sessionID, r); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleSessionEvents exposes structured runtime events over HTTP for a single session.
func (s *Server) handleSessionEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sub, unsubscribe, err := s.sessMgr.SubscribeRuntimeEvents(id, 128)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	defer unsubscribe()

	timeout := time.NewTimer(2 * time.Second)
	defer timeout.Stop()

	var events []any
	for {
		select {
		case evt, ok := <-sub:
			if !ok {
				writeJSON(w, http.StatusOK, events)
				return
			}
			events = append(events, evt)
			if len(events) >= 100 {
				writeJSON(w, http.StatusOK, events)
				return
			}
		case <-timeout.C:
			writeJSON(w, http.StatusOK, events)
			return
		}
	}
}

// handleSessionConsoleEvents returns durable console events for a session.
func (s *Server) handleSessionConsoleEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	afterSeq, _ := strconv.ParseInt(r.URL.Query().Get("after_seq"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events, err := s.sessMgr.ListConsoleEvents(id, afterSeq, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

// handleSessionWS handles WebSocket connections for terminal I/O
func (s *Server) handleSessionWS(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := s.sessMgr.GetSession(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	upgrader := getSessionUpgrader()
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("WebSocket upgrade failed: %v", err)
		return
	}
	defer conn.Close()

	ag, err := s.sessMgr.GetAgent(id)
	if err != nil {
		return
	}

	// Subscribe to PTY output via the agent's dispatcher.
	// The dispatcher fans out PTY output to all subscribers.
	subID := fmt.Sprintf("ws-sess-%d", time.Now().UnixNano())
	sub := &pty.Subscriber{ID: subID, Conn: conn}
	ag.SubscribeOutput(sub)
	defer ag.UnsubscribeOutput(subID)

	// Read input from WebSocket → PTY stdin
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			break
		}

		var input struct {
			Type string `json:"type"`
			Data string `json:"data"`
			Rows uint16 `json:"rows"`
			Cols uint16 `json:"cols"`
		}
		if json.Unmarshal(msg, &input) == nil {
			switch input.Type {
			case "input":
				_ = s.sessMgr.SendInputWithSource(id, input.Data, "web")
			case "resize":
				ag.Resize(input.Rows, input.Cols)
			}
		}
	}
}

// handleSessionEventsWS streams structured runtime events for a session.
func (s *Server) handleSessionEventsWS(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	upgrader := getEventUpgrader()
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("WebSocket upgrade failed: %v", err)
		return
	}
	defer conn.Close()

	sub, unsubscribe, err := s.sessMgr.SubscribeRuntimeEvents(id, 128)
	if err != nil {
		return
	}
	defer unsubscribe()

	for evt := range sub {
		data, err := json.Marshal(evt)
		if err != nil {
			continue
		}
		if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
			break
		}
	}
}

// handleSessionConsoleWS replays and streams durable console events for a session.
func (s *Server) handleSessionConsoleWS(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	afterSeq, _ := strconv.ParseInt(r.URL.Query().Get("after_seq"), 10, 64)

	upgrader := getEventUpgrader()
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("WebSocket upgrade failed: %v", err)
		return
	}
	defer conn.Close()

	sub, unsubscribe, err := s.sessMgr.SubscribeConsoleEvents(id, 128)
	if err != nil {
		return
	}
	defer unsubscribe()

	replay, err := s.sessMgr.ListConsoleEvents(id, afterSeq, 1000)
	if err != nil {
		return
	}
	for _, evt := range replay {
		data, err := json.Marshal(evt)
		if err != nil {
			continue
		}
		if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
			return
		}
		if evt.Seq > afterSeq {
			afterSeq = evt.Seq
		}
	}

	for evt := range sub {
		if evt.Seq <= afterSeq {
			continue
		}
		data, err := json.Marshal(evt)
		if err != nil {
			continue
		}
		if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
			break
		}
	}
}

// handleEventsWS handles WebSocket connections for event streaming
func (s *Server) handleEventsWS(w http.ResponseWriter, r *http.Request) {
	upgrader := getEventUpgrader()
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("WebSocket upgrade failed: %v", err)
		return
	}
	defer conn.Close()

	subID := fmt.Sprintf("ws-evt-%d", time.Now().UnixNano())
	afterID := r.URL.Query().Get("after")

	sub := s.eventEng.Subscribe(subID, nil)
	defer s.eventEng.Unsubscribe(subID)

	// Replay missed events if reconnecting
	if afterID != "" {
		s.eventEng.ReplayFrom(sub, afterID)
	}

	for evt := range sub.Ch {
		data, err := json.Marshal(evt)
		if err != nil {
			continue
		}
		if err := conn.WriteMessage(1, data); err != nil {
			break
		}
	}
}

// writeJSON writes a JSON response.
func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

// writeError writes an error response.
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	project := &core.Project{
		ID:          core.GenerateID("prj"),
		Name:        req.Name,
		Description: req.Description,
		CreatedAt:   time.Now().Unix(),
	}
	if err := s.sessMgr.Store().SaveProject(project); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, project)
}

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	items, err := s.sessMgr.Store().ListProjects()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	item, err := s.sessMgr.Store().GetProject(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if item == nil {
		writeError(w, http.StatusNotFound, "project not found")
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	if err := s.sessMgr.Store().DeleteProject(r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectID   string `json:"project_id"`
		Name        string `json:"name"`
		Path        string `json:"path"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ProjectID == "" || req.Name == "" || req.Path == "" {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	item := &core.Workspace{
		ID:          core.GenerateID("ws"),
		ProjectID:   req.ProjectID,
		Name:        req.Name,
		Path:        req.Path,
		Description: req.Description,
		CreatedAt:   time.Now().Unix(),
	}
	if err := s.sessMgr.Store().SaveWorkspace(item); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	projectID := r.URL.Query().Get("project_id")
	items, err := s.sessMgr.Store().ListWorkspaces(projectID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleGetWorkspace(w http.ResponseWriter, r *http.Request) {
	item, err := s.sessMgr.Store().GetWorkspace(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if item == nil {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	if err := s.sessMgr.Store().DeleteWorkspace(r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleCreateRuntimeNode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name         string `json:"name"`
		Address      string `json:"address"`
		Capabilities string `json:"capabilities"`
		Status       string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.Status == "" {
		req.Status = "online"
	}
	item := &core.RuntimeNode{
		ID:           core.GenerateID("rt"),
		Name:         req.Name,
		Address:      req.Address,
		Capabilities: req.Capabilities,
		Status:       req.Status,
		CreatedAt:    time.Now().Unix(),
	}
	if err := s.sessMgr.Store().SaveRuntimeNode(item); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleListRuntimeNodes(w http.ResponseWriter, r *http.Request) {
	items, err := s.sessMgr.Store().ListRuntimeNodes()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleGetRuntimeNode(w http.ResponseWriter, r *http.Request) {
	item, err := s.sessMgr.Store().GetRuntimeNode(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if item == nil {
		writeError(w, http.StatusNotFound, "runtime node not found")
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteRuntimeNode(w http.ResponseWriter, r *http.Request) {
	if err := s.sessMgr.Store().DeleteRuntimeNode(r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleCreateSkill(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Content     string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" || req.Content == "" {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	item := &core.Skill{
		ID:          core.GenerateID("sk"),
		Name:        req.Name,
		Description: req.Description,
		Content:     req.Content,
		CreatedAt:   time.Now().Unix(),
	}
	if err := s.sessMgr.Store().SaveSkill(item); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	items, err := s.sessMgr.Store().ListSkills()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleGetSkill(w http.ResponseWriter, r *http.Request) {
	item, err := s.sessMgr.Store().GetSkill(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if item == nil {
		writeError(w, http.StatusNotFound, "skill not found")
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteSkill(w http.ResponseWriter, r *http.Request) {
	if err := s.sessMgr.Store().DeleteSkill(r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectID   string          `json:"project_id"`
		WorkspaceID string          `json:"workspace_id"`
		RuntimeID   string          `json:"runtime_id"`
		Title       string          `json:"title"`
		Description string          `json:"description"`
		Kind        string          `json:"kind"`
		SkillID     string          `json:"skill_id"`
		Input       string          `json:"input"`
		Status      core.TaskStatus `json:"status"`
		AgentType   core.AgentType  `json:"agent_type"`
		SessionID   string          `json:"session_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ProjectID == "" || req.Title == "" {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.Status == "" {
		req.Status = core.TaskPending
	}
	now := time.Now().Unix()
	item := &core.Task{
		ID:          core.GenerateID("task"),
		ProjectID:   req.ProjectID,
		WorkspaceID: req.WorkspaceID,
		RuntimeID:   req.RuntimeID,
		Title:       req.Title,
		Description: req.Description,
		Kind:        req.Kind,
		SkillID:     req.SkillID,
		Input:       req.Input,
		Status:      req.Status,
		AgentType:   req.AgentType,
		SessionID:   req.SessionID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.sessMgr.Store().SaveTask(item); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	projectID := r.URL.Query().Get("project_id")
	items, err := s.sessMgr.Store().ListTasks(projectID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	item, err := s.sessMgr.Store().GetTask(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if item == nil {
		writeError(w, http.StatusNotFound, "task not found")
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	if err := s.sessMgr.Store().DeleteTask(r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleRetryTask(w http.ResponseWriter, r *http.Request) {
	item, err := s.sessMgr.Store().GetTask(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if item == nil {
		writeError(w, http.StatusNotFound, "task not found")
		return
	}
	now := time.Now().Unix()
	item.Status = core.TaskPending
	item.Error = ""
	item.Result = ""
	item.SessionID = ""
	item.StartedAt = nil
	item.CompletedAt = nil
	item.UpdatedAt = now
	if err := s.sessMgr.Store().SaveTask(item); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	item, err := s.sessMgr.Store().GetTask(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if item == nil {
		writeError(w, http.StatusNotFound, "task not found")
		return
	}
	if item.SessionID != "" {
		_ = s.sessMgr.StopSession(item.SessionID)
	}
	now := time.Now().Unix()
	item.Status = core.TaskCancelled
	item.UpdatedAt = now
	item.CompletedAt = &now
	if err := s.sessMgr.Store().SaveTask(item); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
}

// parseIntParam parses an integer query parameter.
func parseIntParam(r *http.Request, name string, defaultVal int) int {
	val := r.URL.Query().Get(name)
	if val == "" {
		return defaultVal
	}
	n, err := strconv.Atoi(val)
	if err != nil {
		return defaultVal
	}
	return n
}
