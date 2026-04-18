package agent

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/pty"
	runtimepkg "github.com/user/rhcode/internal/runtime"
)

func TestClaudeCodeAdapterCreation(t *testing.T) {
	mgr := pty.NewManager()

	cfg := ClaudeCodeConfig{
		BaseConfig: BaseConfig{
			SessionID:   "test-claude",
			AgentType:   core.AgentClaude,
			PTyMgr:      mgr,
			IdleTimeout: 30 * time.Minute,
		},
	}

	adapter := NewClaudeCodeAdapter(cfg)

	if adapter.GetStatus() != core.StatusStarting {
		t.Errorf("Expected starting status, got %s", adapter.GetStatus())
	}
	if adapter.IsAlive() {
		t.Error("Process should not be alive before Start()")
	}
}

func TestCodexAdapterCreation(t *testing.T) {
	mgr := pty.NewManager()

	cfg := CodexConfig{
		BaseConfig: BaseConfig{
			SessionID:   "test-codex",
			AgentType:   core.AgentCodex,
			PTyMgr:      mgr,
			IdleTimeout: 30 * time.Minute,
		},
		Model:    "o4-mini",
		YoloMode: true,
	}

	adapter := NewCodexAdapter(cfg)

	if adapter.GetStatus() != core.StatusStarting {
		t.Errorf("Expected starting status, got %s", adapter.GetStatus())
	}
}

func TestClaudeCodeBuildResumeCommand(t *testing.T) {
	mgr := pty.NewManager()

	cfg := ClaudeCodeConfig{
		BaseConfig: BaseConfig{
			SessionID: "test-resume",
			AgentType: core.AgentClaude,
			PTyMgr:    mgr,
		},
		Model: "claude-sonnet-4-20250514",
	}

	adapter := NewClaudeCodeAdapter(cfg)
	cmd := adapter.BuildResumeCommand("/tmp", "session-abc123")

	foundResume := false
	foundSessionID := false
	for _, arg := range cmd {
		if arg == "--resume" {
			foundResume = true
		}
		if arg == "session-abc123" {
			foundSessionID = true
		}
	}

	if !foundResume {
		t.Error("Resume command should contain --resume flag")
	}
	if !foundSessionID {
		t.Error("Resume command should contain session ID")
	}
}

func TestCodexBuildResumeCommand(t *testing.T) {
	mgr := pty.NewManager()

	cfg := CodexConfig{
		BaseConfig: BaseConfig{
			SessionID: "test-resume",
			AgentType: core.AgentCodex,
			PTyMgr:    mgr,
		},
		Model:    "o4-mini",
		YoloMode: true,
	}

	adapter := NewCodexAdapter(cfg)
	cmd := adapter.BuildResumeCommand("/tmp", "codex-session-xyz")

	foundResume := false
	for _, arg := range cmd {
		if arg == "resume" {
			foundResume = true
		}
	}

	if !foundResume {
		t.Error("Codex resume command should contain 'resume' subcommand")
	}
}

func TestWriteClaudeHookConfig(t *testing.T) {
	tmpDir := t.TempDir()

	err := writeClaudeHookConfig(tmpDir, "http://localhost:8080", HookScriptsConfig{})
	if err != nil {
		t.Fatalf("Failed to write Claude hook config: %v", err)
	}

	claudeDir := tmpDir + "/.claude"
	if _, err := os.Stat(claudeDir); os.IsNotExist(err) {
		t.Error("Expected .claude directory to exist")
	}

	settingsPath := claudeDir + "/settings.json"
	if _, err := os.Stat(settingsPath); os.IsNotExist(err) {
		t.Error("Expected settings.json to exist")
	}
}

func TestWriteCodexExecPolicy(t *testing.T) {
	tmpDir := t.TempDir()

	err := writeCodexExecPolicy(tmpDir, "http://localhost:8080", "moderate")
	if err != nil {
		t.Fatalf("Failed to write Codex exec policy: %v", err)
	}

	codexDir := tmpDir + "/.codex"
	if _, err := os.Stat(codexDir); os.IsNotExist(err) {
		t.Error("Expected .codex directory to exist")
	}

	policyPath := codexDir + "/execpolicy.toml"
	if _, err := os.Stat(policyPath); os.IsNotExist(err) {
		t.Error("Expected execpolicy.toml to exist")
	}
}

func TestRuntimeAdapterHandleRuntimeEvent(t *testing.T) {
	adapter := NewRuntimeAdapter(nil, BaseConfig{
		SessionID: "test-runtime",
		AgentType: core.AgentCodex,
	})

	outCh := adapter.dispatcher.AddOutputChannel(8)
	adapter.HandleRuntimeEvent(runtimepkg.Event{
		SessionID: "test-runtime",
		Type:      runtimepkg.EventAssistantText,
		Text:      "hello from runtime",
	})

	select {
	case got := <-outCh:
		if !bytes.Contains(got, []byte("hello from runtime")) {
			t.Fatalf("unexpected output: %q", string(got))
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for dispatcher output")
	}
}
