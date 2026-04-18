package pty

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/creack/pty"
)

const (
	outputBufferSize = 8192
	readInterval     = 10 * time.Millisecond
)

// Process wraps a PTY-managed subprocess.
type Process struct {
	ID       string
	Pty      *os.File
	Cmd      *exec.Cmd
	StdoutCh chan []byte
	DoneCh   chan error
	done     bool
	closed   bool
	mu       sync.Mutex
}

// NewProcess creates a new PTY process for the given command.
func NewProcess(id string, cmd *exec.Cmd) (*Process, error) {
	ptmx, err := pty.Start(cmd)
	if err != nil {
		return nil, fmt.Errorf("failed to start PTY: %w", err)
	}

	p := &Process{
		ID:       id,
		Pty:      ptmx,
		Cmd:      cmd,
		StdoutCh: make(chan []byte, outputBufferSize),
		DoneCh:   make(chan error, 1),
	}

	go p.readOutput()
	go p.waitExit()

	return p, nil
}

// WriteInput writes data to the PTY's stdin (the master side).
func (p *Process) WriteInput(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.done {
		return fmt.Errorf("process %s is not running", p.ID)
	}

	_, err := p.Pty.Write(data)
	if err != nil {
		return fmt.Errorf("failed to write to PTY: %w", err)
	}
	return nil
}

// Resize changes the terminal dimensions.
func (p *Process) Resize(rows, cols uint16) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.done {
		return fmt.Errorf("process %s is not running", p.ID)
	}

	return pty.Setsize(p.Pty, &pty.Winsize{
		Rows: rows,
		Cols: cols,
	})
}

// IsAlive returns whether the process is still running.
func (p *Process) IsAlive() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.done
}

// Kill terminates the process.
func (p *Process) Kill() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.done {
		return nil
	}

	err := p.Cmd.Process.Kill()
	if err != nil {
		return fmt.Errorf("failed to kill process %s: %w", p.ID, err)
	}

	p.done = true
	return nil
}

// Close cleans up the PTY and process resources.
func (p *Process) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return
	}
	if !p.done {
		p.Cmd.Process.Kill()
		p.done = true
	}

	p.Pty.Close()
	p.closed = true
	close(p.StdoutCh)
}

// readOutput continuously reads from the PTY and sends output to StdoutCh.
func (p *Process) readOutput() {
	buf := make([]byte, 4096)
	for {
		n, err := p.Pty.Read(buf)
		if n > 0 {
			data := make([]byte, n)
			copy(data, buf[:n])
			p.mu.Lock()
			closed := p.closed
			p.mu.Unlock()
			if !closed {
				p.StdoutCh <- data
			}
		}
		if err != nil {
			if err != io.EOF {
				p.DoneCh <- fmt.Errorf("PTY read error: %w", err)
			}
			return
		}
	}
}

// waitExit waits for the process to exit and signals DoneCh.
func (p *Process) waitExit() {
	err := p.Cmd.Wait()

	p.mu.Lock()
	p.done = true
	p.mu.Unlock()

	select {
	case p.DoneCh <- err:
	default:
	}
}
