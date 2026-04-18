package channel

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/user/rhcode/internal/core"
)

const feishuMessageLimit = 1800
const feishuCardLimit = 6000
const feishuProgressCardLimit = 28000 // bytes: rough safety limit for progress card JSON

// stripANSI removes ANSI escape sequences from a string.
func stripANSI(s string) string {
	var result strings.Builder
	i := 0
	for i < len(s) {
		if s[i] == '\x1b' {
			i++
			if i < len(s) && s[i] == '[' {
				i++
				for i < len(s) && !isLetter(s[i]) {
					i++
				}
				if i < len(s) {
					i++
				}
			}
		} else {
			result.WriteByte(s[i])
			i++
		}
	}
	return result.String()
}

func isLetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func splitTextForLimit(text string, limit int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if limit <= 0 {
		return []string{text}
	}

	var parts []string
	runes := []rune(text)
	for len(runes) > limit {
		cut := limit
		for i := limit; i > limit/2; i-- {
			if runes[i-1] == '\n' {
				cut = i
				break
			}
		}
		part := strings.TrimSpace(string(runes[:cut]))
		if part != "" {
			parts = append(parts, part)
		}
		runes = []rune(strings.TrimSpace(string(runes[cut:])))
	}
	if len(runes) > 0 {
		parts = append(parts, string(runes))
	}
	return parts
}

func splitCodeFenceAware(text string, limit int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if limit <= 0 || len([]rune(text)) <= limit {
		return []string{text}
	}

	const closingFence = "\n```"
	lines := strings.Split(text, "\n")
	var chunks []string
	var current []string
	currentLen := 0
	openFence := ""

	for _, line := range lines {
		lineLen := len([]rune(line)) + 1
		effectiveLimit := limit
		if openFence != "" {
			effectiveLimit -= len([]rune(closingFence))
		}

		if currentLen+lineLen > effectiveLimit && len(current) > 0 {
			chunk := strings.Join(current, "\n")
			if openFence != "" {
				chunk += closingFence
			}
			chunks = append(chunks, chunk)

			current = nil
			currentLen = 0
			if openFence != "" {
				current = append(current, openFence)
				currentLen = len([]rune(openFence)) + 1
			}
		}

		current = append(current, line)
		currentLen += lineLen

		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if openFence != "" {
				openFence = ""
			} else {
				openFence = trimmed
			}
		}
	}

	if len(current) > 0 {
		chunk := strings.Join(current, "\n")
		if openFence != "" {
			chunk += "\n```"
		}
		chunks = append(chunks, chunk)
	}

	return chunks
}

func truncateID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:12]
}

func formatSessionListLine(index int, name, agentType, status, workspace string, createdAt int64, id string) string {
	wsLabel := sessionWorkspaceLabel(workspace)
	timeLabel := sessionTimeLabel(createdAt)
	return strconv.Itoa(index) + ". " + name + " [" + agentType + "] " + status + " | " + wsLabel + " | " + timeLabel + " | " + truncateID(id)
}

func formatSessionListLineActive(index int, active bool, name, agentType, status, workspace string, createdAt int64, id string) string {
	prefix := "  "
	if active {
		prefix = "* "
	}
	return prefix + formatSessionListLine(index, name, agentType, status, workspace, createdAt, id)
}

func sessionWorkspaceLabel(workspace string) string {
	workspace = strings.TrimSpace(workspace)
	if workspace == "" {
		return "-"
	}
	base := filepath.Base(workspace)
	if base == "." || base == string(filepath.Separator) || base == "" {
		return workspace
	}
	return base
}

func sessionTimeLabel(createdAt int64) string {
	if createdAt <= 0 {
		return "-"
	}
	return time.Unix(createdAt, 0).Format("01-02 15:04")
}

func findSessionsByNameOrPrefix(target string, sessions []*core.Session) []*core.Session {
	target = strings.TrimSpace(strings.ToLower(target))
	if target == "" {
		return nil
	}
	var matches []*core.Session
	for _, s := range sessions {
		if strings.HasPrefix(strings.ToLower(s.ID), target) || strings.EqualFold(s.Name, target) {
			matches = append(matches, s)
		}
	}
	if len(matches) > 0 {
		return matches
	}
	for _, s := range sessions {
		if strings.Contains(strings.ToLower(s.Name), target) {
			matches = append(matches, s)
		}
	}
	return matches
}

const toolResultDisplayLimit = 500   // runes shown for tool results in progress
const toolInputDisplayLimit = 500    // runes shown for tool input in progress

// summarizeLongText truncates text to maxRunes and appends a summary suffix
// indicating the original length. If text fits within maxRunes, it is returned as-is.
func summarizeLongText(text string, maxRunes int) string {
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	shown := maxRunes - 30 // reserve space for suffix
	if shown < 50 {
		shown = 50
	}
	return string(runes[:shown]) + fmt.Sprintf("\n\n... (已截断，完整内容共 %d 字)", len(runes))
}
