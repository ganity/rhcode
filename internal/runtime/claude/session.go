package claude

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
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

func New(workDir, model, sessionID string) *Session {
	return &Session{
		workDir:   workDir,
		model:     model,
		sessionID: sessionID,
		events:    make(chan runtime.Event, 64),
		alive:     true,
		status:    core.StatusStarting,
	}
}

func (s *Session) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.ctx, s.cancel = context.WithCancel(ctx)

	args := []string{
		"--output-format", "stream-json",
		"--input-format", "stream-json",
		"--permission-prompt-tool", "stdio",
		"--dangerously-skip-permissions",
	}
	if s.model != "" {
		args = append(args, "--model", s.model)
	}

	cmd := exec.CommandContext(s.ctx, "claude", args...)
	cmd.Dir = s.workDir

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("claude runtime stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("claude runtime stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("claude runtime start: %w", err)
	}

	s.mu.Lock()
	s.cmd = cmd
	s.stdin = stdin
	s.status = core.StatusIdle
	s.mu.Unlock()

	s.publish(runtime.EventSessionStarted, "")
	s.publish(runtime.EventSessionReady, "")

	go s.readLoop(stdout)
	return nil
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

	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.alive || s.stdin == nil {
		return fmt.Errorf("claude runtime session not running")
	}
	content := buildMessageContentBlocks(prompt, attachments)
	payload := map[string]any{
		"type":    "user",
		"message": map[string]any{"role": "user", "content": content},
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := s.stdin.Write(append(b, '\n')); err != nil {
		return err
	}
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

func (s *Session) readLoop(stdout io.ReadCloser) {
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.status != core.StatusStopped && s.status != core.StatusError {
			s.status = core.StatusIdle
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
