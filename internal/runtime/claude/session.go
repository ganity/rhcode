package claude

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"strings"
	"sync"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/runtime"
)

// Session implements a structured Claude Code runtime session using stream-json.
type Session struct {
	workDir   string
	model     string
	sessionID string
	config    core.ClaudeRuntimeConfig
	resumeID  string

	ctx    context.Context
	cancel context.CancelFunc

	cmd     *exec.Cmd
	stdin   io.WriteCloser
	events  chan runtime.Event
	mu      sync.RWMutex
	alive   bool
	status  core.SessionStatus
	agentID string
}

func New(workDir, model, sessionID string, cfg core.ClaudeRuntimeConfig, resumeID ...string) *Session {
	resume := ""
	if len(resumeID) > 0 {
		resume = strings.TrimSpace(resumeID[0])
	}
	return &Session{
		workDir:   workDir,
		model:     model,
		sessionID: sessionID,
		config:    cfg,
		resumeID:  resume,
		events:    make(chan runtime.Event, 64),
		alive:     true,
		status:    core.StatusStarting,
		agentID:   resume,
	}
}

func (s *Session) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.ctx, s.cancel = context.WithCancel(ctx)

	cmd, stdin, stdout, stderrBuf, err := s.startProcess(s.buildStartArgs())
	if err != nil {
		if s.resumeID != "" && isClaudeResumeFailure(err) {
			s.publish(runtime.EventSessionError, fmt.Sprintf("Claude resume failed for %s, starting a fresh session", s.resumeID))
			s.resumeID = ""
			s.agentID = ""
			cmd, stdin, stdout, stderrBuf, err = s.startProcess(s.buildStartArgs())
		}
		if err != nil {
			return err
		}
	}

	s.mu.Lock()
	s.cmd = cmd
	s.stdin = stdin
	s.status = core.StatusIdle
	s.mu.Unlock()

	s.publish(runtime.EventSessionStarted, "")
	s.publish(runtime.EventSessionReady, "")

	go s.readLoop(cmd, stdout, &stderrBuf)
	return nil
}

func (s *Session) startProcess(args []string) (*exec.Cmd, io.WriteCloser, io.ReadCloser, bytes.Buffer, error) {
	cmd := exec.CommandContext(s.ctx, "claude", args...)
	cmd.Dir = s.workDir
	cmd.Env = s.commandEnv()
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, nil, stderrBuf, fmt.Errorf("claude runtime stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, stderrBuf, fmt.Errorf("claude runtime stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg != "" {
			return nil, nil, nil, stderrBuf, fmt.Errorf("%s", msg)
		}
		return nil, nil, nil, stderrBuf, fmt.Errorf("claude runtime start: %w", err)
	}
	return cmd, stdin, stdout, stderrBuf, nil
}

func (s *Session) buildStartArgs() []string {
	args := []string{
		"--print",
		"--verbose",
		"--output-format", "stream-json",
		"--input-format", "stream-json",
		"--permission-prompt-tool", "stdio",
	}
	if s.resumeID != "" {
		args = append(args, "--resume", s.resumeID)
	}
	if s.config.DangerouslySkipPermissions {
		args = append(args, "--dangerously-skip-permissions")
	}
	if s.model != "" {
		args = append(args, "--model", s.model)
	}
	return args
}

func isClaudeResumeFailure(err error) bool {
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(msg, "--resume requires a valid session id") ||
		strings.Contains(msg, "does not match any session title")
}

func (s *Session) commandEnv() []string {
	env := os.Environ()
	if strings.TrimSpace(s.config.BaseURL) != "" {
		env = append(env, "ANTHROPIC_BASE_URL="+strings.TrimSpace(s.config.BaseURL))
	}
	if token := strings.TrimSpace(s.config.AuthToken); token != "" {
		// Claude CLI treats API keys and auth tokens differently:
		// sk-* credentials must be exposed as ANTHROPIC_API_KEY, while
		// oauth/session-style tokens belong in ANTHROPIC_AUTH_TOKEN.
		if strings.HasPrefix(token, "sk-") {
			env = append(env, "ANTHROPIC_API_KEY="+token)
		} else {
			env = append(env, "ANTHROPIC_AUTH_TOKEN="+token)
		}
	}
	if s.config.DisableNonessentialTraffic {
		env = append(env, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	}
	return env
}

func (s *Session) DangerouslySkipPermissionsEnabled() bool {
	return s.config.DangerouslySkipPermissions
}

func (s *Session) Send(prompt string) error {
	return s.SendWithAttachments(prompt, nil)
}

func (s *Session) SendWithAttachments(prompt string, attachments []core.Attachment) error {
	materialized, err := runtime.MaterializeAttachments(s.workDir, s.sessionID, attachments)
	if err != nil {
		return err
	}
	prompt = runtime.AppendFileAttachmentContext(prompt, materialized)

	content := buildMessageContentBlocks(prompt, attachments)
	payload := map[string]any{
		"type":    "user",
		"message": map[string]any{"role": "user", "content": content},
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.alive || s.stdin == nil {
		return fmt.Errorf("claude runtime session not running")
	}
	if _, err := s.stdin.Write(append(b, '\n')); err != nil {
		s.alive = false
		s.status = core.StatusError
		s.stdin = nil
		if isBrokenPipe(err) {
			return fmt.Errorf("claude runtime session exited before it could receive input; check Claude CLI startup/auth/config: %w", err)
		}
		return fmt.Errorf("claude runtime session exited before it could receive input: %w", err)
	}
	s.status = core.StatusWorking
	return nil
}

func (s *Session) ResolvePermissionRequest(requestID string, approved bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.alive || s.stdin == nil {
		return fmt.Errorf("claude runtime session not running")
	}
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return fmt.Errorf("missing permission request id")
	}

	responsePayload := map[string]any{
		"behavior": "deny",
		"message":  "Permission denied by rhcode",
	}
	if approved {
		responsePayload = map[string]any{
			"behavior":     "allow",
			"updatedInput": map[string]any{},
		}
	}

	envelope := map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": requestID,
			"response":   responsePayload,
		},
	}
	b, err := json.Marshal(envelope)
	if err != nil {
		return err
	}
	if _, err := s.stdin.Write(append(b, '\n')); err != nil {
		s.alive = false
		s.status = core.StatusError
		s.stdin = nil
		if isBrokenPipe(err) {
			return fmt.Errorf("claude runtime session exited before it could receive permission response: %w", err)
		}
		return fmt.Errorf("claude runtime failed to send permission response: %w", err)
	}
	s.publish(runtime.EventPermissionResolved, permissionDecisionText(approved))
	s.status = core.StatusWorking
	return nil
}

func buildMessageContentBlocks(prompt string, attachments []core.Attachment) []map[string]any {
	blocks := make([]map[string]any, 0, 1+len(attachments))
	if strings.TrimSpace(prompt) != "" || len(attachments) == 0 {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": prompt,
		})
	}
	for _, attachment := range attachments {
		if !attachment.IsImage() {
			continue
		}
		mediaType := strings.TrimSpace(attachment.MIMEType)
		if mediaType == "" {
			mediaType = inferImageMediaType(attachment.Name)
		}
		blocks = append(blocks, map[string]any{
			"type": "image",
			"source": map[string]any{
				"type":       "base64",
				"media_type": mediaType,
				"data":       base64.StdEncoding.EncodeToString(attachment.Data),
			},
		})
	}
	return blocks
}

func inferImageMediaType(name string) string {
	switch strings.ToLower(strings.TrimPrefix(filepathExt(name), ".")) {
	case "jpg", "jpeg":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	case "bmp":
		return "image/bmp"
	case "tif", "tiff":
		return "image/tiff"
	case "ico":
		return "image/x-icon"
	default:
		return "image/png"
	}
}

func filepathExt(name string) string {
	idx := strings.LastIndex(name, ".")
	if idx < 0 {
		return ""
	}
	return name[idx:]
}

func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.alive {
		return nil
	}
	s.alive = false
	s.status = core.StatusStopped
	if s.cancel != nil {
		s.cancel()
	}
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	close(s.events)
	return nil
}

func (s *Session) Interrupt() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.cmd != nil && s.cmd.Process != nil {
		return s.cmd.Process.Kill()
	}
	return nil
}

func (s *Session) Events() <-chan runtime.Event {
	return s.events
}

func (s *Session) SessionID() string {
	return s.sessionID
}

func (s *Session) AgentSessionID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.agentID
}

func (s *Session) CurrentStatus() core.SessionStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status
}

func (s *Session) readLoop(cmd *exec.Cmd, stdout io.ReadCloser, stderrBuf *bytes.Buffer) {
	defer func() {
		if err := cmd.Wait(); err != nil {
			if !s.isStopped() {
				msg := strings.TrimSpace(stderrBuf.String())
				if msg == "" {
					msg = err.Error()
				}
				s.publishErr(runtime.EventSessionError, fmt.Errorf("%s", msg))
				s.markExited(core.StatusError)
			}
			return
		}
		if !s.isStopped() {
			s.markExited(core.StatusStopped)
		}
	}()

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		var raw map[string]any
		if json.Unmarshal([]byte(line), &raw) != nil {
			continue
		}
		s.handleEvent(raw)
	}
	if err := scanner.Err(); err != nil {
		s.publishErr(runtime.EventSessionError, fmt.Errorf("read stdout: %w", err))
		s.mu.Lock()
		s.status = core.StatusError
		s.mu.Unlock()
	}
}

func (s *Session) isStopped() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status == core.StatusStopped
}

func (s *Session) markExited(status core.SessionStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status == core.StatusStopped {
		return
	}
	s.alive = false
	s.status = status
	s.stdin = nil
}

func isBrokenPipe(err error) bool {
	return errors.Is(err, syscall.EPIPE)
}

func (s *Session) handleEvent(raw map[string]any) {
	eventType, _ := raw["type"].(string)
	switch eventType {
	case "system":
		if sid, ok := raw["session_id"].(string); ok && sid != "" {
			s.mu.Lock()
			s.agentID = sid
			s.mu.Unlock()
		}
	case "assistant":
		msg, ok := raw["message"].(map[string]any)
		if !ok {
			return
		}
		contentArr, ok := msg["content"].([]any)
		if !ok {
			return
		}
		for _, contentItem := range contentArr {
			item, ok := contentItem.(map[string]any)
			if !ok {
				continue
			}
			contentType, _ := item["type"].(string)
			switch contentType {
			case "tool_use":
				toolName, _ := item["name"].(string)
				s.publishToolUse(toolName, summarizeInput(item["input"]))
			case "tool_result":
				toolName, _ := item["name"].(string)
				resultText := extractClaudeToolResultText(item)
				success := item["is_error"] != true
				status := "completed"
				if !success {
					status = "failed"
				}
				s.publishToolResult(toolName, resultText, status, nil, &success)
			case "thinking":
				if thinking, ok := item["thinking"].(string); ok && thinking != "" {
					s.publish(runtime.EventAssistantThinking, thinking)
				}
			case "text":
				if text, ok := item["text"].(string); ok && text != "" {
					s.publish(runtime.EventAssistantText, text)
				}
			}
		}
	case "result":
		content, _ := raw["result"].(string)
		if content != "" {
			s.publish(runtime.EventAssistantText, content)
		}
		s.publish(runtime.EventSessionDone, "")
		s.mu.Lock()
		s.status = core.StatusIdle
		s.mu.Unlock()
	case "control_request":
		requestID, _ := raw["request_id"].(string)
		request, _ := raw["request"].(map[string]any)
		if request == nil {
			return
		}
		toolName, _ := request["tool_name"].(string)
		evt := runtime.Event{
			SessionID:    s.sessionID,
			Type:         runtime.EventPermissionRequest,
			PermissionID: requestID,
			ToolName:     toolName,
			ToolInput:    summarizeInput(request["input"]),
			PermissionText: summarizePermissionRequest(toolName, request["input"]),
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
}

func extractClaudeToolResultText(item map[string]any) string {
	if text, ok := item["text"].(string); ok && strings.TrimSpace(text) != "" {
		return strings.TrimSpace(text)
	}
	if content, ok := item["content"].([]any); ok {
		parts := make([]string, 0, len(content))
		for _, raw := range content {
			block, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if text, ok := block["text"].(string); ok && strings.TrimSpace(text) != "" {
				parts = append(parts, strings.TrimSpace(text))
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	return ""
}

func summarizePermissionRequest(toolName string, input any) string {
	toolName = strings.TrimSpace(toolName)
	inputSummary := strings.TrimSpace(summarizeInput(input))
	switch {
	case toolName == "" && inputSummary == "":
		return ""
	case toolName == "":
		return inputSummary
	case inputSummary == "":
		return toolName
	default:
		return toolName + ": " + inputSummary
	}
}

func permissionDecisionText(approved bool) string {
	if approved {
		return "Permission approved"
	}
	return "Permission denied"
}

func summarizeInput(v any) string {
	switch vv := v.(type) {
	case string:
		return strings.TrimSpace(vv)
	case map[string]any:
		b, _ := json.Marshal(vv)
		return string(b)
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

func (s *Session) publish(eventType runtime.EventType, text string) {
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

func (s *Session) publishErr(eventType runtime.EventType, err error) {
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

func (s *Session) publishToolUse(name, input string) {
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

func (s *Session) publishToolResult(name, result, status string, exitCode *int, success *bool) {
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
