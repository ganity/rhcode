package channel

import (
	"strings"
	"testing"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/pty"
	"github.com/user/rhcode/internal/session"
	"github.com/user/rhcode/internal/store"
)

func TestTelegramHelpCommand(t *testing.T) {
	bot := NewTelegramBot(TelegramConfig{})
	resp := bot.HandleCommand(123, "/help")
	if !strings.Contains(resp, "/new") {
		t.Error("Help should mention /new command")
	}
}

func TestTelegramUnallowedUser(t *testing.T) {
	bot := NewTelegramBot(TelegramConfig{
		AllowedIDs: []int64{999},
	})
	resp := bot.HandleCommand(123, "/list")
	if !strings.Contains(resp, "Access denied") {
		t.Errorf("Unallowed user should be denied, got: %s", resp)
	}
}

func TestTelegramAllowedUser(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	mgr := session.NewManager(session.Config{
		Store:  s,
		PTyMgr: pty.NewManager(),
	})

	bot := NewTelegramBot(TelegramConfig{
		AllowedIDs: []int64{123},
		SessMgr:    mgr,
	})
	resp := bot.HandleCommand(123, "/list")
	if strings.Contains(resp, "Access denied") {
		t.Error("Allowed user should not be denied")
	}
}

func TestTelegramListSessions(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	s.SaveSession(&core.Session{
		ID: "sess-list-1", Name: "Test 1", AgentType: core.AgentClaude,
		Workspace: "/tmp", Status: core.StatusIdle,
		CreatedAt: 1000, LastActiveAt: 1000,
	})

	mgr := session.NewManager(session.Config{
		Store:  s,
		PTyMgr: pty.NewManager(),
	})
	mgr.RestoreSessions()

	bot := NewTelegramBot(TelegramConfig{SessMgr: mgr})
	resp := bot.HandleCommand(1, "/list")
	if !strings.Contains(resp, "Test 1") {
		t.Errorf("List should contain session name, got: %s", resp)
	}
}

func TestTelegramNewSessionValidation(t *testing.T) {
	bot := NewTelegramBot(TelegramConfig{})
	resp := bot.HandleCommand(1, "/new")
	if !strings.Contains(resp, "Usage") {
		t.Errorf("Missing args should show usage, got: %s", resp)
	}
}

func TestNewSessionNameAndWorkspaceTreatsPathAsWorkspace(t *testing.T) {
	name, workspace := newSessionNameAndWorkspace([]string{"~/code/train"})
	if name != "train" {
		t.Fatalf("name = %q, want train", name)
	}
	if workspace != "~/code/train" {
		t.Fatalf("workspace = %q, want ~/code/train", workspace)
	}
}

func TestNewSessionNameAndWorkspaceTreatsPlainNameNormally(t *testing.T) {
	name, workspace := newSessionNameAndWorkspace([]string{"demo"})
	if name != "demo" {
		t.Fatalf("name = %q, want demo", name)
	}
	if workspace != "~/projects/demo" {
		t.Fatalf("workspace = %q, want ~/projects/demo", workspace)
	}
}

func TestTelegramCallbackInvalidData(t *testing.T) {
	bot := NewTelegramBot(TelegramConfig{})
	resp := bot.HandleCallback(1, "invalid")
	if !strings.Contains(resp, "Invalid") {
		t.Errorf("Invalid callback data should return error, got: %s", resp)
	}
}

func TestTelegramNoActiveSession(t *testing.T) {
	bot := NewTelegramBot(TelegramConfig{})
	resp := bot.HandleCommand(1, "/pause")
	if !strings.Contains(resp, "No active session") {
		t.Errorf("Should report no active session, got: %s", resp)
	}
}

func TestTelegramUnknownCommandWithSession(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	s.SaveSession(&core.Session{
		ID: "sess-fwd", Name: "Forward Test", AgentType: core.AgentClaude,
		Workspace: "/tmp", Status: core.StatusIdle,
		CreatedAt: 1000, LastActiveAt: 1000,
	})

	mgr := session.NewManager(session.Config{
		Store:  s,
		PTyMgr: pty.NewManager(),
	})
	mgr.RestoreSessions()

	bot := NewTelegramBot(TelegramConfig{SessMgr: mgr})
	bot.setActiveSession(1, "sess-fwd")

	// Non-command text with active session should attempt input forwarding
	// (will fail since no real agent running, but should not crash)
	resp := bot.HandleCommand(1, "hello world")
	// Response is empty for forwarded input or error message
	_ = resp
}

func TestTelegramDirCommand(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	s, _ := store.NewSQLiteStore(dbPath)
	defer s.Close()

	s.SaveSession(&core.Session{
		ID: "sess-dir", Name: "Dir Test", AgentType: core.AgentCodex,
		Workspace: "/home/user/project", Status: core.StatusIdle,
		CreatedAt: 1000, LastActiveAt: 1000,
	})

	mgr := session.NewManager(session.Config{
		Store:  s,
		PTyMgr: pty.NewManager(),
	})
	mgr.RestoreSessions()

	bot := NewTelegramBot(TelegramConfig{SessMgr: mgr})
	bot.setActiveSession(1, "sess-dir")

	resp := bot.HandleCommand(1, "/dir")
	if !strings.Contains(resp, "/home/user/project") {
		t.Errorf("Dir should show workspace, got: %s", resp)
	}
}
