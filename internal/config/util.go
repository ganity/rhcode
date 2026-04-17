package config

import (
	"strconv"
	"strings"
)

// splitLines splits text into lines.
func splitLines(s string) []string {
	return strings.Split(s, "\n")
}

// trimSpace trims whitespace.
func trimSpace(s string) string {
	return strings.TrimSpace(s)
}

// parseKV parses "key = value" returning key, value, ok.
func parseKV(line string) (string, string, bool) {
	idx := strings.Index(line, "=")
	if idx < 0 {
		return "", "", false
	}
	key := strings.TrimSpace(line[:idx])
	value := strings.TrimSpace(line[idx+1:])
	return key, value, true
}

// unquote removes surrounding quotes from a string.
func unquote(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

// atoi parses an integer with a default fallback.
func atoi(s string, defaultVal int) int {
	n, err := strconv.Atoi(unquote(s))
	if err != nil {
		return defaultVal
	}
	return n
}

// parseIntArray parses a TOML array of integers like [12345, 67890].
func parseIntArray(s string) []int64 {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return nil
	}
	inner := s[1 : len(s)-1]
	if inner == "" {
		return nil
	}
	parts := strings.Split(inner, ",")
	var result []int64
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if n, err := strconv.ParseInt(p, 10, 64); err == nil {
			result = append(result, n)
		}
	}
	return result
}
