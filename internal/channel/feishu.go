package channel

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/user/rhcode/internal/approval"
	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/session"
)

// FeishuConfig holds Feishu bot configuration.
type FeishuConfig struct {
	WebhookURL string
	Secret     string
	SessMgr    *session.Manager
	Broker     *approval.Broker
	PushCh     <-chan approval.PushEvent
}

// FeishuBot implements a Feishu (Lark) bot for IM interaction.
type FeishuBot struct {
	config   FeishuConfig
	client   *http.Client
	mu       sync.RWMutex
	userSess map[string]string // open_id -> active session ID
}

// NewFeishuBot creates a new Feishu bot.
func NewFeishuBot(cfg FeishuConfig) *FeishuBot {
	return &FeishuBot{
		config:   cfg,
		client:   &http.Client{Timeout: 10 * time.Second},
		userSess: make(map[string]string),
	}
}

// ServeHTTP handles Feishu event callback requests.
// This implements http.Handler so it can be registered directly on a ServeMux.
// Feishu sends:
//   - URL verification when configuring the webhook
//   - Card action callbacks when a user clicks an interactive button
//   - Message events (im.message.receive_v1) when a user sends a message to the bot
func (f *FeishuBot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Failed to read body", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	// Parse the top-level callback structure
	var callback struct {
		Challenge string `json:"challenge"` // for URL verification
		Type      string `json:"type"`      // "url_verification" or "event_callback"
		Token     string `json:"token"`
		Event     json.RawMessage `json:"event"`
	}

	if err := json.Unmarshal(body, &callback); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	// Handle URL verification (Feishu sends this when configuring the webhook)
	if callback.Type == "url_verification" {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"challenge": callback.Challenge,
		})
		return
	}

	// Handle event_callback
	if callback.Type == "event_callback" {
		// Try to determine the event type from the raw JSON
		var evtHeader struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(callback.Event, &evtHeader); err != nil {
			w.WriteHeader(http.StatusOK)
			return
		}

		switch evtHeader.Type {
		case "card":
			f.handleCardAction(callback.Event)
		case "im.message.receive_v1":
			f.handleMessageEvent(callback.Event)
		}
	}

	w.WriteHeader(http.StatusOK)
}

// handleCardAction processes a Feishu card action callback.
func (f *FeishuBot) handleCardAction(rawEvent json.RawMessage) {
	var event struct {
		Type string `json:"type"`
		Action struct {
			Value map[string]string `json:"value"`
			Tag   string           `json:"tag"`
		} `json:"action"`
		OpenID string `json:"open_id"`
	}

	if err := json.Unmarshal(rawEvent, &event); err != nil {
		return
	}

	value := event.Action.Value
	if value == nil {
		return
	}

	approvalID, hasApprovalID := value["approval_id"]
	action, hasAction := value["action"]

	if hasApprovalID && hasAction {
		approved := action == "approve"
		result, err := f.HandleApprovalAction(approvalID, approved, "feishu")
		if err != nil {
			log.Printf("[Feishu] Approval action error: %v", err)
		} else {
			log.Printf("[Feishu] Approval %s: %s", action, result)
		}
	}
}

// handleMessageEvent processes a Feishu im.message.receive_v1 event.
func (f *FeishuBot) handleMessageEvent(rawEvent json.RawMessage) {
	var event struct {
		Sender struct {
			SenderID struct {
				OpenID string `json:"open_id"`
			} `json:"sender_id"`
		} `json:"sender"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}

	if err := json.Unmarshal(rawEvent, &event); err != nil {
		return
	}

	openID := event.Sender.SenderID.OpenID
	if openID == "" {
		return
	}

	// Parse message content — Feishu sends JSON like {"text":"hello"}
	var content struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(event.Message.Content), &content); err != nil {
		return
	}

	text := strings.TrimSpace(content.Text)
	if text == "" {
		return
	}

	reply := f.handleCommandText(openID, text)
	if reply != "" {
		if err := f.SendMessage(reply); err != nil {
			log.Printf("[Feishu] Failed to send reply: %v", err)
		}
	}
}

// Start begins the Feishu bot push listener.
func (f *FeishuBot) Start() error {
	if f.config.WebhookURL == "" {
		return fmt.Errorf("feishu webhook URL not configured")
	}

	log.Println("Feishu bot starting...")
	go f.listenPushEvents()
	return nil
}

// listenPushEvents handles approval push events and sends notifications to Feishu.
func (f *FeishuBot) listenPushEvents() {
	if f.config.PushCh == nil {
		return
	}

	for evt := range f.config.PushCh {
		if evt.Action == "created" {
			f.sendApprovalNotification(evt.Approval)
		} else if evt.Action == "resolved" {
			f.sendResolutionNotification(evt.Approval)
		}
	}
}

// sendApprovalNotification sends an approval request to Feishu.
func (f *FeishuBot) sendApprovalNotification(req *core.ApprovalRequest) {
	severityEmoji := map[core.Severity]string{
		core.SeverityLow:    "🟢",
		core.SeverityMedium: "🟡",
		core.SeverityHigh:   "🔴",
	}

	emoji := severityEmoji[req.Severity]
	title := fmt.Sprintf("%s 审批请求 [%s]", emoji, req.Severity)
	content := fmt.Sprintf(
		"**工具**: %s\n**描述**: %s\n**会话**: %s\n**级别**: %s",
		req.Tool, req.Description, req.SessionID, req.Severity,
	)

	f.sendInteractiveCard(title, content, req.ID)
}

// sendResolutionNotification sends a resolution notification to Feishu.
func (f *FeishuBot) sendResolutionNotification(req *core.ApprovalRequest) {
	statusText := "已批准"
	if req.Status == core.ApprovalRejected {
		statusText = "已拒绝"
	} else if req.Status == core.ApprovalExpired {
		statusText = "已超时"
	}

	title := fmt.Sprintf("审批%s", statusText)
	content := fmt.Sprintf("**工具**: %s\n**描述**: %s\n**渠道**: %s", req.Tool, req.Description, req.ResolvedVia)

	f.sendInteractiveCard(title, content, "")
}

// HandleApprovalAction processes a Feishu card action callback.
func (f *FeishuBot) HandleApprovalAction(approvalID string, approved bool, via string) (string, error) {
	req, err := f.config.Broker.ResolveApproval(approvalID, approved, via)
	if err != nil {
		return "", err
	}
	if approved {
		return fmt.Sprintf("已批准: %s (%s)", req.Tool, req.Description), nil
	}
	return fmt.Sprintf("已拒绝: %s (%s)", req.Tool, req.Description), nil
}

// sendInteractiveCard sends a Feishu interactive card message.
func (f *FeishuBot) sendInteractiveCard(title, content, approvalID string) {
	card := map[string]interface{}{
		"msg_type": "interactive",
		"card": map[string]interface{}{
			"header": map[string]interface{}{
				"title": map[string]string{
					"tag":     "plain_text",
					"content": title,
				},
				"template": "red",
			},
			"elements": []interface{}{
				map[string]interface{}{
					"tag": "markdown",
					"content": content,
				},
			},
		},
	}

	// Add action buttons if there's an approval ID
	if approvalID != "" {
		elements := card["card"].(map[string]interface{})["elements"].([]interface{})
		elements = append(elements, map[string]interface{}{
			"tag": "action",
			"actions": []interface{}{
				map[string]interface{}{
					"tag":  "button",
					"text": map[string]string{"tag": "plain_text", "content": "批准"},
					"type": "primary",
					"value": map[string]string{
						"approval_id": approvalID,
						"action":      "approve",
					},
				},
				map[string]interface{}{
					"tag":  "button",
					"text": map[string]string{"tag": "plain_text", "content": "拒绝"},
					"type": "danger",
					"value": map[string]string{
						"approval_id": approvalID,
						"action":      "reject",
					},
				},
			},
		})
		card["card"].(map[string]interface{})["elements"] = elements
	}

	f.sendWebhook(card)
}

// SendMessage sends a plain text message to Feishu.
func (f *FeishuBot) SendMessage(text string) error {
	msg := map[string]interface{}{
		"msg_type": "text",
		"content": map[string]string{
			"text": text,
		},
	}
	return f.sendWebhook(msg)
}

// sendWebhook sends a payload to the Feishu webhook URL.
func (f *FeishuBot) sendWebhook(payload map[string]interface{}) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal payload: %w", err)
	}

	url := f.config.WebhookURL

	// Add signature if secret is configured
	if f.config.Secret != "" {
		timestamp := time.Now().Unix()
		sign := f.sign(timestamp, f.config.Secret)
		url = fmt.Sprintf("%s&timestamp=%d&sign=%s", url, timestamp, sign)
	}

	resp, err := f.client.Post(url, "application/json", bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("failed to send webhook: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("webhook returned %d: %s", resp.StatusCode, string(body))
	}

	return nil
}

// sign generates the Feishu webhook signature.
func (f *FeishuBot) sign(timestamp int64, secret string) string {
	stringToSign := fmt.Sprintf("%d\n%s", timestamp, secret)
	h := hmac.New(sha256.New, []byte(stringToSign))
	h.Write([]byte(""))
	return fmt.Sprintf("%x", h.Sum(nil))
}

// SendOutputSummary compresses PTY output into a summary and sends to Feishu.
func (f *FeishuBot) SendOutputSummary(sessionName string, output string) error {
	// Truncate long output
	summary := output
	maxLen := 2000
	if len(summary) > maxLen {
		summary = summary[:maxLen] + "\n... (输出已截断)"
	}

	// Clean ANSI escape codes
	summary = stripANSI(summary)

	text := fmt.Sprintf("📋 **%s** 输出摘要:\n```\n%s\n```", sessionName, summary)
	return f.SendMessage(text)
}

// handleCommandText processes text commands from Feishu users.
// It returns the reply text (empty string means no reply).
func (f *FeishuBot) handleCommandText(openID string, text string) string {
	parts := strings.Fields(text)
	if len(parts) == 0 {
		return f.feishuHelpText()
	}

	cmd := parts[0]
	args := parts[1:]

	switch cmd {
	case "/new":
		return f.feishuHandleNew(openID, args)
	case "/list":
		return f.feishuHandleList()
	case "/switch":
		return f.feishuHandleSwitch(openID, args)
	case "/stop":
		return f.feishuHandleStop(openID)
	case "/pause":
		return f.feishuHandlePause(openID)
	case "/resume":
		return f.feishuHandleResume(openID)
	case "/dir":
		return f.feishuHandleDir(openID)
	case "/mode":
		return f.feishuHandleMode(openID, args)
	case "/review":
		return f.feishuHandleReview(openID, args)
	case "/help":
		return f.feishuHelpText()
	default:
		// If user has an active session, forward as input
		if sessID := f.getActiveSession(openID); sessID != "" {
			err := f.config.SessMgr.SendInput(sessID, text+"\n")
			if err != nil {
				return fmt.Sprintf("错误: %v", err)
			}
			return "" // No reply for forwarded input
		}
		return "未知命令。使用 /help 查看可用命令。"
	}
}

func (f *FeishuBot) getActiveSession(openID string) string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.userSess[openID]
}

func (f *FeishuBot) setActiveSession(openID string, sessionID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.userSess[openID] = sessionID
}

func (f *FeishuBot) feishuHandleNew(openID string, args []string) string {
	if len(args) < 2 {
		return "用法: /new <claude|codex> <名称> [工作目录]"
	}

	agentType := core.AgentType(args[0])
	if agentType != core.AgentClaude && agentType != core.AgentCodex {
		return "引擎类型必须是 'claude' 或 'codex'"
	}

	name := args[1]
	workspace := "~/projects/" + name
	if len(args) > 2 {
		workspace = args[2]
	}

	sess, err := f.config.SessMgr.CreateSession(name, agentType, workspace)
	if err != nil {
		return fmt.Sprintf("创建会话失败: %v", err)
	}

	f.setActiveSession(openID, sess.ID)
	return fmt.Sprintf("已创建会话 '%s' (%s) 在 %s\n会话ID: %s",
		name, agentType, workspace, sess.ID)
}

func (f *FeishuBot) feishuHandleList() string {
	sessions := f.config.SessMgr.ListSessions()
	if len(sessions) == 0 {
		return "没有活跃的会话。"
	}

	var sb strings.Builder
	for _, s := range sessions {
		sb.WriteString(fmt.Sprintf("- %s [%s] %s (%s)\n", s.Name, s.AgentType, s.Status, truncateID(s.ID)))
	}
	return sb.String()
}

func (f *FeishuBot) feishuHandleSwitch(openID string, args []string) string {
	if len(args) < 1 {
		return "用法: /switch <会话ID前缀>"
	}

	prefix := args[0]
	sessions := f.config.SessMgr.ListSessions()
	for _, s := range sessions {
		if strings.HasPrefix(s.ID, prefix) {
			f.setActiveSession(openID, s.ID)
			return fmt.Sprintf("已切换到会话 '%s' (%s)", s.Name, truncateID(s.ID))
		}
	}
	return "未找到会话。"
}

func (f *FeishuBot) feishuHandleStop(openID string) string {
	sessID := f.getActiveSession(openID)
	if sessID == "" {
		return "没有活跃会话。请先使用 /switch 切换。"
	}

	if err := f.config.SessMgr.StopSession(sessID); err != nil {
		return fmt.Sprintf("错误: %v", err)
	}
	f.setActiveSession(openID, "")
	return "会话已停止。"
}

func (f *FeishuBot) feishuHandlePause(openID string) string {
	sessID := f.getActiveSession(openID)
	if sessID == "" {
		return "没有活跃会话。请先使用 /switch 切换。"
	}

	if err := f.config.SessMgr.PauseSession(sessID); err != nil {
		return fmt.Sprintf("错误: %v", err)
	}
	return "会话已暂停。"
}

func (f *FeishuBot) feishuHandleResume(openID string) string {
	sessID := f.getActiveSession(openID)
	if sessID == "" {
		return "没有活跃会话。请先使用 /switch 切换。"
	}

	if err := f.config.SessMgr.ResumeSession(sessID); err != nil {
		return fmt.Sprintf("错误: %v", err)
	}
	return "会话已恢复。"
}

func (f *FeishuBot) feishuHandleDir(openID string) string {
	sessID := f.getActiveSession(openID)
	if sessID == "" {
		return "没有活跃会话。请先使用 /switch 切换。"
	}
	sess, err := f.config.SessMgr.GetSession(sessID)
	if err != nil {
		return fmt.Sprintf("错误: %v", err)
	}
	return fmt.Sprintf("工作目录: %s", sess.Workspace)
}

func (f *FeishuBot) feishuHandleMode(openID string, args []string) string {
	sessID := f.getActiveSession(openID)
	if sessID == "" {
		return "没有活跃会话。请先使用 /switch 切换。"
	}
	sess, _ := f.config.SessMgr.GetSession(sessID)
	if sess == nil {
		return "会话未找到。"
	}
	if len(args) > 0 {
		mode := args[0]
		if mode != "strict" && mode != "moderate" && mode != "permissive" {
			return "无效模式。请使用: strict、moderate 或 permissive"
		}
		if err := f.config.SessMgr.SetApprovalMode(sessID, mode); err != nil {
			return fmt.Sprintf("错误: %v", err)
		}
		return fmt.Sprintf("审批模式已设为: %s (引擎: %s)", mode, sess.AgentType)
	}
	currentMode := sess.ApprovalMode
	if currentMode == "" {
		currentMode = "moderate (默认)"
	}
	return fmt.Sprintf("引擎: %s | 审批模式: %s", sess.AgentType, currentMode)
}

func (f *FeishuBot) feishuHandleReview(openID string, args []string) string {
	sessID := f.getActiveSession(openID)
	if sessID == "" {
		return "没有活跃会话。请先使用 /switch 切换。"
	}

	// Optional: specify reviewer engine type
	var agentType core.AgentType
	if len(args) > 0 {
		agentType = core.AgentType(args[0])
		if agentType != core.AgentClaude && agentType != core.AgentCodex {
			return "审查引擎必须是 'claude' 或 'codex'。留空则自动选择。"
		}
	}

	output, err := f.config.SessMgr.ReviewCode(sessID, agentType)
	if err != nil {
		return fmt.Sprintf("代码审查失败: %v", err)
	}

	// Truncate for Feishu message
	maxLen := 2000
	if len(output) > maxLen {
		output = output[:maxLen] + "\n... (审查已截断)"
	}

	return fmt.Sprintf("代码审查结果:\n```\n%s\n```", output)
}

func (f *FeishuBot) feishuHelpText() string {
	return `rhcode - 托管式远程编程

命令:
  /new <claude|codex> <名称> [目录]  创建新会话
  /list                              列出会话
  /switch <ID前缀>                   切换活跃会话
  /pause                             暂停活跃会话
  /resume                            恢复活跃会话
  /stop                              停止活跃会话
  /dir                               显示工作目录
  /mode [strict|moderate|permissive] 显示/设置审批模式
  /review [claude|codex]             用另一引擎进行代码审查
  /help                              显示帮助

其他文本将作为输入发送到活跃会话。`
}
