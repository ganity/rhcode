package pty

import (
	"bytes"
	"context"
	"strings"
	"time"
)

// Status represents the detected state of an agent process.
type Status string

const (
	StatusIdle      Status = "idle"
	StatusThinking  Status = "thinking"
	StatusWaiting   Status = "waiting_approval"
	StatusExecuting Status = "executing"
	StatusDone      Status = "done"
	StatusError     Status = "error"
	StatusUnknown   Status = "unknown"
)

// StatusDetector analyzes PTY output to detect agent state changes.
type StatusDetector struct {
	agentType AgentType
	statusCh  chan []byte
	resultCh  chan StatusResult
	patterns  []statusPattern
}

// AgentType identifies which coding agent is running.
type AgentType string

const (
	AgentClaudeCode AgentType = "claude_code"
	AgentCodex      AgentType = "codex"
)

// StatusResult wraps a detected status with metadata.
type StatusResult struct {
	Status    Status
	Timestamp int64
	Detail    string
}

type statusPattern struct {
	status  Status
	pattern []byte
}

// NewStatusDetector creates a status detector for the given agent type.
func NewStatusDetector(agentType AgentType, statusCh chan []byte, resultCh chan StatusResult) *StatusDetector {
	d := &StatusDetector{
		agentType: agentType,
		statusCh:  statusCh,
		resultCh:  resultCh,
		patterns:  defaultPatterns(agentType),
	}
	go d.run()
	return d
}

// run is the main detection loop.
func (d *StatusDetector) run() {
	var partialLine []byte

	for data := range d.statusCh {
		partialLine = append(partialLine, data...)

		for {
			idx := bytes.IndexByte(partialLine, '\n')
			if idx < 0 {
				break
			}

			line := string(partialLine[:idx])
			partialLine = partialLine[idx+1:]

			d.analyzeLine(line)
		}
	}
}

// analyzeLine checks a line of output against known status patterns.
func (d *StatusDetector) analyzeLine(line string) {
	for _, p := range d.patterns {
		if bytes.Contains([]byte(line), p.pattern) {
			d.resultCh <- StatusResult{
				Status:    p.status,
				Timestamp: time.Now().Unix(),
				Detail:    strings.TrimSpace(line),
			}
			return
		}
	}
}

// defaultPatterns returns the default status detection patterns for an agent.
func defaultPatterns(agentType AgentType) []statusPattern {
	switch agentType {
	case AgentClaudeCode:
		return []statusPattern{
			{StatusWaiting, []byte("Allow this action?")},
			{StatusWaiting, []byte("Do you want to")},
			{StatusThinking, []byte("Thinking")},
			{StatusThinking, []byte("Reading")},
			{StatusThinking, []byte("Writing")},
			{StatusThinking, []byte("Editing")},
			{StatusExecuting, []byte("Running")},
			{StatusExecuting, []byte("Executing")},
			{StatusDone, []byte("Task completed")},
			{StatusError, []byte("Error:")},
		}
	case AgentCodex:
		return []statusPattern{
			{StatusWaiting, []byte("approve")},
			{StatusWaiting, []byte("confirm")},
			{StatusThinking, []byte("thinking")},
			{StatusThinking, []byte("analyzing")},
			{StatusExecuting, []byte("running")},
			{StatusExecuting, []byte("executing")},
			{StatusDone, []byte("completed")},
			{StatusError, []byte("error:")},
		}
	default:
		return nil
	}
}

// DetectFromOutput is a one-shot status detection from raw output bytes.
// Useful for initial state detection or fallback when hooks are unavailable.
func DetectFromOutput(agentType AgentType, data []byte) Status {
	patterns := defaultPatterns(agentType)
	for _, p := range patterns {
		if bytes.Contains(data, p.pattern) {
			return p.status
		}
	}
	return StatusUnknown
}

// WatchForApproval uses a context to watch for approval prompts within a timeout.
func WatchForApproval(ctx context.Context, resultCh chan StatusResult, timeout time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for {
		select {
		case <-ctx.Done():
			return false
		case result := <-resultCh:
			if result.Status == StatusWaiting {
				return true
			}
		}
	}
}
