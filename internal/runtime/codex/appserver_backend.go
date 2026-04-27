package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/runtime"
)

type appServerBackend struct {
	workDir   string
	model     string
	sessionID string
	yoloMode  bool
	resumeID  string
	cfg       Config

	events chan runtime.Event

	ctx    context.Context
	cancel context.CancelFunc

	procMu  sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	writeMu sync.Mutex
	wg      sync.WaitGroup

	nextID atomic.Int64

	pendingMu sync.Mutex
	pending   map[int64]chan rpcResponseEnvelope

	approvalMu       sync.Mutex
	pendingApprovals map[string]appServerPendingApproval

	threadID atomic.Value
	alive    atomic.Bool

	stateMu     sync.Mutex
	currentTurn string

	statusMu sync.RWMutex
	status   core.SessionStatus

	usageMu      sync.RWMutex
	contextUsage map[string]any
	rateLimits   map[string]any

	closeOnce sync.Once
}

type appServerPendingApproval struct {
	RequestID string
	Method    string
	Params    map[string]any
	RPCID     any
}

type rpcResponseEnvelope struct {
	ID     any             `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type rpcNotificationEnvelope struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type appServerInitResponse struct {
	ProtocolVersion string `json:"protocolVersion"`
}

type appServerThreadResponse struct {
	Cwd    string `json:"cwd"`
	Model  string `json:"model"`
	Thread struct {
		ID string `json:"id"`
	} `json:"thread"`
}

type appServerTurnResponse struct {
	Turn struct {
		ID string `json:"id"`
	} `json:"turn"`
}

type appServerTurnNotification struct {
	ThreadID string `json:"threadId"`
	Turn     struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	} `json:"turn"`
}

type appServerItemNotification struct {
	ThreadID string         `json:"threadId"`
	TurnID   string         `json:"turnId"`
	Item     map[string]any `json:"item"`
}

type appServerErrorNotification struct {
	Message string `json:"message"`
}

type appServerGuardianReviewNotification struct {
	ReviewID string         `json:"reviewId"`
	ThreadID string         `json:"threadId"`
	TurnID   string         `json:"turnId"`
	Action   map[string]any `json:"action"`
	Review   map[string]any `json:"review"`
}

const appServerRequestTimeout = 120 * time.Second

func newAppServerBackend(workDir, model, sessionID string, yoloMode bool, cfg Config, resumeID ...string) *appServerBackend {
	resume := ""
	if len(resumeID) > 0 {
		resume = strings.TrimSpace(resumeID[0])
	}
	b := &appServerBackend{
		workDir:          workDir,
		model:            model,
		sessionID:        sessionID,
		yoloMode:         yoloMode,
		resumeID:         resume,
		cfg:              cfg,
		events:           make(chan runtime.Event, 64),
		status:           core.StatusStarting,
		pending:          make(map[int64]chan rpcResponseEnvelope),
		pendingApprovals: make(map[string]appServerPendingApproval),
	}
	b.alive.Store(true)
	if resume != "" {
		b.threadID.Store(resume)
	}
	return b
}

func (b *appServerBackend) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	b.ctx, b.cancel = context.WithCancel(ctx)
	if err := b.connect(); err != nil {
		b.setStatus(core.StatusError)
		b.alive.Store(false)
		return err
	}
	if err := b.initialize(); err != nil {
		_ = b.Close()
		b.setStatus(core.StatusError)
		return err
	}
	if err := b.ensureThread(); err != nil {
		_ = b.Close()
		b.setStatus(core.StatusError)
		return err
	}
	b.setStatus(core.StatusIdle)
	b.publish(runtime.EventSessionStarted, "")
	b.publish(runtime.EventSessionReady, "")
	return nil
}

func (b *appServerBackend) Send(prompt string) error {
	return b.SendWithAttachments(prompt, nil)
}

func (b *appServerBackend) SendWithAttachments(prompt string, attachments []core.Attachment) error {
	if !b.alive.Load() {
		return fmt.Errorf("codex app-server backend is closed")
	}

	materialized, err := runtime.MaterializeAttachments(b.workDir, b.sessionID, attachments)
	if err != nil {
		return err
	}
	imagePaths := make([]string, 0, len(materialized))
	for _, attachment := range materialized {
		if attachment.IsImage() {
			imagePaths = append(imagePaths, attachment.Path)
		}
	}
	prompt = runtime.AppendFileAttachmentContext(prompt, materialized)
	input := make([]map[string]any, 0, 1+len(imagePaths))
	input = append(input, map[string]any{
		"type": "text",
		"text": prompt,
	})
	for _, imagePath := range imagePaths {
		input = append(input, map[string]any{
			"type": "localImage",
			"path": imagePath,
		})
	}

	threadID := b.AgentSessionID()
	if threadID == "" {
		return fmt.Errorf("codex app-server thread id is empty")
	}
	params := map[string]any{
		"threadId": threadID,
		"input":    input,
	}
	if strings.TrimSpace(b.model) != "" {
		params["model"] = strings.TrimSpace(b.model)
	}
	if approval := b.approvalPolicy(); approval != "" {
		params["approvalPolicy"] = approval
	}
	if sandbox := b.sandboxPolicy(); sandbox != nil {
		params["sandboxPolicy"] = sandbox
	}

	var resp appServerTurnResponse
	if err := b.request("turn/start", params, &resp); err != nil {
		b.publishErr(runtime.EventSessionError, fmt.Errorf("codex app-server turn/start: %w", err))
		b.setStatus(core.StatusError)
		return err
	}
	if strings.TrimSpace(resp.Turn.ID) == "" {
		err := fmt.Errorf("codex app-server turn/start returned empty turn id")
		b.publishErr(runtime.EventSessionError, err)
		b.setStatus(core.StatusError)
		return err
	}
	b.stateMu.Lock()
	b.currentTurn = resp.Turn.ID
	b.stateMu.Unlock()
	b.setStatus(core.StatusWorking)
	return nil
}

func (b *appServerBackend) ResolvePermissionRequest(requestID string, approved bool) error {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return fmt.Errorf("missing permission request id")
	}

	b.approvalMu.Lock()
	pending, ok := b.pendingApprovals[requestID]
	if ok {
		delete(b.pendingApprovals, requestID)
	}
	b.approvalMu.Unlock()
	if !ok {
		return fmt.Errorf("permission request %s not found", requestID)
	}

	result, err := b.approvalResultForRequest(pending, approved)
	if err != nil {
		return err
	}
	if err := b.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      pending.RPCID,
		"result":  result,
	}); err != nil {
		return err
	}

	outcome := "denied"
	if approved {
		outcome = "approved"
	}
	b.emitPermissionResolved(requestID, outcome)
	return nil
}

func (b *appServerBackend) Close() error {
	b.closeOnce.Do(func() {
		b.alive.Store(false)
		b.setStatus(core.StatusStopped)
		if b.cancel != nil {
			b.cancel()
		}

		b.procMu.Lock()
		if b.stdin != nil {
			_ = b.stdin.Close()
			b.stdin = nil
		}
		if b.cmd != nil && b.cmd.Process != nil {
			_ = b.cmd.Process.Kill()
		}
		b.procMu.Unlock()

		done := make(chan struct{})
		go func() {
			b.wg.Wait()
			close(done)
		}()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}

		close(b.events)
	})
	return nil
}

func (b *appServerBackend) Interrupt() error {
	if !b.alive.Load() {
		return nil
	}
	threadID := b.AgentSessionID()
	b.stateMu.Lock()
	turnID := b.currentTurn
	b.stateMu.Unlock()
	if threadID == "" || turnID == "" {
		b.setStatus(core.StatusIdle)
		return nil
	}
	if err := b.request("turn/interrupt", map[string]any{
		"threadId": threadID,
		"turnId":   turnID,
	}, nil); err != nil {
		return err
	}
	b.stateMu.Lock()
	b.currentTurn = ""
	b.stateMu.Unlock()
	b.setStatus(core.StatusIdle)
	return nil
}

func (b *appServerBackend) Events() <-chan runtime.Event {
	return b.events
}

func (b *appServerBackend) SessionID() string {
	return b.sessionID
}

func (b *appServerBackend) AgentSessionID() string {
	if threadID, ok := b.threadID.Load().(string); ok {
		return strings.TrimSpace(threadID)
	}
	return ""
}

func (b *appServerBackend) CurrentStatus() core.SessionStatus {
	b.statusMu.RLock()
	defer b.statusMu.RUnlock()
	return b.status
}

func (b *appServerBackend) ContextUsage() map[string]any {
	b.usageMu.RLock()
	defer b.usageMu.RUnlock()
	return cloneAnyMap(b.contextUsage)
}

func (b *appServerBackend) RateLimits() map[string]any {
	b.usageMu.RLock()
	defer b.usageMu.RUnlock()
	return cloneAnyMap(b.rateLimits)
}

func (b *appServerBackend) connect() error {
	args := []string{"app-server"}
	listen := strings.TrimSpace(b.cfg.AppServerURL)
	if listen != "" {
		args = append(args, "--listen", listen)
	}
	cmd := exec.CommandContext(b.ctx, "codex", args...)
	cmd.Dir = b.workDir

	env := os.Environ()
	if strings.TrimSpace(b.cfg.CodexHome) != "" {
		env = append(env, "CODEX_HOME="+strings.TrimSpace(b.cfg.CodexHome))
	}
	cmd.Env = env

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("codex app-server stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("codex app-server stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("codex app-server stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("codex app-server start: %w", err)
	}

	b.procMu.Lock()
	b.cmd = cmd
	b.stdin = stdin
	b.procMu.Unlock()

	b.wg.Add(3)
	go b.readLoop(stdout)
	go b.stderrLoop(stderr)
	go b.waitLoop()
	return nil
}

func (b *appServerBackend) initialize() error {
	params := map[string]any{
		"clientInfo": map[string]any{
			"name":    "rhcode-codex-runtime",
			"title":   "rhcode Codex Runtime",
			"version": "0.1.0",
		},
		"capabilities": map[string]any{
			"experimentalApi": true,
			"optOutNotificationMethods": []string{
				"command/exec/outputDelta",
				"item/agentMessage/delta",
				"item/plan/delta",
				"item/fileChange/outputDelta",
				"item/reasoning/summaryTextDelta",
				"item/reasoning/textDelta",
			},
		},
	}

	var resp appServerInitResponse
	if err := b.request("initialize", params, &resp); err != nil {
		return fmt.Errorf("codex app-server initialize: %w", err)
	}
	if err := b.notify("initialized", nil); err != nil {
		return fmt.Errorf("codex app-server initialized notify: %w", err)
	}
	return nil
}

func (b *appServerBackend) ensureThread() error {
	params := map[string]any{
		"cwd":            b.workDir,
		"approvalPolicy": b.approvalPolicy(),
		"sandbox":        b.threadSandboxMode(),
	}
	if strings.TrimSpace(b.model) != "" {
		params["model"] = strings.TrimSpace(b.model)
	}

	var resp appServerThreadResponse
	resumeID := strings.TrimSpace(b.resumeID)
	if resumeID != "" {
		params["threadId"] = resumeID
		if err := b.request("thread/resume", params, &resp); err == nil {
			if strings.TrimSpace(resp.Thread.ID) == "" {
				return fmt.Errorf("codex app-server resume returned empty thread id")
			}
			b.applyThreadState(resp.Thread.ID, resp.Cwd, resp.Model)
			return nil
		}
	}
	delete(params, "threadId")
	if err := b.request("thread/start", params, &resp); err != nil {
		return fmt.Errorf("codex app-server thread/start: %w", err)
	}
	if strings.TrimSpace(resp.Thread.ID) == "" {
		return fmt.Errorf("codex app-server start returned empty thread id")
	}
	b.applyThreadState(resp.Thread.ID, resp.Cwd, resp.Model)
	return nil
}

func (b *appServerBackend) applyThreadState(threadID, cwd, model string) {
	threadID = strings.TrimSpace(threadID)
	if threadID != "" {
		b.threadID.Store(threadID)
	}
	if strings.TrimSpace(cwd) != "" {
		b.workDir = strings.TrimSpace(cwd)
	}
	if strings.TrimSpace(model) != "" {
		b.model = strings.TrimSpace(model)
	}
}

func (b *appServerBackend) approvalPolicy() string {
	if b.yoloMode {
		return "never"
	}
	return "on-request"
}

func (b *appServerBackend) threadSandboxMode() string {
	if b.yoloMode {
		return "danger-full-access"
	}
	return "workspace-write"
}

func (b *appServerBackend) sandboxPolicy() map[string]any {
	mode := b.threadSandboxMode()
	switch mode {
	case "danger-full-access":
		return map[string]any{
			"type": "dangerFullAccess",
		}
	case "workspace-write":
		return map[string]any{
			"type":           "workspaceWrite",
			"networkAccess":  false,
			"readOnlyAccess": map[string]any{"type": "fullAccess"},
			"writableRoots":  []string{},
		}
	default:
		return nil
	}
}

func (b *appServerBackend) readLoop(r io.Reader) {
	defer b.wg.Done()
	scanner := bufio.NewScanner(r)
	scanBuf := make([]byte, 0, 64*1024)
	const maxLineSize = 10 * 1024 * 1024
	scanner.Buffer(scanBuf, maxLineSize)

	for scanner.Scan() {
		select {
		case <-b.ctx.Done():
			return
		default:
		}

		data := scanner.Bytes()
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(data, &probe); err != nil {
			log.Printf("[CodexAppServer] invalid JSON session=%s err=%v", b.sessionID, err)
			continue
		}

		if _, ok := probe["id"]; ok {
			if _, hasMethod := probe["method"]; hasMethod {
				var req rpcNotificationEnvelope
				if err := json.Unmarshal(data, &req); err == nil {
					var raw map[string]any
					if err := json.Unmarshal(data, &raw); err == nil {
						if b.handleServerRequest(raw["id"], req.Method, req.Params) {
							continue
						}
					}
				}
			}
			var resp rpcResponseEnvelope
			if err := json.Unmarshal(data, &resp); err == nil {
				b.handleResponse(resp)
			}
			continue
		}

		var notif rpcNotificationEnvelope
		if err := json.Unmarshal(data, &notif); err != nil {
			log.Printf("[CodexAppServer] invalid notification session=%s err=%v", b.sessionID, err)
			continue
		}
		b.handleNotification(notif.Method, notif.Params)
	}

	err := scanner.Err()
	if err != nil && b.ctx.Err() == nil && !errors.Is(err, io.EOF) {
		b.publishErr(runtime.EventSessionError, fmt.Errorf("codex app-server read failed: %w", err))
		b.setStatus(core.StatusError)
		b.rejectPending(err)
		return
	}
	b.rejectPending(io.EOF)
}

func (b *appServerBackend) stderrLoop(r io.Reader) {
	defer b.wg.Done()
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		log.Printf("[CodexAppServer] stderr session=%s line=%s", b.sessionID, line)
	}
}

func (b *appServerBackend) waitLoop() {
	defer b.wg.Done()

	b.procMu.Lock()
	cmd := b.cmd
	b.procMu.Unlock()
	if cmd == nil {
		return
	}

	err := cmd.Wait()
	if b.ctx.Err() == nil && err != nil {
		b.publishErr(runtime.EventSessionError, fmt.Errorf("codex app-server exited: %w", err))
		b.setStatus(core.StatusError)
	}
	b.alive.Store(false)
	if err == nil {
		err = io.EOF
	}
	b.rejectPending(err)
}

func (b *appServerBackend) handleResponse(resp rpcResponseEnvelope) {
	id, ok := rpcIDToInt64(resp.ID)
	if !ok {
		return
	}

	b.pendingMu.Lock()
	ch := b.pending[id]
	delete(b.pending, id)
	b.pendingMu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- resp:
	default:
	}
}

func (b *appServerBackend) handleNotification(method string, paramsRaw json.RawMessage) {
	switch method {
	case "turn/started":
		var notif appServerTurnNotification
		if err := json.Unmarshal(paramsRaw, &notif); err == nil {
			if strings.TrimSpace(notif.ThreadID) != "" {
				b.threadID.Store(strings.TrimSpace(notif.ThreadID))
			}
			b.stateMu.Lock()
			b.currentTurn = strings.TrimSpace(notif.Turn.ID)
			b.stateMu.Unlock()
			b.setStatus(core.StatusWorking)
		}
	case "item/started":
		var notif appServerItemNotification
		if err := json.Unmarshal(paramsRaw, &notif); err == nil {
			b.handleItemStarted(notif.Item)
		}
	case "item/completed":
		var notif appServerItemNotification
		if err := json.Unmarshal(paramsRaw, &notif); err == nil {
			b.handleItemCompleted(notif.Item)
		}
	case "turn/completed":
		var notif appServerTurnNotification
		if err := json.Unmarshal(paramsRaw, &notif); err == nil {
			b.stateMu.Lock()
			b.currentTurn = ""
			b.stateMu.Unlock()
			if strings.EqualFold(strings.TrimSpace(notif.Turn.Status), "failed") {
				msg := "turn failed"
				if notif.Turn.Error != nil && strings.TrimSpace(notif.Turn.Error.Message) != "" {
					msg = strings.TrimSpace(notif.Turn.Error.Message)
				}
				b.publishErr(runtime.EventSessionError, fmt.Errorf("%s", msg))
				b.setStatus(core.StatusError)
				return
			}
			b.publish(runtime.EventSessionDone, "")
			b.setStatus(core.StatusIdle)
		}
	case "thread/tokenUsage/updated":
		var notif map[string]any
		if err := json.Unmarshal(paramsRaw, &notif); err == nil {
			b.handleThreadTokenUsageUpdated(notif)
		}
	case "account/rateLimits/updated":
		var notif map[string]any
		if err := json.Unmarshal(paramsRaw, &notif); err == nil {
			b.handleRateLimitsUpdated(notif)
		}
	case "item/autoApprovalReview/started":
		var notif appServerGuardianReviewNotification
		if err := json.Unmarshal(paramsRaw, &notif); err == nil {
			b.handleGuardianApprovalReview("started", notif)
		}
	case "item/autoApprovalReview/completed":
		var notif appServerGuardianReviewNotification
		if err := json.Unmarshal(paramsRaw, &notif); err == nil {
			b.handleGuardianApprovalReview("completed", notif)
		}
	case "error":
		var notif appServerErrorNotification
		if err := json.Unmarshal(paramsRaw, &notif); err == nil && strings.TrimSpace(notif.Message) != "" {
			b.publishErr(runtime.EventSessionError, fmt.Errorf("%s", strings.TrimSpace(notif.Message)))
			b.setStatus(core.StatusError)
		}
	}
}

func (b *appServerBackend) handleServerRequest(id any, method string, paramsRaw json.RawMessage) bool {
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval":
		var params map[string]any
		if err := json.Unmarshal(paramsRaw, &params); err != nil {
			_ = b.writeJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result":  map[string]any{"decision": "decline"},
			})
			return true
		}
		requestID := b.buildApprovalRequestID(method, params)
		b.approvalMu.Lock()
		b.pendingApprovals[requestID] = appServerPendingApproval{
			RequestID: requestID,
			Method:    method,
			Params:    params,
			RPCID:     id,
		}
		b.approvalMu.Unlock()
		b.emitPermissionRequest(requestID, method, params)
		return true
	default:
		return false
	}
}

func (b *appServerBackend) handleItemStarted(item map[string]any) {
	itemType, _ := item["type"].(string)
	switch itemType {
	case "commandExecution":
		command, _ := item["command"].(string)
		b.publishToolUse("Bash", command)
	case "mcpToolCall":
		server, _ := item["server"].(string)
		tool, _ := item["tool"].(string)
		name := strings.Trim(strings.Join([]string{server, tool}, ":"), ":")
		b.publishToolUse("MCP", strings.TrimSpace(name+"\n"+appServerJSON(item["arguments"])))
	case "webSearch":
		query, _ := item["query"].(string)
		b.publishToolUse("WebSearch", query)
	case "dynamicToolCall":
		tool, _ := item["tool"].(string)
		b.publishToolUse(tool, appServerJSON(item["arguments"]))
	case "fileChange":
		b.publishToolUse("file_change", summarizeFileChanges(item))
	}
}

func (b *appServerBackend) handleItemCompleted(item map[string]any) {
	itemType, _ := item["type"].(string)
	switch itemType {
	case "reasoning":
		if text := appServerReasoningText(item); text != "" {
			b.publish(runtime.EventAssistantThinking, text)
		}
	case "agentMessage":
		if text, _ := item["text"].(string); strings.TrimSpace(text) != "" {
			b.publish(runtime.EventAssistantText, strings.TrimSpace(text))
		}
	case "commandExecution":
		status, _ := item["status"].(string)
		output, _ := item["aggregatedOutput"].(string)
		var codePtr *int
		if exitCode, ok := toInt(item["exitCode"]); ok {
			code := exitCode
			codePtr = &code
		}
		success := appServerToolSuccess(status, codePtr)
		command, _ := item["command"].(string)
		_ = command
		b.publishToolResult("Bash", strings.TrimSpace(output), strings.TrimSpace(status), codePtr, &success)
	case "mcpToolCall":
		tool, _ := item["tool"].(string)
		status, _ := item["status"].(string)
		result := appServerJSON(item["result"])
		if strings.TrimSpace(result) == "" {
			result = appServerJSON(item["error"])
		}
		success := appServerToolSuccess(status, nil)
		b.publishToolResult(tool, strings.TrimSpace(result), strings.TrimSpace(status), nil, &success)
	case "webSearch":
		query, _ := item["query"].(string)
		b.publishToolResult("WebSearch", strings.TrimSpace(query), "completed", nil, nil)
	case "dynamicToolCall":
		tool, _ := item["tool"].(string)
		status, _ := item["status"].(string)
		result := appServerDynamicToolText(item["contentItems"])
		success := appServerToolSuccess(status, nil)
		b.publishToolResult(tool, strings.TrimSpace(result), strings.TrimSpace(status), nil, &success)
	case "fileChange":
		status, _ := item["status"].(string)
		summary := summarizeFileChanges(item)
		success := appServerToolSuccess(status, nil)
		b.publishToolResult("file_change", summary, strings.TrimSpace(status), nil, &success)
	}
}

func (b *appServerBackend) buildApprovalRequestID(method string, params map[string]any) string {
	switch method {
	case "item/commandExecution/requestApproval":
		if approvalID := stringValueFromMap(params, "approvalId"); approvalID != "" {
			return approvalID
		}
	case "item/fileChange/requestApproval":
		if itemID := stringValueFromMap(params, "itemId"); itemID != "" {
			return "filechange:" + itemID
		}
	case "item/permissions/requestApproval":
		if itemID := stringValueFromMap(params, "itemId"); itemID != "" {
			return "permissions:" + itemID
		}
	}
	if turnID := stringValueFromMap(params, "turnId"); turnID != "" {
		if itemID := stringValueFromMap(params, "itemId"); itemID != "" {
			return method + ":" + turnID + ":" + itemID
		}
		return method + ":" + turnID
	}
	return method + ":" + fmt.Sprintf("%d", time.Now().UnixNano())
}

func (b *appServerBackend) emitPermissionRequest(requestID, method string, params map[string]any) {
	evt := runtime.Event{
		SessionID:      b.sessionID,
		Type:           runtime.EventPermissionRequest,
		Timestamp:      time.Now(),
		PermissionID:   requestID,
		PermissionText: b.describeApprovalRequest(method, params),
		Metadata: map[string]any{
			"method": method,
			"params": params,
		},
	}
	switch method {
	case "item/commandExecution/requestApproval":
		evt.ToolName = "Bash"
		evt.ToolInput = stringValueFromMap(params, "command")
	case "item/fileChange/requestApproval":
		evt.ToolName = "file_change"
		evt.ToolInput = stringValueFromMap(params, "reason")
	case "item/permissions/requestApproval":
		evt.ToolName = "permissions"
		evt.ToolInput = appServerJSON(params["permissions"])
	}
	select {
	case b.events <- evt:
	default:
	}
}

func (b *appServerBackend) emitPermissionResolved(requestID, outcome string) {
	evt := runtime.Event{
		SessionID:      b.sessionID,
		Type:           runtime.EventPermissionResolved,
		Timestamp:      time.Now(),
		PermissionID:   requestID,
		PermissionText: outcome,
	}
	select {
	case b.events <- evt:
	default:
	}
}

func (b *appServerBackend) describeApprovalRequest(method string, params map[string]any) string {
	switch method {
	case "item/commandExecution/requestApproval":
		command := stringValueFromMap(params, "command")
		reason := stringValueFromMap(params, "reason")
		switch {
		case command != "" && reason != "":
			return reason + "\n\n" + command
		case command != "":
			return command
		case reason != "":
			return reason
		}
	case "item/fileChange/requestApproval":
		if reason := stringValueFromMap(params, "reason"); reason != "" {
			return reason
		}
	case "item/permissions/requestApproval":
		if reason := stringValueFromMap(params, "reason"); reason != "" {
			return reason
		}
		if permissions := appServerJSON(params["permissions"]); permissions != "" {
			return permissions
		}
	}
	return method
}

func (b *appServerBackend) approvalResultForRequest(pending appServerPendingApproval, approved bool) (map[string]any, error) {
	switch pending.Method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		decision := "decline"
		if approved {
			decision = "accept"
		}
		return map[string]any{"decision": decision}, nil
	case "item/permissions/requestApproval":
		if !approved {
			return map[string]any{
				"permissions": map[string]any{},
				"scope":       "turn",
			}, nil
		}
		permissions, ok := pending.Params["permissions"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("permissions request missing permissions payload")
		}
		return map[string]any{
			"permissions": permissions,
			"scope":       "turn",
		}, nil
	default:
		return nil, fmt.Errorf("unsupported approval request method: %s", pending.Method)
	}
}

func (b *appServerBackend) request(method string, params any, out any) error {
	id := b.nextID.Add(1)
	ch := make(chan rpcResponseEnvelope, 1)

	b.pendingMu.Lock()
	if b.pending == nil {
		b.pending = make(map[int64]chan rpcResponseEnvelope)
	}
	b.pending[id] = ch
	b.pendingMu.Unlock()

	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}
	if err := b.writeJSON(payload); err != nil {
		b.pendingMu.Lock()
		delete(b.pending, id)
		b.pendingMu.Unlock()
		return err
	}

	select {
	case resp := <-ch:
		if resp.Error != nil {
			return fmt.Errorf("%s", strings.TrimSpace(resp.Error.Message))
		}
		if out != nil {
			if err := json.Unmarshal(resp.Result, out); err != nil {
				return fmt.Errorf("decode %s response: %w", method, err)
			}
		}
		return nil
	case <-b.ctx.Done():
		return b.ctx.Err()
	case <-time.After(appServerRequestTimeout):
		b.pendingMu.Lock()
		delete(b.pending, id)
		b.pendingMu.Unlock()
		return fmt.Errorf("%s timed out", method)
	}
}

func (b *appServerBackend) notify(method string, params any) error {
	payload := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	}
	if params != nil {
		payload["params"] = params
	}
	return b.writeJSON(payload)
}

func (b *appServerBackend) writeJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("codex app-server encode: %w", err)
	}

	b.procMu.Lock()
	stdin := b.stdin
	b.procMu.Unlock()
	if stdin == nil {
		return fmt.Errorf("codex app-server connection is closed")
	}

	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	if _, err := stdin.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("codex app-server write: %w", err)
	}
	return nil
}

func (b *appServerBackend) rejectPending(err error) {
	b.pendingMu.Lock()
	defer b.pendingMu.Unlock()
	for id, ch := range b.pending {
		delete(b.pending, id)
		msg := "connection closed"
		if err != nil {
			msg = err.Error()
		}
		select {
		case ch <- rpcResponseEnvelope{Error: &rpcError{Message: msg}}:
		default:
		}
	}
}

func (b *appServerBackend) setStatus(status core.SessionStatus) {
	b.statusMu.Lock()
	defer b.statusMu.Unlock()
	b.status = status
}

func (b *appServerBackend) publish(eventType runtime.EventType, text string) {
	evt := runtime.Event{
		SessionID: b.sessionID,
		Type:      eventType,
		Text:      text,
		Timestamp: time.Now(),
	}
	select {
	case b.events <- evt:
	default:
	}
}

func (b *appServerBackend) publishErr(eventType runtime.EventType, err error) {
	evt := runtime.Event{
		SessionID: b.sessionID,
		Type:      eventType,
		Err:       err,
		Timestamp: time.Now(),
	}
	select {
	case b.events <- evt:
	default:
	}
}

func (b *appServerBackend) publishToolUse(name, input string) {
	evt := runtime.Event{
		SessionID: b.sessionID,
		Type:      runtime.EventToolUse,
		ToolName:  name,
		ToolInput: input,
		Timestamp: time.Now(),
	}
	b.attachUsageMetadata(&evt)
	select {
	case b.events <- evt:
	default:
	}
}

func (b *appServerBackend) publishToolResult(name, result, status string, exitCode *int, success *bool) {
	evt := runtime.Event{
		SessionID:    b.sessionID,
		Type:         runtime.EventToolResult,
		ToolName:     name,
		ToolResult:   result,
		ToolStatus:   status,
		ToolExitCode: exitCode,
		ToolSuccess:  success,
		Timestamp:    time.Now(),
	}
	b.attachUsageMetadata(&evt)
	select {
	case b.events <- evt:
	default:
	}
}

func (b *appServerBackend) handleThreadTokenUsageUpdated(notif map[string]any) {
	tokenUsage, ok := notif["tokenUsage"].(map[string]any)
	if !ok {
		return
	}
	contextUsage := map[string]any{
		"thread_id":            stringValueFromMap(notif, "threadId"),
		"turn_id":              stringValueFromMap(notif, "turnId"),
		"model_context_window": tokenUsage["modelContextWindow"],
		"last":                 tokenUsage["last"],
		"total":                tokenUsage["total"],
	}
	b.usageMu.Lock()
	b.contextUsage = contextUsage
	b.usageMu.Unlock()
}

func (b *appServerBackend) handleRateLimitsUpdated(notif map[string]any) {
	rateLimits := map[string]any{
		"rate_limits":             notif["rateLimits"],
		"rate_limits_by_limit_id": notif["rateLimitsByLimitId"],
	}
	b.usageMu.Lock()
	b.rateLimits = rateLimits
	b.usageMu.Unlock()
}

func (b *appServerBackend) handleGuardianApprovalReview(stage string, notif appServerGuardianReviewNotification) {
	text := "auto approval review"
	if stage == "started" {
		text = "auto approval review started"
	} else if status := stringValueFromMap(notif.Review, "status"); status != "" {
		text = "auto approval review " + status
	}
	evt := runtime.Event{
		SessionID: b.sessionID,
		Type:      runtime.EventAssistantThinking,
		Timestamp: time.Now(),
		Text:      text,
		Metadata: map[string]any{
			"auto_approval_review": map[string]any{
				"stage":     stage,
				"review_id": notif.ReviewID,
				"thread_id": notif.ThreadID,
				"turn_id":   notif.TurnID,
				"action":    notif.Action,
				"review":    notif.Review,
			},
		},
	}
	select {
	case b.events <- evt:
	default:
	}
}

func (b *appServerBackend) attachUsageMetadata(evt *runtime.Event) {
	b.usageMu.RLock()
	defer b.usageMu.RUnlock()
	if len(b.contextUsage) == 0 {
		return
	}
	if evt.Metadata == nil {
		evt.Metadata = make(map[string]any)
	}
	evt.Metadata["context_usage"] = b.contextUsage
}

func rpcIDToInt64(raw any) (int64, bool) {
	switch v := raw.(type) {
	case float64:
		return int64(v), true
	case int64:
		return v, true
	case int:
		return int64(v), true
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	default:
		return 0, false
	}
}

func stringValueFromMap(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if raw, ok := m[key]; ok {
		switch v := raw.(type) {
		case string:
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func appServerReasoningText(item map[string]any) string {
	if text := extractStringArray(item["summary"]); text != "" {
		return text
	}
	return extractStringArray(item["content"])
}

func extractStringArray(raw any) string {
	items, ok := raw.([]any)
	if !ok {
		return ""
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
			parts = append(parts, strings.TrimSpace(text))
		}
	}
	return strings.Join(parts, "\n")
}

func appServerDynamicToolText(raw any) string {
	items, ok := raw.([]any)
	if !ok {
		return appServerJSON(raw)
	}
	parts := make([]string, 0, len(items))
	for _, entry := range items {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if text, _ := m["text"].(string); strings.TrimSpace(text) != "" {
			parts = append(parts, strings.TrimSpace(text))
		}
	}
	if len(parts) == 0 {
		return appServerJSON(raw)
	}
	return strings.Join(parts, "\n")
}

func appServerToolSuccess(status string, exitCode *int) bool {
	s := strings.ToLower(strings.TrimSpace(status))
	if exitCode != nil {
		return *exitCode == 0
	}
	return s == "completed" || s == "success" || s == "succeeded" || s == "ok" || s == ""
}

func appServerJSON(v any) string {
	if v == nil {
		return ""
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		data, err = json.Marshal(v)
		if err != nil {
			return ""
		}
	}
	return strings.TrimSpace(string(data))
}

func toInt(raw any) (int, bool) {
	switch v := raw.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case json.Number:
		n, err := v.Int64()
		return int(n), err == nil
	default:
		return 0, false
	}
}

func codexImageExt(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	default:
		return ".img"
	}
}

func stageAppServerImage(workDir string, attachment runtime.MaterializedAttachment, index int) string {
	if strings.TrimSpace(attachment.Path) != "" {
		return attachment.Path
	}
	imgDir := filepath.Join(workDir, ".rhcode", "attachments")
	_ = os.MkdirAll(imgDir, 0o755)
	name := attachment.SafeName(index + 1)
	if filepath.Ext(name) == "" {
		name += codexImageExt(attachment.MIMEType)
	}
	return filepath.Join(imgDir, name)
}
