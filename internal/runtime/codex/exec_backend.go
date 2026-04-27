package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/runtime"
)

// execBackendSession implements a structured Codex runtime session using `codex exec --json`.
type execBackendSession struct {
	workDir   string
	model     string
	yoloMode  bool
	sessionID string

	ctx    context.Context
	cancel context.CancelFunc

	events chan runtime.Event

	threadMu  sync.RWMutex
	threadID  string
	cmdMu     sync.Mutex
	cmds      map[*exec.Cmd]struct{}
	closeOnce sync.Once
	alive     bool
	statusMu  sync.RWMutex
	status    core.SessionStatus
}

func newExecBackendSession(workDir, model, sessionID string, yoloMode bool, resumeID ...string) *execBackendSession {
	threadID := ""
	if len(resumeID) > 0 {
		threadID = strings.TrimSpace(resumeID[0])
	}
	return &execBackendSession{
		workDir:   workDir,
		model:     model,
		yoloMode:  yoloMode,
		sessionID: sessionID,
		events:    make(chan runtime.Event, 64),
		cmds:      make(map[*exec.Cmd]struct{}),
		alive:     true,
		status:    core.StatusStarting,
		threadID:  threadID,
	}
}

func (s *execBackendSession) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.ctx, s.cancel = context.WithCancel(ctx)
	s.setStatus(core.StatusIdle)
	s.publish(runtime.EventSessionStarted, "")
	s.publish(runtime.EventSessionReady, "")
	return nil
}

func (s *execBackendSession) Send(prompt string) error {
	return s.SendWithAttachments(prompt, nil)
}

func (s *execBackendSession) ResolvePermissionRequest(requestID string, approved bool) error {
	return fmt.Errorf("codex runtime does not support permission request resolution")
}

func (s *execBackendSession) SendWithAttachments(prompt string, attachments []core.Attachment) error {
	if !s.isAlive() {
		return fmt.Errorf("codex runtime session closed")
	}

	materialized, err := runtime.MaterializeAttachments(s.workDir, s.sessionID, attachments)
	if err != nil {
		return err
	}
	imagePaths := make([]string, 0, len(materialized))
	for _, attachment := range materialized {
		if attachment.IsImage() {
			imagePaths = append(imagePaths, attachment.Path)
		}
	}
	prompt = runtime.AppendFileAttachmentContext(prompt, materialized)

	args := s.buildExecArgs(imagePaths)
	cmd := exec.CommandContext(s.ctx, "codex", args...)
	cmd.Dir = s.workDir
	cmd.Stdin = strings.NewReader(prompt)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("codex runtime stdout pipe: %w", err)
	}

	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("codex runtime start: %w", err)
	}

	s.setStatus(core.StatusWorking)
	s.trackCmd(cmd, true)

	go s.readLoop(cmd, stdout, &stderrBuf)
	return nil
}

func (s *execBackendSession) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.statusMu.Lock()
		s.alive = false
		s.status = core.StatusStopped
		s.statusMu.Unlock()
		if s.cancel != nil {
			s.cancel()
		}
		s.cmdMu.Lock()
		for cmd := range s.cmds {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		}
		s.cmds = nil
		s.cmdMu.Unlock()
		close(s.events)
	})
	return err
}

func (s *execBackendSession) Interrupt() error {
	s.cmdMu.Lock()
	defer s.cmdMu.Unlock()
	for cmd := range s.cmds {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}
	s.setStatus(core.StatusIdle)
	return nil
}

func (s *execBackendSession) Events() <-chan runtime.Event {
	return s.events
}

func (s *execBackendSession) SessionID() string {
	return s.sessionID
}

func (s *execBackendSession) AgentSessionID() string {
	s.threadMu.RLock()
	defer s.threadMu.RUnlock()
	return s.threadID
}

func (s *execBackendSession) CurrentStatus() core.SessionStatus {
	s.statusMu.RLock()
	defer s.statusMu.RUnlock()
	return s.status
}

func (s *execBackendSession) buildExecArgs(imagePaths []string) []string {
	args := []string{"exec", "--skip-git-repo-check"}
	if s.threadID != "" {
		args = []string{"exec", "resume", "--skip-git-repo-check"}
	}

	if s.yoloMode {
		args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	} else {
		args = append(args, "--full-auto")
	}
	if s.model != "" {
		args = append(args, "--model", s.model)
	}
	for _, imagePath := range imagePaths {
		args = append(args, "--image", imagePath)
	}

	if s.threadID != "" {
		args = append(args, s.threadID, "--json", "-")
	} else {
		args = append(args, "--json", "--cd", s.workDir, "-")
	}
	return args
}

func (s *execBackendSession) readLoop(cmd *exec.Cmd, stdout io.ReadCloser, stderrBuf *bytes.Buffer) {
	defer s.trackCmd(cmd, false)
	defer func() {
		if err := cmd.Wait(); err != nil {
			msg := strings.TrimSpace(stderrBuf.String())
			if msg == "" {
				msg = err.Error()
			}
			s.publishErr(runtime.EventSessionError, fmt.Errorf("%s", msg))
			s.setStatus(core.StatusError)
			return
		}
		if s.CurrentStatus() != core.StatusError && s.CurrentStatus() != core.StatusStopped {
			s.setStatus(core.StatusIdle)
		}
	}()

	reader := bufio.NewReader(stdout)
	for {
		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) && len(line) == 0 {
			return
		}
		if err != nil && !errors.Is(err, io.EOF) {
			s.publishErr(runtime.EventSessionError, fmt.Errorf("read stdout: %w", err))
			s.setStatus(core.StatusError)
			return
		}

		line = bytes.TrimRight(line, "\r\n")
		if len(line) > 0 {
			log.Printf("[CodexRuntime] session=%s line=%s", s.sessionID, truncateForLog(string(line), 1000))
			var raw map[string]any
			if json.Unmarshal(line, &raw) == nil {
				s.handleEvent(raw)
			}
		}

		if errors.Is(err, io.EOF) {
			return
		}
	}
}

func truncateForLog(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "...(truncated)"
}

func (s *execBackendSession) handleEvent(raw map[string]any) {
	eventType, _ := raw["type"].(string)
	switch eventType {
	case "thread.started":
		if tid, ok := raw["thread_id"].(string); ok && tid != "" {
			s.threadMu.Lock()
			s.threadID = tid
			s.threadMu.Unlock()
		}
	case "item.started":
		s.handleItemStarted(raw)
	case "item.completed":
		s.handleItemCompleted(raw)
	case "turn.completed":
		s.publish(runtime.EventSessionDone, "")
		s.setStatus(core.StatusIdle)
	case "turn.failed":
		msg := "turn failed"
		if errObj, ok := raw["error"].(map[string]any); ok {
			if v, ok := errObj["message"].(string); ok && v != "" {
				msg = v
			}
		}
		s.publishErr(runtime.EventSessionError, fmt.Errorf("%s", msg))
		s.setStatus(core.StatusError)
	}
}

func (s *execBackendSession) handleItemStarted(raw map[string]any) {
	item, ok := raw["item"].(map[string]any)
	if !ok {
		return
	}
	itemType, _ := item["type"].(string)

	switch itemType {
	case "command_execution":
		command, _ := item["command"].(string)
		s.publishToolUse("Bash", command)
	case "function_call":
		name, _ := item["name"].(string)
		args, _ := item["arguments"].(string)
		s.publishToolUse(name, args)
	case "file_change":
		s.publishToolUse("file_change", summarizeFileChanges(item))
	}
}

func (s *execBackendSession) handleItemCompleted(raw map[string]any) {
	item, ok := raw["item"].(map[string]any)
	if !ok {
		return
	}
	itemType, _ := item["type"].(string)

	switch itemType {
	case "reasoning":
		if text := extractItemText(item, "summary", "summary_text"); text != "" {
			s.publish(runtime.EventAssistantThinking, text)
		}
	case "agent_message", "message":
		if text := extractItemText(item, "text", "content", "output_text"); text != "" {
			s.publish(runtime.EventAssistantText, text)
		}
	case "command_execution":
		status, _ := item["status"].(string)
		output, _ := item["aggregated_output"].(string)
		var codePtr *int
		if exitCode, ok := item["exit_code"].(float64); ok {
			code := int(exitCode)
			codePtr = &code
		}
		success := status == "completed" || status == "success"
		s.publishToolResult("Bash", strings.TrimSpace(output), status, codePtr, &success)
	case "function_call":
		name, _ := item["name"].(string)
		status, _ := item["status"].(string)
		output, _ := item["output"].(string)
		success := status == "completed" || status == "success"
		s.publishToolResult(name, strings.TrimSpace(output), status, nil, &success)
	case "file_change":
		status, _ := item["status"].(string)
		summary := summarizeFileChanges(item)
		success := status == "completed" || status == "success" || status == ""
		if status == "" {
			status = "completed"
		}
		s.publishToolResult("file_change", summary, status, nil, &success)
	}
}

func summarizeFileChanges(item map[string]any) string {
	changes, ok := item["changes"].([]any)
	if !ok || len(changes) == 0 {
		return ""
	}
	parts := make([]string, 0, len(changes))
	for _, raw := range changes {
		change, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		path, _ := change["path"].(string)
		kind, _ := change["kind"].(string)
		path = strings.TrimSpace(path)
		kind = strings.TrimSpace(kind)
		switch {
		case kind != "" && path != "":
			parts = append(parts, kind+": "+path)
		case path != "":
			parts = append(parts, path)
		case kind != "":
			parts = append(parts, kind)
		}
	}
	return strings.Join(parts, "\n")
}

func extractItemText(item map[string]any, fields ...string) string {
	for _, field := range fields {
		if raw, ok := item[field]; ok {
			switch v := raw.(type) {
			case string:
				return strings.TrimSpace(v)
			case []any:
				var parts []string
				for _, elem := range v {
					if m, ok := elem.(map[string]any); ok {
						if text, ok := m["text"].(string); ok && text != "" {
							parts = append(parts, text)
						}
					}
				}
				if len(parts) > 0 {
					return strings.TrimSpace(strings.Join(parts, "\n"))
				}
			}
		}
	}
	return ""
}

func (s *execBackendSession) publish(eventType runtime.EventType, text string) {
	log.Printf("[CodexRuntime] session=%s publish type=%s text=%q", s.sessionID, eventType, truncateForLog(text, 200))
	evt := runtime.Event{
		SessionID: s.sessionID,
		Type:      eventType,
		Text:      text,
		Timestamp: time.Now(),
	}
	if s.ctx == nil {
		select {
		case s.events <- evt:
		default:
		}
		return
	}
	select {
	case s.events <- evt:
	case <-s.ctx.Done():
	}
}

func (s *execBackendSession) publishErr(eventType runtime.EventType, err error) {
	evt := runtime.Event{
		SessionID: s.sessionID,
		Type:      eventType,
		Err:       err,
		Timestamp: time.Now(),
	}
	if s.ctx == nil {
		select {
		case s.events <- evt:
		default:
		}
		return
	}
	select {
	case s.events <- evt:
	case <-s.ctx.Done():
	}
}

func (s *execBackendSession) publishToolUse(name, input string) {
	evt := runtime.Event{
		SessionID: s.sessionID,
		Type:      runtime.EventToolUse,
		ToolName:  name,
		ToolInput: input,
		Timestamp: time.Now(),
	}
	if s.ctx == nil {
		select {
		case s.events <- evt:
		default:
		}
		return
	}
	select {
	case s.events <- evt:
	case <-s.ctx.Done():
	}
}

func (s *execBackendSession) publishToolResult(name, result, status string, exitCode *int, success *bool) {
	evt := runtime.Event{
		SessionID:    s.sessionID,
		Type:         runtime.EventToolResult,
		ToolName:     name,
		ToolResult:   result,
		ToolStatus:   status,
		ToolExitCode: exitCode,
		ToolSuccess:  success,
		Timestamp:    time.Now(),
	}
	if s.ctx == nil {
		select {
		case s.events <- evt:
		default:
		}
		return
	}
	select {
	case s.events <- evt:
	case <-s.ctx.Done():
	}
}

func (s *execBackendSession) setStatus(status core.SessionStatus) {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	s.status = status
}

func (s *execBackendSession) isAlive() bool {
	s.statusMu.RLock()
	defer s.statusMu.RUnlock()
	return s.alive
}

func (s *execBackendSession) trackCmd(cmd *exec.Cmd, add bool) {
	s.cmdMu.Lock()
	defer s.cmdMu.Unlock()
	if add {
		s.cmds[cmd] = struct{}{}
		return
	}
	delete(s.cmds, cmd)
}
