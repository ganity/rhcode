package claude

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/runtime"
)

func TestHandleAssistantText(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", core.ClaudeRuntimeConfig{})
	raw := map[string]any{
		"type": "assistant",
		"message": map[string]any{
			"content": []any{
				map[string]any{"type": "text", "text": "hello"},
			},
		},
	}
	s.handleEvent(raw)
	evt := <-s.Events()
	if evt.Type != runtime.EventAssistantText || evt.Text != "hello" {
		t.Fatalf("evt = %#v", evt)
	}
}

func TestHandleThinking(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", core.ClaudeRuntimeConfig{})
	raw := map[string]any{
		"type": "assistant",
		"message": map[string]any{
			"content": []any{
				map[string]any{"type": "thinking", "thinking": "plan first"},
			},
		},
	}
	s.handleEvent(raw)
	evt := <-s.Events()
	if evt.Type != runtime.EventAssistantThinking || evt.Text != "plan first" {
		t.Fatalf("evt = %#v", evt)
	}
}

func TestHandlePermissionRequest(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", core.ClaudeRuntimeConfig{})
	raw := map[string]any{
		"type":       "control_request",
		"request_id": "req-1",
		"request": map[string]any{
			"tool_name": "Bash",
			"input":     map[string]any{"command": "pwd"},
		},
	}
	s.handleEvent(raw)
	evt := <-s.Events()
	if evt.Type != runtime.EventPermissionRequest || evt.PermissionID != "req-1" {
		t.Fatalf("evt = %#v", evt)
	}
}

func TestHandleToolResult(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", core.ClaudeRuntimeConfig{})
	raw := map[string]any{
		"type": "assistant",
		"message": map[string]any{
			"content": []any{
				map[string]any{
					"type":  "tool_result",
					"name":  "Edit",
					"text":  "updated /tmp/a.go",
					"is_error": false,
				},
			},
		},
	}
	s.handleEvent(raw)
	evt := <-s.Events()
	if evt.Type != runtime.EventToolResult || evt.ToolName != "Edit" || evt.ToolResult != "updated /tmp/a.go" {
		t.Fatalf("evt = %#v", evt)
	}
}

func TestBuildMessageContentBlocksWithImage(t *testing.T) {
	blocks := buildMessageContentBlocks("inspect this", []core.Attachment{{
		Kind: core.AttachmentImage,
		Name: "screen.png",
		Data: []byte("png"),
	}})
	if len(blocks) != 2 {
		t.Fatalf("blocks len = %d, want 2", len(blocks))
	}
	if blocks[0]["type"] != "text" || blocks[0]["text"] != "inspect this" {
		t.Fatalf("unexpected text block: %#v", blocks[0])
	}
	imageBlock := blocks[1]
	if imageBlock["type"] != "image" {
		t.Fatalf("unexpected image block: %#v", imageBlock)
	}
	source, ok := imageBlock["source"].(map[string]any)
	if !ok {
		t.Fatalf("missing image source: %#v", imageBlock)
	}
	if source["type"] != "base64" {
		t.Fatalf("unexpected source type: %#v", source)
	}
	if source["media_type"] != "image/png" {
		t.Fatalf("unexpected media type: %#v", source)
	}
	if source["data"] != base64.StdEncoding.EncodeToString([]byte("png")) {
		t.Fatalf("unexpected base64 data: %#v", source)
	}
}

func TestIsBrokenPipe(t *testing.T) {
	if !isBrokenPipe(syscall.EPIPE) {
		t.Fatal("expected EPIPE to be recognized as broken pipe")
	}
	if isBrokenPipe(errors.New("other")) {
		t.Fatal("unexpected broken pipe match for unrelated error")
	}
}

func TestCommandEnvUsesAPIKeyForSKPrefix(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", core.ClaudeRuntimeConfig{
		BaseURL:   "http://claude-gateway.local",
		AuthToken: "sk-test-secret",
	})
	env := s.commandEnv()
	joined := "\n" + strings.Join(env, "\n") + "\n"
	if !strings.Contains(joined, "\nANTHROPIC_BASE_URL=http://claude-gateway.local\n") {
		t.Fatalf("base url missing from env: %v", env)
	}
	if !strings.Contains(joined, "\nANTHROPIC_API_KEY=sk-test-secret\n") {
		t.Fatalf("api key missing from env: %v", env)
	}
	if strings.Contains(joined, "\nANTHROPIC_AUTH_TOKEN=sk-test-secret\n") {
		t.Fatalf("sk token should not be exported as ANTHROPIC_AUTH_TOKEN: %v", env)
	}
}

func TestBuildStartArgsResume(t *testing.T) {
	s := New("/tmp/project", "sonnet", "sess-1", core.ClaudeRuntimeConfig{}, "resume-123")
	args := s.buildStartArgs()
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--resume resume-123") {
		t.Fatalf("expected resume args, got %v", args)
	}
}

func TestIsClaudeResumeFailure(t *testing.T) {
	err := errors.New(`Error: --resume requires a valid session ID or session title when used with --print. Usage: claude -p --resume <session-id|title>. Provided value "invalid-session-id" is not a UUID and does not match any session title.`)
	if !isClaudeResumeFailure(err) {
		t.Fatal("expected resume failure matcher to return true")
	}
	if isClaudeResumeFailure(errors.New("other failure")) {
		t.Fatal("unexpected resume failure match for unrelated error")
	}
}

func TestResolvePermissionRequestWritesControlResponse(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", core.ClaudeRuntimeConfig{})
	reader, writer := io.Pipe()
	t.Cleanup(func() { _ = reader.Close() })
	s.stdin = writer
	s.alive = true
	s.status = core.StatusWaitingApproval

	done := make(chan []byte, 1)
	go func() {
		if raw, err := io.ReadAll(reader); err == nil {
			done <- raw
		}
	}()

	if err := s.ResolvePermissionRequest("req-1", true); err != nil {
		t.Fatalf("ResolvePermissionRequest: %v", err)
	}
	_ = writer.Close()

	select {
	case raw := <-done:
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v raw=%q", err, string(raw))
		}
		if payload["type"] != "control_response" {
			t.Fatalf("unexpected payload type: %#v", payload)
		}
		resp, ok := payload["response"].(map[string]any)
		if !ok {
			t.Fatalf("missing response object: %#v", payload)
		}
		if resp["request_id"] != "req-1" {
			t.Fatalf("unexpected request_id: %#v", resp)
		}
		inner, ok := resp["response"].(map[string]any)
		if !ok {
			t.Fatalf("missing nested response: %#v", resp)
		}
		if inner["behavior"] != "allow" {
			t.Fatalf("unexpected behavior: %#v", inner)
		}
	case <-time.After(time.Second):
		t.Fatal("expected control_response payload")
	}
}

func TestCommandEnvUsesAuthTokenForNonSKPrefix(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", core.ClaudeRuntimeConfig{
		AuthToken: "oauth-test-token",
	})
	env := s.commandEnv()
	joined := "\n" + strings.Join(env, "\n") + "\n"
	if !strings.Contains(joined, "\nANTHROPIC_AUTH_TOKEN=oauth-test-token\n") {
		t.Fatalf("auth token missing from env: %v", env)
	}
	if strings.Contains(joined, "\nANTHROPIC_API_KEY=oauth-test-token\n") {
		t.Fatalf("oauth token should not be exported as ANTHROPIC_API_KEY: %v", env)
	}
}
