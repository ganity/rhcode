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
	if cfg.Codex.Backend != "app_server" {
		t.Errorf("Expected codex backend app_server, got %q", cfg.Codex.Backend)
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
base_url = "http://claude-gateway.local"
auth_token = "sk-claude"
disable_nonessential_traffic = true
dangerously_skip_permissions = true

[codex]
default_model = "o4-mini"
full_auto = true
backend = "app_server"
app_server_url = "stdio://"
codex_home = "/home/user/.codex"
app_server_workspaces = ["/srv/repo-a", "/srv/repo-b"]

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
	if cfg.Claude.BaseURL != "http://claude-gateway.local" {
		t.Errorf("Expected claude base url, got '%s'", cfg.Claude.BaseURL)
	}
	if cfg.Claude.AuthToken != "sk-claude" {
		t.Errorf("Expected claude auth token, got '%s'", cfg.Claude.AuthToken)
	}
	if !cfg.Claude.DisableNonessentialTraffic {
		t.Error("Expected claude disable_nonessential_traffic = true")
	}
	if !cfg.Claude.DangerouslySkipPermissions {
		t.Error("Expected claude dangerously_skip_permissions = true")
	}
	if cfg.Codex.DefaultModel != "o4-mini" {
		t.Errorf("Expected codex model, got '%s'", cfg.Codex.DefaultModel)
	}
	if !cfg.Codex.FullAuto {
		t.Error("Expected codex full_auto = true")
	}
	if cfg.Codex.Backend != "app_server" {
		t.Errorf("Expected codex backend, got '%s'", cfg.Codex.Backend)
	}
	if cfg.Codex.AppServerURL != "stdio://" {
		t.Errorf("Expected codex app server url, got '%s'", cfg.Codex.AppServerURL)
	}
	if cfg.Codex.CodexHome != "/home/user/.codex" {
		t.Errorf("Expected codex home, got '%s'", cfg.Codex.CodexHome)
	}
	if len(cfg.Codex.AppServerWorkspaces) != 2 || cfg.Codex.AppServerWorkspaces[0] != "/srv/repo-a" {
		t.Errorf("Expected app_server_workspaces, got %#v", cfg.Codex.AppServerWorkspaces)
	}
	if cfg.Store.DBPath != "/data/rhcode.db" {
		t.Errorf("Expected db_path '/data/rhcode.db', got '%s'", cfg.Store.DBPath)
	}
}

func TestSaveConfigIncludesClaudeSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := DefaultConfig()
	cfg.Claude.DefaultModel = "claude-sonnet"
	cfg.Claude.BaseURL = "http://claude-gateway.local"
	cfg.Claude.AuthToken = "sk-claude"
	cfg.Claude.DisableNonessentialTraffic = true
	cfg.Claude.DangerouslySkipPermissions = true
	cfg.Codex.Backend = "app_server"
	cfg.Codex.AppServerURL = "stdio://"
	cfg.Codex.CodexHome = "/home/user/.codex"
	cfg.Codex.AppServerWorkspaces = []string{"/srv/repo-a", "/srv/repo-b"}

	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Claude.BaseURL != cfg.Claude.BaseURL {
		t.Fatalf("base url = %q, want %q", loaded.Claude.BaseURL, cfg.Claude.BaseURL)
	}
	if loaded.Claude.AuthToken != cfg.Claude.AuthToken {
		t.Fatalf("auth token = %q, want %q", loaded.Claude.AuthToken, cfg.Claude.AuthToken)
	}
	if loaded.Codex.Backend != cfg.Codex.Backend {
		t.Fatalf("codex backend = %q, want %q", loaded.Codex.Backend, cfg.Codex.Backend)
	}
	if loaded.Codex.AppServerURL != cfg.Codex.AppServerURL {
		t.Fatalf("codex app_server_url = %q, want %q", loaded.Codex.AppServerURL, cfg.Codex.AppServerURL)
	}
	if loaded.Codex.CodexHome != cfg.Codex.CodexHome {
		t.Fatalf("codex_home = %q, want %q", loaded.Codex.CodexHome, cfg.Codex.CodexHome)
	}
	if len(loaded.Codex.AppServerWorkspaces) != 2 || loaded.Codex.AppServerWorkspaces[1] != "/srv/repo-b" {
		t.Fatalf("app_server_workspaces = %#v, want %#v", loaded.Codex.AppServerWorkspaces, cfg.Codex.AppServerWorkspaces)
	}
	if !loaded.Claude.DisableNonessentialTraffic || !loaded.Claude.DangerouslySkipPermissions {
		t.Fatalf("claude flags not persisted: %#v", loaded.Claude)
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
