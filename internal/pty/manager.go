package pty

import (
	"fmt"
	"os"
	"os/exec"
	"sync"
)

// Manager manages a pool of PTY processes, keyed by session ID.
type Manager struct {
	mu        sync.RWMutex
	processes map[string]*Process
}

// NewManager creates a new PTY process manager.
func NewManager() *Manager {
	return &Manager{
		processes: make(map[string]*Process),
	}
}

// Create starts a new PTY process and registers it under the given session ID.
func (m *Manager) Create(sessionID string, cmdStr string, args []string, dir string, env []string) (*Process, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.processes[sessionID]; exists {
		return nil, fmt.Errorf("session %s already has a running process", sessionID)
	}

	cmd := exec.Command(cmdStr, args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	} else {
		cmd.Env = os.Environ()
	}
	cmd.Env = upsertEnv(cmd.Env, "TERM", "xterm-256color")

	proc, err := NewProcess(sessionID, cmd)
	if err != nil {
		return nil, fmt.Errorf("failed to create PTY process for session %s: %w", sessionID, err)
	}

	m.processes[sessionID] = proc

	// Clean up on process exit
	go func() {
		<-proc.DoneCh
		m.mu.Lock()
		delete(m.processes, sessionID)
		m.mu.Unlock()
	}()

	return proc, nil
}

func upsertEnv(env []string, key, value string) []string {
	prefix := key + "="
	for i, entry := range env {
		if len(entry) >= len(prefix) && entry[:len(prefix)] == prefix {
			env[i] = prefix + value
			return env
		}
	}
	return append(env, prefix+value)
}

// Get retrieves a PTY process by session ID.
func (m *Manager) Get(sessionID string) (*Process, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	proc, ok := m.processes[sessionID]
	return proc, ok
}

// Kill terminates and removes a PTY process by session ID.
func (m *Manager) Kill(sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	proc, ok := m.processes[sessionID]
	if !ok {
		return fmt.Errorf("no process found for session %s", sessionID)
	}

	proc.Kill()
	proc.Close()
	delete(m.processes, sessionID)

	return nil
}

// List returns all active session IDs.
func (m *Manager) List() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	ids := make([]string, 0, len(m.processes))
	for id := range m.processes {
		ids = append(ids, id)
	}
	return ids
}

// KillAll terminates and removes all managed PTY processes.
func (m *Manager) KillAll() {
	m.mu.Lock()
	defer m.mu.Unlock()

	for id, proc := range m.processes {
		proc.Kill()
		proc.Close()
		delete(m.processes, id)
	}
}

// Size returns the number of managed processes.
func (m *Manager) Size() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.processes)
}
