package codex

import (
	"testing"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/runtime"
)

func TestBuildExecArgsFresh(t *testing.T) {
	s := New("/tmp/project", "gpt-5", "sess-1", false)
	args := s.buildExecArgs(nil)
	wantSeq := []string{"exec", "--skip-git-repo-check", "--full-auto", "--model", "gpt-5", "--json", "--cd", "/tmp/project", "-"}
	for i, want := range wantSeq {
		if args[i] != want {
			t.Fatalf("args[%d] = %q, want %q; full=%v", i, args[i], want, args)
		}
	}
}

func TestBuildExecArgsResume(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", true)
	s.threadID = "thread-123"
	args := s.buildExecArgs(nil)
	wantSeq := []string{"exec", "resume", "--skip-git-repo-check", "--dangerously-bypass-approvals-and-sandbox", "thread-123", "--json", "-"}
	for i, want := range wantSeq {
		if args[i] != want {
			t.Fatalf("args[%d] = %q, want %q; full=%v", i, args[i], want, args)
		}
	}
}

func TestBuildExecArgsWithImages(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", false)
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
	s := New("/tmp/project", "", "sess-1", false)
	s.handleEvent(map[string]any{"type": "thread.started", "thread_id": "thread-abc"})
	if got := s.AgentSessionID(); got != "thread-abc" {
		t.Fatalf("AgentSessionID = %q, want thread-abc", got)
	}
}

func TestHandleAssistantMessage(t *testing.T) {
	s := New("/tmp/project", "", "sess-1", false)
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
	s := New("/tmp/project", "", "sess-1", false)
	s.setStatus(core.StatusWorking)
	if got := s.CurrentStatus(); got != core.StatusWorking {
		t.Fatalf("status = %s, want working", got)
	}
}
