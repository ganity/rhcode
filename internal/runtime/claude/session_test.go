package claude

import (
	"encoding/base64"
	"testing"

	"github.com/user/rhcode/internal/core"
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
