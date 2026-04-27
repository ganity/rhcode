package approval

import (
	"testing"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/hook"
	"github.com/user/rhcode/internal/store"
)

func TestRequestAndResolveApproval(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	pushCh := make(chan PushEvent, 10)
	broker := NewBroker(Config{
		Store:           s,
		ApprovalTimeout: 5 * time.Minute,
		PushChannel:     pushCh,
	})

	// Create a session first (FK constraint)
	s.SaveSession(&core.Session{
		ID: "sess-1", Name: "Test", AgentType: core.AgentClaude,
		Workspace: "/tmp", Status: core.StatusIdle,
		CreatedAt: time.Now().Unix(), LastActiveAt: time.Now().Unix(),
	})

	// Request approval
	event := hook.ApprovalEvent{
		SessionID:      "sess-1",
		Tool:           "bash",
		Description:    "rm -rf /tmp/test",
		Severity:       core.SeverityHigh,
		IdempotencyKey: "key-1",
	}

	req, err := broker.RequestApproval(event)
	if err != nil {
		t.Fatalf("RequestApproval failed: %v", err)
	}

	if req.Status != core.ApprovalPending {
		t.Errorf("Expected pending status, got %s", req.Status)
	}
	if req.Tool != "bash" {
		t.Errorf("Expected tool 'bash', got '%s'", req.Tool)
	}

	// Check push event
	select {
	case evt := <-pushCh:
		if evt.Action != "created" {
			t.Errorf("Expected action 'created', got '%s'", evt.Action)
		}
	default:
		t.Error("Expected push event")
	}

	// Approve it
	resolved, err := broker.ResolveApproval(req.ID, true, "web")
	if err != nil {
		t.Fatalf("ResolveApproval failed: %v", err)
	}

	if resolved.Status != core.ApprovalApproved {
		t.Errorf("Expected approved status, got %s", resolved.Status)
	}
	if resolved.ResolvedVia != "web" {
		t.Errorf("Expected resolved_via 'web', got '%s'", resolved.ResolvedVia)
	}

	// Check resolution push event
	select {
	case evt := <-pushCh:
		if evt.Action != "resolved" {
			t.Errorf("Expected action 'resolved', got '%s'", evt.Action)
		}
	default:
		t.Error("Expected push event")
	}
}

func TestIdempotentApproval(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	broker := NewBroker(Config{
		Store:           s,
		ApprovalTimeout: 5 * time.Minute,
	})

	s.SaveSession(&core.Session{
		ID: "sess-2", Name: "Test", AgentType: core.AgentClaude,
		Workspace: "/tmp", Status: core.StatusIdle,
		CreatedAt: time.Now().Unix(), LastActiveAt: time.Now().Unix(),
	})

	event := hook.ApprovalEvent{
		SessionID:      "sess-2",
		Tool:           "bash",
		Description:    "rm -rf /tmp",
		Severity:       core.SeverityHigh,
		IdempotencyKey: "idem-key-1",
	}

	req1, _ := broker.RequestApproval(event)
	req2, _ := broker.RequestApproval(event) // Same idempotency key

	if req1.ID != req2.ID {
		t.Errorf("Idempotent request should return same approval, got %s vs %s", req1.ID, req2.ID)
	}
}

func TestRejectApproval(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	broker := NewBroker(Config{
		Store:           s,
		ApprovalTimeout: 5 * time.Minute,
	})

	s.SaveSession(&core.Session{
		ID: "sess-3", Name: "Test", AgentType: core.AgentClaude,
		Workspace: "/tmp", Status: core.StatusIdle,
		CreatedAt: time.Now().Unix(), LastActiveAt: time.Now().Unix(),
	})

	event := hook.ApprovalEvent{
		SessionID:      "sess-3",
		Tool:           "bash",
		Description:    "dangerous cmd",
		Severity:       core.SeverityHigh,
		IdempotencyKey: "key-reject",
	}

	req, _ := broker.RequestApproval(event)
	resolved, _ := broker.ResolveApproval(req.ID, false, "telegram")

	if resolved.Status != core.ApprovalRejected {
		t.Errorf("Expected rejected status, got %s", resolved.Status)
	}
}

func TestDoubleResolution(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	broker := NewBroker(Config{
		Store:           s,
		ApprovalTimeout: 5 * time.Minute,
	})

	s.SaveSession(&core.Session{
		ID: "sess-4", Name: "Test", AgentType: core.AgentClaude,
		Workspace: "/tmp", Status: core.StatusIdle,
		CreatedAt: time.Now().Unix(), LastActiveAt: time.Now().Unix(),
	})

	event := hook.ApprovalEvent{
		SessionID:      "sess-4",
		Tool:           "bash",
		Description:    "test",
		Severity:       core.SeverityMedium,
		IdempotencyKey: "key-double",
	}

	req, _ := broker.RequestApproval(event)

	// First resolution
	resolved1, _ := broker.ResolveApproval(req.ID, true, "web")
	if resolved1.Status != core.ApprovalApproved {
		t.Errorf("Expected approved, got %s", resolved1.Status)
	}

	// Second resolution (should be idempotent)
	resolved2, _ := broker.ResolveApproval(req.ID, false, "telegram")
	if resolved2.Status != core.ApprovalApproved {
		t.Errorf("Expected first resolution to stick (approved), got %s", resolved2.Status)
	}
}

func TestGetPending(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	broker := NewBroker(Config{
		Store:           s,
		ApprovalTimeout: 5 * time.Minute,
	})

	s.SaveSession(&core.Session{
		ID: "sess-5", Name: "Test", AgentType: core.AgentClaude,
		Workspace: "/tmp", Status: core.StatusIdle,
		CreatedAt: time.Now().Unix(), LastActiveAt: time.Now().Unix(),
	})

	pending := broker.GetPending()
	if len(pending) != 0 {
		t.Errorf("Expected 0 pending, got %d", len(pending))
	}

	broker.RequestApproval(hook.ApprovalEvent{
		SessionID: "sess-5", Tool: "bash", Description: "test1",
		Severity: core.SeverityMedium, IdempotencyKey: "p1",
	})
	broker.RequestApproval(hook.ApprovalEvent{
		SessionID: "sess-5", Tool: "bash", Description: "test2",
		Severity: core.SeverityHigh, IdempotencyKey: "p2",
	})

	pending = broker.GetPending()
	if len(pending) != 2 {
		t.Errorf("Expected 2 pending, got %d", len(pending))
	}
}

func TestRequestApprovalDerivesAgentTypeFromSession(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	broker := NewBroker(Config{
		Store:           s,
		ApprovalTimeout: 5 * time.Minute,
	})

	s.SaveSession(&core.Session{
		ID: "sess-agent-type", Name: "Test", AgentType: core.AgentCodex,
		Workspace: "/tmp", Status: core.StatusIdle,
		CreatedAt: time.Now().Unix(), LastActiveAt: time.Now().Unix(),
	})

	req, err := broker.RequestApproval(hook.ApprovalEvent{
		SessionID:      "sess-agent-type",
		Tool:           "bash",
		Description:    "echo hi",
		Severity:       core.SeverityLow,
		IdempotencyKey: "agent-type-1",
	})
	if err != nil {
		t.Fatalf("RequestApproval failed: %v", err)
	}
	if req.AgentType != core.AgentCodex {
		t.Fatalf("AgentType = %q, want %q", req.AgentType, core.AgentCodex)
	}
}
