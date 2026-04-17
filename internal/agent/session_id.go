package agent

import (
	"regexp"

	"github.com/user/rhcode/internal/pty"
)

// sessionIDPatterns maps agent types to regex patterns for extracting session IDs.
var sessionIDPatterns = map[pty.AgentType][]*regexp.Regexp{
	pty.AgentClaudeCode: {
		regexp.MustCompile(`Session\s*ID[:\s]+([a-f0-9\-]{8,})`),
		regexp.MustCompile(`session[:\s]+([a-f0-9\-]{8,})`),
	},
	pty.AgentCodex: {
		regexp.MustCompile(`session[:\s]+([a-f0-9\-]{8,})`),
		regexp.MustCompile(`Session\s*ID[:\s]+([a-zA-Z0-9\-]{8,})`),
	},
}

// ExtractSessionID attempts to extract an agent's internal session ID from output.
func ExtractSessionID(agentType pty.AgentType, output string) string {
	patterns, ok := sessionIDPatterns[agentType]
	if !ok {
		return ""
	}

	for _, pattern := range patterns {
		matches := pattern.FindStringSubmatch(output)
		if len(matches) >= 2 {
			return matches[1]
		}
	}

	return ""
}
