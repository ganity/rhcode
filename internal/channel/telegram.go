package channel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/user/rhcode/internal/approval"
	"github.com/user/rhcode/internal/core"
	runtimepkg "github.com/user/rhcode/internal/runtime"
	"github.com/user/rhcode/internal/session"
)

const telegramAPIBase = "https://api.telegram.org/bot"

// TelegramConfig holds Telegram bot configuration.
type TelegramConfig struct {
	Token      string
	AllowedIDs []int64
	SessMgr    *session.Manager
	Broker     *approval.Broker
	HookMgr    interface {
		SetSessionMode(sessionID string, mode string)
	}
	PushCh <-chan approval.PushEvent
}

// pendingMessage represents a buffered message during disconnection.
type pendingMessage struct {
	userID int64
	chatID int64
	text   string
}

// TelegramBot implements a Telegram bot for IM interaction.
type TelegramBot struct {
	config      TelegramConfig
	client      *http.Client
	mu          sync.RWMutex
	userSess    map[int64]string // user ID -> active session ID
	offset      int              // polling offset for getUpdates
	connected   bool             // whether polling is active
	pendingMu   sync.Mutex
	pendingMsgs []pendingMessage // buffered messages during disconnection
	obsMu       sync.Mutex
	observed    map[string]context.CancelFunc
	awaitingMu  sync.Mutex
	awaitingMap map[string]time.Time
}

// NewTelegramBot creates a new Telegram bot.
func NewTelegramBot(cfg TelegramConfig) *TelegramBot {
	return &TelegramBot{
		config:      cfg,
		client:      &http.Client{Timeout: 30 * time.Second},
		userSess:    make(map[int64]string),
		observed:    make(map[string]context.CancelFunc),
		awaitingMap: make(map[string]time.Time),
	}
}

// Start begins the Telegram bot long-polling loop.
func (b *TelegramBot) Start() error {
	if b.config.Token == "" {
		return fmt.Errorf("telegram bot token not configured")
	}

	// Verify bot token by calling getMe
	var me struct {
		OK     bool `json:"ok"`
		Result struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
		} `json:"result"`
	}
	if err := b.callAPI("getMe", nil, &me); err != nil {
		return fmt.Errorf("telegram bot token invalid: %w", err)
	}
	if !me.OK {
		return fmt.Errorf("telegram bot token invalid: getMe returned not ok")
	}

	log.Printf("Telegram bot @%s starting...", me.Result.Username)

	// Start approval push listener
	go b.listenPushEvents()

	// Start long-polling for updates
	go b.pollUpdates()

	return nil
}

// pollUpdates runs the long-polling loop to receive Telegram updates.
// Uses exponential backoff on errors: starts at 2s, doubles each failure, max 60s.
// Resets to 2s on successful response.
func (b *TelegramBot) pollUpdates() {
	backoff := 2 * time.Second
	maxBackoff := 60 * time.Second

	for {
		params := map[string]interface{}{
			"offset":  b.offset,
			"timeout": 30, // long polling timeout in seconds
		}

		var resp struct {
			OK     bool `json:"ok"`
			Result []struct {
				UpdateID int64 `json:"update_id"`
				Message  *struct {
					MessageID int64 `json:"message_id"`
					From      struct {
						ID       int64  `json:"id"`
						Username string `json:"username"`
					} `json:"from"`
					Chat struct {
						ID int64 `json:"id"`
					} `json:"chat"`
					Text string `json:"text"`
				} `json:"message"`
				CallbackQuery *struct {
					ID   string `json:"id"`
					From struct {
						ID       int64  `json:"id"`
						Username string `json:"username"`
					} `json:"from"`
					Data    string `json:"data"`
					Message *struct {
						Chat struct {
							ID int64 `json:"id"`
						} `json:"chat"`
						MessageID int64 `json:"message_id"`
					} `json:"message"`
				} `json:"callback_query"`
			} `json:"result"`
		}

		if err := b.callAPI("getUpdates", params, &resp); err != nil {
			log.Printf("[Telegram] getUpdates error: %v (retrying in %v)", err, backoff)
			b.pendingMu.Lock()
			b.connected = false
			b.pendingMu.Unlock()
			time.Sleep(backoff)
			backoff = backoff * 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
			continue
		}

		if !resp.OK {
			log.Printf("[Telegram] getUpdates returned not ok (retrying in %v)", backoff)
			b.pendingMu.Lock()
			b.connected = false
			b.pendingMu.Unlock()
			time.Sleep(backoff)
			backoff = backoff * 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
			continue
		}

		// Success — reset backoff and mark connected
		backoff = 2 * time.Second
		b.pendingMu.Lock()
		wasDisconnected := !b.connected
		b.connected = true
		// Flush any buffered messages from disconnection
		buffered := b.pendingMsgs
		b.pendingMsgs = nil
		b.pendingMu.Unlock()

		if wasDisconnected && len(buffered) > 0 {
			log.Printf("[Telegram] Reconnected — flushing %d buffered messages", len(buffered))
			go func(msgs []pendingMessage) {
				for _, msg := range msgs {
					reply := b.handleCommandText(msg.userID, msg.text)
					if reply != "" {
						b.sendText(msg.chatID, reply)
					}
					time.Sleep(100 * time.Millisecond) // rate limit
				}
			}(buffered)
		}

		for _, update := range resp.Result {
			b.offset = int(update.UpdateID) + 1

			if update.Message != nil && update.Message.Text != "" {
				b.handleMessage(update.Message.From.ID, update.Message.Chat.ID, update.Message.Text)
			}

			if update.CallbackQuery != nil {
				b.handleCallbackQuery(update.CallbackQuery)
			}
		}
	}
}

// HandleCommand processes a Telegram message as a command.
// This is exported for external callers (e.g., web API, testing) that
// don't use the built-in polling mechanism.
func (b *TelegramBot) HandleCommand(userID int64, text string) string {
	return b.handleCommandText(userID, text)
}

// HandleCallback processes a Telegram inline keyboard callback.
// This is exported for external callers (e.g., web API, testing).
func (b *TelegramBot) HandleCallback(userID int64, data string) string {
	return b.handleCallbackData(userID, data)
}

// handleCommandText is the internal implementation for command handling.
// It returns the reply text (empty string means no reply).
func (b *TelegramBot) handleCommandText(userID int64, text string) string {
	if !b.isAllowed(userID) {
		return "Access denied. Your Telegram ID is not authorized."
	}

	parts := strings.Fields(text)
	if len(parts) == 0 {
		return b.helpText()
	}

	cmd := parts[0]
	args := parts[1:]

	// Handle commands
	switch cmd {
	case "/new":
		return b.handleNew(userID, args)
	case "/list":
		return b.handleList(userID)
	case "/switch":
		return b.handleSwitch(userID, args)
	case "/stop":
		return b.handleStop(userID)
	case "/pause":
		return b.handlePause(userID)
	case "/resume":
		return b.handleResume(userID)
	case "/dir":
		return b.handleDir(userID)
	case "/mode":
		return b.handleMode(userID, args)
	case "/review":
		return b.handleReview(userID, args)
	case "/help":
		return b.helpText()
	default:
		// If user has an active session, forward as input
		if sessID := b.getActiveSession(userID); sessID != "" {
			b.markAwaitingOutput(sessID)
			b.ensureObserved(sessID)
			err := b.config.SessMgr.SendInput(sessID, text+"\n")
			if err != nil {
				return fmt.Sprintf("Error: %v", err)
			}
			b.ensureObserved(sessID)
			return "Sent to session, processing..."
		}
		return "Unknown command. Use /help to see available commands."
	}
}

// handleMessage processes an incoming Telegram message.
// If the bot is disconnected (polling errors), the message is buffered
// and will be processed on reconnection.
func (b *TelegramBot) handleMessage(userID int64, chatID int64, text string) {
	b.pendingMu.Lock()
	if !b.connected {
		// Buffer message during disconnection
		if len(b.pendingMsgs) < 100 { // max buffer size
			b.pendingMsgs = append(b.pendingMsgs, pendingMessage{
				userID: userID,
				chatID: chatID,
				text:   text,
			})
			log.Printf("[Telegram] Buffered message from %d during disconnection (buffer: %d)", userID, len(b.pendingMsgs))
		}
		b.pendingMu.Unlock()
		return
	}
	b.pendingMu.Unlock()

	reply := b.handleCommandText(userID, text)
	if reply != "" {
		b.sendText(chatID, reply)
	}
}

func (b *TelegramBot) markAwaitingOutput(sessionID string) {
	b.awaitingMu.Lock()
	defer b.awaitingMu.Unlock()
	b.awaitingMap[sessionID] = time.Now().Add(30 * time.Second)
}

func (b *TelegramBot) shouldAwaitOutput(sessionID string) bool {
	b.awaitingMu.Lock()
	defer b.awaitingMu.Unlock()
	until, ok := b.awaitingMap[sessionID]
	if !ok {
		return false
	}
	if time.Now().After(until) {
		delete(b.awaitingMap, sessionID)
		return false
	}
	return true
}

func (b *TelegramBot) clearAwaitingOutput(sessionID string) {
	b.awaitingMu.Lock()
	defer b.awaitingMu.Unlock()
	delete(b.awaitingMap, sessionID)
}

func (b *TelegramBot) ensureObserved(sessionID string) {
	b.obsMu.Lock()
	defer b.obsMu.Unlock()
	if _, ok := b.observed[sessionID]; ok {
		return
	}
	ch, unsubscribe, err := b.config.SessMgr.SubscribeRuntimeEvents(sessionID, 128)
	if err != nil {
		log.Printf("[Telegram] observe subscribe failed session=%s err=%v", sessionID, err)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.observed[sessionID] = func() {
		cancel()
		unsubscribe()
	}
	go b.observeRuntime(ctx, sessionID, ch)
}

func (b *TelegramBot) observeRuntime(ctx context.Context, sessionID string, events <-chan runtimepkg.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case evt, ok := <-events:
			if !ok {
				b.clearAwaitingOutput(sessionID)
				return
			}
			if !b.shouldAwaitOutput(sessionID) {
				continue
			}
			msg := renderRuntimeEventForTelegram(evt)
			if msg == "" {
				continue
			}
			b.sendOutputToSessionUsers(sessionID, msg)
			if evt.Type == runtimepkg.EventSessionDone || evt.Type == runtimepkg.EventSessionError {
				b.clearAwaitingOutput(sessionID)
			}
		}
	}
}

func (b *TelegramBot) sendOutputToSessionUsers(sessionID string, output string) {
	if len(output) > 1500 {
		output = output[:1500] + "\n... (output truncated)"
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for userID, activeSessionID := range b.userSess {
		if activeSessionID == sessionID {
			b.sendText(userID, output)
		}
	}
}

func renderRuntimeEventForTelegram(evt runtimepkg.Event) string {
	switch evt.Type {
	case runtimepkg.EventAssistantText:
		return evt.Text
	case runtimepkg.EventAssistantThinking:
		return "💭 Thinking..."
	case runtimepkg.EventToolUse:
		name := evt.ToolName
		if name == "" {
			name = "tool"
		}
		if evt.ToolInput == "" {
			return fmt.Sprintf("🔧 %s", name)
		}
		input := strings.TrimSpace(evt.ToolInput)
		firstLine := input
		if idx := strings.Index(input, "\n"); idx >= 0 {
			firstLine = input[:idx]
		}
		if len([]rune(firstLine)) > 80 {
			firstLine = string([]rune(firstLine)[:77]) + "..."
		}
		return fmt.Sprintf("🔧 %s: %s", name, firstLine)
	case runtimepkg.EventToolResult:
		name := evt.ToolName
		if name == "" {
			name = "tool"
		}
		result := strings.TrimSpace(evt.ToolResult)
		runeCount := len([]rune(result))
		if runeCount == 0 {
			return fmt.Sprintf("🧾 %s: done", name)
		}
		if runeCount <= 200 {
			return fmt.Sprintf("🧾 %s: %s", name, result)
		}
		lines := strings.SplitN(result, "\n", 3)
		preview := lines[0]
		if len(lines) > 1 && len([]rune(preview))+len([]rune(lines[1])) < 120 {
			preview += "\n" + lines[1]
		}
		if len([]rune(preview)) > 120 {
			preview = string([]rune(preview)[:117]) + "..."
		}
		return fmt.Sprintf("🧾 %s:\n%s\n... (%d chars total)", name, preview, runeCount)
	case runtimepkg.EventSessionError:
		if evt.Err != nil {
			return "❌ Error: " + evt.Err.Error()
		}
		return "❌ Session error."
	default:
		return ""
	}
}

// handleCallbackData is the internal implementation for callback handling.
func (b *TelegramBot) handleCallbackData(userID int64, data string) string {
	if !b.isAllowed(userID) {
		return "Access denied."
	}

	// Data format: "approve:appr-id" or "reject:appr-id"
	parts := strings.SplitN(data, ":", 2)
	if len(parts) != 2 {
		return "Invalid callback data."
	}

	action, apprID := parts[0], parts[1]

	switch action {
	case "approve":
		req, err := b.config.Broker.ResolveApproval(apprID, true, "telegram")
		if err != nil {
			return fmt.Sprintf("Error: %v", err)
		}
		return fmt.Sprintf("Approved: %s (%s)", req.Tool, req.Description)
	case "reject":
		req, err := b.config.Broker.ResolveApproval(apprID, false, "telegram")
		if err != nil {
			return fmt.Sprintf("Error: %v", err)
		}
		return fmt.Sprintf("Rejected: %s (%s)", req.Tool, req.Description)
	default:
		return "Unknown action."
	}
}

// handleCallbackQuery processes a Telegram inline keyboard callback from the polling loop.
func (b *TelegramBot) handleCallbackQuery(cb *struct {
	ID   string `json:"id"`
	From struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	} `json:"from"`
	Data    string `json:"data"`
	Message *struct {
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
		MessageID int64 `json:"message_id"`
	} `json:"message"`
}) {
	resultText := b.handleCallbackData(cb.From.ID, cb.Data)
	b.answerCallback(cb.ID, resultText)

	// Also update the message with the result
	if cb.Message != nil {
		b.sendText(cb.Message.Chat.ID, resultText)
	}
}

// SendOutputSummary sends a compressed output summary to a user's chat.
func (b *TelegramBot) SendOutputSummary(chatID int64, sessionName string, output string) {
	clean := stripANSI(output)

	maxLen := 1500
	if len(clean) > maxLen {
		clean = clean[:maxLen] + "\n... (output truncated)"
	}

	text := fmt.Sprintf("📋 *%s output:*\n```\n%s\n```", sessionName, clean)
	b.sendText(chatID, text)
}

// pendingPush represents a buffered approval push event during disconnection.
type pendingPush struct {
	chatID int64
	text   string
	apprID string
}

// listenPushEvents handles approval push events and sends Telegram notifications.
// If disconnected, push notifications are buffered and sent on reconnection.
func (b *TelegramBot) listenPushEvents() {
	if b.config.PushCh == nil {
		return
	}

	var pendingPushes []pendingPush

	for evt := range b.config.PushCh {
		if evt.Action == "created" {
			// Send approval notification to all allowed users with inline buttons
			severityEmoji := map[core.Severity]string{
				core.SeverityLow:    "🟢",
				core.SeverityMedium: "🟡",
				core.SeverityHigh:   "🔴",
			}
			emoji := severityEmoji[evt.Approval.Severity]
			text := fmt.Sprintf("%s *Approval Required* [%s]\nTool: %s\nDescription: %s\nSession: %s",
				emoji, evt.Approval.Severity, evt.Approval.Tool, evt.Approval.Description,
				truncateID(evt.Approval.SessionID))

			b.pendingMu.Lock()
			isConnected := b.connected
			b.pendingMu.Unlock()

			if !isConnected {
				// Buffer push events for each allowed user
				if len(b.config.AllowedIDs) > 0 {
					for _, uid := range b.config.AllowedIDs {
						if len(pendingPushes) < 50 { // max buffer for pushes
							pendingPushes = append(pendingPushes, pendingPush{
								chatID: uid,
								text:   text,
								apprID: evt.Approval.ID,
							})
						}
					}
				}
				log.Printf("[Telegram] Buffered approval push during disconnection: %s (buffer: %d)",
					evt.Approval.Tool, len(pendingPushes))
				continue
			}

			// Connected — flush any buffered pushes first
			if len(pendingPushes) > 0 {
				go func(pushes []pendingPush) {
					for _, p := range pushes {
						b.sendInlineKeyboard(p.chatID, p.text, p.apprID)
						time.Sleep(100 * time.Millisecond)
					}
				}(pendingPushes)
				pendingPushes = nil
			}

			// Send current push
			if len(b.config.AllowedIDs) > 0 {
				for _, uid := range b.config.AllowedIDs {
					b.sendInlineKeyboard(uid, text, evt.Approval.ID)
				}
			}
			// If no whitelist, log the approval (can't send to unknown users)
			log.Printf("[Telegram] Approval requested: %s - %s (severity: %s)",
				evt.Approval.Tool, evt.Approval.Description, evt.Approval.Severity)
		}
	}
}

// sendText sends a text message to a Telegram chat.
func (b *TelegramBot) sendText(chatID int64, text string) {
	params := map[string]interface{}{
		"chat_id":    chatID,
		"text":       text,
		"parse_mode": "Markdown",
	}
	var resp struct {
		OK bool `json:"ok"`
	}
	if err := b.callAPI("sendMessage", params, &resp); err != nil {
		log.Printf("[Telegram] sendMessage error: %v", err)
	}
}

// sendInlineKeyboard sends a message with approve/reject inline keyboard buttons.
func (b *TelegramBot) sendInlineKeyboard(chatID int64, text string, approvalID string) {
	params := map[string]interface{}{
		"chat_id":    chatID,
		"text":       text,
		"parse_mode": "Markdown",
		"reply_markup": map[string]interface{}{
			"inline_keyboard": [][]map[string]interface{}{
				{
					{
						"text":          "✅ Approve",
						"callback_data": "approve:" + approvalID,
					},
					{
						"text":          "❌ Reject",
						"callback_data": "reject:" + approvalID,
					},
				},
			},
		},
	}
	var resp struct {
		OK bool `json:"ok"`
	}
	if err := b.callAPI("sendMessage", params, &resp); err != nil {
		log.Printf("[Telegram] sendMessage with keyboard error: %v", err)
	}
}

// answerCallback acknowledges a callback query with a text notification.
func (b *TelegramBot) answerCallback(callbackQueryID string, text string) {
	params := map[string]interface{}{
		"callback_query_id": callbackQueryID,
		"text":              text,
	}
	var resp struct {
		OK bool `json:"ok"`
	}
	if err := b.callAPI("answerCallbackQuery", params, &resp); err != nil {
		log.Printf("[Telegram] answerCallbackQuery error: %v", err)
	}
}

// callAPI makes a request to the Telegram Bot API.
func (b *TelegramBot) callAPI(method string, params map[string]interface{}, result interface{}) error {
	url := telegramAPIBase + b.config.Token + "/" + method

	var body io.Reader
	if params != nil {
		data, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("failed to marshal params: %w", err)
		}
		body = bytes.NewReader(data)
	}

	req, err := http.NewRequest("POST", url, body)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	if params != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("API returned %d: %s", resp.StatusCode, string(respBody))
	}

	if err := json.Unmarshal(respBody, result); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}

	return nil
}

// GetActiveSession returns the current active session for a user.
func (b *TelegramBot) getActiveSession(userID int64) string {
	b.mu.RLock()
	sessionID := b.userSess[userID]
	b.mu.RUnlock()
	if sessionID != "" {
		return sessionID
	}
	if b.config.SessMgr == nil {
		return ""
	}
	sid, err := b.config.SessMgr.GetPlatformActiveSession("telegram", strconv.FormatInt(userID, 10))
	if err != nil {
		return ""
	}
	if sid != "" {
		b.setActiveSession(userID, sid)
	}
	return sid
}

// SetActiveSession sets the active session for a user.
func (b *TelegramBot) setActiveSession(userID int64, sessionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if sessionID == "" {
		delete(b.userSess, userID)
		if b.config.SessMgr != nil {
			_ = b.config.SessMgr.SetPlatformActiveSession("telegram", strconv.FormatInt(userID, 10), "")
		}
		return
	}
	b.userSess[userID] = sessionID
	if b.config.SessMgr != nil {
		_ = b.config.SessMgr.SetPlatformActiveSession("telegram", strconv.FormatInt(userID, 10), sessionID)
	}
}

// isAllowed checks if a Telegram user ID is in the allowed list.
func (b *TelegramBot) isAllowed(userID int64) bool {
	if len(b.config.AllowedIDs) == 0 {
		return true // Allow all if no whitelist
	}
	for _, id := range b.config.AllowedIDs {
		if id == userID {
			return true
		}
	}
	return false
}

func (b *TelegramBot) handleNew(userID int64, args []string) string {
	if len(args) < 2 {
		return "Usage: /new <claude|codex> <name> [workspace]"
	}

	agentType := core.AgentType(args[0])
	if agentType != core.AgentClaude && agentType != core.AgentCodex {
		return "Agent type must be 'claude' or 'codex'"
	}

	name, workspace := newSessionNameAndWorkspace(args[1:])

	sess, err := b.config.SessMgr.CreateSession(name, agentType, workspace)
	if err != nil {
		return fmt.Sprintf("Failed to create session: %v", err)
	}

	b.setActiveSession(userID, sess.ID)
	return fmt.Sprintf("Created session '%s' (%s) in %s\nSession ID: %s",
		name, agentType, workspace, sess.ID)
}

func newSessionNameAndWorkspace(args []string) (string, string) {
	name := args[0]
	if isPathLike(name) {
		return pathBase(name), name
	}
	workspace := "~/projects/" + name
	if len(args) > 1 {
		workspace = args[1]
	}
	return name, workspace
}

func (b *TelegramBot) handleList(userID int64) string {
	sessions := b.config.SessMgr.ListSessions()
	if len(sessions) == 0 {
		return "No active sessions."
	}

	current := b.getActiveSession(userID)
	var sb strings.Builder
	sb.WriteString("Sessions:\n")
	for i, s := range sessions {
		sb.WriteString(formatSessionListLineActive(i+1, s.ID == current, s.Name, string(s.AgentType), string(s.Status), s.Workspace, s.CreatedAt, s.ID))
		sb.WriteString("\n")
	}
	sb.WriteString("* marks the current session\n")
	sb.WriteString("Use /switch <index|name|session-id-prefix>.")
	return sb.String()
}

func (b *TelegramBot) handleSwitch(userID int64, args []string) string {
	if len(args) < 1 {
		return "Usage: /switch <index|name|session-id-prefix>"
	}

	sessions := b.config.SessMgr.ListSessions()
	target := strings.TrimSpace(args[0])
	if idx, err := strconv.Atoi(target); err == nil {
		if idx >= 1 && idx <= len(sessions) {
			s := sessions[idx-1]
			b.setActiveSession(userID, s.ID)
			return fmt.Sprintf("Switched to session #%d: '%s' [%s] (%s)", idx, s.Name, s.AgentType, truncateID(s.ID))
		}
		return "Index out of range. Use /list first."
	}
	matches := findSessionsByNameOrPrefix(target, sessions)
	if len(matches) == 1 {
		s := matches[0]
		b.setActiveSession(userID, s.ID)
		return fmt.Sprintf("Switched to session '%s' [%s] (%s)", s.Name, s.AgentType, truncateID(s.ID))
	}
	if len(matches) > 1 {
		var sb strings.Builder
		sb.WriteString("Multiple matches, use index:\n")
		current := b.getActiveSession(userID)
		for i, s := range sessions {
			for _, m := range matches {
				if s.ID == m.ID {
					sb.WriteString(formatSessionListLineActive(i+1, s.ID == current, s.Name, string(s.AgentType), string(s.Status), s.Workspace, s.CreatedAt, s.ID))
					sb.WriteString("\n")
				}
			}
		}
		return strings.TrimSpace(sb.String())
	}
	return "Session not found. Use /list first."
}

func (b *TelegramBot) handleStop(userID int64) string {
	sessID := b.getActiveSession(userID)
	if sessID == "" {
		return "No active session. Use /switch first."
	}

	if err := b.config.SessMgr.StopSession(sessID); err != nil {
		return fmt.Sprintf("Error: %v", err)
	}
	b.setActiveSession(userID, "")
	return "Session stopped."
}

func (b *TelegramBot) handlePause(userID int64) string {
	sessID := b.getActiveSession(userID)
	if sessID == "" {
		return "No active session. Use /switch first."
	}

	if err := b.config.SessMgr.PauseSession(sessID); err != nil {
		return fmt.Sprintf("Error: %v", err)
	}
	return "Session paused."
}

func (b *TelegramBot) handleResume(userID int64) string {
	sessID := b.getActiveSession(userID)
	if sessID == "" {
		return "No active session. Use /switch first."
	}

	if err := b.config.SessMgr.ResumeSession(sessID); err != nil {
		return fmt.Sprintf("Error: %v", err)
	}
	return "Session resumed."
}

func (b *TelegramBot) handleDir(userID int64) string {
	sessID := b.getActiveSession(userID)
	if sessID == "" {
		return "No active session. Use /switch first."
	}
	sess, err := b.config.SessMgr.GetSession(sessID)
	if err != nil {
		return fmt.Sprintf("Error: %v", err)
	}
	return fmt.Sprintf("Working directory: %s", sess.Workspace)
}

func (b *TelegramBot) handleMode(userID int64, args []string) string {
	sessID := b.getActiveSession(userID)
	if sessID == "" {
		return "No active session. Use /switch first."
	}
	sess, _ := b.config.SessMgr.GetSession(sessID)
	if sess == nil {
		return "Session not found."
	}
	if len(args) > 0 {
		mode := args[0]
		if mode != "strict" && mode != "moderate" && mode != "permissive" {
			return "Invalid mode. Use: strict, moderate, or permissive"
		}
		if err := b.config.SessMgr.SetApprovalMode(sessID, mode); err != nil {
			return fmt.Sprintf("Error: %v", err)
		}
		if b.config.HookMgr != nil {
			b.config.HookMgr.SetSessionMode(sessID, mode)
		}
		return fmt.Sprintf("Approval mode set to: %s (engine: %s)", mode, sess.AgentType)
	}
	currentMode := sess.ApprovalMode
	if currentMode == "" {
		currentMode = "permissive (default)"
	}
	return fmt.Sprintf("Engine: %s | Approval mode: %s", sess.AgentType, currentMode)
}

func (b *TelegramBot) handleReview(userID int64, args []string) string {
	sessID := b.getActiveSession(userID)
	if sessID == "" {
		return "No active session. Use /switch first."
	}

	// Optional: specify reviewer engine type
	var agentType core.AgentType
	if len(args) > 0 {
		agentType = core.AgentType(args[0])
		if agentType != core.AgentClaude && agentType != core.AgentCodex {
			return "Reviewer engine must be 'claude' or 'codex'. Leave empty for auto-select."
		}
	}

	output, err := b.config.SessMgr.ReviewCode(sessID, agentType)
	if err != nil {
		return fmt.Sprintf("Review failed: %v", err)
	}

	// Truncate for Telegram message
	maxLen := 1500
	if len(output) > maxLen {
		output = output[:maxLen] + "\n... (review truncated)"
	}

	return fmt.Sprintf("Code Review:\n```\n%s\n```", output)
}

func (b *TelegramBot) helpText() string {
	return `rhcode - Remote Hosted Coding

Commands:
  /new <claude|codex> <name> [dir]  Create new session
  /list                             List sessions
  /switch <index|id-prefix>         Switch active session
  /pause                            Pause active session
  /resume                           Resume active session
  /stop                             Stop active session
  /dir                              Show working directory
  /mode [strict|moderate|permissive] Show/set approval mode
  /review [claude|codex]            Run code review with other engine
  /help                             Show this help

Any other text is sent as input to the active session.`
}
