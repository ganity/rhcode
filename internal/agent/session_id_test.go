package agent

import (
	"testing"

	"github.com/user/rhcode/internal/pty"
)

func TestExtractSessionIDClaudeCode(t *testing.T) {
	tests := []struct {
		name   string
		output string
		expect string
	}{
		{
			name:   "standard session ID",
			output: "Welcome to Claude Code\nSession ID: abc12345-def6-7890-abcd-ef1234567890\n",
			expect: "abc12345-def6-7890-abcd-ef1234567890",
		},
		{
			name:   "lowercase session label",
			output: "session: fedcba09-8765-4321-abcd-ef0987654321",
			expect: "fedcba09-8765-4321-abcd-ef0987654321",
		},
		{
			name:   "no session ID",
			output: "Some random output without a session ID",
			expect: "",
		},
		{
			name:   "short hex ID",
			output: "Session ID: a1b2c3d4e5f6",
			expect: "a1b2c3d4e5f6",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ExtractSessionID(pty.AgentClaudeCode, tt.output)
			if got != tt.expect {
				t.Errorf("ExtractSessionID() = %q, want %q", got, tt.expect)
			}
		})
	}
}

func TestExtractSessionIDCodex(t *testing.T) {
	tests := []struct {
		name   string
		output string
		expect string
	}{
		{
			name:   "codex session",
			output: "session: abc12345-1234",
			expect: "abc12345-1234",
		},
		{
			name:   "no session",
			output: "Running codex...",
			expect: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ExtractSessionID(pty.AgentCodex, tt.output)
			if got != tt.expect {
				t.Errorf("ExtractSessionID() = %q, want %q", got, tt.expect)
			}
		})
	}
}
