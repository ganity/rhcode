package pty

import (
	"testing"
	"time"
)

func TestProcessCreateAndKill(t *testing.T) {
	mgr := NewManager()

	proc, err := mgr.Create("test-session", "echo", []string{"hello"}, "/tmp", nil)
	if err != nil {
		t.Fatalf("Failed to create process: %v", err)
	}

	if !proc.IsAlive() {
		t.Error("Process should be alive immediately after creation")
	}

	// Wait for the process to complete (echo exits quickly)
	time.Sleep(500 * time.Millisecond)

	if proc.IsAlive() {
		t.Error("Process should have exited after echo completes")
	}
}

func TestManagerList(t *testing.T) {
	mgr := NewManager()

	_, err := mgr.Create("session-1", "sleep", []string{"10"}, "/tmp", nil)
	if err != nil {
		t.Fatalf("Failed to create process: %v", err)
	}

	_, err = mgr.Create("session-2", "sleep", []string{"10"}, "/tmp", nil)
	if err != nil {
		t.Fatalf("Failed to create process: %v", err)
	}

	ids := mgr.List()
	if len(ids) != 2 {
		t.Errorf("Expected 2 sessions, got %d", len(ids))
	}

	mgr.KillAll()

	time.Sleep(100 * time.Millisecond)

	if mgr.Size() != 0 {
		t.Errorf("Expected 0 sessions after KillAll, got %d", mgr.Size())
	}
}

func TestProcessWriteInput(t *testing.T) {
	mgr := NewManager()

	proc, err := mgr.Create("input-test", "cat", nil, "/tmp", nil)
	if err != nil {
		t.Fatalf("Failed to create process: %v", err)
	}
	defer mgr.Kill("input-test")

	// Give cat a moment to start
	time.Sleep(100 * time.Millisecond)

	err = proc.WriteInput([]byte("test input\n"))
	if err != nil {
		t.Fatalf("Failed to write input: %v", err)
	}

	// Read output
	select {
	case data := <-proc.StdoutCh:
		if len(data) == 0 {
			t.Error("Expected some output from cat")
		}
	case <-time.After(2 * time.Second):
		t.Error("Timeout waiting for output from cat")
	}
}

func TestProcessResize(t *testing.T) {
	mgr := NewManager()

	proc, err := mgr.Create("resize-test", "sleep", []string{"10"}, "/tmp", nil)
	if err != nil {
		t.Fatalf("Failed to create process: %v", err)
	}
	defer mgr.Kill("resize-test")

	err = proc.Resize(50, 120)
	if err != nil {
		t.Fatalf("Failed to resize PTY: %v", err)
	}
}

func TestDuplicateSession(t *testing.T) {
	mgr := NewManager()

	_, err := mgr.Create("dup-session", "sleep", []string{"10"}, "/tmp", nil)
	if err != nil {
		t.Fatalf("Failed to create process: %v", err)
	}
	defer mgr.Kill("dup-session")

	_, err = mgr.Create("dup-session", "sleep", []string{"10"}, "/tmp", nil)
	if err == nil {
		t.Error("Expected error when creating duplicate session")
	}
}

func TestKillNonExistent(t *testing.T) {
	mgr := NewManager()

	err := mgr.Kill("nonexistent")
	if err == nil {
		t.Error("Expected error when killing non-existent session")
	}
}

func TestDetectFromOutput(t *testing.T) {
	tests := []struct {
		name      string
		agentType AgentType
		output    []byte
		expected  Status
	}{
		{
			name:      "claude approval prompt",
			agentType: AgentClaudeCode,
			output:    []byte("Allow this action? [y/n]"),
			expected:  StatusWaiting,
		},
		{
			name:      "claude thinking",
			agentType: AgentClaudeCode,
			output:    []byte("Thinking about the problem..."),
			expected:  StatusThinking,
		},
		{
			name:      "codex approval",
			agentType: AgentCodex,
			output:    []byte("Please approve this action"),
			expected:  StatusWaiting,
		},
		{
			name:      "unknown output",
			agentType: AgentClaudeCode,
			output:    []byte("some random output"),
			expected:  StatusUnknown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := DetectFromOutput(tt.agentType, tt.output)
			if result != tt.expected {
				t.Errorf("Expected %s, got %s", tt.expected, result)
			}
		})
	}
}

func TestOutputDispatcher(t *testing.T) {
	d := NewOutputDispatcher()
	defer d.Stop()

	// Add an output channel
	outCh := d.AddOutputChannel(16)

	// Test broadcast to output channel
	d.Broadcast([]byte("test data"))

	select {
	case data := <-outCh:
		if string(data) != "test data" {
			t.Errorf("Expected 'test data', got '%s'", string(data))
		}
	case <-time.After(1 * time.Second):
		t.Error("Timeout waiting for output channel data")
	}
}

func TestOutputDispatcherMultipleChannels(t *testing.T) {
	d := NewOutputDispatcher()
	defer d.Stop()

	ch1 := d.AddOutputChannel(16)
	ch2 := d.AddOutputChannel(16)

	d.Broadcast([]byte("fan-out"))

	// Both channels should receive the data
	select {
	case data := <-ch1:
		if string(data) != "fan-out" {
			t.Errorf("ch1: Expected 'fan-out', got '%s'", string(data))
		}
	case <-time.After(1 * time.Second):
		t.Error("Timeout waiting for ch1")
	}

	select {
	case data := <-ch2:
		if string(data) != "fan-out" {
			t.Errorf("ch2: Expected 'fan-out', got '%s'", string(data))
		}
	case <-time.After(1 * time.Second):
		t.Error("Timeout waiting for ch2")
	}
}
