package channel

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
	"github.com/user/rhcode/internal/approval"
	"github.com/user/rhcode/internal/core"
	runtimepkg "github.com/user/rhcode/internal/runtime"
	"github.com/user/rhcode/internal/session"
)

// FeishuConfig holds Feishu bot configuration.
type FeishuConfig struct {
	AppID      string
	AppSecret  string
	EnableCard bool
	SessMgr    *session.Manager
	Broker     *approval.Broker
	PushCh     <-chan approval.PushEvent
}

// FeishuBot implements a Feishu (Lark) app bot for IM interaction.
type FeishuBot struct {
	config      FeishuConfig
	client      *lark.Client
	wsClient    *larkws.Client
	mu          sync.RWMutex
	userSess    map[string]string // open_id -> active session ID
	obsMu       sync.Mutex
	observed    map[string]context.CancelFunc
	awaitingMu  sync.Mutex
	awaitingMap map[string]time.Time
	progressMu  sync.Mutex
	progress    map[string]*feishuProgressState
	turnSeq     map[string]uint64
}

// NewFeishuBot creates a new Feishu bot.
func NewFeishuBot(cfg FeishuConfig) *FeishuBot {
	return &FeishuBot{
		config:      cfg,
		client:      lark.NewClient(cfg.AppID, cfg.AppSecret),
		userSess:    make(map[string]string),
		observed:    make(map[string]context.CancelFunc),
		awaitingMap: make(map[string]time.Time),
		progress:    make(map[string]*feishuProgressState),
		turnSeq:     make(map[string]uint64),
	}
}

// Start begins the Feishu bot event listener and approval push loop.
func (f *FeishuBot) Start() error {
	if f.config.AppID == "" || f.config.AppSecret == "" {
		return fmt.Errorf("feishu app_id/app_secret not configured")
	}

	eventHandler := dispatcher.NewEventDispatcher("", "").
		OnP2MessageReceiveV1(func(ctx context.Context, event *larkim.P2MessageReceiveV1) error {
			return f.handleMessageEvent(ctx, event)
		}).
		OnP2CardActionTrigger(func(ctx context.Context, event *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
			return f.handleCardAction(event)
		})

	f.wsClient = larkws.NewClient(
		f.config.AppID,
		f.config.AppSecret,
		larkws.WithEventHandler(eventHandler),
		larkws.WithLogLevel(larkcore.LogLevelInfo),
	)

	log.Println("Feishu bot starting...")
	go func() {
		if err := f.wsClient.Start(context.Background()); err != nil {
			log.Printf("[Feishu] websocket error: %v", err)
		}
	}()
	go f.listenPushEvents()
	return nil
}

func (f *FeishuBot) handleCardAction(event *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
	if event == nil || event.Event == nil || event.Event.Action == nil {
		return nil, nil
	}

	action, _ := event.Event.Action.Value["action"].(string)
	approvalID, _ := event.Event.Action.Value["approval_id"].(string)
	if action == "" || approvalID == "" {
		return nil, nil
	}

	approved := action == "approve"
	result, err := f.HandleApprovalAction(approvalID, approved, "feishu")
	if err != nil {
		log.Printf("[Feishu] Approval action error: %v", err)
		return &callback.CardActionTriggerResponse{
			Toast: &callback.Toast{Type: "danger", Content: "审批处理失败"},
		}, nil
	}

	return &callback.CardActionTriggerResponse{
		Toast: &callback.Toast{Type: "success", Content: result},
		Card: &callback.Card{Type: "raw", Data: map[string]any{
			"config": map[string]any{"wide_screen_mode": true},
			"header": map[string]any{
				"title":    map[string]string{"tag": "plain_text", "content": "审批已处理"},
				"template": "green",
			},
			"elements": []map[string]any{{"tag": "markdown", "content": result}},
		}},
	}, nil
}

func (f *FeishuBot) handleMessageEvent(ctx context.Context, event *larkim.P2MessageReceiveV1) error {
	if event == nil || event.Event == nil || event.Event.Message == nil || event.Event.Sender == nil {
		return nil
	}

	msg := event.Event.Message
	sender := event.Event.Sender

	if msg.MessageType == nil || *msg.MessageType != "text" || msg.Content == nil {
		return nil
	}
	if sender.SenderId == nil || sender.SenderId.OpenId == nil {
		return nil
	}

	openID := *sender.SenderId.OpenId
	chatID := openID
	if msg.ChatId != nil && *msg.ChatId != "" {
		chatID = *msg.ChatId
	}
	messageID := ""
	if msg.MessageId != nil {
		messageID = *msg.MessageId
	}

	var content struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(*msg.Content), &content); err != nil {
		return nil
	}

	text := strings.TrimSpace(content.Text)
	if text == "" {
		return nil
	}
	log.Printf("[Feishu] inbound message open_id=%s chat_id=%s message_id=%s text=%q", openID, chatID, messageID, text)

	if !strings.HasPrefix(text, "/") {
		sessID := f.getActiveSession(openID)
		if sessID == "" {
			log.Printf("[Feishu] no active session for open_id=%s", openID)
			return f.replyText(ctx, feishuReplyContext{chatID: chatID, messageID: messageID, openID: openID}, "没有活跃会话。请先使用 /switch 切换。")
		}
		log.Printf("[Feishu] forwarding message to session=%s", sessID)
		if err := f.config.SessMgr.SendInput(sessID, text+"\n"); err != nil {
			log.Printf("[Feishu] send input failed session=%s err=%v", sessID, err)
			return f.replyText(ctx, feishuReplyContext{chatID: chatID, messageID: messageID, openID: openID}, fmt.Sprintf("错误: %v", err))
		}
		// Always send a plain-text ack first so users don't experience silence if
		// interactive cards or patch updates are unavailable in the current Feishu app config.
		rc := feishuReplyContext{chatID: chatID, messageID: messageID, openID: openID}
		turnID := f.beginProgressTurn(sessID, rc)
		if err := f.replyText(ctx, rc, "已发送到会话，处理中..."); err != nil {
			log.Printf("[Feishu] ack reply failed session=%s turn=%d err=%v", sessID, turnID, err)
		} else {
			log.Printf("[Feishu] ack reply sent session=%s turn=%d", sessID, turnID)
		}
		f.markAwaitingOutput(sessID)
		if err := f.sendOrUpdateProgressCard(ctx, sessID, turnID, false); err != nil {
			f.setProgressMode(sessID, turnID, feishuReplyModeText)
			log.Printf("[Feishu] progress card init failed: %v", err)
		} else {
			log.Printf("[Feishu] progress card initialized session=%s turn=%d", sessID, turnID)
		}
		f.ensureObserved(sessID)
		return nil
	}

	reply := f.handleCommandText(openID, text)
	if reply == "" {
		return nil
	}
	return f.replyText(ctx, feishuReplyContext{chatID: chatID, messageID: messageID, openID: openID}, reply)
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

// SendMessage sends a plain text message to the bot's current chat context if possible.
func (f *FeishuBot) SendMessage(text string) error {
	return fmt.Errorf("feishu SendMessage requires reply context")
}

func (f *FeishuBot) listenPushEvents() {
	if f.config.PushCh == nil {
		return
	}

	for evt := range f.config.PushCh {
		switch evt.Action {
		case "created":
			f.sendApprovalNotification(evt.Approval)
		case "resolved":
			f.sendResolutionNotification(evt.Approval)
		}
	}
}

func (f *FeishuBot) sendApprovalNotification(req *core.ApprovalRequest) {
	severityEmoji := map[core.Severity]string{
		core.SeverityLow:    "🟢",
		core.SeverityMedium: "🟡",
		core.SeverityHigh:   "🔴",
	}

	title := fmt.Sprintf("%s 审批请求 [%s]", severityEmoji[req.Severity], req.Severity)
	content := fmt.Sprintf("**工具**: %s\n**描述**: %s\n**会话**: %s\n**级别**: %s", req.Tool, req.Description, req.SessionID, req.Severity)
	card := f.buildApprovalCard(title, content, req.ID)

	f.mu.RLock()
	users := make([]string, 0, len(f.userSess))
	for openID := range f.userSess {
		users = append(users, openID)
	}
	f.mu.RUnlock()

	for _, openID := range users {
		if err := f.sendCardToUser(context.Background(), openID, card); err != nil {
			log.Printf("[Feishu] Failed to send approval notification: %v", err)
		}
	}
}

func (f *FeishuBot) sendResolutionNotification(req *core.ApprovalRequest) {
	statusText := "已批准"
	if req.Status == core.ApprovalRejected {
		statusText = "已拒绝"
	} else if req.Status == core.ApprovalExpired {
		statusText = "已超时"
	}

	text := fmt.Sprintf("审批%s\n工具: %s\n描述: %s\n渠道: %s", statusText, req.Tool, req.Description, req.ResolvedVia)
	f.mu.RLock()
	users := make([]string, 0, len(f.userSess))
	for openID := range f.userSess {
		users = append(users, openID)
	}
	f.mu.RUnlock()

	for _, openID := range users {
		if err := f.sendTextToUser(context.Background(), openID, text); err != nil {
			log.Printf("[Feishu] Failed to send resolution notification: %v", err)
		}
	}
}

func (f *FeishuBot) buildApprovalCard(title, content, approvalID string) map[string]any {
	card := map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"title":    map[string]string{"tag": "plain_text", "content": title},
			"template": "red",
		},
		"elements": []any{
			map[string]any{"tag": "markdown", "content": content},
		},
	}

	if approvalID != "" && f.config.EnableCard {
		card["elements"] = append(card["elements"].([]any), map[string]any{
			"tag": "action",
			"actions": []any{
				map[string]any{
					"tag":   "button",
					"text":  map[string]string{"tag": "plain_text", "content": "批准"},
					"type":  "primary",
					"value": map[string]any{"approval_id": approvalID, "action": "approve"},
				},
				map[string]any{
					"tag":   "button",
					"text":  map[string]string{"tag": "plain_text", "content": "拒绝"},
					"type":  "danger",
					"value": map[string]any{"approval_id": approvalID, "action": "reject"},
				},
			},
		})
	}

	return card
}

func (f *FeishuBot) replyText(ctx context.Context, rc feishuReplyContext, text string) error {
	clean := stripANSI(text)
	content, err := json.Marshal(map[string]string{"text": clean})
	if err != nil {
		return err
	}

	if rc.messageID != "" {
		req := larkim.NewReplyMessageReqBuilder().
			MessageId(rc.messageID).
			Body(larkim.NewReplyMessageReqBodyBuilder().
				MsgType("text").
				Content(string(content)).
				Build()).
			Build()
		resp, err := f.client.Im.Message.Reply(ctx, req)
		if err == nil && resp != nil && resp.Success() {
			return nil
		}
		if err != nil {
			log.Printf("[Feishu] reply failed, falling back to chat create: %v", err)
		} else if resp != nil {
			log.Printf("[Feishu] reply unsuccessful, falling back to chat create: code=%d msg=%s", resp.Code, resp.Msg)
		}
	}

	return f.sendTextToChat(ctx, rc.chatID, clean)
}

func (f *FeishuBot) sendTextToUser(ctx context.Context, openID string, text string) error {
	clean := stripANSI(text)
	content, err := json.Marshal(map[string]string{"text": clean})
	if err != nil {
		return err
	}
	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType("open_id").
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(openID).
			MsgType("text").
			Content(string(content)).
			Build()).
		Build()
	resp, err := f.client.Im.Message.Create(ctx, req)
	if err != nil {
		return err
	}
	if !resp.Success() {
		return fmt.Errorf("feishu create user message failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	return nil
}

func (f *FeishuBot) sendTextToChat(ctx context.Context, chatID string, text string) error {
	clean := stripANSI(text)
	content, err := json.Marshal(map[string]string{"text": clean})
	if err != nil {
		return err
	}
	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType(larkim.ReceiveIdTypeChatId).
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(chatID).
			MsgType("text").
			Content(string(content)).
			Build()).
		Build()
	resp, err := f.client.Im.Message.Create(ctx, req)
	if err != nil {
		return err
	}
	if !resp.Success() {
		return fmt.Errorf("feishu create chat message failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	return nil
}

func (f *FeishuBot) sendCardToUser(ctx context.Context, openID string, card map[string]any) error {
	content, err := json.Marshal(card)
	if err != nil {
		return err
	}
	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType("open_id").
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(openID).
			MsgType("interactive").
			Content(string(content)).
			Build()).
		Build()
	resp, err := f.client.Im.Message.Create(ctx, req)
	if err != nil {
		return err
	}
	if !resp.Success() {
		return fmt.Errorf("feishu create card failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	return nil
}

// SendOutputSummary compresses PTY output into a summary and sends to Feishu users.
func (f *FeishuBot) SendOutputSummary(sessionName string, output string) error {
	summary := stripANSI(output)
	if len(summary) > 2000 {
		summary = summary[:2000] + "\n... (输出已截断)"
	}
	text := fmt.Sprintf("📋 %s 输出摘要:\n%s", sessionName, summary)

	f.mu.RLock()
	users := make([]string, 0, len(f.userSess))
	for openID := range f.userSess {
		users = append(users, openID)
	}
	f.mu.RUnlock()

	var firstErr error
	for _, openID := range users {
		if err := f.sendTextToUser(context.Background(), openID, text); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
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
		return f.feishuHandleList(openID)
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
		if sessID := f.getActiveSession(openID); sessID != "" {
			err := f.config.SessMgr.SendInput(sessID, text+"\n")
			if err != nil {
				return fmt.Sprintf("错误: %v", err)
			}
			f.markAwaitingOutput(sessID)
			f.ensureObserved(sessID)
			return "已发送到会话，处理中..."
		}
		return "未知命令。使用 /help 查看可用命令。"
	}
}

func (f *FeishuBot) getActiveSession(openID string) string {
	f.mu.RLock()
	sessionID := f.userSess[openID]
	f.mu.RUnlock()
	if sessionID != "" {
		return sessionID
	}
	if f.config.SessMgr == nil {
		return ""
	}
	sid, err := f.config.SessMgr.GetPlatformActiveSession("feishu", openID)
	if err != nil || sid == "" {
		return ""
	}
	f.setActiveSession(openID, sid)
	return sid
}

func (f *FeishuBot) setActiveSession(openID string, sessionID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if sessionID == "" {
		delete(f.userSess, openID)
		if f.config.SessMgr != nil {
			_ = f.config.SessMgr.SetPlatformActiveSession("feishu", openID, "")
		}
		return
	}
	f.userSess[openID] = sessionID
	if f.config.SessMgr != nil {
		_ = f.config.SessMgr.SetPlatformActiveSession("feishu", openID, sessionID)
	}
}

func (f *FeishuBot) markAwaitingOutput(sessionID string) {
	f.awaitingMu.Lock()
	defer f.awaitingMu.Unlock()
	f.awaitingMap[sessionID] = time.Now().Add(30 * time.Minute)
}

func (f *FeishuBot) shouldAwaitOutput(sessionID string) bool {
	f.awaitingMu.Lock()
	defer f.awaitingMu.Unlock()
	until, ok := f.awaitingMap[sessionID]
	if !ok {
		return false
	}
	if time.Now().After(until) {
		delete(f.awaitingMap, sessionID)
		return false
	}
	return true
}

func (f *FeishuBot) clearAwaitingOutput(sessionID string) {
	f.awaitingMu.Lock()
	defer f.awaitingMu.Unlock()
	delete(f.awaitingMap, sessionID)
}

func (f *FeishuBot) ensureObserved(sessionID string) {
	f.obsMu.Lock()
	defer f.obsMu.Unlock()
	if _, ok := f.observed[sessionID]; ok {
		return
	}

	ch, unsubscribe, err := f.config.SessMgr.SubscribeRuntimeEvents(sessionID, 32)
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.observed[sessionID] = func() {
		cancel()
		unsubscribe()
	}
	go f.observeRuntime(ctx, sessionID, ch)
}

func (f *FeishuBot) observeRuntime(ctx context.Context, sessionID string, events <-chan runtimepkg.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case evt, ok := <-events:
			if !ok {
				f.clearAwaitingOutput(sessionID)
				return
			}
			if !f.shouldAwaitOutput(sessionID) {
				continue
			}
			f.recordProgressEvent(sessionID, evt)

			snap, ok := f.getProgressSnapshot(sessionID)
			if !ok {
				log.Printf("[Feishu] no progress snapshot for session=%s event=%s", sessionID, evt.Type)
				continue
			}
			done := evt.Type == runtimepkg.EventSessionDone || evt.Type == runtimepkg.EventSessionError
			log.Printf("[Feishu] runtime event session=%s turn=%d type=%s mode=%s done=%t", sessionID, snap.turnID, evt.Type, snap.mode, done)
			if snap.mode == feishuReplyModeCard {
				if err := f.sendOrUpdateProgressCard(context.Background(), sessionID, snap.turnID, done); err != nil {
					log.Printf("[Feishu] progress card update failed: %v", err)
					f.setProgressMode(sessionID, snap.turnID, feishuReplyModeText)
					if msg := renderRuntimeEventForIM(evt); msg != "" && evt.Type != runtimepkg.EventAssistantText {
						_ = f.sendOutputToSessionUsers(sessionID, msg)
					}
				}
			} else if msg := renderRuntimeEventForIM(evt); msg != "" && evt.Type != runtimepkg.EventAssistantText && !done {
				_ = f.sendOutputToSessionUsers(sessionID, msg)
			}
			if done {
				if err := f.sendFinalReply(sessionID, snap.turnID); err != nil {
					log.Printf("[Feishu] final reply failed: %v", err)
				} else {
					log.Printf("[Feishu] final reply sent session=%s turn=%d", sessionID, snap.turnID)
				}
				f.clearAwaitingOutput(sessionID)
			}
		}
	}
}

func (f *FeishuBot) replyCard(ctx context.Context, rc feishuReplyContext, cardJSON string) (string, error) {
	req := larkim.NewReplyMessageReqBuilder().
		MessageId(rc.messageID).
		Body(larkim.NewReplyMessageReqBodyBuilder().
			MsgType(larkim.MsgTypeInteractive).
			Content(cardJSON).
			Build()).
		Build()
	resp, err := f.client.Im.Message.Reply(ctx, req)
	if err != nil {
		return "", err
	}
	if !resp.Success() {
		return "", fmt.Errorf("feishu reply card failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	if resp.Data != nil && resp.Data.MessageId != nil {
		return *resp.Data.MessageId, nil
	}
	return "", fmt.Errorf("feishu reply card returned no message id")
}

func (f *FeishuBot) patchCard(ctx context.Context, messageID string, cardJSON string) error {
	req := larkim.NewPatchMessageReqBuilder().
		MessageId(messageID).
		Body(larkim.NewPatchMessageReqBodyBuilder().
			Content(cardJSON).
			Build()).
		Build()
	resp, err := f.client.Im.Message.Patch(ctx, req)
	if err != nil {
		return err
	}
	if !resp.Success() {
		return fmt.Errorf("feishu patch card failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	return nil
}

func (f *FeishuBot) sendFinalReply(sessionID string, turnID uint64) error {
	rc, finalText, ok := f.finalizeProgressTurn(sessionID, turnID)
	if !ok {
		return nil
	}
	if err := f.sendFinalCardToReplyContext(rc, finalText); err == nil {
		return nil
	}
	return f.sendFinalOutputToReplyContext(rc, finalText)
}

func (f *FeishuBot) sendOutputToSessionUsers(sessionID string, output string) error {
	f.progressMu.Lock()
	state := f.progress[sessionID]
	var rc feishuReplyContext
	if state != nil {
		rc = state.replyCtx
	}
	f.progressMu.Unlock()
	if rc.chatID != "" || rc.openID != "" {
		return f.sendOutputToReplyContext(rc, output)
	}

	var firstErr error
	f.mu.RLock()
	defer f.mu.RUnlock()
	for openID, activeSessionID := range f.userSess {
		if activeSessionID != sessionID {
			continue
		}
		if err := f.sendTextToUser(context.Background(), openID, output); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (f *FeishuBot) sendOutputToReplyContext(rc feishuReplyContext, output string) error {
	output = strings.TrimSpace(output)
	if output == "" {
		return nil
	}
	if rc.messageID != "" {
		return f.replyText(context.Background(), rc, output)
	}
	if rc.chatID != "" {
		return f.sendTextToChat(context.Background(), rc.chatID, output)
	}
	if rc.openID != "" {
		return f.sendTextToUser(context.Background(), rc.openID, output)
	}
	return nil
}

func (f *FeishuBot) sendFinalOutputToReplyContext(rc feishuReplyContext, output string) error {
	parts := splitFinalText(output)
	if len(parts) == 0 {
		return nil
	}
	var firstErr error
	for _, part := range parts {
		err := f.sendOutputToReplyContext(rc, part)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (f *FeishuBot) sendFinalCardToReplyContext(rc feishuReplyContext, output string) error {
	content := strings.TrimSpace(stripANSI(output))
	if content == "" {
		return nil
	}
	if len([]rune(content)) > feishuCardLimit {
		return fmt.Errorf("final card content too long")
	}
	cardJSON := buildFinalMarkdownCardJSON(content)
	if rc.messageID != "" {
		_, err := f.replyCard(context.Background(), rc, cardJSON)
		return err
	}
	if rc.chatID != "" {
		return f.sendCardToChat(context.Background(), rc.chatID, cardJSON)
	}
	return fmt.Errorf("missing feishu reply context for final card")
}

func (f *FeishuBot) sendCardToChat(ctx context.Context, chatID string, cardJSON string) error {
	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType(larkim.ReceiveIdTypeChatId).
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(chatID).
			MsgType(larkim.MsgTypeInteractive).
			Content(cardJSON).
			Build()).
		Build()
	resp, err := f.client.Im.Message.Create(ctx, req)
	if err != nil {
		return err
	}
	if !resp.Success() {
		return fmt.Errorf("feishu create chat card failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	return nil
}

func buildFinalMarkdownCardJSON(content string) string {
	card := map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"title":    map[string]string{"tag": "plain_text", "content": "本轮已结束"},
			"template": "green",
		},
		"elements": []map[string]any{
			{"tag": "markdown", "content": content},
			{"tag": "hr"},
			{"tag": "markdown", "content": "_可直接继续回复下一轮问题_"},
		},
	}
	b, _ := json.Marshal(card)
	return string(b)
}

func splitFinalText(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if strings.Contains(text, "```") {
		return splitCodeFenceAware(text, feishuMessageLimit)
	}
	return splitTextForLimit(text, feishuMessageLimit)
}

func renderRuntimeEventForIM(evt runtimepkg.Event) string {
	switch evt.Type {
	case runtimepkg.EventAssistantText:
		return evt.Text
	case runtimepkg.EventAssistantThinking:
		if evt.Text == "" {
			return ""
		}
		return "思考中: " + strings.TrimSpace(evt.Text)
	case runtimepkg.EventToolUse:
		if evt.ToolInput == "" {
			return fmt.Sprintf("调用工具: %s", evt.ToolName)
		}
		return fmt.Sprintf("调用工具 %s:\n%s", evt.ToolName, strings.TrimSpace(evt.ToolInput))
	case runtimepkg.EventToolResult:
		if evt.ToolResult == "" {
			return ""
		}
		return fmt.Sprintf("工具结果 %s:\n%s", evt.ToolName, strings.TrimSpace(evt.ToolResult))
	case runtimepkg.EventSessionError:
		if evt.Err != nil {
			return "会话错误: " + evt.Err.Error()
		}
		return "会话错误"
	default:
		return ""
	}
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
	return fmt.Sprintf("已创建会话 '%s' (%s) 在 %s\n会话ID: %s", name, agentType, workspace, sess.ID)
}

func (f *FeishuBot) feishuHandleList(openID string) string {
	sessions := f.config.SessMgr.ListSessions()
	if len(sessions) == 0 {
		return "没有活跃的会话。"
	}

	current := f.getActiveSession(openID)
	var sb strings.Builder
	sb.WriteString("会话列表：\n")
	for i, s := range sessions {
		sb.WriteString(formatSessionListLineActive(i+1, s.ID == current, s.Name, string(s.AgentType), string(s.Status), s.Workspace, s.CreatedAt, s.ID))
		sb.WriteString("\n")
	}
	sb.WriteString("* 表示当前会话\n")
	sb.WriteString("使用 /switch <序号|名称|会话ID前缀> 切换。")
	return sb.String()
}

func (f *FeishuBot) feishuHandleSwitch(openID string, args []string) string {
	if len(args) < 1 {
		return "用法: /switch <序号|名称|会话ID前缀>"
	}

	sessions := f.config.SessMgr.ListSessions()
	target := strings.TrimSpace(args[0])
	if idx, err := strconv.Atoi(target); err == nil {
		if idx >= 1 && idx <= len(sessions) {
			s := sessions[idx-1]
			f.setActiveSession(openID, s.ID)
			return fmt.Sprintf("已切换到会话 #%d: '%s' [%s] (%s)", idx, s.Name, s.AgentType, truncateID(s.ID))
		}
		return "序号超出范围。先用 /list 查看可选会话。"
	}
	matches := findSessionsByNameOrPrefix(target, sessions)
	if len(matches) == 1 {
		s := matches[0]
		f.setActiveSession(openID, s.ID)
		return fmt.Sprintf("已切换到会话 '%s' [%s] (%s)", s.Name, s.AgentType, truncateID(s.ID))
	}
	if len(matches) > 1 {
		var sb strings.Builder
		sb.WriteString("匹配到多个会话，请用序号切换：\n")
		current := f.getActiveSession(openID)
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
	return "未找到会话。先用 /list 查看可选会话。"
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
	if len(output) > 2000 {
		output = output[:2000] + "\n... (审查已截断)"
	}
	return fmt.Sprintf("代码审查结果:\n%s", output)
}

func (f *FeishuBot) feishuHelpText() string {
	return `rhcode - 托管式远程编程

命令:
  /new <claude|codex> <名称> [目录]  创建新会话
  /list                              列出会话
  /switch <序号|ID前缀>              切换活跃会话
  /pause                             暂停活跃会话
  /resume                            恢复活跃会话
  /stop                              停止活跃会话
  /dir                               显示工作目录
  /mode [strict|moderate|permissive] 显示/设置审批模式
  /review [claude|codex]             用另一引擎进行代码审查
  /help                              显示帮助

其他文本将作为输入发送到活跃会话。`
}
