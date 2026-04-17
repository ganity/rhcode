package store

import (
	"testing"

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
