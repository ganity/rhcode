package task

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/user/rhcode/internal/core"
	runtimepkg "github.com/user/rhcode/internal/runtime"
	"github.com/user/rhcode/internal/session"
	"github.com/user/rhcode/internal/skill"
	"github.com/user/rhcode/internal/store"
)

// Executor executes queued tasks by creating sessions and consuming runtime events.
type Executor struct {
	store       store.Store
	sessMgr     *session.Manager
	skillEngine *skill.Engine
	mu          sync.Mutex
	running     map[string]struct{}
}

func NewExecutor(store store.Store, sessMgr *session.Manager, skillEngine *skill.Engine) *Executor {
	return &Executor{
		store:       store,
		sessMgr:     sessMgr,
		skillEngine: skillEngine,
		running:     make(map[string]struct{}),
	}
}

// Start launches a background worker that polls for pending tasks.
func (e *Executor) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				e.tick(ctx)
			}
		}
	}()
}

func (e *Executor) tick(ctx context.Context) {
	tasks, err := e.store.ListTasks("")
	if err != nil {
		log.Printf("[TaskExecutor] list tasks failed: %v", err)
		return
	}
	for _, t := range tasks {
		if t.Status != core.TaskPending {
			continue
		}
		e.mu.Lock()
		if _, ok := e.running[t.ID]; ok {
			e.mu.Unlock()
			continue
		}
		e.running[t.ID] = struct{}{}
		e.mu.Unlock()
		go e.runTask(ctx, t)
	}
}

func (e *Executor) runTask(ctx context.Context, task *core.Task) {
	defer func() {
		e.mu.Lock()
		delete(e.running, task.ID)
		e.mu.Unlock()
	}()

	now := time.Now().Unix()
	task.Status = core.TaskRunning
	task.UpdatedAt = now
	task.StartedAt = &now
	task.Error = ""
	task.Result = ""
	if err := e.store.SaveTask(task); err != nil {
		log.Printf("[TaskExecutor] save running task failed: %v", err)
		return
	}

	prompt, err := e.skillEngine.RenderTaskPrompt(task)
	if err != nil {
		e.failTask(task, err)
		return
	}

	workspacePath, err := e.resolveWorkspacePath(task)
	if err != nil {
		e.failTask(task, err)
		return
	}

	agentType := task.AgentType
	if agentType == "" {
		agentType = core.AgentCodex
	}

	sess, err := e.sessMgr.CreateSession(task.Title, agentType, workspacePath)
	if err != nil {
		e.failTask(task, err)
		return
	}
	task.SessionID = sess.ID
	task.UpdatedAt = time.Now().Unix()
	if err := e.store.SaveTask(task); err != nil {
		e.failTask(task, err)
		return
	}

	rtEvents, unsubscribe, err := e.sessMgr.SubscribeRuntimeEvents(sess.ID, 128)
	if err != nil {
		e.failTask(task, err)
		return
	}
	defer unsubscribe()

	if err := e.sessMgr.SendInput(sess.ID, prompt+"\n"); err != nil {
		e.failTask(task, err)
		return
	}

	var result string
	deadline := time.NewTimer(10 * time.Minute)
	defer deadline.Stop()
	statusTicker := time.NewTicker(2 * time.Second)
	defer statusTicker.Stop()
	var doneGrace <-chan time.Time

	for {
		select {
		case <-ctx.Done():
			e.failTask(task, fmt.Errorf("task executor stopped"))
			return
		case <-deadline.C:
			e.failTask(task, fmt.Errorf("task timed out"))
			return
		case <-statusTicker.C:
			sess, err := e.sessMgr.GetSession(sess.ID)
			if err == nil && sess != nil {
				switch sess.Status {
				case core.StatusIdle:
					e.completeTask(task, result)
					return
				case core.StatusError:
					e.failTask(task, fmt.Errorf("session ended in error"))
					return
				}
			}
		case evt, ok := <-rtEvents:
			if !ok {
				e.completeTask(task, result)
				return
			}
			switch evt.Type {
			case runtimepkg.EventAssistantText:
				if evt.Text != "" {
					if result != "" {
						result += "\n"
					}
					result += evt.Text
				}
			case runtimepkg.EventToolResult:
				if evt.ToolResult != "" {
					if result != "" {
						result += "\n"
					}
					result += fmt.Sprintf("[tool:%s] %s", evt.ToolName, evt.ToolResult)
				}
			case runtimepkg.EventSessionDone:
				if doneGrace == nil {
					doneGrace = time.After(1500 * time.Millisecond)
				}
			case runtimepkg.EventSessionError:
				if evt.Err != nil {
					e.failTask(task, evt.Err)
					return
				}
			}
		case <-doneGrace:
			e.completeTask(task, result)
			return
		}
	}
}

func (e *Executor) resolveWorkspacePath(task *core.Task) (string, error) {
	if task.WorkspaceID == "" {
		return "", fmt.Errorf("task %s missing workspace_id", task.ID)
	}
	workspace, err := e.store.GetWorkspace(task.WorkspaceID)
	if err != nil {
		return "", err
	}
	if workspace == nil {
		return "", fmt.Errorf("workspace %s not found", task.WorkspaceID)
	}
	return workspace.Path, nil
}

func (e *Executor) completeTask(task *core.Task, result string) {
	current, err := e.store.GetTask(task.ID)
	if err == nil && current != nil && current.Status == core.TaskCancelled {
		return
	}
	now := time.Now().Unix()
	task.Status = core.TaskCompleted
	task.Result = result
	task.UpdatedAt = now
	task.CompletedAt = &now
	_ = e.store.SaveTask(task)
}

func (e *Executor) failTask(task *core.Task, err error) {
	current, getErr := e.store.GetTask(task.ID)
	if getErr == nil && current != nil && current.Status == core.TaskCancelled {
		return
	}
	now := time.Now().Unix()
	task.Status = core.TaskFailed
	task.Error = err.Error()
	task.UpdatedAt = now
	task.CompletedAt = &now
	_ = e.store.SaveTask(task)
}
