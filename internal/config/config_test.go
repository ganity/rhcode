package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Server.Port != 8080 {
		t.Errorf("Expected port 8080, got %d", cfg.Server.Port)
	}
	if cfg.Session.IdleTimeoutMins != 30 {
		t.Errorf("Expected idle timeout 30, got %d", cfg.Session.IdleTimeoutMins)
	}
	if cfg.Approval.TimeoutSecs != 300 {
		t.Errorf("Expected approval timeout 300, got %d", cfg.Approval.TimeoutSecs)
	}
}

func TestLoadNonExistent(t *testing.T) {
	cfg, err := Load("/nonexistent/path/config.toml")
	if err != nil {
		t.Fatalf("Should not error on missing file: %v", err)
	}
	if cfg.Server.Port != 8080 {
		t.Errorf("Should return defaults, got port %d", cfg.Server.Port)
	}
}

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.toml")

	content := `
# rhcode config
[server]
port = 9090
auth_token = "my-secret"

[session]
default_workspace = "/home/user/projects"
idle_timeout_mins = 60

[approval]
timeout_secs = 600

	[telegram]
	token = "123456:ABC-DEF"

	[feishu]
	app_id = "cli_xxx"
	app_secret = "feishu-secret"
	enable_card = true

[claude_code]
default_model = "claude-sonnet-4-20250514"

[codex]
default_model = "o4-mini"
full_auto = true

[store]
db_path = "/data/rhcode.db"
`
	os.WriteFile(path, []byte(content), 0644)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}

	if cfg.Server.Port != 9090 {
		t.Errorf("Expected port 9090, got %d", cfg.Server.Port)
	}
	if cfg.Server.AuthToken != "my-secret" {
		t.Errorf("Expected auth_token 'my-secret', got '%s'", cfg.Server.AuthToken)
	}
	if cfg.Session.DefaultWorkspace != "/home/user/projects" {
		t.Errorf("Expected workspace '/home/user/projects', got '%s'", cfg.Session.DefaultWorkspace)
	}
	if cfg.Session.IdleTimeoutMins != 60 {
		t.Errorf("Expected idle timeout 60, got %d", cfg.Session.IdleTimeoutMins)
	}
	if cfg.Approval.TimeoutSecs != 600 {
		t.Errorf("Expected approval timeout 600, got %d", cfg.Approval.TimeoutSecs)
	}
	if cfg.Telegram.Token != "123456:ABC-DEF" {
		t.Errorf("Expected telegram token, got '%s'", cfg.Telegram.Token)
	}
	if cfg.Feishu.AppID != "cli_xxx" {
		t.Errorf("Expected feishu app ID, got '%s'", cfg.Feishu.AppID)
	}
	if cfg.Feishu.AppSecret != "feishu-secret" {
		t.Errorf("Expected feishu app secret, got '%s'", cfg.Feishu.AppSecret)
	}
	if !cfg.Feishu.EnableCard {
		t.Error("Expected feishu enable_card = true")
	}
	if cfg.Claude.DefaultModel != "claude-sonnet-4-20250514" {
		t.Errorf("Expected claude model, got '%s'", cfg.Claude.DefaultModel)
	}
	if cfg.Codex.DefaultModel != "o4-mini" {
		t.Errorf("Expected codex model, got '%s'", cfg.Codex.DefaultModel)
	}
	if !cfg.Codex.FullAuto {
		t.Error("Expected codex full_auto = true")
	}
	if cfg.Store.DBPath != "/data/rhcode.db" {
		t.Errorf("Expected db_path '/data/rhcode.db', got '%s'", cfg.Store.DBPath)
	}
}

func TestConfigHelpers(t *testing.T) {
	cfg := DefaultConfig()

	if cfg.IdleTimeout().Minutes() != 30 {
		t.Errorf("Expected 30 minutes, got %v", cfg.IdleTimeout())
	}
	if cfg.ApprovalTimeout().Seconds() != 300 {
		t.Errorf("Expected 300 seconds, got %v", cfg.ApprovalTimeout())
	}
	if cfg.Addr() != ":8080" {
		t.Errorf("Expected ':8080', got '%s'", cfg.Addr())
	}
}
