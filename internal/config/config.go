package config

import (
	"fmt"
	"os"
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
	AppID      string `toml:"app_id"`
	AppSecret  string `toml:"app_secret"`
	EnableCard bool   `toml:"enable_card"`
}

// ClaudeConfig holds Claude Code specific settings.
type ClaudeConfig struct {
	DefaultModel string `toml:"default_model"`
}

// CodexConfig holds Codex specific settings.
type CodexConfig struct {
	DefaultModel string `toml:"default_model"`
	FullAuto     bool   `toml:"full_auto"`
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
		},
		Store: StoreConfig{
			DBPath: "rhcode.db",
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
		}
	case "claude_code":
		switch key {
		case "default_model":
			cfg.Claude.DefaultModel = unquote(value)
		}
	case "codex":
		switch key {
		case "default_model":
			cfg.Codex.DefaultModel = unquote(value)
		case "full_auto":
			cfg.Codex.FullAuto = value == "true"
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
