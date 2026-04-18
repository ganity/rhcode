package task

import (
	"context"
	"testing"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/session"
	"github.com/user/rhcode/internal/skill"
	"github.com/user/rhcode/internal/store"
)

func TestResolveWorkspacePath(t *testing.T) {
	s, _ := store.NewSQLiteStore(t.TempDir() + "/test.db")
	defer s.Close()
	mgr := session.NewManager(session.Config{Store: s, HookBase: "http://localhost:8080"})
	engine := skill.NewEngine(s)
	exec := NewExecutor(s, mgr, engine)

	ws := &core.Workspace{
		ID:        "ws-1",
		ProjectID: "prj-1",
		Name:      "repo",
		Path:      "/tmp/repo",
		CreatedAt: time.Now().Unix(),
	}
	if err := s.SaveWorkspace(ws); err != nil {
		t.Fatalf("SaveWorkspace: %v", err)
	}
	path, err := exec.resolveWorkspacePath(&core.Task{ID: "task-1", WorkspaceID: "ws-1"})
	if err != nil {
		t.Fatalf("resolveWorkspacePath: %v", err)
	}
	if path != "/tmp/repo" {
		t.Fatalf("path = %q", path)
	}
}

func TestExecutorStartNoCrash(t *testing.T) {
	s, _ := store.NewSQLiteStore(t.TempDir() + "/test.db")
	defer s.Close()
	mgr := session.NewManager(session.Config{Store: s, HookBase: "http://localhost:8080"})
	engine := skill.NewEngine(s)
	exec := NewExecutor(s, mgr, engine)

	ctx, cancel := context.WithCancel(context.Background())
	exec.Start(ctx)
	time.Sleep(50 * time.Millisecond)
	cancel()
}
