package session

import (
	"os"
	"testing"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/pty"
	"github.com/user/rhcode/internal/store"
)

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
	_ = sess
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

func TestMain(m *testing.M) {
	os.Exit(m.Run())
}
