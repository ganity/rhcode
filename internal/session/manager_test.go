package session

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/user/rhcode/internal/agent"
	"github.com/user/rhcode/internal/approval"
	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/pty"
	runtimepkg "github.com/user/rhcode/internal/runtime"
	clauderuntime "github.com/user/rhcode/internal/runtime/claude"
	"github.com/user/rhcode/internal/store"
)

type fakeRuntime struct {
	events            chan runtimepkg.Event
	sentPrompt        string
	sentAttachments   []core.Attachment
	currentStatus     core.SessionStatus
	agentSessionID    string
	startResumeID     string
	resolvedRequestID string
	resolvedApproved  bool
}

func newFakeRuntime() *fakeRuntime {
	return &fakeRuntime{
		events:         make(chan runtimepkg.Event, 8),
		currentStatus:  core.StatusIdle,
		agentSessionID: "agent-runtime-1",
	}
}

func (f *fakeRuntime) Start(ctx context.Context) error {
	f.startResumeID = f.agentSessionID
	return nil
}
func (f *fakeRuntime) Send(prompt string) error {
	f.sentPrompt = prompt
	return nil
}
func (f *fakeRuntime) ResolvePermissionRequest(requestID string, approved bool) error {
	f.resolvedRequestID = requestID
	f.resolvedApproved = approved
	return nil
}
func (f *fakeRuntime) SendWithAttachments(prompt string, attachments []core.Attachment) error {
	f.sentPrompt = prompt
	f.sentAttachments = append([]core.Attachment(nil), attachments...)
	return nil
}
func (f *fakeRuntime) Close() error                      { close(f.events); return nil }
func (f *fakeRuntime) Interrupt() error                  { return nil }
func (f *fakeRuntime) Events() <-chan runtimepkg.Event   { return f.events }
func (f *fakeRuntime) SessionID() string                 { return "sess-runtime" }
func (f *fakeRuntime) AgentSessionID() string            { return f.agentSessionID }
func (f *fakeRuntime) CurrentStatus() core.SessionStatus { return f.currentStatus }

type fakeAgent struct {
	inputs []string
	status core.SessionStatus
}

func (f *fakeAgent) Start(workspace string) error                                   { return nil }
func (f *fakeAgent) StartResume(workspace string, agentSessionID string) error      { return nil }
func (f *fakeAgent) Stop() error                                                    { f.status = core.StatusStopped; return nil }
func (f *fakeAgent) SendInput(input string) error                                   { f.inputs = append(f.inputs, input); return nil }
func (f *fakeAgent) ReadOutput() <-chan []byte                                      { return nil }
func (f *fakeAgent) GetStatus() core.SessionStatus                                  { return f.status }
func (f *fakeAgent) GetAgentSessionID() string                                      { return "fake-agent-1" }
func (f *fakeAgent) BuildResumeCommand(workspace string, sessionID string) []string { return nil }
func (f *fakeAgent) ConfigureHooks(workspace string, hookEndpoint string, approvalMode string) error {
	return nil
}
func (f *fakeAgent) SetCustomHooks(hooks agent.HookScriptsConfig) {}
func (f *fakeAgent) IsAlive() bool                                { return f.status != core.StatusStopped }
func (f *fakeAgent) Resize(rows, cols uint16) error               { return nil }
func (f *fakeAgent) SubscribeOutput(sub *pty.Subscriber)          {}
func (f *fakeAgent) UnsubscribeOutput(id string)                  {}

func TestCreateSession(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, err := store.NewSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer s.Close()

	mgr := NewManager(Config{
		Store:       s,
		PTyMgr:      pty.NewManager(),
		HookBase:    "http://localhost:8080/api/hooks",
		IdleTimeout: 30 * time.Minute,
	})

	// Need a real workspace directory
	workspace := t.TempDir()

	// Create Claude Code session (will fail to start claude CLI but tests the flow)
	sess, err := mgr.CreateSession("test-claude", core.AgentClaude, workspace)
	if err != nil {
		// Expected: claude CLI not installed
		t.Logf("CreateSession failed (expected if claude not installed): %v", err)
	}
	if sess != nil && sess.ApprovalMode != "permissive" {
		t.Fatalf("expected default approval mode permissive, got %q", sess.ApprovalMode)
	}
}

func TestCreateSessionDefaultsApprovalModeToConfiguredValue(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, err := store.NewSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer s.Close()

	mgr := NewManager(Config{
		Store:               s,
		PTyMgr:              pty.NewManager(),
		HookBase:            "http://localhost:8080/api/hooks",
		DefaultApprovalMode: "strict",
	})

	workspace := t.TempDir()
	sess, err := mgr.CreateSession("test-codex", core.AgentCodex, workspace)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if sess.ApprovalMode != "strict" {
		t.Fatalf("expected approval mode strict, got %q", sess.ApprovalMode)
	}
}

func TestForwardRuntimePermissionRequestCreatesApprovalAndResolvesRuntime(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, err := store.NewSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer s.Close()

	pushCh := make(chan approval.PushEvent, 8)
	var resolvedSessionID string
	var resolvedKey string
	var resolvedApproved bool
	broker := approval.NewBroker(approval.Config{
		Store:           s,
		ApprovalTimeout: time.Minute,
		PushChannel:     pushCh,
	})

	mgr := NewManager(Config{
		Store:          s,
		PTyMgr:         pty.NewManager(),
		HookBase:       "http://localhost:8080/api/hooks",
		ApprovalBroker: broker,
		OnApprovalResolved: func(sessionID string, idempotencyKey string, approved bool) {
			resolvedSessionID = sessionID
			resolvedKey = idempotencyKey
			resolvedApproved = approved
		},
	})

	sess := &core.Session{
		ID:           "sess-runtime-approval",
		Name:         "Runtime Approval",
		AgentType:    core.AgentClaude,
		Workspace:    t.TempDir(),
		Status:       core.StatusIdle,
		CreatedAt:    time.Now().Unix(),
		LastActiveAt: time.Now().Unix(),
	}
	if err := s.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	mgr.sessions[sess.ID] = sess

	fakeRT := newFakeRuntime()
	fakeRT.events = make(chan runtimepkg.Event, 8)
	mgr.runtimes[sess.ID] = fakeRT
	mgr.agents[sess.ID] = agent.NewRuntimeAdapter(fakeRT, agent.BaseConfig{
		SessionID: sess.ID,
		AgentType: sess.AgentType,
	})

	done := make(chan struct{})
	go func() {
		mgr.forwardRuntimeEvents(fakeRT)
		close(done)
	}()

	fakeRT.events <- runtimepkg.Event{
		SessionID:      sess.ID,
		Type:           runtimepkg.EventPermissionRequest,
		PermissionID:   "req-123",
		ToolName:       "Bash",
		ToolInput:      `{"command":"rm -rf /tmp/demo"}`,
		PermissionText: `Bash: {"command":"rm -rf /tmp/demo"}`,
		Timestamp:      time.Now(),
	}

	var created *core.ApprovalRequest
	select {
	case evt := <-pushCh:
		if evt.Action != "created" {
			t.Fatalf("unexpected push action: %s", evt.Action)
		}
		created = evt.Approval
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for approval creation")
	}

	if created == nil {
		t.Fatal("expected approval request")
	}
	if created.SessionID != sess.ID {
		t.Fatalf("approval session = %q, want %q", created.SessionID, sess.ID)
	}
	if created.Status != core.ApprovalPending {
		t.Fatalf("approval status = %q, want pending", created.Status)
	}
	if created.Severity != core.SeverityHigh {
		t.Fatalf("approval severity = %q, want high", created.Severity)
	}

	if _, err := broker.ResolveApproval(created.ID, true, "test"); err != nil {
		t.Fatalf("ResolveApproval: %v", err)
	}

	deadline := time.After(2 * time.Second)
	for fakeRT.resolvedRequestID == "" {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for runtime permission resolution")
		default:
			time.Sleep(20 * time.Millisecond)
		}
	}

	if fakeRT.resolvedRequestID != "req-123" {
		t.Fatalf("resolved request id = %q, want req-123", fakeRT.resolvedRequestID)
	}
	if !fakeRT.resolvedApproved {
		t.Fatal("expected runtime approval to be approved")
	}
	if resolvedSessionID != sess.ID || resolvedKey != "req-123" || !resolvedApproved {
		t.Fatalf("unexpected approval resolver callback: session=%q key=%q approved=%v", resolvedSessionID, resolvedKey, resolvedApproved)
	}

	close(fakeRT.events)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for forwardRuntimeEvents to exit")
	}
}

func TestApprovalModeAffectsRuntime(t *testing.T) {
	if !approvalModeAffectsRuntime(core.AgentClaude, "moderate", "permissive") {
		t.Fatal("expected Claude runtime to restart when entering permissive mode")
	}
	if !approvalModeAffectsRuntime(core.AgentClaude, "permissive", "strict") {
		t.Fatal("expected Claude runtime to restart when leaving permissive mode")
	}
	if approvalModeAffectsRuntime(core.AgentClaude, "strict", "moderate") {
		t.Fatal("did not expect Claude runtime restart when permissive state is unchanged")
	}
	if !approvalModeAffectsRuntime(core.AgentCodex, "moderate", "permissive") {
		t.Fatal("expected Codex runtime to restart when entering permissive mode")
	}
}

func TestNewSessionRuntimeClaudeMapsPermissiveToDangerouslySkipPermissions(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, err := store.NewSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer s.Close()

	mgr := NewManager(Config{
		Store:  s,
		PTyMgr: pty.NewManager(),
		ClaudeRuntimeConfig: core.ClaudeRuntimeConfig{
			BaseURL:                    "http://claude-gateway.local",
			AuthToken:                  "sk-test",
			DisableNonessentialTraffic: true,
			DangerouslySkipPermissions: false,
		},
	})

	rtPermissive, _, err := mgr.newSessionRuntime("sess-claude-perm", core.AgentClaude, t.TempDir(), "", "permissive", "")
	if err != nil {
		t.Fatalf("newSessionRuntime permissive: %v", err)
	}
	defer rtPermissive.Close()

	claudePermissive, ok := rtPermissive.(*clauderuntime.Session)
	if !ok {
		t.Fatalf("unexpected runtime type: %T", rtPermissive)
	}
	if !claudePermissive.DangerouslySkipPermissionsEnabled() {
		t.Fatal("expected permissive Claude runtime to enable dangerously skip permissions")
	}

	rtModerate, _, err := mgr.newSessionRuntime("sess-claude-mod", core.AgentClaude, t.TempDir(), "", "moderate", "")
	if err != nil {
		t.Fatalf("newSessionRuntime moderate: %v", err)
	}
	defer rtModerate.Close()

	claudeModerate, ok := rtModerate.(*clauderuntime.Session)
	if !ok {
		t.Fatalf("unexpected runtime type: %T", rtModerate)
	}
	if claudeModerate.DangerouslySkipPermissionsEnabled() {
		t.Fatal("expected non-permissive Claude runtime to keep dangerously skip permissions disabled")
	}
}

func TestForwardRuntimeEventsPersistsAgentSessionID(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, err := store.NewSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer s.Close()

	mgr := NewManager(Config{
		Store:    s,
		PTyMgr:   pty.NewManager(),
		HookBase: "http://localhost:8080/api/hooks",
	})

	sess := &core.Session{
		ID:           "sess-sync-agent-id",
		Name:         "Sync Agent ID",
		AgentType:    core.AgentClaude,
		Workspace:    t.TempDir(),
		Status:       core.StatusIdle,
		CreatedAt:    time.Now().Unix(),
		LastActiveAt: time.Now().Unix(),
	}
	if err := s.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	mgr.sessions[sess.ID] = sess

	fakeRT := newFakeRuntime()
	fakeRT.agentSessionID = "runtime-session-1"
	fakeRT.events = make(chan runtimepkg.Event, 1)
	mgr.runtimes[sess.ID] = fakeRT
	mgr.agents[sess.ID] = agent.NewRuntimeAdapter(fakeRT, agent.BaseConfig{
		SessionID: sess.ID,
		AgentType: sess.AgentType,
	})

	done := make(chan struct{})
	go func() {
		mgr.forwardRuntimeEvents(fakeRT)
		close(done)
	}()

	fakeRT.events <- runtimepkg.Event{
		SessionID: sess.ID,
		Type:      runtimepkg.EventSessionReady,
		Timestamp: time.Now(),
	}

	deadline := time.After(2 * time.Second)
	for sess.AgentSessionID != "runtime-session-1" {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for agent session id sync, got %q", sess.AgentSessionID)
		default:
			time.Sleep(20 * time.Millisecond)
		}
	}

	stored, err := s.GetSession(sess.ID)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if stored.AgentSessionID != "runtime-session-1" {
		t.Fatalf("stored AgentSessionID = %q, want runtime-session-1", stored.AgentSessionID)
	}

	close(fakeRT.events)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for forwardRuntimeEvents to exit")
	}
}

func TestListSessions(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, err := store.NewSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer s.Close()

	mgr := NewManager(Config{
		Store:       s,
		PTyMgr:      pty.NewManager(),
		HookBase:    "http://localhost:8080/api/hooks",
		IdleTimeout: 30 * time.Minute,
	})

	// Directly create sessions in store to test listing
	sess1 := &core.Session{
		ID:           "sess-1",
		Name:         "Test 1",
		AgentType:    core.AgentClaude,
		Workspace:    "/tmp/ws1",
		Status:       core.StatusIdle,
		CreatedAt:    time.Now().Unix(),
		LastActiveAt: time.Now().Unix(),
	}
	s.SaveSession(sess1)
	mgr.sessions["sess-1"] = sess1

	sess2 := &core.Session{
		ID:           "sess-2",
		Name:         "Test 2",
		AgentType:    core.AgentCodex,
		Workspace:    "/tmp/ws2",
		Status:       core.StatusWorking,
		CreatedAt:    time.Now().Unix(),
		LastActiveAt: time.Now().Unix(),
	}
	s.SaveSession(sess2)
	mgr.sessions["sess-2"] = sess2

	list := mgr.ListSessions()
	if len(list) != 2 {
		t.Errorf("Expected 2 sessions, got %d", len(list))
	}
}

func TestGetSession(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, err := store.NewSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer s.Close()

	mgr := NewManager(Config{
		Store:    s,
		PTyMgr:   pty.NewManager(),
		HookBase: "http://localhost:8080/api/hooks",
	})

	sess := &core.Session{
		ID:           "sess-x",
		Name:         "Test X",
		AgentType:    core.AgentClaude,
		Workspace:    "/tmp/wsx",
		Status:       core.StatusIdle,
		CreatedAt:    time.Now().Unix(),
		LastActiveAt: time.Now().Unix(),
	}
	mgr.sessions["sess-x"] = sess

	got, err := mgr.GetSession("sess-x")
	if err != nil {
		t.Fatalf("Failed to get session: %v", err)
	}
	if got.Name != "Test X" {
		t.Errorf("Expected name 'Test X', got '%s'", got.Name)
	}

	_, err = mgr.GetSession("nonexistent")
	if err == nil {
		t.Error("Expected error for non-existent session")
	}
}

func TestRestoreSessions(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, err := store.NewSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer s.Close()

	// Create a session in the store
	sess := &core.Session{
		ID:           "sess-restore",
		Name:         "Restore Test",
		AgentType:    core.AgentClaude,
		Workspace:    "/tmp/ws",
		Status:       core.StatusIdle,
		CreatedAt:    time.Now().Unix(),
		LastActiveAt: time.Now().Unix(),
	}
	s.SaveSession(sess)

	mgr := NewManager(Config{
		Store:    s,
		PTyMgr:   pty.NewManager(),
		HookBase: "http://localhost:8080/api/hooks",
	})

	err = mgr.RestoreSessions()
	if err != nil {
		t.Fatalf("Failed to restore sessions: %v", err)
	}

	got, err := mgr.GetSession("sess-restore")
	if err != nil {
		t.Fatalf("Failed to get restored session: %v", err)
	}
	// Should be paused after restore
	if got.Status != core.StatusPaused {
		t.Errorf("Expected paused status after restore, got %s", got.Status)
	}
}

func TestCreateSessionWorkspaceExclusive(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, err := store.NewSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer s.Close()

	mgr := NewManager(Config{
		Store:    s,
		HookBase: "http://localhost:8080/api/hooks",
	})

	ws := t.TempDir()
	mgr.sessions["sess-existing"] = &core.Session{
		ID:           "sess-existing",
		Name:         "Existing",
		AgentType:    core.AgentCodex,
		Workspace:    ws,
		Status:       core.StatusWorking,
		CreatedAt:    time.Now().Unix(),
		LastActiveAt: time.Now().Unix(),
	}

	if _, err := mgr.CreateSession("new", core.AgentCodex, ws); err == nil {
		t.Fatal("expected workspace exclusivity error")
	}
}

func TestGetWorkspacePath(t *testing.T) {
	// Absolute path
	result := getWorkspacePath("/base", "/absolute/path")
	if result != "/absolute/path" {
		t.Errorf("Expected /absolute/path, got %s", result)
	}

	// Relative path
	result = getWorkspacePath("/base", "relative")
	expected := "/base/relative"
	if result != expected {
		t.Errorf("Expected %s, got %s", expected, result)
	}
}

func TestPublishConsoleEventAndSubscribe(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, err := store.NewSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer s.Close()

	mgr := NewManager(Config{
		Store:    s,
		PTyMgr:   pty.NewManager(),
		HookBase: "http://localhost:8080/api/hooks",
	})

	sess := &core.Session{
		ID:           "sess-console",
		Name:         "Console Test",
		AgentType:    core.AgentCodex,
		Workspace:    t.TempDir(),
		Status:       core.StatusIdle,
		CreatedAt:    time.Now().Unix(),
		LastActiveAt: time.Now().Unix(),
	}
	if err := s.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	mgr.sessions[sess.ID] = sess

	sub, unsubscribe, err := mgr.SubscribeConsoleEvents(sess.ID, 4)
	if err != nil {
		t.Fatalf("SubscribeConsoleEvents: %v", err)
	}
	defer unsubscribe()

	evt, err := mgr.PublishConsoleEvent(&core.ConsoleEvent{
		SessionID: sess.ID,
		Type:      "assistant.text",
		Source:    "runtime",
		Role:      "assistant",
		Text:      "hello from runtime",
	})
	if err != nil {
		t.Fatalf("PublishConsoleEvent: %v", err)
	}
	if evt.Seq != 1 {
		t.Fatalf("expected seq 1, got %d", evt.Seq)
	}

	select {
	case got := <-sub:
		if got.Text != "hello from runtime" || got.Seq != 1 {
			t.Fatalf("unexpected subscriber event: %#v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for console subscriber event")
	}

	events, err := mgr.ListConsoleEvents(sess.ID, 0, 10)
	if err != nil {
		t.Fatalf("ListConsoleEvents: %v", err)
	}
	if len(events) != 1 || events[0].Text != "hello from runtime" {
		t.Fatalf("unexpected persisted events: %#v", events)
	}
}

func TestSendInputWithAttachmentsAndSourcePublishesConsoleEvent(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, err := store.NewSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer s.Close()

	mgr := NewManager(Config{
		Store:    s,
		PTyMgr:   pty.NewManager(),
		HookBase: "http://localhost:8080/api/hooks",
	})

	sess := &core.Session{
		ID:           "sess-input",
		Name:         "Input Test",
		AgentType:    core.AgentCodex,
		Workspace:    t.TempDir(),
		Status:       core.StatusIdle,
		CreatedAt:    time.Now().Unix(),
		LastActiveAt: time.Now().Unix(),
	}
	if err := s.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	mgr.sessions[sess.ID] = sess

	fakeRT := newFakeRuntime()
	fakeAG := &fakeAgent{status: core.StatusIdle}
	mgr.runtimes[sess.ID] = fakeRT
	mgr.agents[sess.ID] = fakeAG

	attachments := []core.Attachment{{
		Kind: "file",
		Name: "note.txt",
		Data: []byte("abc"),
	}}
	if err := mgr.SendInputWithAttachmentsAndSource(sess.ID, "check this\n", attachments, "web"); err != nil {
		t.Fatalf("SendInputWithAttachmentsAndSource attachments: %v", err)
	}
	if fakeRT.sentPrompt != "check this" {
		t.Fatalf("expected trimmed runtime prompt, got %q", fakeRT.sentPrompt)
	}
	if len(fakeRT.sentAttachments) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(fakeRT.sentAttachments))
	}

	if err := mgr.SendInputWithAttachmentsAndSource(sess.ID, "plain input\n", nil, "im"); err != nil {
		t.Fatalf("SendInputWithAttachmentsAndSource plain: %v", err)
	}
	if len(fakeAG.inputs) != 1 || fakeAG.inputs[0] != "plain input\n" {
		t.Fatalf("unexpected agent inputs: %#v", fakeAG.inputs)
	}

	events, err := mgr.ListConsoleEvents(sess.ID, 0, 10)
	if err != nil {
		t.Fatalf("ListConsoleEvents: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected 2 console events, got %d", len(events))
	}
	if events[0].Source != "web" || events[0].Type != "user.input" {
		t.Fatalf("unexpected first console event: %#v", events[0])
	}
	if got := events[0].Metadata["attachments"]; got != float64(1) && got != 1 {
		t.Fatalf("expected attachments metadata 1, got %#v", got)
	}
	if events[1].Source != "im" || events[1].Text != "plain input" {
		t.Fatalf("unexpected second console event: %#v", events[1])
	}
}

func TestSendInputWithSourceRunsShellBangCommand(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, err := store.NewSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer s.Close()

	workspace := t.TempDir()
	mgr := NewManager(Config{
		Store:    s,
		PTyMgr:   pty.NewManager(),
		HookBase: "http://localhost:8080/api/hooks",
	})

	sess := &core.Session{
		ID:           "sess-shell-ok",
		Name:         "Shell Test",
		AgentType:    core.AgentCodex,
		Workspace:    workspace,
		Status:       core.StatusIdle,
		CreatedAt:    time.Now().Unix(),
		LastActiveAt: time.Now().Unix(),
	}
	if err := s.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	mgr.sessions[sess.ID] = sess
	mgr.runtimes[sess.ID] = newFakeRuntime()
	fakeAG := &fakeAgent{status: core.StatusIdle}
	mgr.agents[sess.ID] = fakeAG
	runtimeSub, unsubscribe, err := mgr.SubscribeRuntimeEvents(sess.ID, 8)
	if err != nil {
		t.Fatalf("SubscribeRuntimeEvents: %v", err)
	}
	defer unsubscribe()

	if err := mgr.SendInputWithSource(sess.ID, "!pwd\n", "im"); err != nil {
		t.Fatalf("SendInputWithSource shell: %v", err)
	}
	if len(fakeAG.inputs) != 0 {
		t.Fatalf("expected shell command not to hit agent, got %#v", fakeAG.inputs)
	}

	events, err := mgr.ListConsoleEvents(sess.ID, 0, 10)
	if err != nil {
		t.Fatalf("ListConsoleEvents: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("expected 3 console events, got %d", len(events))
	}
	if events[0].Type != "user.input" || events[0].Text != "!pwd" {
		t.Fatalf("unexpected first event: %#v", events[0])
	}
	if events[1].Type != "tool.use" || events[1].ToolName != "shell" || events[1].Text != "pwd" {
		t.Fatalf("unexpected tool.use event: %#v", events[1])
	}
	if events[2].Type != "tool.result" || events[2].ToolName != "shell" {
		t.Fatalf("unexpected tool.result event: %#v", events[2])
	}
	if strings.TrimSpace(events[2].Text) != workspace {
		t.Fatalf("expected pwd output %q, got %q", workspace, events[2].Text)
	}

	var runtimeEvents []runtimepkg.Event
	deadline := time.After(2 * time.Second)
	for len(runtimeEvents) < 3 {
		select {
		case evt := <-runtimeSub:
			runtimeEvents = append(runtimeEvents, evt)
		case <-deadline:
			t.Fatalf("timed out waiting for runtime events, got %#v", runtimeEvents)
		}
	}
	if runtimeEvents[0].Type != runtimepkg.EventToolUse || runtimeEvents[0].ToolInput != "pwd" {
		t.Fatalf("unexpected first runtime event: %#v", runtimeEvents[0])
	}
	if runtimeEvents[1].Type != runtimepkg.EventToolResult || strings.TrimSpace(runtimeEvents[1].ToolResult) != workspace {
		t.Fatalf("unexpected second runtime event: %#v", runtimeEvents[1])
	}
	if runtimeEvents[2].Type != runtimepkg.EventSessionDone {
		t.Fatalf("unexpected third runtime event: %#v", runtimeEvents[2])
	}
}

func TestSendInputWithSourceRunsShellBangCommandFailure(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, err := store.NewSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer s.Close()

	workspace := t.TempDir()
	mgr := NewManager(Config{
		Store:    s,
		PTyMgr:   pty.NewManager(),
		HookBase: "http://localhost:8080/api/hooks",
	})

	sess := &core.Session{
		ID:           "sess-shell-fail",
		Name:         "Shell Fail Test",
		AgentType:    core.AgentCodex,
		Workspace:    workspace,
		Status:       core.StatusIdle,
		CreatedAt:    time.Now().Unix(),
		LastActiveAt: time.Now().Unix(),
	}
	if err := s.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	mgr.sessions[sess.ID] = sess
	mgr.runtimes[sess.ID] = newFakeRuntime()
	mgr.agents[sess.ID] = &fakeAgent{status: core.StatusIdle}
	runtimeSub, unsubscribe, err := mgr.SubscribeRuntimeEvents(sess.ID, 8)
	if err != nil {
		t.Fatalf("SubscribeRuntimeEvents: %v", err)
	}
	defer unsubscribe()

	err = mgr.SendInputWithSource(sess.ID, "!exit 7\n", "web")
	if err != nil {
		t.Fatalf("expected shell failure to be reported via events, got error: %v", err)
	}

	events, listErr := mgr.ListConsoleEvents(sess.ID, 0, 10)
	if listErr != nil {
		t.Fatalf("ListConsoleEvents: %v", listErr)
	}
	if len(events) != 3 {
		t.Fatalf("expected 3 console events, got %d", len(events))
	}
	if events[2].Type != "tool.result" || events[2].Status != "failed" {
		t.Fatalf("unexpected failed tool.result event: %#v", events[2])
	}
	if got := events[2].Metadata["exit_code"]; got != float64(7) && got != 7 {
		t.Fatalf("expected exit_code 7, got %#v", got)
	}
	if !strings.Contains(events[2].Text, "exit code: 7") {
		t.Fatalf("expected exit code in result text, got %q", events[2].Text)
	}

	var runtimeEvents []runtimepkg.Event
	deadline := time.After(2 * time.Second)
	for len(runtimeEvents) < 3 {
		select {
		case evt := <-runtimeSub:
			runtimeEvents = append(runtimeEvents, evt)
		case <-deadline:
			t.Fatalf("timed out waiting for runtime events, got %#v", runtimeEvents)
		}
	}
	if runtimeEvents[0].Type != runtimepkg.EventToolUse {
		t.Fatalf("unexpected first runtime event: %#v", runtimeEvents[0])
	}
	if runtimeEvents[1].Type != runtimepkg.EventToolResult || runtimeEvents[1].ToolStatus != "failed" {
		t.Fatalf("unexpected second runtime event: %#v", runtimeEvents[1])
	}
	if runtimeEvents[2].Type != runtimepkg.EventSessionError || runtimeEvents[2].Err == nil {
		t.Fatalf("unexpected third runtime event: %#v", runtimeEvents[2])
	}
}

func TestMain(m *testing.M) {
	os.Exit(m.Run())
}
