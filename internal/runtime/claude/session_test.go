package claude

import (
	"testing"

	"github.com/user/rhcode/internal/runtime"
)

func TestHandleAssistantText(t *testing.T) {
	s := New("/tmp/project", "", "sess-1")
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
	s := New("/tmp/project", "", "sess-1")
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
	s := New("/tmp/project", "", "sess-1")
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
