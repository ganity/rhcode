package store

import (
	"testing"
	"time"

	"github.com/user/rhcode/internal/core"
)

func TestSQLiteStoreSessions(t *testing.T) {
	store, err := NewSQLiteStore(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer store.Close()

	// Test Save and Get
	session := &core.Session{
		ID:           "sess-1",
		Name:         "Test Session",
		AgentType:    core.AgentClaude,
		Workspace:    "/tmp/workspace",
		Status:       core.StatusIdle,
		CreatedAt:    1000,
		LastActiveAt: 1000,
	}

	err = store.SaveSession(session)
	if err != nil {
		t.Fatalf("Failed to save session: %v", err)
	}

	got, err := store.GetSession("sess-1")
	if err != nil {
		t.Fatalf("Failed to get session: %v", err)
	}
	if got == nil {
		t.Fatal("Expected session, got nil")
	}
	if got.Name != "Test Session" {
		t.Errorf("Expected name 'Test Session', got '%s'", got.Name)
	}
	if got.AgentType != core.AgentClaude {
		t.Errorf("Expected agent type claude, got %s", got.AgentType)
	}

	// Test List
	sessions, err := store.ListSessions()
	if err != nil {
		t.Fatalf("Failed to list sessions: %v", err)
	}
	if len(sessions) != 1 {
		t.Errorf("Expected 1 session, got %d", len(sessions))
	}

	// Test Update
	session.Status = core.StatusWorking
	session.LastActiveAt = 2000
	err = store.SaveSession(session)
	if err != nil {
		t.Fatalf("Failed to update session: %v", err)
	}

	got, _ = store.GetSession("sess-1")
	if got.Status != core.StatusWorking {
		t.Errorf("Expected status working, got %s", got.Status)
	}

	// Test Delete
	err = store.DeleteSession("sess-1")
	if err != nil {
		t.Fatalf("Failed to delete session: %v", err)
	}

	got, _ = store.GetSession("sess-1")
	if got != nil {
		t.Error("Expected nil after delete")
	}
}

func TestSQLiteStoreSessionWithPausedAt(t *testing.T) {
	store, err := NewSQLiteStore(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer store.Close()

	pausedAt := int64(3000)
	session := &core.Session{
		ID:           "sess-2",
		Name:         "Paused Session",
		AgentType:    core.AgentCodex,
		Workspace:    "/tmp/ws2",
		Status:       core.StatusPaused,
		CreatedAt:    1000,
		LastActiveAt: 2000,
		PausedAt:     &pausedAt,
	}

	err = store.SaveSession(session)
	if err != nil {
		t.Fatalf("Failed to save session: %v", err)
	}

	got, _ := store.GetSession("sess-2")
	if got == nil {
		t.Fatal("Expected session, got nil")
	}
	if got.PausedAt == nil {
		t.Fatal("Expected PausedAt to be set")
	}
	if *got.PausedAt != pausedAt {
		t.Errorf("Expected PausedAt %d, got %d", pausedAt, *got.PausedAt)
	}
}

func TestSQLiteStoreApprovals(t *testing.T) {
	store, err := NewSQLiteStore(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer store.Close()

	// First create a session (foreign key)
	session := &core.Session{
		ID:           "sess-3",
		Name:         "Approval Test",
		AgentType:    core.AgentClaude,
		Workspace:    "/tmp/ws3",
		Status:       core.StatusWorking,
		CreatedAt:    1000,
		LastActiveAt: 1000,
	}
	store.SaveSession(session)

	// Test Save and Get
	approval := &core.ApprovalRequest{
		ID:             "appr-1",
		SessionID:      "sess-3",
		AgentType:      core.AgentClaude,
		Tool:           "bash",
		Description:    "rm -rf /tmp/test",
		Severity:       core.SeverityHigh,
		Status:         core.ApprovalPending,
		CreatedAt:      1000,
		ExpiresAt:      2000,
		IdempotencyKey: "key-1",
	}

	err = store.SaveApproval(approval)
	if err != nil {
		t.Fatalf("Failed to save approval: %v", err)
	}

	got, err := store.GetApproval("appr-1")
	if err != nil {
		t.Fatalf("Failed to get approval: %v", err)
	}
	if got == nil {
		t.Fatal("Expected approval, got nil")
	}
	if got.Tool != "bash" {
		t.Errorf("Expected tool 'bash', got '%s'", got.Tool)
	}
	if got.Severity != core.SeverityHigh {
		t.Errorf("Expected severity high, got %s", got.Severity)
	}

	// Test ListByStatus
	pending, err := store.ListApprovalsByStatus(core.ApprovalPending)
	if err != nil {
		t.Fatalf("Failed to list approvals: %v", err)
	}
	if len(pending) != 1 {
		t.Errorf("Expected 1 pending approval, got %d", len(pending))
	}

	// Test Update (approve)
	resolvedAt := int64(1500)
	got.Status = core.ApprovalApproved
	got.ResolvedAt = &resolvedAt
	got.ResolvedVia = "web"
	err = store.SaveApproval(got)
	if err != nil {
		t.Fatalf("Failed to update approval: %v", err)
	}

	got2, _ := store.GetApproval("appr-1")
	if got2.Status != core.ApprovalApproved {
		t.Errorf("Expected status approved, got %s", got2.Status)
	}

	// Test GetByIdempotencyKey
	got3, err := store.GetApprovalByIdempotencyKey("key-1")
	if err != nil {
		t.Fatalf("Failed to get by idempotency key: %v", err)
	}
	if got3 == nil {
		t.Fatal("Expected approval by idempotency key, got nil")
	}
	if got3.ID != "appr-1" {
		t.Errorf("Expected ID 'appr-1', got '%s'", got3.ID)
	}
}

func TestSQLiteStoreGetNonExistent(t *testing.T) {
	store, err := NewSQLiteStore(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer store.Close()

	got, err := store.GetSession("nonexistent")
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if got != nil {
		t.Error("Expected nil for non-existent session")
	}

	gotAppr, err := store.GetApproval("nonexistent")
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if gotAppr != nil {
		t.Error("Expected nil for non-existent approval")
	}
}

func TestSQLiteStoreTaskLayerCRUD(t *testing.T) {
	store, err := NewSQLiteStore(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer store.Close()

	project := &core.Project{ID: "prj-1", Name: "Project 1", CreatedAt: time.Now().Unix()}
	if err := store.SaveProject(project); err != nil {
		t.Fatalf("SaveProject: %v", err)
	}
	if got, _ := store.GetProject("prj-1"); got == nil || got.Name != "Project 1" {
		t.Fatalf("GetProject mismatch: %#v", got)
	}

	workspace := &core.Workspace{ID: "ws-1", ProjectID: "prj-1", Name: "Repo", Path: "/tmp/repo", CreatedAt: time.Now().Unix()}
	if err := store.SaveWorkspace(workspace); err != nil {
		t.Fatalf("SaveWorkspace: %v", err)
	}
	if got, _ := store.GetWorkspace("ws-1"); got == nil || got.Path != "/tmp/repo" {
		t.Fatalf("GetWorkspace mismatch: %#v", got)
	}

	skill := &core.Skill{ID: "sk-1", Name: "Skill", Type: "prompt-template", Content: "hello", CreatedAt: time.Now().Unix()}
	if err := store.SaveSkill(skill); err != nil {
		t.Fatalf("SaveSkill: %v", err)
	}
	if got, _ := store.GetSkill("sk-1"); got == nil || got.Type != "prompt-template" {
		t.Fatalf("GetSkill mismatch: %#v", got)
	}

	task := &core.Task{
		ID:          "task-1",
		ProjectID:   "prj-1",
		WorkspaceID: "ws-1",
		Title:       "Run",
		Kind:        "skill",
		SkillID:     "sk-1",
		Status:      core.TaskPending,
		CreatedAt:   time.Now().Unix(),
		UpdatedAt:   time.Now().Unix(),
	}
	if err := store.SaveTask(task); err != nil {
		t.Fatalf("SaveTask: %v", err)
	}
	if got, _ := store.GetTask("task-1"); got == nil || got.SkillID != "sk-1" {
		t.Fatalf("GetTask mismatch: %#v", got)
	}

	if err := store.SetSessionBinding("feishu", "ou_1", "sess-1"); err != nil {
		t.Fatalf("SetSessionBinding: %v", err)
	}
	if got, err := store.GetSessionBinding("feishu", "ou_1"); err != nil || got != "sess-1" {
		t.Fatalf("GetSessionBinding = %q err=%v", got, err)
	}
	if err := store.DeleteSessionBinding("feishu", "ou_1"); err != nil {
		t.Fatalf("DeleteSessionBinding: %v", err)
	}
}

func TestSQLiteStoreConsoleEvents(t *testing.T) {
	store, err := NewSQLiteStore(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer store.Close()

	sess := &core.Session{
		ID:           "sess-console",
		Name:         "Console Test",
		AgentType:    core.AgentCodex,
		Workspace:    "/tmp/console",
		Status:       core.StatusIdle,
		CreatedAt:    time.Now().Unix(),
		LastActiveAt: time.Now().Unix(),
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	seq, err := store.NextConsoleSeq(sess.ID)
	if err != nil {
		t.Fatalf("NextConsoleSeq initial: %v", err)
	}
	if seq != 1 {
		t.Fatalf("expected first seq 1, got %d", seq)
	}

	evt1 := &core.ConsoleEvent{
		ID:        "cev-1",
		SessionID: sess.ID,
		Seq:       seq,
		Type:      "user.input",
		Source:    "web",
		Role:      "user",
		Text:      "hello",
		Metadata:  map[string]any{"attachments": 2},
		CreatedAt: 111,
	}
	if err := store.SaveConsoleEvent(evt1); err != nil {
		t.Fatalf("SaveConsoleEvent evt1: %v", err)
	}

	seq, err = store.NextConsoleSeq(sess.ID)
	if err != nil {
		t.Fatalf("NextConsoleSeq second: %v", err)
	}
	if seq != 2 {
		t.Fatalf("expected second seq 2, got %d", seq)
	}

	evt2 := &core.ConsoleEvent{
		ID:        "cev-2",
		SessionID: sess.ID,
		Seq:       seq,
		Type:      "assistant.text",
		Source:    "runtime",
		Role:      "assistant",
		Text:      "world",
		CreatedAt: 222,
	}
	if err := store.SaveConsoleEvent(evt2); err != nil {
		t.Fatalf("SaveConsoleEvent evt2: %v", err)
	}

	events, err := store.ListConsoleEvents(sess.ID, 0, 10)
	if err != nil {
		t.Fatalf("ListConsoleEvents: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected 2 console events, got %d", len(events))
	}
	if events[0].Seq != 1 || events[1].Seq != 2 {
		t.Fatalf("unexpected sequence ordering: %#v", events)
	}
	if got := events[0].Metadata["attachments"]; got != float64(2) && got != 2 {
		t.Fatalf("expected attachments metadata 2, got %#v", got)
	}

	afterOne, err := store.ListConsoleEvents(sess.ID, 1, 10)
	if err != nil {
		t.Fatalf("ListConsoleEvents after seq: %v", err)
	}
	if len(afterOne) != 1 || afterOne[0].ID != "cev-2" {
		t.Fatalf("unexpected filtered result: %#v", afterOne)
	}
}
