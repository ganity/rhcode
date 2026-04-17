package agent

import (
	"fmt"
)

// ClaudeCodeAdapter implements Agent for Anthropic's Claude Code CLI.
type ClaudeCodeAdapter struct {
	*BaseAgent
	workspace string
	model     string
}

// ClaudeCodeConfig holds Claude Code specific configuration.
type ClaudeCodeConfig struct {
	BaseConfig
	Model     string
	Workspace string
}

// NewClaudeCodeAdapter creates a new Claude Code agent adapter.
func NewClaudeCodeAdapter(cfg ClaudeCodeConfig) *ClaudeCodeAdapter {
	return &ClaudeCodeAdapter{
		BaseAgent: NewBaseAgent(cfg.BaseConfig),
		model:     cfg.Model,
		workspace: cfg.Workspace,
	}
}

// Start launches the Claude Code CLI process.
func (c *ClaudeCodeAdapter) Start(workspace string) error {
	if workspace != "" {
		c.workspace = workspace
	}

	args := []string{}

	if c.model != "" {
		args = append(args, "--model", c.model)
	}

	// Use --dangerously-skip-permissions since we manage approvals via hooks
	args = append(args, "--dangerously-skip-permissions")

	// Pass session ID as environment variable for hook scripts
	env := []string{fmt.Sprintf("RHCODE_SESSION_ID=%s", c.sessionID)}

	return c.startProcess("claude", args, c.workspace, env)
}

// StartResume launches Claude Code with --resume to restore a previous session.
func (c *ClaudeCodeAdapter) StartResume(workspace string, agentSessionID string) error {
	if workspace != "" {
		c.workspace = workspace
	}

	if agentSessionID == "" {
		return c.Start(workspace)
	}

	args := []string{"--resume", agentSessionID}
	if c.model != "" {
		args = append(args, "--model", c.model)
	}
	args = append(args, "--dangerously-skip-permissions")

	env := []string{fmt.Sprintf("RHCODE_SESSION_ID=%s", c.sessionID)}

	return c.startProcess("claude", args, c.workspace, env)
}

// ConfigureHooks sets up Claude Code hook configuration in the workspace.
func (c *ClaudeCodeAdapter) ConfigureHooks(workspace string, hookEndpoint string, approvalMode string) error {
	return writeClaudeHookConfig(workspace, hookEndpoint, c.customHooks)
}

// BuildResumeCommand returns the command to resume a Claude Code session.
func (c *ClaudeCodeAdapter) BuildResumeCommand(workspace string, sessionID string) []string {
	args := []string{"--resume", sessionID}
	if c.model != "" {
		args = append(args, "--model", c.model)
	}
	args = append(args, "--dangerously-skip-permissions")
	return args
}

// ExtractSessionID attempts to extract Claude Code's internal session ID from output.
// Claude Code prints session IDs in format like "Session ID: abc123" or in the prompt.
func (c *ClaudeCodeAdapter) ExtractSessionID(output string) (string, error) {
	// Claude Code session IDs are typically displayed on startup
	// Pattern: "Session: <id>" or stored in .claude/ directory
	if c.proc == nil {
		return "", fmt.Errorf("agent not started")
	}

	// The session ID will primarily come from hook notifications
	// This is a fallback that parses output
	return "", nil
}
