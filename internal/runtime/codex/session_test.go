package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/runtime"
)

func TestBuildExecArgsFresh(t *testing.T) {
	s := New("/tmp/project", "gpt-5", "sess-1", false, Config{Backend: "exec_json"})
	args := s.buildExecArgs(nil)
	wantSeq := []string{"exec", "--skip-git-repo-check", "--full-auto", "--model", "gpt-5", "--json", "--cd", "/tmp/project", "-"}
	for i, want := range wantSeq {
		if args[i] != want {
			t.Fatalf("args[%d] = %q, want %q; full=%v", i, args[i], want, args)
		}
	}
}

func TestBuildExecArgsResume(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", true, Config{Backend: "exec_json"})
	s.exec().threadID = "thread-123"
	args := s.buildExecArgs(nil)
	wantSeq := []string{"exec", "resume", "--skip-git-repo-check", "--dangerously-bypass-approvals-and-sandbox", "thread-123", "--json", "-"}
	for i, want := range wantSeq {
		if args[i] != want {
			t.Fatalf("args[%d] = %q, want %q; full=%v", i, args[i], want, args)
		}
	}
}

func TestNewResumeIDSetsThreadID(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", false, Config{Backend: "exec_json"}, "thread-456")
	if got := s.AgentSessionID(); got != "thread-456" {
		t.Fatalf("AgentSessionID = %q, want thread-456", got)
	}
}

func TestBuildExecArgsWithImages(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", false, Config{Backend: "exec_json"})
	args := s.buildExecArgs([]string{"/tmp/a.png", "/tmp/b.png"})
	want := []string{"--image", "/tmp/a.png", "--image", "/tmp/b.png"}
	found := 0
	for i := 0; i < len(args)-1; i++ {
		if args[i] == want[found] && args[i+1] == want[found+1] {
			found += 2
			if found == len(want) {
				return
			}
		}
	}
	t.Fatalf("image args missing from %v", args)
}

func TestHandleThreadStarted(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", false, Config{Backend: "exec_json"})
	s.handleEvent(map[string]any{"type": "thread.started", "thread_id": "thread-abc"})
	if got := s.AgentSessionID(); got != "thread-abc" {
		t.Fatalf("AgentSessionID = %q, want thread-abc", got)
	}
}

func TestHandleAssistantMessage(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", false, Config{Backend: "exec_json"})
	raw := map[string]any{
		"type": "item.completed",
		"item": map[string]any{
			"type":    "agent_message",
			"content": []any{map[string]any{"text": "hello"}},
		},
	}
	s.handleEvent(raw)
	evt := <-s.Events()
	if evt.Type != runtime.EventAssistantText || evt.Text != "hello" {
		t.Fatalf("evt = %#v", evt)
	}
}

func TestStatusTransitions(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", false, Config{Backend: "exec_json"})
	s.setStatus(core.StatusWorking)
	if got := s.CurrentStatus(); got != core.StatusWorking {
		t.Fatalf("status = %s, want working", got)
	}
}

func TestHandleFileChangeEvents(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", false, Config{Backend: "exec_json"})
	s.handleEvent(map[string]any{
		"type": "item.started",
		"item": map[string]any{
			"type": "file_change",
			"changes": []any{
				map[string]any{"path": "/tmp/a.go", "kind": "update"},
			},
			"status": "in_progress",
		},
	})
	startEvt := <-s.Events()
	if startEvt.Type != runtime.EventToolUse || startEvt.ToolName != "file_change" {
		t.Fatalf("unexpected start evt: %#v", startEvt)
	}
	if startEvt.ToolInput == "" {
		t.Fatalf("expected file_change summary, got %#v", startEvt)
	}

	s.handleEvent(map[string]any{
		"type": "item.completed",
		"item": map[string]any{
			"type": "file_change",
			"changes": []any{
				map[string]any{"path": "/tmp/a.go", "kind": "update"},
			},
			"status": "completed",
		},
	})
	doneEvt := <-s.Events()
	if doneEvt.Type != runtime.EventToolResult || doneEvt.ToolName != "file_change" {
		t.Fatalf("unexpected completed evt: %#v", doneEvt)
	}
}

func TestNewUsesAppServerBackendWhenConfigured(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", false, Config{Backend: "app_server"})
	if _, ok := s.backend.(*appServerBackend); !ok {
		t.Fatalf("backend = %T, want *appServerBackend", s.backend)
	}
	if got := s.BackendName(); got != "app_server" {
		t.Fatalf("BackendName = %q, want app_server", got)
	}
}

func TestNewUsesAppServerBackendByDefault(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", false, Config{})
	if got := s.BackendName(); got != "app_server" {
		t.Fatalf("BackendName = %q, want app_server", got)
	}
}

func TestWorkspaceOverrideUsesAppServerBackend(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", false, Config{AppServerWorkspaces: []string{"/tmp/project"}})
	if got := s.BackendName(); got != "app_server" {
		t.Fatalf("BackendName = %q, want app_server", got)
	}
}

func TestAppServerSandboxPolicyShape(t *testing.T) {
	b := newAppServerBackend("/tmp/project", "", "sess-1", false, Config{Backend: "app_server"})
	policy := b.sandboxPolicy()
	if policy["type"] != "workspaceWrite" {
		t.Fatalf("sandboxPolicy = %#v", policy)
	}

	yolo := newAppServerBackend("/tmp/project", "", "sess-1", true, Config{Backend: "app_server"})
	policy = yolo.sandboxPolicy()
	if policy["type"] != "dangerFullAccess" {
		t.Fatalf("danger sandboxPolicy = %#v", policy)
	}
}

func TestAppServerHandleTurnStartedStoresThreadAndStatus(t *testing.T) {
	b := newAppServerBackend("/tmp/project", "", "sess-1", false, Config{Backend: "app_server"})
	b.handleNotification("turn/started", mustJSON(t, map[string]any{
		"threadId": "thread-1",
		"turn": map[string]any{
			"id":     "turn-1",
			"status": "inProgress",
		},
	}))
	if got := b.AgentSessionID(); got != "thread-1" {
		t.Fatalf("AgentSessionID = %q, want thread-1", got)
	}
	if got := b.CurrentStatus(); got != core.StatusWorking {
		t.Fatalf("status = %s, want working", got)
	}
}

func TestAppServerHandleReasoningAndAssistantMessage(t *testing.T) {
	b := newAppServerBackend("/tmp/project", "", "sess-1", false, Config{Backend: "app_server"})
	b.handleNotification("item/completed", mustJSON(t, map[string]any{
		"threadId": "thread-1",
		"turnId":   "turn-1",
		"item": map[string]any{
			"type":    "reasoning",
			"summary": []any{"first", "second"},
		},
	}))
	thinking := <-b.Events()
	if thinking.Type != runtime.EventAssistantThinking || thinking.Text != "first\nsecond" {
		t.Fatalf("thinking = %#v", thinking)
	}

	b.handleNotification("item/completed", mustJSON(t, map[string]any{
		"threadId": "thread-1",
		"turnId":   "turn-1",
		"item": map[string]any{
			"type": "agentMessage",
			"text": "hello from app-server",
		},
	}))
	msg := <-b.Events()
	if msg.Type != runtime.EventAssistantText || msg.Text != "hello from app-server" {
		t.Fatalf("msg = %#v", msg)
	}
}

func TestAppServerHandleCommandExecutionEvents(t *testing.T) {
	b := newAppServerBackend("/tmp/project", "", "sess-1", false, Config{Backend: "app_server"})
	b.handleNotification("item/started", mustJSON(t, map[string]any{
		"threadId": "thread-1",
		"turnId":   "turn-1",
		"item": map[string]any{
			"type":    "commandExecution",
			"command": "sed -n '1,10p' foo.go",
		},
	}))
	startEvt := <-b.Events()
	if startEvt.Type != runtime.EventToolUse || startEvt.ToolName != "Bash" {
		t.Fatalf("startEvt = %#v", startEvt)
	}

	b.handleNotification("item/completed", mustJSON(t, map[string]any{
		"threadId": "thread-1",
		"turnId":   "turn-1",
		"item": map[string]any{
			"type":             "commandExecution",
			"command":          "sed -n '1,10p' foo.go",
			"status":           "completed",
			"aggregatedOutput": "package main",
			"exitCode":         0,
		},
	}))
	resultEvt := <-b.Events()
	if resultEvt.Type != runtime.EventToolResult || resultEvt.ToolName != "Bash" {
		t.Fatalf("resultEvt = %#v", resultEvt)
	}
	if resultEvt.ToolResult != "package main" {
		t.Fatalf("ToolResult = %q, want package main", resultEvt.ToolResult)
	}
	if resultEvt.ToolExitCode == nil || *resultEvt.ToolExitCode != 0 {
		t.Fatalf("ToolExitCode = %#v, want 0", resultEvt.ToolExitCode)
	}
}

func TestAppServerHandleTurnCompletedAndFailure(t *testing.T) {
	okBackend := newAppServerBackend("/tmp/project", "", "sess-1", false, Config{Backend: "app_server"})
	okBackend.setStatus(core.StatusWorking)
	okBackend.handleNotification("turn/completed", mustJSON(t, map[string]any{
		"threadId": "thread-1",
		"turn": map[string]any{
			"id":     "turn-1",
			"status": "completed",
		},
	}))
	doneEvt := <-okBackend.Events()
	if doneEvt.Type != runtime.EventSessionDone {
		t.Fatalf("doneEvt = %#v", doneEvt)
	}
	if got := okBackend.CurrentStatus(); got != core.StatusIdle {
		t.Fatalf("status = %s, want idle", got)
	}

	failBackend := newAppServerBackend("/tmp/project", "", "sess-1", false, Config{Backend: "app_server"})
	failBackend.setStatus(core.StatusWorking)
	failBackend.handleNotification("turn/completed", mustJSON(t, map[string]any{
		"threadId": "thread-1",
		"turn": map[string]any{
			"id":     "turn-2",
			"status": "failed",
			"error": map[string]any{
				"message": "boom",
			},
		},
	}))
	errEvt := <-failBackend.Events()
	if errEvt.Type != runtime.EventSessionError || errEvt.Err == nil || errEvt.Err.Error() != "boom" {
		t.Fatalf("errEvt = %#v", errEvt)
	}
	if got := failBackend.CurrentStatus(); got != core.StatusError {
		t.Fatalf("status = %s, want error", got)
	}
}

func TestAppServerHandleCommandApprovalRequest(t *testing.T) {
	b := newAppServerBackend("/tmp/project", "", "sess-1", false, Config{Backend: "app_server"})
	ok := b.handleServerRequest("rpc-1", "item/commandExecution/requestApproval", mustJSON(t, map[string]any{
		"threadId": "thread-1",
		"turnId":   "turn-1",
		"itemId":   "item-1",
		"reason":   "Need network access",
		"command":  "curl https://example.com",
	}))
	if !ok {
		t.Fatal("expected approval server request to be handled")
	}
	evt := <-b.Events()
	if evt.Type != runtime.EventPermissionRequest {
		t.Fatalf("evt.Type = %s, want permission.request", evt.Type)
	}
	if evt.PermissionID == "" {
		t.Fatal("expected permission id")
	}
	if evt.ToolName != "Bash" || evt.ToolInput != "curl https://example.com" {
		t.Fatalf("evt = %#v", evt)
	}
	if evt.Metadata["method"] != "item/commandExecution/requestApproval" {
		t.Fatalf("metadata = %#v", evt.Metadata)
	}
}

func TestAppServerResolvePermissionRequestWritesResponse(t *testing.T) {
	b := newAppServerBackend("/tmp/project", "", "sess-1", false, Config{Backend: "app_server"})
	var out bytes.Buffer
	b.stdin = nopWriteCloser{Writer: &out}
	b.pendingApprovals["approval-1"] = appServerPendingApproval{
		RequestID: "approval-1",
		Method:    "item/commandExecution/requestApproval",
		Params: map[string]any{
			"command": "make test",
		},
		RPCID: "rpc-7",
	}
	if err := b.ResolvePermissionRequest("approval-1", true); err != nil {
		t.Fatalf("ResolvePermissionRequest: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if payload["id"] != "rpc-7" {
		t.Fatalf("id = %#v, want rpc-7", payload["id"])
	}
	result, ok := payload["result"].(map[string]any)
	if !ok {
		t.Fatalf("result = %#v", payload["result"])
	}
	if result["decision"] != "accept" {
		t.Fatalf("decision = %#v, want accept", result["decision"])
	}
	resolved := <-b.Events()
	if resolved.Type != runtime.EventPermissionResolved || resolved.PermissionID != "approval-1" {
		t.Fatalf("resolved = %#v", resolved)
	}
}

func TestAppServerThreadTokenUsageAddsMetadataToToolEvents(t *testing.T) {
	b := newAppServerBackend("/tmp/project", "", "sess-1", false, Config{Backend: "app_server"})
	b.handleNotification("thread/tokenUsage/updated", mustJSON(t, map[string]any{
		"threadId": "thread-1",
		"turnId":   "turn-1",
		"tokenUsage": map[string]any{
			"modelContextWindow": 128000,
			"last": map[string]any{
				"inputTokens":  11,
				"outputTokens": 7,
			},
			"total": map[string]any{
				"inputTokens":  111,
				"outputTokens": 70,
			},
		},
	}))
	b.handleNotification("item/started", mustJSON(t, map[string]any{
		"threadId": "thread-1",
		"turnId":   "turn-1",
		"item": map[string]any{
			"type":    "commandExecution",
			"command": "rg TODO",
		},
	}))
	evt := <-b.Events()
	if evt.Type != runtime.EventToolUse {
		t.Fatalf("evt = %#v", evt)
	}
	usage, ok := evt.Metadata["context_usage"].(map[string]any)
	if !ok {
		t.Fatalf("context_usage metadata missing: %#v", evt.Metadata)
	}
	if usage["model_context_window"] != float64(128000) && usage["model_context_window"] != 128000 {
		t.Fatalf("context_usage = %#v", usage)
	}
	gotUsage := b.ContextUsage()
	if gotUsage == nil {
		t.Fatal("ContextUsage() = nil, want data")
	}
}

func TestAppServerRateLimitsDiagnostics(t *testing.T) {
	b := newAppServerBackend("/tmp/project", "", "sess-1", false, Config{Backend: "app_server"})
	b.handleNotification("account/rateLimits/updated", mustJSON(t, map[string]any{
		"rateLimits": map[string]any{
			"limitId": "main",
		},
		"rateLimitsByLimitId": map[string]any{
			"main": map[string]any{"limitId": "main"},
		},
	}))
	limits := b.RateLimits()
	if limits == nil {
		t.Fatal("RateLimits() = nil, want data")
	}
	if _, ok := limits["rate_limits"]; !ok {
		t.Fatalf("RateLimits = %#v", limits)
	}
}

func TestAppServerGuardianApprovalReviewEmitsThinkingEvent(t *testing.T) {
	b := newAppServerBackend("/tmp/project", "", "sess-1", false, Config{Backend: "app_server"})
	b.handleNotification("item/autoApprovalReview/started", mustJSON(t, map[string]any{
		"reviewId": "review-1",
		"threadId": "thread-1",
		"turnId":   "turn-1",
		"action":   map[string]any{"type": "command"},
		"review":   map[string]any{"status": "inProgress"},
	}))
	evt := <-b.Events()
	if evt.Type != runtime.EventAssistantThinking {
		t.Fatalf("evt = %#v", evt)
	}
	meta, ok := evt.Metadata["auto_approval_review"].(map[string]any)
	if !ok || meta["review_id"] != "review-1" {
		t.Fatalf("metadata = %#v", evt.Metadata)
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	return data
}

func TestRPCIDToInt64(t *testing.T) {
	got, ok := rpcIDToInt64(float64(7))
	if !ok || got != 7 {
		t.Fatalf("rpcIDToInt64(float64) = (%d, %v), want (7, true)", got, ok)
	}
	got, ok = rpcIDToInt64(json.Number("11"))
	if !ok || got != 11 {
		t.Fatalf("rpcIDToInt64(json.Number) = (%d, %v), want (11, true)", got, ok)
	}
	_, ok = rpcIDToInt64(fmt.Sprintf("bad"))
	if ok {
		t.Fatal("rpcIDToInt64(string) = ok, want false")
	}
}

type nopWriteCloser struct {
	Writer *bytes.Buffer
}

func (n nopWriteCloser) Write(p []byte) (int, error) {
	return n.Writer.Write(p)
}

func (nopWriteCloser) Close() error {
	return nil
}
