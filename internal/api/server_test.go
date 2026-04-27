package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/user/rhcode/internal/approval"
	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/event"
	"github.com/user/rhcode/internal/hook"
	"github.com/user/rhcode/internal/pty"
	"github.com/user/rhcode/internal/session"
	"github.com/user/rhcode/internal/store"
)

func setupTestServer(t *testing.T) (*Server, *store.SQLiteStore) {
	t.Helper()

	dbPath := t.TempDir() + "/test.db"
	s, err := store.NewSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}

	ptyMgr := pty.NewManager()
	eventEng := event.NewEngine(event.Config{EventStore: s, BufferSize: 100})
	pushCh := make(chan approval.PushEvent, 64)
	approvalCh := make(chan hook.ApprovalEvent, 64)
	notifyCh := make(chan hook.NotificationEvent, 64)
	hookHandler := hook.NewHandler(approvalCh, notifyCh, "moderate")

	broker := approval.NewBroker(approval.Config{
		Store:           s,
		ApprovalTimeout: 5 * time.Minute,
		PushChannel:     pushCh,
		OnResolved: func(sessionID string, idempotencyKey string, approved bool) {
			hookHandler.ResolveApproval(sessionID, idempotencyKey, approved)
		},
	})

	// Forward hook events to broker
	go func() {
		for evt := range approvalCh {
			broker.ProcessHookEvent(evt)
		}
	}()

	sessMgr := session.NewManager(session.Config{
		Store:       s,
		PTyMgr:      ptyMgr,
		HookBase:    "http://localhost:8080/api/hooks",
		IdleTimeout: 30 * time.Minute,
		ClaudeRuntimeConfig: core.ClaudeRuntimeConfig{
			DangerouslySkipPermissions: true,
		},
	})

	configPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(configPath, []byte(`# test config
[claude_code]
default_model = ""
base_url = ""
auth_token = ""
disable_nonessential_traffic = false
dangerously_skip_permissions = true
`), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	server := NewServer(Config{
		Addr:       ":0",
		SessMgr:    sessMgr,
		Broker:     broker,
		HookMgr:    hookHandler,
		EventEng:   eventEng,
		ConfigPath: configPath,
	})

	return server, s
}

func TestListSessionsEmpty(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	req := httptest.NewRequest("GET", "/api/sessions", nil)
	w := httptest.NewRecorder()
	server.handleListSessions(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("Expected 200, got %d", w.Code)
	}

	var sessions []*core.Session
	json.NewDecoder(w.Body).Decode(&sessions)
	if len(sessions) != 0 {
		t.Errorf("Expected empty list, got %d", len(sessions))
	}
}

func TestGetSessionNotFound(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	req := httptest.NewRequest("GET", "/api/sessions/nonexistent", nil)
	req.SetPathValue("id", "nonexistent")
	w := httptest.NewRecorder()
	server.handleGetSession(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("Expected 404, got %d", w.Code)
	}
}

func TestGetSessionIncludesRuntimeDiagnostics(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	sess := &core.Session{
		ID:             "sess-runtime-diag",
		Name:           "Runtime Diag Session",
		AgentType:      core.AgentCodex,
		Workspace:      t.TempDir(),
		Status:         core.StatusPaused,
		AgentSessionID: "thr_persisted",
		ApprovalMode:   "moderate",
		CreatedAt:      time.Now().Unix(),
		LastActiveAt:   time.Now().Unix(),
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if err := server.sessMgr.RestoreSessions(); err != nil {
		t.Fatalf("RestoreSessions: %v", err)
	}

	req := httptest.NewRequest("GET", "/api/sessions/"+sess.ID, nil)
	req.SetPathValue("id", sess.ID)
	w := httptest.NewRecorder()
	server.handleGetSession(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", w.Code)
	}

	var resp map[string]any
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	runtimeDiag, ok := resp["runtime"].(map[string]any)
	if !ok {
		t.Fatalf("runtime diagnostics missing: %#v", resp)
	}
	if runtimeDiag["agent_session_id"] != "thr_persisted" {
		t.Fatalf("agent_session_id = %#v, want thr_persisted", runtimeDiag["agent_session_id"])
	}
}

func TestDeleteSessionNotFound(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	req := httptest.NewRequest("DELETE", "/api/sessions/nonexistent", nil)
	req.SetPathValue("id", "nonexistent")
	w := httptest.NewRecorder()
	server.handleDeleteSession(w, req)

	// DeleteSession returns 200 even for non-existent (idempotent delete)
	if w.Code != http.StatusOK {
		t.Errorf("Expected 200, got %d", w.Code)
	}
}

func TestGetClaudeSettings(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	server.sessMgr.SetClaudeRuntimeConfig(core.ClaudeRuntimeConfig{
		BaseURL:                    "http://example.test",
		AuthToken:                  "sk-test-secret",
		DisableNonessentialTraffic: true,
		DangerouslySkipPermissions: true,
	})

	req := httptest.NewRequest("GET", "/api/settings/claude", nil)
	w := httptest.NewRecorder()
	server.handleGetClaudeSettings(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", w.Code)
	}
	var resp map[string]any
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if resp["base_url"] != "http://example.test" {
		t.Fatalf("unexpected base_url: %#v", resp["base_url"])
	}
	if resp["has_auth_token"] != true {
		t.Fatalf("expected has_auth_token=true, got %#v", resp["has_auth_token"])
	}
	if resp["dangerously_skip_permissions"] != true {
		t.Fatalf("unexpected skip permissions flag: %#v", resp["dangerously_skip_permissions"])
	}
}

func TestSetClaudeSettings(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	body := bytes.NewBufferString(`{
		"base_url":"http://claude-gateway.local",
		"auth_token":"sk-updated",
		"update_auth_token":true,
		"disable_nonessential_traffic":true,
		"dangerously_skip_permissions":false
	}`)
	req := httptest.NewRequest("PUT", "/api/settings/claude", body)
	w := httptest.NewRecorder()
	server.handleSetClaudeSettings(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	cfg := server.sessMgr.GetClaudeRuntimeConfig()
	if cfg.BaseURL != "http://claude-gateway.local" {
		t.Fatalf("unexpected base_url: %#v", cfg.BaseURL)
	}
	if cfg.AuthToken != "sk-updated" {
		t.Fatalf("unexpected auth token: %#v", cfg.AuthToken)
	}
	if !cfg.DisableNonessentialTraffic {
		t.Fatal("expected disable_nonessential_traffic=true")
	}
	if cfg.DangerouslySkipPermissions {
		t.Fatal("expected dangerously_skip_permissions=false")
	}
}

func TestPauseSessionNotFound(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	req := httptest.NewRequest("POST", "/api/sessions/nonexistent/pause", nil)
	req.SetPathValue("id", "nonexistent")
	w := httptest.NewRecorder()
	server.handlePauseSession(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("Expected 400, got %d", w.Code)
	}
}

func TestListApprovals(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	req := httptest.NewRequest("GET", "/api/approvals", nil)
	w := httptest.NewRecorder()
	server.handleListApprovals(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("Expected 200, got %d", w.Code)
	}
}

func TestApproveNonExistent(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	req := httptest.NewRequest("POST", "/api/approvals/nonexistent/approve", nil)
	req.SetPathValue("id", "nonexistent")
	w := httptest.NewRecorder()
	server.handleApprove(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("Expected 404, got %d", w.Code)
	}
}

func TestRejectNonExistent(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	req := httptest.NewRequest("POST", "/api/approvals/nonexistent/reject", nil)
	req.SetPathValue("id", "nonexistent")
	w := httptest.NewRecorder()
	server.handleReject(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("Expected 404, got %d", w.Code)
	}
}

func TestHookPreToolUse(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	payload := hook.PreToolUsePayload{
		ToolName:  "bash",
		ToolInput: map[string]interface{}{"command": "ls -la"},
		SessionID: "test-session",
	}
	body, _ := json.Marshal(payload)

	req := httptest.NewRequest("POST", "/api/hooks/pre-tool-use", bytes.NewReader(body))
	w := httptest.NewRecorder()
	server.handlePreToolUse(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("Expected 200, got %d", w.Code)
	}

	var resp hook.HookResponse
	json.NewDecoder(w.Body).Decode(&resp)
	if resp.Decision != "allow" {
		t.Errorf("Expected allow for safe command, got %s", resp.Decision)
	}
}

func TestHookPreToolUseDangerous(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	payload := hook.PreToolUsePayload{
		ToolName:  "bash",
		ToolInput: map[string]interface{}{"command": "rm -rf /tmp/test"},
		SessionID: "test-session",
	}
	body, _ := json.Marshal(payload)

	req := httptest.NewRequest("POST", "/api/hooks/pre-tool-use", bytes.NewReader(body))

	// HandlePreToolUse now blocks until approval is resolved,
	// so we need to run it in a goroutine and resolve via broker.
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		server.handlePreToolUse(w, req)
		close(done)
	}()

	// Wait for the approval to appear in the broker
	var appr *core.ApprovalRequest
	for i := 0; i < 50; i++ {
		pending := server.broker.GetPending()
		if len(pending) > 0 {
			appr = pending[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if appr == nil {
		t.Fatal("Timed out waiting for approval to appear")
	}

	// Approve it
	server.broker.ResolveApproval(appr.ID, true, "test")

	// Wait for the response
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Timed out waiting for handlePreToolUse to complete")
	}

	if w.Code != http.StatusOK {
		t.Errorf("Expected 200, got %d", w.Code)
	}

	var resp hook.HookResponse
	json.NewDecoder(w.Body).Decode(&resp)
	if resp.Decision != "allow" {
		t.Errorf("Expected allow after approval, got %s", resp.Decision)
	}
	if resp.ExitCode != 0 {
		t.Errorf("Expected exit code 0 after approval, got %d", resp.ExitCode)
	}
}

func TestHookNotification(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	payload := hook.NotificationPayload{
		Title:     "Test",
		Message:   "Test notification",
		Level:     "info",
		SessionID: "test-session",
	}
	body, _ := json.Marshal(payload)

	req := httptest.NewRequest("POST", "/api/hooks/notification", bytes.NewReader(body))
	w := httptest.NewRecorder()
	server.handleNotification(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("Expected 200, got %d", w.Code)
	}
}

func TestAuthMiddleware(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()
	server.authToken = "secret-token"

	handler := server.auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// No auth header
	req := httptest.NewRequest("GET", "/api/sessions", nil)
	w := httptest.NewRecorder()
	handler(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("Expected 401 without auth, got %d", w.Code)
	}

	// Wrong token
	req = httptest.NewRequest("GET", "/api/sessions", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	w = httptest.NewRecorder()
	handler(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("Expected 401 with wrong token, got %d", w.Code)
	}

	// Correct token
	req = httptest.NewRequest("GET", "/api/sessions", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	w = httptest.NewRecorder()
	handler(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("Expected 200 with correct token, got %d", w.Code)
	}
}

func TestSendInputNoSession(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	body, _ := json.Marshal(map[string]string{"input": "hello"})
	req := httptest.NewRequest("POST", "/api/sessions/nonexistent/input", bytes.NewReader(body))
	req.SetPathValue("id", "nonexistent")
	w := httptest.NewRecorder()
	server.handleSendInput(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("Expected 400, got %d", w.Code)
	}
}

func TestSendInputInvalidAttachmentPayload(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	body, _ := json.Marshal(map[string]any{
		"input": "hello",
		"attachments": []map[string]string{{
			"kind": "file",
			"name": "bad.txt",
			"data": "%%%not-base64%%%",
		}},
	})
	req := httptest.NewRequest("POST", "/api/sessions/nonexistent/input", bytes.NewReader(body))
	req.SetPathValue("id", "nonexistent")
	w := httptest.NewRecorder()
	server.handleSendInput(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("Expected 400, got %d", w.Code)
	}
}

func TestHandleSessionConsoleEvents(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	sess := &core.Session{
		ID:           "sess-console",
		Name:         "Console Session",
		AgentType:    core.AgentCodex,
		Workspace:    t.TempDir(),
		Status:       core.StatusIdle,
		CreatedAt:    time.Now().Unix(),
		LastActiveAt: time.Now().Unix(),
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if err := server.sessMgr.Store().SaveConsoleEvent(&core.ConsoleEvent{
		ID:        "cev-1",
		SessionID: sess.ID,
		Seq:       1,
		Type:      "user.input",
		Source:    "web",
		Text:      "first",
		CreatedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatalf("SaveConsoleEvent 1: %v", err)
	}
	if err := server.sessMgr.Store().SaveConsoleEvent(&core.ConsoleEvent{
		ID:        "cev-2",
		SessionID: sess.ID,
		Seq:       2,
		Type:      "assistant.text",
		Source:    "runtime",
		Text:      "second",
		CreatedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatalf("SaveConsoleEvent 2: %v", err)
	}

	req := httptest.NewRequest("GET", "/api/sessions/"+sess.ID+"/console-events?after_seq=1&limit=10", nil)
	req.SetPathValue("id", sess.ID)
	w := httptest.NewRecorder()
	server.handleSessionConsoleEvents(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", w.Code)
	}

	var resp struct {
		Events []*core.ConsoleEvent `json:"events"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("Decode response: %v", err)
	}
	if len(resp.Events) != 1 || resp.Events[0].ID != "cev-2" {
		t.Fatalf("unexpected console events response: %#v", resp.Events)
	}
}

func TestHandleSessionConsoleWSReplaysAndStreams(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	sess := &core.Session{
		ID:           "sess-console-ws",
		Name:         "Console WS Session",
		AgentType:    core.AgentCodex,
		Workspace:    t.TempDir(),
		Status:       core.StatusIdle,
		CreatedAt:    time.Now().Unix(),
		LastActiveAt: time.Now().Unix(),
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if err := server.sessMgr.RestoreSessions(); err != nil {
		t.Fatalf("RestoreSessions: %v", err)
	}
	if err := server.sessMgr.Store().SaveConsoleEvent(&core.ConsoleEvent{
		ID:        "cev-1",
		SessionID: sess.ID,
		Seq:       1,
		Type:      "user.input",
		Source:    "web",
		Text:      "before connect",
		CreatedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatalf("SaveConsoleEvent replay 1: %v", err)
	}
	if err := server.sessMgr.Store().SaveConsoleEvent(&core.ConsoleEvent{
		ID:        "cev-2",
		SessionID: sess.ID,
		Seq:       2,
		Type:      "assistant.text",
		Source:    "runtime",
		Text:      "replay me",
		CreatedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatalf("SaveConsoleEvent replay 2: %v", err)
	}

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/session-console/" + sess.ID + "?after_seq=1"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("Dial websocket: %v", err)
	}
	defer conn.Close()

	readEvent := func() *core.ConsoleEvent {
		t.Helper()
		if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatalf("SetReadDeadline: %v", err)
		}
		_, msg, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("ReadMessage: %v", err)
		}
		var evt core.ConsoleEvent
		if err := json.Unmarshal(msg, &evt); err != nil {
			t.Fatalf("Unmarshal event: %v", err)
		}
		return &evt
	}

	replay := readEvent()
	if replay.ID != "cev-2" || replay.Seq != 2 {
		t.Fatalf("unexpected replay event: %#v", replay)
	}

	if _, err := server.sessMgr.PublishConsoleEvent(&core.ConsoleEvent{
		SessionID: sess.ID,
		Type:      "session.control",
		Source:    "system",
		Text:      "live event",
	}); err != nil {
		t.Fatalf("PublishConsoleEvent live: %v", err)
	}

	live := readEvent()
	if live.Text != "live event" || live.Seq != 3 {
		t.Fatalf("unexpected live event: %#v", live)
	}
}

func TestProjectAndTaskCRUD(t *testing.T) {
	server, store := setupTestServer(t)
	defer store.Close()

	projectBody, _ := json.Marshal(map[string]string{
		"name":        "Project A",
		"description": "test",
	})
	req := httptest.NewRequest("POST", "/api/projects", bytes.NewReader(projectBody))
	w := httptest.NewRecorder()
	server.handleCreateProject(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("Expected 201, got %d", w.Code)
	}
	var project core.Project
	_ = json.NewDecoder(w.Body).Decode(&project)
	if project.ID == "" {
		t.Fatal("expected project id")
	}

	workspaceBody, _ := json.Marshal(map[string]string{
		"project_id": project.ID,
		"name":       "Repo",
		"path":       "/tmp/repo",
	})
	req = httptest.NewRequest("POST", "/api/workspaces", bytes.NewReader(workspaceBody))
	w = httptest.NewRecorder()
	server.handleCreateWorkspace(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("Expected 201, got %d", w.Code)
	}
	var workspace core.Workspace
	_ = json.NewDecoder(w.Body).Decode(&workspace)

	taskBody, _ := json.Marshal(map[string]any{
		"project_id":   project.ID,
		"workspace_id": workspace.ID,
		"title":        "Task 1",
		"kind":         "prompt",
		"input":        "echo hi",
		"status":       core.TaskPending,
		"agent_type":   core.AgentCodex,
	})
	req = httptest.NewRequest("POST", "/api/tasks", bytes.NewReader(taskBody))
	w = httptest.NewRecorder()
	server.handleCreateTask(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("Expected 201, got %d", w.Code)
	}

	req = httptest.NewRequest("GET", "/api/tasks", nil)
	w = httptest.NewRecorder()
	server.handleListTasks(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", w.Code)
	}

	var tasks []*core.Task
	_ = json.NewDecoder(w.Body).Decode(&tasks)
	if len(tasks) == 0 {
		t.Fatal("expected tasks")
	}
	taskID := tasks[0].ID

	req = httptest.NewRequest("POST", "/api/tasks/"+taskID+"/retry", nil)
	req.SetPathValue("id", taskID)
	w = httptest.NewRecorder()
	server.handleRetryTask(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 retry, got %d", w.Code)
	}

	req = httptest.NewRequest("POST", "/api/tasks/"+taskID+"/cancel", nil)
	req.SetPathValue("id", taskID)
	w = httptest.NewRecorder()
	server.handleCancelTask(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 cancel, got %d", w.Code)
	}
}
