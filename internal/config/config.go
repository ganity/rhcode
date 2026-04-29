package config

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// Config holds the full application configuration.
type Config struct {
	Server    ServerConfig    `toml:"server"`
	Session   SessionConfig   `toml:"session"`
	Approval  ApprovalConfig  `toml:"approval"`
	Telegram  TelegramConfig  `toml:"telegram"`
	Feishu    FeishuConfig    `toml:"feishu"`
	Claude    ClaudeConfig    `toml:"claude_code"`
	Codex     CodexConfig     `toml:"codex"`
	Store     StoreConfig     `toml:"store"`
	Scheduler SchedulerConfig `toml:"scheduler"`
	Hooks     HooksConfig     `toml:"hooks"`
}

// HooksConfig holds custom hook script settings.
type HooksConfig struct {
	PreToolUse   string `toml:"pre_tool_use"`  // path to custom PreToolUse hook script
	PostToolUse  string `toml:"post_tool_use"` // path to custom PostToolUse hook script
	Notification string `toml:"notification"`  // path to custom Notification hook script
}

// SchedulerConfig holds scheduler settings.
type SchedulerConfig struct {
	Enabled          bool `toml:"enabled"`
	TickIntervalSecs int  `toml:"tick_interval_secs"` // defaults to 60
}

// ServerConfig holds HTTP server settings.
type ServerConfig struct {
	Port      int    `toml:"port"`
	AuthToken string `toml:"auth_token"`
}

// SessionConfig holds session management settings.
type SessionConfig struct {
	DefaultWorkspace  string `toml:"default_workspace"`
	IdleTimeoutMins   int    `toml:"idle_timeout_mins"`
	ZombieTimeoutMins int    `toml:"zombie_timeout_mins"` // agent stuck detection (default 15)
}

// ApprovalConfig holds approval broker settings.
type ApprovalConfig struct {
	TimeoutSecs int    `toml:"timeout_secs"`
	Mode        string `toml:"mode"` // "strict", "moderate" (default), "permissive"
}

// TelegramConfig holds Telegram bot settings.
type TelegramConfig struct {
	Token      string  `toml:"token"`
	AllowedIDs []int64 `toml:"allowed_ids"`
}

// FeishuConfig holds Feishu bot settings.
type FeishuConfig struct {
	AppID                   string `toml:"app_id"`
	AppSecret               string `toml:"app_secret"`
	EnableCard              bool   `toml:"enable_card"`
	SendReferencedFilesBack bool   `toml:"send_referenced_files_back"`
}

// ClaudeConfig holds Claude Code specific settings.
type ClaudeConfig struct {
	DefaultModel               string `toml:"default_model"`
	BaseURL                    string `toml:"base_url"`
	AuthToken                  string `toml:"auth_token"`
	DisableNonessentialTraffic bool   `toml:"disable_nonessential_traffic"`
	DangerouslySkipPermissions bool   `toml:"dangerously_skip_permissions"`
}

// CodexConfig holds Codex specific settings.
type CodexConfig struct {
	DefaultModel        string   `toml:"default_model"`
	FullAuto            bool     `toml:"full_auto"`
	Backend             string   `toml:"backend"`
	AppServerURL        string   `toml:"app_server_url"`
	CodexHome           string   `toml:"codex_home"`
	AppServerWorkspaces []string `toml:"app_server_workspaces"`
}

// StoreConfig holds storage settings.
type StoreConfig struct {
	DBPath   string `toml:"db_path"`
	Type     string `toml:"type"`      // "sqlite" (default) or "redis"
	RedisURL string `toml:"redis_url"` // e.g., "localhost:6379"
}

// DefaultConfig returns a config with sensible defaults.
func DefaultConfig() *Config {
	return &Config{
		Server: ServerConfig{
			Port: 8080,
		},
		Session: SessionConfig{
			DefaultWorkspace:  "~/projects",
			IdleTimeoutMins:   30,
			ZombieTimeoutMins: 15,
		},
		Approval: ApprovalConfig{
			TimeoutSecs: 300,
			Mode:        "permissive",
		},
		Store: StoreConfig{
			DBPath: "rhcode.db",
		},
		Codex: CodexConfig{
			Backend: "app_server",
		},
	}
}

// IdleTimeout returns the idle timeout as a time.Duration.
func (c *Config) IdleTimeout() time.Duration {
	return time.Duration(c.Session.IdleTimeoutMins) * time.Minute
}

// ZombieTimeout returns the zombie timeout as a time.Duration.
func (c *Config) ZombieTimeout() time.Duration {
	if c.Session.ZombieTimeoutMins <= 0 {
		return 15 * time.Minute
	}
	return time.Duration(c.Session.ZombieTimeoutMins) * time.Minute
}

// ApprovalTimeout returns the approval timeout as a time.Duration.
func (c *Config) ApprovalTimeout() time.Duration {
	return time.Duration(c.Approval.TimeoutSecs) * time.Second
}

// Addr returns the server listen address.
func (c *Config) Addr() string {
	return fmt.Sprintf(":%d", c.Server.Port)
}

// SchedulerTickInterval returns the scheduler tick interval as a time.Duration.
func (c *Config) SchedulerTickInterval() time.Duration {
	if c.Scheduler.TickIntervalSecs <= 0 {
		return 1 * time.Minute
	}
	return time.Duration(c.Scheduler.TickIntervalSecs) * time.Second
}

// Load reads and parses a TOML config file.
// Falls back to defaults for missing fields.
func Load(path string) (*Config, error) {
	cfg := DefaultConfig()

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil // Return defaults if file doesn't exist
		}
		return nil, fmt.Errorf("failed to read config: %w", err)
	}

	if err := parseTOML(data, cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}

	return cfg, nil
}

// parseTOML does a simple TOML parse for the sections we need.
// This avoids adding a heavy TOML dependency for MVP.
func parseTOML(data []byte, cfg *Config) error {
	// Simple line-by-line parser for basic key=value TOML
	// This handles: [section], key = "value", key = 123
	var section string
	for _, line := range splitLines(string(data)) {
		line = trimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}

		// Section header
		if line[0] == '[' {
			section = line[1 : len(line)-1]
			continue
		}

		// Key = value
		key, value, ok := parseKV(line)
		if !ok {
			continue
		}

		assignConfigValue(cfg, section, key, value)
	}
	return nil
}

func assignConfigValue(cfg *Config, section, key, value string) {
	switch section {
	case "server":
		switch key {
		case "port":
			cfg.Server.Port = atoi(value, 8080)
		case "auth_token":
			cfg.Server.AuthToken = unquote(value)
		}
	case "session":
		switch key {
		case "default_workspace":
			cfg.Session.DefaultWorkspace = unquote(value)
		case "idle_timeout_mins":
			cfg.Session.IdleTimeoutMins = atoi(value, 30)
		case "zombie_timeout_mins":
			cfg.Session.ZombieTimeoutMins = atoi(value, 15)
		}
	case "approval":
		switch key {
		case "timeout_secs":
			cfg.Approval.TimeoutSecs = atoi(value, 300)
		case "mode":
			cfg.Approval.Mode = unquote(value)
		}
	case "telegram":
		switch key {
		case "token":
			cfg.Telegram.Token = unquote(value)
		case "allowed_ids":
			cfg.Telegram.AllowedIDs = parseIntArray(value)
		}
	case "feishu":
		switch key {
		case "app_id":
			cfg.Feishu.AppID = unquote(value)
		case "app_secret":
			cfg.Feishu.AppSecret = unquote(value)
		case "enable_card":
			cfg.Feishu.EnableCard = value == "true"
		case "send_referenced_files_back":
			cfg.Feishu.SendReferencedFilesBack = value == "true"
		}
	case "claude_code":
		switch key {
		case "default_model":
			cfg.Claude.DefaultModel = unquote(value)
		case "base_url":
			cfg.Claude.BaseURL = unquote(value)
		case "auth_token":
			cfg.Claude.AuthToken = unquote(value)
		case "disable_nonessential_traffic":
			cfg.Claude.DisableNonessentialTraffic = value == "true"
		case "dangerously_skip_permissions":
			cfg.Claude.DangerouslySkipPermissions = value == "true"
		}
	case "codex":
		switch key {
		case "default_model":
			cfg.Codex.DefaultModel = unquote(value)
		case "full_auto":
			cfg.Codex.FullAuto = value == "true"
		case "backend":
			cfg.Codex.Backend = unquote(value)
		case "app_server_url":
			cfg.Codex.AppServerURL = unquote(value)
		case "codex_home":
			cfg.Codex.CodexHome = unquote(value)
		case "app_server_workspaces":
			cfg.Codex.AppServerWorkspaces = parseStringArray(value)
		}
	case "store":
		switch key {
		case "db_path":
			cfg.Store.DBPath = unquote(value)
		case "type":
			cfg.Store.Type = unquote(value)
		case "redis_url":
			cfg.Store.RedisURL = unquote(value)
		}
	case "scheduler":
		switch key {
		case "enabled":
			cfg.Scheduler.Enabled = value == "true"
		case "tick_interval_secs":
			cfg.Scheduler.TickIntervalSecs = atoi(value, 60)
		}
	case "hooks":
		switch key {
		case "pre_tool_use":
			cfg.Hooks.PreToolUse = unquote(value)
		case "post_tool_use":
			cfg.Hooks.PostToolUse = unquote(value)
		case "notification":
			cfg.Hooks.Notification = unquote(value)
		}
	}
}

// Save writes the current config to a TOML file.
func Save(path string, cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("config is nil")
	}
	var sb strings.Builder
	sb.WriteString("# rhcode configuration\n\n")

	sb.WriteString("[server]\n")
	sb.WriteString(fmt.Sprintf("port = %d\n", cfg.Server.Port))
	sb.WriteString(fmt.Sprintf("auth_token = %q\n\n", cfg.Server.AuthToken))

	sb.WriteString("[session]\n")
	sb.WriteString(fmt.Sprintf("default_workspace = %q\n", cfg.Session.DefaultWorkspace))
	sb.WriteString(fmt.Sprintf("idle_timeout_mins = %d\n", cfg.Session.IdleTimeoutMins))
	sb.WriteString(fmt.Sprintf("zombie_timeout_mins = %d\n\n", cfg.Session.ZombieTimeoutMins))

	sb.WriteString("[approval]\n")
	sb.WriteString(fmt.Sprintf("timeout_secs = %d\n", cfg.Approval.TimeoutSecs))
	sb.WriteString(fmt.Sprintf("mode = %q\n\n", cfg.Approval.Mode))

	sb.WriteString("[telegram]\n")
	sb.WriteString(fmt.Sprintf("token = %q\n", cfg.Telegram.Token))
	sb.WriteString("allowed_ids = [")
	for i, id := range cfg.Telegram.AllowedIDs {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(fmt.Sprintf("%d", id))
	}
	sb.WriteString("]\n\n")

	sb.WriteString("[feishu]\n")
	sb.WriteString(fmt.Sprintf("app_id = %q\n", cfg.Feishu.AppID))
	sb.WriteString(fmt.Sprintf("app_secret = %q\n", cfg.Feishu.AppSecret))
	sb.WriteString(fmt.Sprintf("enable_card = %t\n", cfg.Feishu.EnableCard))
	sb.WriteString(fmt.Sprintf("send_referenced_files_back = %t\n\n", cfg.Feishu.SendReferencedFilesBack))

	sb.WriteString("[claude_code]\n")
	sb.WriteString(fmt.Sprintf("default_model = %q\n", cfg.Claude.DefaultModel))
	sb.WriteString(fmt.Sprintf("base_url = %q\n", cfg.Claude.BaseURL))
	sb.WriteString(fmt.Sprintf("auth_token = %q\n", cfg.Claude.AuthToken))
	sb.WriteString(fmt.Sprintf("disable_nonessential_traffic = %t\n", cfg.Claude.DisableNonessentialTraffic))
	sb.WriteString(fmt.Sprintf("dangerously_skip_permissions = %t\n\n", cfg.Claude.DangerouslySkipPermissions))

	sb.WriteString("[codex]\n")
	sb.WriteString(fmt.Sprintf("default_model = %q\n", cfg.Codex.DefaultModel))
	sb.WriteString(fmt.Sprintf("full_auto = %t\n", cfg.Codex.FullAuto))
	sb.WriteString(fmt.Sprintf("backend = %q\n", cfg.Codex.Backend))
	sb.WriteString(fmt.Sprintf("app_server_url = %q\n", cfg.Codex.AppServerURL))
	sb.WriteString(fmt.Sprintf("codex_home = %q\n", cfg.Codex.CodexHome))
	sb.WriteString("app_server_workspaces = [")
	for i, workspace := range cfg.Codex.AppServerWorkspaces {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(fmt.Sprintf("%q", workspace))
	}
	sb.WriteString("]\n\n")

	sb.WriteString("[store]\n")
	sb.WriteString(fmt.Sprintf("db_path = %q\n", cfg.Store.DBPath))
	sb.WriteString(fmt.Sprintf("type = %q\n", cfg.Store.Type))
	sb.WriteString(fmt.Sprintf("redis_url = %q\n\n", cfg.Store.RedisURL))

	sb.WriteString("[scheduler]\n")
	sb.WriteString(fmt.Sprintf("enabled = %t\n", cfg.Scheduler.Enabled))
	sb.WriteString(fmt.Sprintf("tick_interval_secs = %d\n\n", cfg.Scheduler.TickIntervalSecs))

	sb.WriteString("[hooks]\n")
	sb.WriteString(fmt.Sprintf("pre_tool_use = %q\n", cfg.Hooks.PreToolUse))
	sb.WriteString(fmt.Sprintf("post_tool_use = %q\n", cfg.Hooks.PostToolUse))
	sb.WriteString(fmt.Sprintf("notification = %q\n", cfg.Hooks.Notification))

	return os.WriteFile(path, []byte(sb.String()), 0644)
}

func parseStringArray(value string) []string {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "[") || !strings.HasSuffix(value, "]") {
		return nil
	}
	inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(value, "["), "]"))
	if inner == "" {
		return []string{}
	}
	parts := strings.Split(inner, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		result = append(result, unquote(part))
	}
	return result
}
