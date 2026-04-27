package channel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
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

// commandResult represents a structured response from a slash command.
// When EnableCard is true, it renders as an interactive Feishu card;
// otherwise the Fallback plain text is sent.
type commandResult struct {
	Title    string       // card header title
	Template string       // card header color: blue/green/red/orange/turquoise
	Content  string       // markdown body
	Actions  []cardAction // interactive buttons (only shown when EnableCard=true)
	Fallback string       // plain-text fallback when cards are disabled
}

// cardAction represents a button in a Feishu interactive card.
type cardAction struct {
	Tag   string            // "button"
	Text  string            // button label
	Type  string            // primary / danger / default
	Value map[string]string // payload carried on click
}

// FeishuConfig holds Feishu bot configuration.
type FeishuConfig struct {
	AppID                   string
	AppSecret               string
	EnableCard              bool
	SendReferencedFilesBack bool
	SessMgr                 *session.Manager
	Broker                  *approval.Broker
	HookMgr                 interface {
		SetSessionMode(sessionID string, mode string)
	}
	PushCh <-chan approval.PushEvent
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

const feishuTextProgressMinInterval = 12 * time.Second
const feishuCardPreviewMinInterval = 1500 * time.Millisecond
const feishuCardPreviewMinDelta = 40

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
			log.Printf("[Feishu] event received: P2MessageReceiveV1")
			return f.handleMessageEvent(ctx, event)
		}).
		OnP2CardActionTrigger(func(ctx context.Context, event *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
			log.Printf("[Feishu] event received: P2CardActionTrigger, event=%+v", event != nil)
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
	if action == "" {
		return nil, nil
	}

	log.Printf("[Feishu] card action received: action=%q, value=%v", action, event.Event.Action.Value)

	// Approval actions (approve/reject)
	if action == "approve" || action == "reject" {
		approvalID, _ := event.Event.Action.Value["approval_id"].(string)
		if approvalID == "" {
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

	// Command button actions
	openID := getOperatorOpenID(event)
	if openID == "" {
		return &callback.CardActionTriggerResponse{
			Toast: &callback.Toast{Type: "danger", Content: "无法识别用户"},
		}, nil
	}

	return f.handleCommandCardAction(action, openID, event)
}

// getOperatorOpenID extracts the operator's open_id from a card action event.
func getOperatorOpenID(event *callback.CardActionTriggerEvent) string {
	if event.Event == nil || event.Event.Operator == nil {
		log.Printf("[Feishu] getOperatorOpenID: event.Event=%v, Operator=%v", event.Event != nil, event.Event != nil && event.Event.Operator != nil)
		return ""
	}
	op := event.Event.Operator
	log.Printf("[Feishu] getOperatorOpenID: OpenID=%q, UserID=%v, TenantKey=%v", op.OpenID, op.UserID, op.TenantKey)
	if op.OpenID != "" {
		return op.OpenID
	}
	// Fallback: UserID is an internal user_id, not open_id, but better than nothing
	if op.UserID != nil && *op.UserID != "" {
		log.Printf("[Feishu] getOperatorOpenID: falling back to UserID=%q", *op.UserID)
		return *op.UserID
	}
	return ""
}

// handleCommandCardAction processes command button clicks from interactive cards.
func (f *FeishuBot) handleCommandCardAction(action, openID string, event *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
	var result commandResult

	switch action {
	case "switch":
		sessionID, _ := event.Event.Action.Value["session_id"].(string)
		if sessionID == "" {
			return &callback.CardActionTriggerResponse{
				Toast: &callback.Toast{Type: "danger", Content: "缺少会话ID"},
			}, nil
		}
		f.setActiveSession(openID, sessionID)
		sess, err := f.config.SessMgr.GetSession(sessionID)
		if err != nil || sess == nil {
			return &callback.CardActionTriggerResponse{
				Toast: &callback.Toast{Type: "danger", Content: "会话未找到"},
			}, nil
		}
		result = f.buildSessionCard("已切换会话", "green", sess)

	case "stop":
		sessionID, _ := event.Event.Action.Value["session_id"].(string)
		if sessionID == "" {
			sessionID = f.getActiveSession(openID)
		}
		if sessionID == "" {
			return &callback.CardActionTriggerResponse{
				Toast: &callback.Toast{Type: "danger", Content: "没有活跃会话"},
			}, nil
		}
		if err := f.config.SessMgr.StopSession(sessionID); err != nil {
			return &callback.CardActionTriggerResponse{
				Toast: &callback.Toast{Type: "danger", Content: fmt.Sprintf("停止失败: %v", err)},
			}, nil
		}
		f.setActiveSession(openID, "")
		result = commandResult{
			Title: "会话已停止", Template: "red",
			Content:  "会话已停止运行。",
			Actions:  []cardAction{{Tag: "button", Text: "查看列表", Type: "default", Value: map[string]string{"action": "list"}}},
			Fallback: "会话已停止。",
		}

	case "pause":
		sessionID, _ := event.Event.Action.Value["session_id"].(string)
		if sessionID == "" {
			sessionID = f.getActiveSession(openID)
		}
		if sessionID == "" {
			return &callback.CardActionTriggerResponse{
				Toast: &callback.Toast{Type: "danger", Content: "没有活跃会话"},
			}, nil
		}
		if err := f.config.SessMgr.PauseSession(sessionID); err != nil {
			return &callback.CardActionTriggerResponse{
				Toast: &callback.Toast{Type: "danger", Content: fmt.Sprintf("暂停失败: %v", err)},
			}, nil
		}
		result = commandResult{
			Title: "会话已暂停", Template: "orange",
			Content:  "会话已暂停，点击下方按钮恢复。",
			Actions:  []cardAction{{Tag: "button", Text: "恢复", Type: "primary", Value: map[string]string{"action": "resume", "session_id": sessionID}}},
			Fallback: "会话已暂停。",
		}

	case "resume":
		sessionID, _ := event.Event.Action.Value["session_id"].(string)
		if sessionID == "" {
			sessionID = f.getActiveSession(openID)
		}
		if sessionID == "" {
			return &callback.CardActionTriggerResponse{
				Toast: &callback.Toast{Type: "danger", Content: "没有活跃会话"},
			}, nil
		}
		if err := f.config.SessMgr.ResumeSession(sessionID); err != nil {
			return &callback.CardActionTriggerResponse{
				Toast: &callback.Toast{Type: "danger", Content: fmt.Sprintf("恢复失败: %v", err)},
			}, nil
		}
		result = commandResult{
			Title: "会话已恢复", Template: "green",
			Content: "会话已恢复运行。",
			Actions: []cardAction{
				{Tag: "button", Text: "暂停", Type: "default", Value: map[string]string{"action": "pause", "session_id": sessionID}},
				{Tag: "button", Text: "停止", Type: "danger", Value: map[string]string{"action": "stop", "session_id": sessionID}},
			},
			Fallback: "会话已恢复。",
		}

	case "mode":
		mode, _ := event.Event.Action.Value["mode"].(string)
		if mode == "" {
			// Just show current mode
			result = f.feishuHandleMode(openID, nil)
		} else {
			result = f.feishuHandleMode(openID, []string{mode})
		}

	case "model":
		model, _ := event.Event.Action.Value["model"].(string)
		if model == "" {
			result = f.feishuHandleModel(openID, nil)
		} else {
			result = f.feishuHandleModel(openID, []string{model})
		}

	case "list":
		result = f.feishuHandleList(openID)

	case "new_prompt":
		result = commandResult{
			Title: "创建新会话", Template: "blue",
			Content:  "请输入命令创建会话：\n`/new <claude|codex> <名称> [工作目录]`",
			Actions:  []cardAction{{Tag: "button", Text: "查看列表", Type: "default", Value: map[string]string{"action": "list"}}},
			Fallback: "用法: /new <claude|codex> <名称> [工作目录]",
		}

	default:
		return &callback.CardActionTriggerResponse{
			Toast: &callback.Toast{Type: "danger", Content: "未知操作"},
		}, nil
	}

	cardJSON := buildCommandCardJSON(result)
	var cardData map[string]any
	_ = json.Unmarshal([]byte(cardJSON), &cardData)
	return &callback.CardActionTriggerResponse{
		Toast: &callback.Toast{Type: "success", Content: result.Title},
		Card:  &callback.Card{Type: "raw", Data: cardData},
	}, nil
}

func (f *FeishuBot) handleMessageEvent(ctx context.Context, event *larkim.P2MessageReceiveV1) error {
	if event == nil || event.Event == nil || event.Event.Message == nil || event.Event.Sender == nil {
		return nil
	}

	msg := event.Event.Message
	sender := event.Event.Sender

	if sender.SenderId == nil || sender.SenderId.OpenId == nil {
		return nil
	}
	if msg.MessageType == nil || msg.Content == nil {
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

	messageType := *msg.MessageType
	text := ""
	var attachments []core.Attachment
	switch messageType {
	case "text":
		var content struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(*msg.Content), &content); err != nil {
			return nil
		}
		text = strings.TrimSpace(content.Text)
		if text == "" {
			return nil
		}
	case "image", "file":
		if messageID == "" {
			return nil
		}
		attachment, err := f.downloadMessageAttachment(ctx, messageType, messageID, *msg.Content)
		if err != nil {
			log.Printf("[Feishu] failed to download %s attachment message_id=%s err=%v", messageType, messageID, err)
			return f.replyText(ctx, feishuReplyContext{chatID: chatID, messageID: messageID, openID: openID}, fmt.Sprintf("读取%s附件失败: %v", messageType, err))
		}
		attachments = append(attachments, attachment)
		text = defaultPromptForAttachments(attachments)
	default:
		log.Printf("[Feishu] ignoring unsupported message type=%s", messageType)
		return nil
	}
	log.Printf("[Feishu] inbound message open_id=%s chat_id=%s message_id=%s type=%s text=%q attachments=%d", openID, chatID, messageID, messageType, text, len(attachments))

	if !strings.HasPrefix(text, "/") {
		sessID := f.getActiveSession(openID)
		if sessID == "" {
			log.Printf("[Feishu] no active session for open_id=%s", openID)
			return f.replyText(ctx, feishuReplyContext{chatID: chatID, messageID: messageID, openID: openID}, "没有活跃会话。请先使用 /switch 切换。")
		}
		log.Printf("[Feishu] forwarding message to session=%s", sessID)
		if err := f.config.SessMgr.SendInputWithAttachments(sessID, text+"\n", attachments); err != nil {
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

	result := f.handleCommandText(openID, text)
	if result.Fallback == "" && result.Content == "" {
		return nil
	}
	rc := feishuReplyContext{chatID: chatID, messageID: messageID, openID: openID}
	if f.config.EnableCard && len(result.Actions) > 0 {
		cardJSON := buildCommandCardJSON(result)
		if _, err := f.replyCard(ctx, rc, cardJSON); err != nil {
			log.Printf("[Feishu] command card failed, falling back to text: %v", err)
			return f.replyText(ctx, rc, result.Fallback)
		}
		return nil
	}
	if result.Fallback != "" {
		return f.replyText(ctx, rc, result.Fallback)
	}
	return f.replyText(ctx, rc, result.Content)
}
func defaultPromptForAttachments(attachments []core.Attachment) string {
	if len(attachments) == 0 {
		return ""
	}
	images := 0
	files := 0
	for _, attachment := range attachments {
		if attachment.IsImage() {
			images++
			continue
		}
		files++
	}
	switch {
	case images > 0 && files == 0:
		return "请结合这张图片继续处理。"
	case files > 0 && images == 0:
		return "请结合这个文件继续处理。"
	default:
		return "请结合这些附件继续处理。"
	}
}

func (f *FeishuBot) downloadMessageAttachment(ctx context.Context, messageType string, messageID string, rawContent string) (core.Attachment, error) {
	switch messageType {
	case "image":
		var content struct {
			ImageKey string `json:"image_key"`
		}
		if err := json.Unmarshal([]byte(rawContent), &content); err != nil {
			return core.Attachment{}, fmt.Errorf("decode image content: %w", err)
		}
		if content.ImageKey == "" {
			return core.Attachment{}, fmt.Errorf("missing image_key")
		}
		req := larkim.NewGetMessageResourceReqBuilder().
			MessageId(messageID).
			FileKey(content.ImageKey).
			Type("image").
			Build()
		resp, err := f.client.Im.MessageResource.Get(ctx, req)
		if err != nil {
			return core.Attachment{}, err
		}
		if !resp.Success() {
			return core.Attachment{}, fmt.Errorf("feishu get image resource failed: code=%d msg=%s", resp.Code, resp.Msg)
		}
		data, err := io.ReadAll(resp.File)
		if err != nil {
			return core.Attachment{}, fmt.Errorf("read image resource: %w", err)
		}
		name := strings.TrimSpace(resp.FileName)
		if name == "" {
			name = content.ImageKey + ".bin"
		}
		return core.Attachment{Kind: core.AttachmentImage, Name: name, Data: data}, nil
	case "file":
		var content struct {
			FileKey  string `json:"file_key"`
			FileName string `json:"file_name"`
		}
		if err := json.Unmarshal([]byte(rawContent), &content); err != nil {
			return core.Attachment{}, fmt.Errorf("decode file content: %w", err)
		}
		if content.FileKey == "" {
			return core.Attachment{}, fmt.Errorf("missing file_key")
		}
		req := larkim.NewGetMessageResourceReqBuilder().
			MessageId(messageID).
			FileKey(content.FileKey).
			Type("file").
			Build()
		resp, err := f.client.Im.MessageResource.Get(ctx, req)
		if err != nil {
			return core.Attachment{}, err
		}
		if !resp.Success() {
			return core.Attachment{}, fmt.Errorf("feishu get file resource failed: code=%d msg=%s", resp.Code, resp.Msg)
		}
		data, err := io.ReadAll(resp.File)
		if err != nil {
			return core.Attachment{}, fmt.Errorf("read file resource: %w", err)
		}
		name := strings.TrimSpace(resp.FileName)
		if name == "" {
			name = strings.TrimSpace(content.FileName)
		}
		if name == "" {
			name = content.FileKey
		}
		return core.Attachment{Kind: core.AttachmentFile, Name: name, Data: data}, nil
	default:
		return core.Attachment{}, fmt.Errorf("unsupported message type: %s", messageType)
	}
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

func feishuContainsMarkdown(s string) bool {
	for _, ind := range []string{"```", "**", "~~", "`", "\n- ", "\n* ", "\n1. ", "\n# ", "---", "[", "]("} {
		if strings.Contains(s, ind) {
			return true
		}
	}
	return false
}

func buildFeishuPostBody(content string) string {
	post := map[string]any{
		"zh_cn": map[string]any{
			"content": [][]map[string]any{{{
				"tag":  "md",
				"text": content,
			}}},
		},
	}
	b, _ := json.Marshal(post)
	return string(b)
}

func feishuTextMessage(content string) (string, string, error) {
	clean := stripANSI(content)
	if feishuContainsMarkdown(clean) {
		return larkim.MsgTypePost, buildFeishuPostBody(clean), nil
	}
	b, err := json.Marshal(map[string]string{"text": clean})
	if err != nil {
		return "", "", err
	}
	return larkim.MsgTypeText, string(b), nil
}
func (f *FeishuBot) replyText(ctx context.Context, rc feishuReplyContext, text string) error {
	msgType, content, err := feishuTextMessage(text)
	if err != nil {
		return err
	}

	if rc.messageID != "" {
		req := larkim.NewReplyMessageReqBuilder().
			MessageId(rc.messageID).
			Body(larkim.NewReplyMessageReqBodyBuilder().
				MsgType(msgType).
				Content(content).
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

	return f.sendTextToChat(ctx, rc.chatID, text)
}

func (f *FeishuBot) sendTextToUser(ctx context.Context, openID string, text string) error {
	msgType, content, err := feishuTextMessage(text)
	if err != nil {
		return err
	}
	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType("open_id").
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(openID).
			MsgType(msgType).
			Content(content).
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
	msgType, content, err := feishuTextMessage(text)
	if err != nil {
		return err
	}
	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType(larkim.ReceiveIdTypeChatId).
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(chatID).
			MsgType(msgType).
			Content(content).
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

func (f *FeishuBot) sendImageToChat(ctx context.Context, chatID string, imagePath string) error {
	body, err := larkim.NewCreateImagePathReqBodyBuilder().
		ImageType("message").
		ImagePath(imagePath).
		Build()
	if err != nil {
		return err
	}
	uploadResp, err := f.client.Im.Image.Create(ctx, larkim.NewCreateImageReqBuilder().Body(body).Build())
	if err != nil {
		return err
	}
	if !uploadResp.Success() || uploadResp.Data == nil || uploadResp.Data.ImageKey == nil {
		return fmt.Errorf("feishu upload image failed: code=%d msg=%s", uploadResp.Code, uploadResp.Msg)
	}
	content, err := json.Marshal(map[string]string{"image_key": *uploadResp.Data.ImageKey})
	if err != nil {
		return err
	}
	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType(larkim.ReceiveIdTypeChatId).
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(chatID).
			MsgType("image").
			Content(string(content)).
			Build()).
		Build()
	resp, err := f.client.Im.Message.Create(ctx, req)
	if err != nil {
		return err
	}
	if !resp.Success() {
		return fmt.Errorf("feishu create image message failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	return nil
}

func (f *FeishuBot) sendFileToChat(ctx context.Context, chatID string, filePath string) error {
	name := filepath.Base(filePath)
	body, err := larkim.NewCreateFilePathReqBodyBuilder().
		FileType(strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")).
		FileName(name).
		FilePath(filePath).
		Build()
	if err != nil {
		return err
	}
	uploadResp, err := f.client.Im.File.Create(ctx, larkim.NewCreateFileReqBuilder().Body(body).Build())
	if err != nil {
		return err
	}
	if !uploadResp.Success() || uploadResp.Data == nil || uploadResp.Data.FileKey == nil {
		return fmt.Errorf("feishu upload file failed: code=%d msg=%s", uploadResp.Code, uploadResp.Msg)
	}
	content, err := json.Marshal(map[string]string{"file_key": *uploadResp.Data.FileKey})
	if err != nil {
		return err
	}
	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType(larkim.ReceiveIdTypeChatId).
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(chatID).
			MsgType("file").
			Content(string(content)).
			Build()).
		Build()
	resp, err := f.client.Im.Message.Create(ctx, req)
	if err != nil {
		return err
	}
	if !resp.Success() {
		return fmt.Errorf("feishu create file message failed: code=%d msg=%s", resp.Code, resp.Msg)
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
// It returns a commandResult for card or text rendering.
func (f *FeishuBot) handleCommandText(openID string, text string) commandResult {
	parts := strings.Fields(text)
	if len(parts) == 0 {
		return f.feishuHelpResult()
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
	case "/model":
		return f.feishuHandleModel(openID, args)
	case "/review":
		return f.feishuHandleReview(openID, args)
	case "/help":
		return f.feishuHelpResult()
	default:
		if sessID := f.getActiveSession(openID); sessID != "" {
			err := f.config.SessMgr.SendInput(sessID, text+"\n")
			if err != nil {
				return commandResult{Fallback: fmt.Sprintf("错误: %v", err)}
			}
			f.markAwaitingOutput(sessID)
			f.ensureObserved(sessID)
			return commandResult{Fallback: "已发送到会话，处理中..."}
		}
		return commandResult{Fallback: "未知命令。使用 /help 查看可用命令。"}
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

	ch, unsubscribe, err := f.config.SessMgr.SubscribeRuntimeEvents(sessionID, 128)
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
			if evt.Type == runtimepkg.EventAssistantText && !done {
				if f.shouldSendAssistantText(sessionID, snap.turnID, evt.Text) {
					if err := f.sendOutputToSessionUsers(sessionID, evt.Text); err != nil {
						log.Printf("[Feishu] assistant text send failed session=%s turn=%d err=%v", sessionID, snap.turnID, err)
					}
				}
			} else if !done {
				msg := f.renderLegacyTextProgress(evt)
				if msg != "" && f.shouldSendTextProgress(sessionID, snap.turnID, msg, 1500*time.Millisecond) {
					if err := f.sendOutputToSessionUsers(sessionID, msg); err != nil {
						log.Printf("[Feishu] text progress send failed session=%s turn=%d err=%v", sessionID, snap.turnID, err)
					}
				}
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

func (f *FeishuBot) renderLegacyTextProgress(evt runtimepkg.Event) string {
	switch evt.Type {
	case runtimepkg.EventAssistantThinking:
		return "💭 思考中..."
	case runtimepkg.EventToolUse:
		return renderRuntimeEventForIM(evt)
	case runtimepkg.EventToolResult:
		return renderRuntimeEventForIM(evt)
	default:
		return ""
	}
}

func (f *FeishuBot) sendFinalReply(sessionID string, turnID uint64) error {
	rc, _, startedAt, finalText, ok, hasStructuredProgress := f.finalizeProgressTurn(sessionID, turnID)
	if !ok {
		log.Printf("[Feishu] sendFinalReply: no progress state found session=%s turn=%d", sessionID, turnID)
		return nil
	}
	if finalized := strings.TrimSpace(strings.TrimPrefix(finalText, "【本轮已结束，可直接回复继续】\n")); finalized == "已完成。" || finalized == "本轮处理已完成。" || finalized == "" {
		if recovered := f.recoverFinalAssistantText(sessionID, startedAt); recovered != "" {
			finalText = feishuFinalizeText(recovered, false)
		}
	}
	trimmed := strings.TrimSpace(strings.TrimPrefix(finalText, "【本轮已结束，可直接回复继续】\n"))
	if trimmed == "" {
		log.Printf("[Feishu] sendFinalReply: final text is empty session=%s turn=%d", sessionID, turnID)
		return nil
	}
	if !hasStructuredProgress {
		return f.sendReferencedAttachments(rc, finalText)
	}
	if err := f.sendFinalOutputToReplyContext(rc, finalText); err != nil {
		return err
	}
	return f.sendReferencedAttachments(rc, finalText)
}
func (f *FeishuBot) recoverFinalAssistantText(sessionID string, startedAt time.Time) string {
	if f.config.SessMgr == nil {
		return ""
	}
	events := f.config.SessMgr.RecentRuntimeEvents(sessionID)
	if len(events) == 0 {
		return ""
	}
	var text string
	for _, evt := range events {
		if evt.Type != runtimepkg.EventAssistantText || strings.TrimSpace(evt.Text) == "" {
			continue
		}
		if !startedAt.IsZero() && evt.Timestamp.Before(startedAt) {
			continue
		}
		text = appendAssistantText(text, evt.Text)
	}
	if text != "" {
		log.Printf("[Feishu] recovered final assistant text from manager buffer session=%s chars=%d", sessionID, len([]rune(text)))
	}
	return text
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

var fileRefPattern = regexp.MustCompile(`((?:/|\.{1,2}/|~/)[A-Za-z0-9._~/-]+)`)

func extractExistingFileRefs(text string) []string {
	matches := fileRefPattern.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	refs := make([]string, 0, len(matches))
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		candidate := strings.TrimSpace(match[1])
		candidate = strings.Trim(candidate, ".,:;!\"'")
		if candidate == "" || !isPathLike(candidate) {
			continue
		}
		resolved := expandHomePath(candidate)
		info, err := os.Stat(resolved)
		if err != nil || info.IsDir() {
			continue
		}
		if _, ok := seen[resolved]; ok {
			continue
		}
		seen[resolved] = struct{}{}
		refs = append(refs, resolved)
	}
	return refs
}

func isImagePath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tiff", ".ico":
		return true
	default:
		return false
	}
}

func expandHomePath(path string) string {
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
	}
	return path
}

func (f *FeishuBot) sendReferencedAttachments(rc feishuReplyContext, output string) error {
	if rc.chatID == "" {
		return nil
	}
	refs := extractExistingFileRefs(output)
	if len(refs) == 0 {
		return nil
	}
	var firstErr error
	for _, ref := range refs {
		var err error
		if isImagePath(ref) {
			err = f.sendImageToChat(context.Background(), rc.chatID, ref)
		} else {
			err = f.sendFileToChat(context.Background(), rc.chatID, ref)
		}
		if err != nil {
			log.Printf("[Feishu] send referenced attachment failed path=%s err=%v", ref, err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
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

// buildSessionCard creates a commandResult card for a session with action buttons.
func (f *FeishuBot) buildSessionCard(title, template string, sess *core.Session) commandResult {
	content := fmt.Sprintf("**名称**: %s\n**引擎**: %s\n**状态**: %s\n**工作目录**: %s",
		sess.Name, sess.AgentType, sess.Status, sess.Workspace)
	fallback := fmt.Sprintf("%s: '%s' [%s] (%s)", title, sess.Name, sess.AgentType, truncateID(sess.ID))
	return commandResult{
		Title: title, Template: template,
		Content: content,
		Actions: []cardAction{
			{Tag: "button", Text: "暂停", Type: "default", Value: map[string]string{"action": "pause", "session_id": sess.ID}},
			{Tag: "button", Text: "停止", Type: "danger", Value: map[string]string{"action": "stop", "session_id": sess.ID}},
		},
		Fallback: fallback,
	}
}

// buildModeCard creates a commandResult card for the approval mode view with mode-switch buttons.
func (f *FeishuBot) buildModeCard(agentType, currentMode string) commandResult {
	modeNames := []string{"strict", "moderate", "permissive"}
	actions := make([]cardAction, 0, 3)
	for _, m := range modeNames {
		btnType := "default"
		if m == currentMode {
			btnType = "primary"
		}
		actions = append(actions, cardAction{
			Tag: "button", Text: m, Type: btnType,
			Value: map[string]string{"action": "mode", "mode": m},
		})
	}
	return commandResult{
		Title: "审批模式", Template: "blue",
		Content:  fmt.Sprintf("**引擎**: %s\n**当前模式**: `%s`", agentType, currentMode),
		Actions:  actions,
		Fallback: fmt.Sprintf("引擎: %s | 审批模式: %s", agentType, currentMode),
	}
}

func (f *FeishuBot) buildModelCard(agentType, currentModel string) commandResult {
	models := modelOptionsForAgent(core.AgentType(agentType), currentModel, f.config.SessMgr.GetDefaultModelForAgent(core.AgentType(agentType)))
	actions := make([]cardAction, 0, len(models))
	for _, m := range models {
		btnType := "default"
		if m == currentModel {
			btnType = "primary"
		}
		actions = append(actions, cardAction{
			Tag: "button", Text: m, Type: btnType,
			Value: map[string]string{"action": "model", "model": m},
		})
	}
	content := fmt.Sprintf("**引擎**: %s\n**当前模型**: `%s`", agentType, currentModel)
	if currentModel == "" {
		content = fmt.Sprintf("**引擎**: %s\n**当前模型**: 使用默认模型", agentType)
	}
	content += "\n\n_候选项来自当前会话/默认配置和本机 CLI 可接受的常用模型标识。选择后会立即重建当前会话。_"
	return commandResult{
		Title: "模型选择", Template: "indigo",
		Content:  content,
		Actions:  actions,
		Fallback: strings.TrimSpace(fmt.Sprintf("引擎: %s | 当前模型: %s", agentType, currentModel)),
	}
}

func modelOptionsForAgent(agentType core.AgentType, currentModel string, defaultModel string) []string {
	seen := make(map[string]struct{})
	add := func(dst *[]string, v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		*dst = append(*dst, v)
	}
	var out []string
	for _, v := range providerModelOptionsForAgent(agentType) {
		add(&out, v)
	}
	add(&out, currentModel)
	add(&out, defaultModel)
	return out
}

func providerModelOptionsForAgent(agentType core.AgentType) []string {
	baseURL, apiKey, err := codexProviderAuth()
	if err != nil || baseURL == "" || apiKey == "" {
		return nil
	}
	models, err := fetchProviderModels(baseURL, apiKey)
	if err != nil {
		return nil
	}
	var out []string
	for _, m := range models {
		switch agentType {
		case core.AgentClaude:
			if strings.HasPrefix(m, "claude-") {
				out = append(out, m)
			}
		case core.AgentCodex:
			if strings.HasPrefix(m, "gpt-") || strings.HasPrefix(m, "o") {
				out = append(out, m)
			}
		}
	}
	return out
}

func codexProviderAuth() (string, string, error) {
	authBytes, err := os.ReadFile("/home/jhz/.codex/auth.json")
	if err != nil {
		return "", "", err
	}
	var auth map[string]string
	if err := json.Unmarshal(authBytes, &auth); err != nil {
		return "", "", err
	}
	apiKey := strings.TrimSpace(auth["OPENAI_API_KEY"])
	if apiKey == "" {
		return "", "", fmt.Errorf("OPENAI_API_KEY missing")
	}
	cfgBytes, err := os.ReadFile("/home/jhz/.codex/config.toml")
	if err != nil {
		return "", "", err
	}
	baseURL := ""
	for _, line := range strings.Split(string(cfgBytes), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "base_url") {
			parts := strings.SplitN(line, "=", 2)
			if len(parts) == 2 {
				baseURL = strings.Trim(strings.TrimSpace(parts[1]), "\"")
				break
			}
		}
	}
	return strings.TrimRight(baseURL, "/"), apiKey, nil
}

func fetchProviderModels(baseURL, apiKey string) ([]string, error) {
	req, err := http.NewRequest(http.MethodGet, baseURL+"/v1/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	models := make([]string, 0, len(payload.Data))
	for _, item := range payload.Data {
		if strings.TrimSpace(item.ID) != "" {
			models = append(models, item.ID)
		}
	}
	return models, nil
}

func renderRuntimeEventForIM(evt runtimepkg.Event) string {
	switch evt.Type {
	case runtimepkg.EventAssistantText:
		return evt.Text
	case runtimepkg.EventAssistantThinking:
		return "💭 思考中..."
	case runtimepkg.EventToolUse:
		name := evt.ToolName
		if name == "" {
			name = "工具"
		}
		if evt.ToolInput == "" {
			return fmt.Sprintf("🔧 调用 %s", name)
		}
		// Show a one-line preview of the input.
		input := strings.TrimSpace(evt.ToolInput)
		firstLine := input
		if idx := strings.Index(input, "\n"); idx >= 0 {
			firstLine = input[:idx]
		}
		if len([]rune(firstLine)) > 80 {
			firstLine = string([]rune(firstLine)[:77]) + "..."
		}
		return fmt.Sprintf("🔧 调用 %s: %s", name, firstLine)
	case runtimepkg.EventToolResult:
		name := evt.ToolName
		if name == "" {
			name = "工具"
		}
		result := strings.TrimSpace(evt.ToolResult)
		runeCount := len([]rune(result))
		if runeCount == 0 {
			return fmt.Sprintf("🧾 %s: 完成", name)
		}
		// For short results, show inline; for long ones, just show summary.
		if runeCount <= 200 {
			return fmt.Sprintf("🧾 %s: %s", name, result)
		}
		// Show first 2 lines as preview + total length.
		lines := strings.SplitN(result, "\n", 3)
		preview := lines[0]
		if len(lines) > 1 && len([]rune(preview))+len([]rune(lines[1])) < 120 {
			preview += "\n" + lines[1]
		}
		if len([]rune(preview)) > 120 {
			preview = string([]rune(preview)[:117]) + "..."
		}
		return fmt.Sprintf("🧾 %s:\n%s\n... (共 %d 字)", name, preview, runeCount)
	case runtimepkg.EventSessionError:
		if evt.Err != nil {
			return "❌ 会话错误: " + evt.Err.Error()
		}
		return "❌ 会话错误"
	default:
		return ""
	}
}

// renderProgressItemAsText renders a progressItem as a short plain-text line,
// used when the card mode fails and we fall back to text output.
func renderProgressItemAsText(item progressItem) string {
	switch item.Kind {
	case progressThinking:
		if item.Text == "" {
			return ""
		}
		return "💭 思考中"
	case progressToolUse:
		name := item.ToolName
		if name == "" {
			name = "工具"
		}
		return fmt.Sprintf("🔧 调用 %s", name)
	case progressToolResult:
		name := item.ToolName
		if name == "" {
			name = "工具"
		}
		meta := ""
		if item.Success != nil {
			if *item.Success {
				meta = " 成功"
			} else {
				meta = " 失败"
			}
		}
		runeCount := len([]rune(item.Text))
		if runeCount > 0 {
			meta += fmt.Sprintf(" (%d字)", runeCount)
		}
		return fmt.Sprintf("🧾 结果 %s%s", name, meta)
	case progressError:
		return "❌ " + item.Text
	default:
		return ""
	}
}

// isPathLike returns true if s looks like a filesystem path rather than a plain name.
func isPathLike(s string) bool {
	return strings.HasPrefix(s, "/") || strings.HasPrefix(s, "./") || strings.HasPrefix(s, "~") || strings.HasPrefix(s, "../")
}

// pathBase extracts the last directory component from a path for use as a session name.
func pathBase(p string) string {
	p = strings.TrimRight(p, "/")
	base := filepath.Base(p)
	if base == "." || base == "/" || base == "" {
		return "session"
	}
	return base
}

func (f *FeishuBot) feishuHandleNew(openID string, args []string) commandResult {
	if len(args) < 2 {
		return commandResult{
			Title: "用法提示", Template: "blue",
			Content:  "用法: `/new <claude|codex> <名称> [工作目录]`",
			Fallback: "用法: /new <claude|codex> <名称> [工作目录]",
		}
	}

	agentType := core.AgentType(args[0])
	if agentType != core.AgentClaude && agentType != core.AgentCodex {
		return commandResult{
			Title: "参数错误", Template: "red",
			Content:  "引擎类型必须是 `claude` 或 `codex`",
			Fallback: "引擎类型必须是 'claude' 或 'codex'",
		}
	}

	name := args[1]
	workspace := ""

	// If the second arg looks like a path, treat it as workspace and derive name from it
	if isPathLike(name) {
		workspace = name
		name = pathBase(workspace)
	} else {
		workspace = "~/projects/" + name
		if len(args) > 2 {
			workspace = args[2]
		}
	}

	sess, err := f.config.SessMgr.CreateSession(name, agentType, workspace)
	if err != nil {
		return commandResult{
			Title: "创建失败", Template: "red",
			Content:  fmt.Sprintf("创建会话失败: %v", err),
			Fallback: fmt.Sprintf("创建会话失败: %v", err),
		}
	}

	f.setActiveSession(openID, sess.ID)
	content := fmt.Sprintf("**名称**: %s\n**引擎**: %s\n**工作目录**: %s\n**会话ID**: `%s`", name, agentType, workspace, truncateID(sess.ID))
	fallback := fmt.Sprintf("已创建会话 '%s' (%s) 在 %s\n会话ID: %s", name, agentType, workspace, sess.ID)
	return commandResult{
		Title: "会话已创建", Template: "green",
		Content: content,
		Actions: []cardAction{
			{Tag: "button", Text: "查看列表", Type: "default", Value: map[string]string{"action": "list"}},
		},
		Fallback: fallback,
	}
}

func (f *FeishuBot) feishuHandleList(openID string) commandResult {
	sessions := f.config.SessMgr.ListSessions()
	if len(sessions) == 0 {
		return commandResult{
			Title: "无活跃会话", Template: "blue",
			Content:  "当前没有任何活跃会话，点击下方按钮创建。",
			Actions:  []cardAction{{Tag: "button", Text: "创建新会话", Type: "primary", Value: map[string]string{"action": "new_prompt"}}},
			Fallback: "没有活跃的会话。",
		}
	}

	current := f.getActiveSession(openID)
	var sb strings.Builder
	actions := make([]cardAction, 0, 5)
	for i, s := range sessions {
		marker := " "
		if s.ID == current {
			marker = " **\\***"
		}
		sb.WriteString(fmt.Sprintf("%d.%s `%s` [%s] %s | %s | %s\n",
			i+1, marker, s.Name, s.AgentType, s.Status,
			sessionWorkspaceLabel(s.Workspace), sessionTimeLabel(s.CreatedAt)))
		if len(actions) < 5 {
			actions = append(actions, cardAction{
				Tag: "button", Text: fmt.Sprintf("切换 %s", s.Name),
				Type: func() string {
					if s.ID == current {
						return "primary"
					}
					return "default"
				}(),
				Value: map[string]string{"action": "switch", "session_id": s.ID},
			})
		}
	}
	sb.WriteString("\\* = 当前会话")
	fallback := "会话列表：\n"
	for i, s := range sessions {
		fallback += formatSessionListLineActive(i+1, s.ID == current, s.Name, string(s.AgentType), string(s.Status), s.Workspace, s.CreatedAt, s.ID) + "\n"
	}
	fallback += "* 表示当前会话\n使用 /switch <序号|名称|会话ID前缀> 切换。"

	return commandResult{
		Title: "会话列表", Template: "blue",
		Content:  sb.String(),
		Actions:  actions,
		Fallback: fallback,
	}
}

func (f *FeishuBot) feishuHandleSwitch(openID string, args []string) commandResult {
	if len(args) < 1 {
		return commandResult{
			Title: "用法提示", Template: "blue",
			Content:  "用法: `/switch <序号|名称|会话ID前缀>`",
			Fallback: "用法: /switch <序号|名称|会话ID前缀>",
		}
	}

	sessions := f.config.SessMgr.ListSessions()
	target := strings.TrimSpace(args[0])
	if idx, err := strconv.Atoi(target); err == nil {
		if idx >= 1 && idx <= len(sessions) {
			s := sessions[idx-1]
			f.setActiveSession(openID, s.ID)
			return f.buildSessionCard("已切换会话", "green", s)
		}
		return commandResult{
			Title: "切换失败", Template: "red",
			Content:  "序号超出范围。先用 /list 查看可选会话。",
			Actions:  []cardAction{{Tag: "button", Text: "查看列表", Type: "default", Value: map[string]string{"action": "list"}}},
			Fallback: "序号超出范围。先用 /list 查看可选会话。",
		}
	}
	matches := findSessionsByNameOrPrefix(target, sessions)
	if len(matches) == 1 {
		s := matches[0]
		f.setActiveSession(openID, s.ID)
		return f.buildSessionCard("已切换会话", "green", s)
	}
	if len(matches) > 1 {
		var sb strings.Builder
		sb.WriteString("匹配到多个会话，请用序号切换：\n")
		current := f.getActiveSession(openID)
		fallback := "匹配到多个会话，请用序号切换：\n"
		for i, s := range sessions {
			for _, m := range matches {
				if s.ID == m.ID {
					sb.WriteString(fmt.Sprintf("%d. `%s` [%s]\n", i+1, s.Name, s.AgentType))
					fallback += formatSessionListLineActive(i+1, s.ID == current, s.Name, string(s.AgentType), string(s.Status), s.Workspace, s.CreatedAt, s.ID) + "\n"
				}
			}
		}
		return commandResult{
			Title: "多个匹配", Template: "orange",
			Content:  sb.String(),
			Fallback: strings.TrimSpace(fallback),
		}
	}
	return commandResult{
		Title: "未找到", Template: "red",
		Content:  "未找到会话。先用 /list 查看可选会话。",
		Actions:  []cardAction{{Tag: "button", Text: "查看列表", Type: "default", Value: map[string]string{"action": "list"}}},
		Fallback: "未找到会话。先用 /list 查看可选会话。",
	}
}

func (f *FeishuBot) feishuHandleStop(openID string) commandResult {
	sessID := f.getActiveSession(openID)
	if sessID == "" {
		return commandResult{
			Title: "无活跃会话", Template: "orange",
			Content:  "请先使用 /switch 切换到一个会话。",
			Actions:  []cardAction{{Tag: "button", Text: "查看列表", Type: "default", Value: map[string]string{"action": "list"}}},
			Fallback: "没有活跃会话。请先使用 /switch 切换。",
		}
	}
	sess, _ := f.config.SessMgr.GetSession(sessID)
	if err := f.config.SessMgr.StopSession(sessID); err != nil {
		return commandResult{
			Title: "停止失败", Template: "red",
			Content:  fmt.Sprintf("错误: %v", err),
			Fallback: fmt.Sprintf("错误: %v", err),
		}
	}
	f.setActiveSession(openID, "")
	name := truncateID(sessID)
	if sess != nil {
		name = sess.Name
	}
	return commandResult{
		Title: "会话已停止", Template: "red",
		Content:  fmt.Sprintf("会话 `%s` 已停止运行。", name),
		Actions:  []cardAction{{Tag: "button", Text: "查看列表", Type: "default", Value: map[string]string{"action": "list"}}},
		Fallback: "会话已停止。",
	}
}

func (f *FeishuBot) feishuHandlePause(openID string) commandResult {
	sessID := f.getActiveSession(openID)
	if sessID == "" {
		return commandResult{
			Title: "无活跃会话", Template: "orange",
			Content:  "请先使用 /switch 切换到一个会话。",
			Actions:  []cardAction{{Tag: "button", Text: "查看列表", Type: "default", Value: map[string]string{"action": "list"}}},
			Fallback: "没有活跃会话。请先使用 /switch 切换。",
		}
	}
	if err := f.config.SessMgr.PauseSession(sessID); err != nil {
		return commandResult{
			Title: "暂停失败", Template: "red",
			Content:  fmt.Sprintf("错误: %v", err),
			Fallback: fmt.Sprintf("错误: %v", err),
		}
	}
	return commandResult{
		Title: "会话已暂停", Template: "orange",
		Content:  fmt.Sprintf("会话已暂停，点击下方按钮恢复。"),
		Actions:  []cardAction{{Tag: "button", Text: "恢复", Type: "primary", Value: map[string]string{"action": "resume", "session_id": sessID}}},
		Fallback: "会话已暂停。",
	}
}

func (f *FeishuBot) feishuHandleResume(openID string) commandResult {
	sessID := f.getActiveSession(openID)
	if sessID == "" {
		return commandResult{
			Title: "无活跃会话", Template: "orange",
			Content:  "请先使用 /switch 切换到一个会话。",
			Actions:  []cardAction{{Tag: "button", Text: "查看列表", Type: "default", Value: map[string]string{"action": "list"}}},
			Fallback: "没有活跃会话。请先使用 /switch 切换。",
		}
	}
	if err := f.config.SessMgr.ResumeSession(sessID); err != nil {
		return commandResult{
			Title: "恢复失败", Template: "red",
			Content:  fmt.Sprintf("错误: %v", err),
			Fallback: fmt.Sprintf("错误: %v", err),
		}
	}
	return commandResult{
		Title: "会话已恢复", Template: "green",
		Content: "会话已恢复运行。",
		Actions: []cardAction{
			{Tag: "button", Text: "暂停", Type: "default", Value: map[string]string{"action": "pause", "session_id": sessID}},
			{Tag: "button", Text: "停止", Type: "danger", Value: map[string]string{"action": "stop", "session_id": sessID}},
		},
		Fallback: "会话已恢复。",
	}
}

func (f *FeishuBot) feishuHandleDir(openID string) commandResult {
	sessID := f.getActiveSession(openID)
	if sessID == "" {
		return commandResult{
			Title: "无活跃会话", Template: "orange",
			Content:  "请先使用 /switch 切换到一个会话。",
			Actions:  []cardAction{{Tag: "button", Text: "查看列表", Type: "default", Value: map[string]string{"action": "list"}}},
			Fallback: "没有活跃会话。请先使用 /switch 切换。",
		}
	}
	sess, err := f.config.SessMgr.GetSession(sessID)
	if err != nil {
		return commandResult{
			Title: "查询失败", Template: "red",
			Content:  fmt.Sprintf("错误: %v", err),
			Fallback: fmt.Sprintf("错误: %v", err),
		}
	}
	return commandResult{
		Title: "工作目录", Template: "turquoise",
		Content:  fmt.Sprintf("`%s`", sess.Workspace),
		Actions:  []cardAction{{Tag: "button", Text: "查看模式", Type: "default", Value: map[string]string{"action": "mode"}}},
		Fallback: fmt.Sprintf("工作目录: %s", sess.Workspace),
	}
}

func (f *FeishuBot) feishuHandleMode(openID string, args []string) commandResult {
	sessID := f.getActiveSession(openID)
	if sessID == "" {
		return commandResult{
			Title: "无活跃会话", Template: "orange",
			Content:  "请先使用 /switch 切换到一个会话。",
			Actions:  []cardAction{{Tag: "button", Text: "查看列表", Type: "default", Value: map[string]string{"action": "list"}}},
			Fallback: "没有活跃会话。请先使用 /switch 切换。",
		}
	}
	sess, _ := f.config.SessMgr.GetSession(sessID)
	if sess == nil {
		return commandResult{
			Title: "错误", Template: "red",
			Content:  "会话未找到。",
			Fallback: "会话未找到。",
		}
	}
	if len(args) > 0 {
		mode := args[0]
		if mode != "strict" && mode != "moderate" && mode != "permissive" {
			return commandResult{
				Title: "无效模式", Template: "red",
				Content:  "请使用: `strict`、`moderate` 或 `permissive`",
				Fallback: "无效模式。请使用: strict、moderate 或 permissive",
			}
		}
		if err := f.config.SessMgr.SetApprovalMode(sessID, mode); err != nil {
			return commandResult{
				Title: "设置失败", Template: "red",
				Content:  fmt.Sprintf("错误: %v", err),
				Fallback: fmt.Sprintf("错误: %v", err),
			}
		}
		if f.config.HookMgr != nil {
			f.config.HookMgr.SetSessionMode(sessID, mode)
		}
		currentMode := mode
		return f.buildModeCard(string(sess.AgentType), currentMode)
	}
	currentMode := sess.ApprovalMode
	if currentMode == "" {
		currentMode = "moderate"
	}
	return f.buildModeCard(string(sess.AgentType), currentMode)
}

func (f *FeishuBot) feishuHandleModel(openID string, args []string) commandResult {
	sessID := f.getActiveSession(openID)
	if sessID == "" {
		return commandResult{
			Title: "无活跃会话", Template: "orange",
			Content:  "请先使用 /switch 切换到一个会话。",
			Actions:  []cardAction{{Tag: "button", Text: "查看列表", Type: "default", Value: map[string]string{"action": "list"}}},
			Fallback: "没有活跃会话。请先使用 /switch 切换。",
		}
	}
	sess, err := f.config.SessMgr.GetSession(sessID)
	if err != nil || sess == nil {
		return commandResult{
			Title: "错误", Template: "red",
			Content:  "会话未找到。",
			Fallback: "会话未找到。",
		}
	}
	if len(args) > 0 {
		model := strings.TrimSpace(args[0])
		if err := f.config.SessMgr.SetSessionModel(sessID, model); err != nil {
			return commandResult{
				Title: "设置失败", Template: "red",
				Content:  fmt.Sprintf("错误: %v", err),
				Fallback: fmt.Sprintf("错误: %v", err),
			}
		}
		sess.Model = model
		return commandResult{
			Title: "模型已更新", Template: "green",
			Content:  fmt.Sprintf("**引擎**: %s\n**当前模型**: `%s`\n\n已重建当前会话，新模型现在生效。", sess.AgentType, model),
			Fallback: fmt.Sprintf("模型已更新为 %s，已立即生效", model),
		}
	}
	return f.buildModelCard(string(sess.AgentType), sess.Model)
}

func (f *FeishuBot) feishuHandleReview(openID string, args []string) commandResult {
	sessID := f.getActiveSession(openID)
	if sessID == "" {
		return commandResult{
			Title: "无活跃会话", Template: "orange",
			Content:  "请先使用 /switch 切换到一个会话。",
			Actions:  []cardAction{{Tag: "button", Text: "查看列表", Type: "default", Value: map[string]string{"action": "list"}}},
			Fallback: "没有活跃会话。请先使用 /switch 切换。",
		}
	}

	var agentType core.AgentType
	if len(args) > 0 {
		agentType = core.AgentType(args[0])
		if agentType != core.AgentClaude && agentType != core.AgentCodex {
			return commandResult{
				Title: "参数错误", Template: "red",
				Content:  "审查引擎必须是 `claude` 或 `codex`。留空则自动选择。",
				Fallback: "审查引擎必须是 'claude' 或 'codex'。留空则自动选择。",
			}
		}
	}

	output, err := f.config.SessMgr.ReviewCode(sessID, agentType)
	if err != nil {
		return commandResult{
			Title: "审查失败", Template: "red",
			Content:  fmt.Sprintf("代码审查失败: %v", err),
			Fallback: fmt.Sprintf("代码审查失败: %v", err),
		}
	}
	cardContent := output
	fallbackContent := output
	if len(output) > 2000 {
		cardContent = output[:2000] + "\n... (审查已截断)"
		fallbackContent = output[:2000] + "\n... (审查已截断)"
	}
	return commandResult{
		Title: "代码审查结果", Template: "blue",
		Content:  cardContent,
		Fallback: fmt.Sprintf("代码审查结果:\n%s", fallbackContent),
	}
}

func (f *FeishuBot) feishuHelpResult() commandResult {
	content := "| 命令 | 说明 |\n|------|------|\n" +
		"| `/new <claude|codex> <名称> [目录]` | 创建新会话 |\n" +
		"| `/list` | 列出会话 |\n" +
		"| `/switch <序号|ID前缀>` | 切换活跃会话 |\n" +
		"| `/pause` | 暂停活跃会话 |\n" +
		"| `/resume` | 恢复活跃会话 |\n" +
		"| `/stop` | 停止活跃会话 |\n" +
		"| `/dir` | 显示工作目录 |\n" +
		"| `/mode [strict|moderate|permissive]` | 显示/设置审批模式 |\n" +
		"| `/model [name]` | 显示/切换当前会话模型 |\n" +
		"| `/review [claude|codex]` | 用另一引擎进行代码审查 |\n" +
		"| `/help` | 显示帮助 |\n\n" +
		"其他文本将作为输入发送到活跃会话。"

	fallback := "rhcode - 托管式远程编程\n\n" +
		"命令:\n" +
		"  /new <claude|codex> <名称> [目录]  创建新会话\n" +
		"  /list                              列出会话\n" +
		"  /switch <序号|ID前缀>              切换活跃会话\n" +
		"  /pause                             暂停活跃会话\n" +
		"  /resume                            恢复活跃会话\n" +
		"  /stop                              停止活跃会话\n" +
		"  /dir                               显示工作目录\n" +
		"  /mode [strict|moderate|permissive] 显示/设置审批模式\n" +
		"  /model [name]                      显示/切换当前会话模型\n" +
		"  /review [claude|codex]             用另一引擎进行代码审查\n" +
		"  /help                              显示帮助\n\n" +
		"其他文本将作为输入发送到活跃会话。"

	return commandResult{
		Title: "rhcode 命令帮助", Template: "blue",
		Content: content,
		Actions: []cardAction{
			{Tag: "button", Text: "创建新会话", Type: "primary", Value: map[string]string{"action": "new_prompt"}},
			{Tag: "button", Text: "查看列表", Type: "default", Value: map[string]string{"action": "list"}},
		},
		Fallback: fallback,
	}
}
