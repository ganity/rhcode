package channel

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	runtimepkg "github.com/user/rhcode/internal/runtime"
)

type feishuReplyContext struct {
	chatID    string
	messageID string
	openID    string
}

type feishuReplyMode string

const (
	feishuReplyModeCard feishuReplyMode = "card"
	feishuReplyModeText feishuReplyMode = "text"
)

type feishuProgressState struct {
	turnID          uint64
	mode            feishuReplyMode
	replyCtx        feishuReplyContext
	messageID       string
	startedAt       time.Time
	lastTextSentAt  time.Time
	lastTextSent    string
	lastAssistantAt time.Time
	acc             turnAccumulator
	previewText     string
	lastPreviewSent string
}

func (f *FeishuBot) beginProgressTurn(sessionID string, rc feishuReplyContext) uint64 {
	f.progressMu.Lock()
	defer f.progressMu.Unlock()
	turnID := f.turnSeq[sessionID] + 1
	f.turnSeq[sessionID] = turnID
	f.progress[sessionID] = &feishuProgressState{
		turnID:    turnID,
		mode:      feishuReplyModeText,
		replyCtx:  rc,
		startedAt: time.Now(),
	}
	return turnID
}

func (f *FeishuBot) getProgressSnapshot(sessionID string) (feishuProgressState, bool) {
	f.progressMu.Lock()
	defer f.progressMu.Unlock()
	state := f.progress[sessionID]
	if state == nil {
		return feishuProgressState{}, false
	}
	snap := *state
	snap.acc.items = append([]progressItem(nil), state.acc.items...)
	return snap, true
}

func (f *FeishuBot) setProgressMode(sessionID string, turnID uint64, mode feishuReplyMode) {
	f.progressMu.Lock()
	defer f.progressMu.Unlock()
	state := f.progress[sessionID]
	if state == nil || state.turnID != turnID {
		return
	}
	state.mode = mode
}

func (f *FeishuBot) setProgressMessageID(sessionID string, turnID uint64, messageID string) {
	f.progressMu.Lock()
	defer f.progressMu.Unlock()
	state := f.progress[sessionID]
	if state == nil || state.turnID != turnID {
		return
	}
	state.messageID = messageID
}

func (f *FeishuBot) shouldSendTextProgress(sessionID string, turnID uint64, msg string, minInterval time.Duration) bool {
	f.progressMu.Lock()
	defer f.progressMu.Unlock()
	state := f.progress[sessionID]
	if state == nil || state.turnID != turnID {
		return false
	}
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return false
	}
	now := time.Now()
	if state.lastTextSent == msg && now.Sub(state.lastTextSentAt) < minInterval {
		return false
	}
	if !state.lastTextSentAt.IsZero() && now.Sub(state.lastTextSentAt) < minInterval {
		return false
	}
	state.lastTextSentAt = now
	state.lastTextSent = msg
	return true
}

func (f *FeishuBot) shouldSendAssistantText(sessionID string, turnID uint64, text string) bool {
	f.progressMu.Lock()
	defer f.progressMu.Unlock()
	state := f.progress[sessionID]
	if state == nil || state.turnID != turnID {
		return false
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	now := time.Now()
	if now.Sub(state.lastAssistantAt) < 200*time.Millisecond {
		return false
	}
	state.lastAssistantAt = now
	return true
}
func (f *FeishuBot) shouldUpdatePreviewCard(sessionID string, turnID uint64, preview string, minInterval time.Duration, minDelta int) bool {
	f.progressMu.Lock()
	defer f.progressMu.Unlock()
	state := f.progress[sessionID]
	if state == nil || state.turnID != turnID {
		return false
	}
	preview = strings.TrimSpace(preview)
	if preview == "" {
		return false
	}
	now := time.Now()
	if state.lastPreviewSent == "" {
		state.lastPreviewSent = preview
		state.lastTextSentAt = now
		return true
	}
	if len([]rune(preview))-len([]rune(state.lastPreviewSent)) < minDelta && now.Sub(state.lastTextSentAt) < minInterval {
		return false
	}
	if preview == state.lastPreviewSent {
		return false
	}
	state.lastPreviewSent = preview
	state.lastTextSentAt = now
	return true
}

func (f *FeishuBot) recordProgressEvent(sessionID string, evt runtimepkg.Event) {
	f.progressMu.Lock()
	defer f.progressMu.Unlock()
	state := f.progress[sessionID]
	if state == nil {
		state = &feishuProgressState{}
		f.progress[sessionID] = state
	}
	state.acc.applyEvent(evt, 8)
	if evt.Type == runtimepkg.EventAssistantText && strings.TrimSpace(evt.Text) != "" {
		state.previewText = appendAssistantText(state.previewText, evt.Text)
	}
}

func (f *FeishuBot) sendOrUpdateProgressCard(ctx context.Context, sessionID string, turnID uint64, done bool) error {
	state, ok := f.getProgressSnapshot(sessionID)
	if !ok || state.turnID != turnID || state.mode != feishuReplyModeCard {
		return nil
	}
	rc := state.replyCtx
	messageID := state.messageID
	items := state.acc.items
	previewText := strings.TrimSpace(state.previewText)

	title := "处理中"
	template := "blue"
	footer := ""
	if done {
		if state.acc.errorText != "" {
			title = "执行失败"
			template = "red"
			footer = "本过程卡片已停止更新（失败），详细信息见下一条消息。"
		} else {
			title = "已完成"
			template = "green"
			footer = "本过程卡片已停止更新，完整答复见下一条消息。"
		}
	}
	cardJSON := buildStructuredProgressCardJSON(title, template, items, previewText, footer)

	// If card content exceeds the size limit, rebuild with compact items.
	if len(cardJSON) > feishuProgressCardLimit {
		compact := make([]progressItem, len(items))
		for i, it := range items {
			compact[i] = compactProgressItem(it)
		}
		cardJSON = buildStructuredProgressCardJSON(title, template, compact, previewText, footer)
		log.Printf("[Feishu] progress card too large (%d bytes), rebuilt with compact items session=%s", len(cardJSON), sessionID)
	}

	if messageID == "" {
		if rc.messageID == "" {
			return fmt.Errorf("feishu progress card requires reply message id")
		}
		msgID, err := f.replyCard(ctx, rc, cardJSON)
		if err != nil {
			return err
		}
		f.setProgressMessageID(sessionID, turnID, msgID)
		return nil
	}
	return f.patchCard(ctx, messageID, cardJSON)
}

// compactProgressItem returns a more concise version of a progress item for
// when the card content would exceed Feishu's size limits.
func compactProgressItem(item progressItem) progressItem {
	c := item
	if len([]rune(c.Text)) > 200 {
		c.Text = summarizeLongText(c.Text, 200)
	}
	return c
}

func buildStructuredProgressCardJSON(title, template string, items []progressItem, previewText string, footer string) string {
	elements := make([]map[string]any, 0, len(items)*2+3)
	if previewText != "" {
		elements = append(elements, map[string]any{
			"tag":     "markdown",
			"content": formatProgressPreview(previewText),
		})
		if len(items) > 0 {
			elements = append(elements, map[string]any{"tag": "hr"})
		}
	}
	if len(items) == 0 && previewText == "" {
		elements = append(elements, map[string]any{
			"tag":     "markdown",
			"content": "已发送到会话，处理中...",
		})
	} else if len(items) > 0 {
		for i, item := range items {
			elements = append(elements, renderProgressItemElement(item))
			if i < len(items)-1 {
				elements = append(elements, map[string]any{"tag": "hr"})
			}
		}
	}
	if footer != "" {
		elements = append(elements, map[string]any{"tag": "hr"})
		elements = append(elements, map[string]any{
			"tag":     "markdown",
			"content": footer,
		})
	}
	card := map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"title":    map[string]string{"tag": "plain_text", "content": title},
			"template": template,
		},
		"elements": elements,
	}
	b, _ := json.Marshal(card)
	return string(b)
}

func formatProgressPreview(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if len([]rune(text)) > 1600 {
		text = summarizeLongText(text, 1600)
	}
	return text
}

func renderProgressItemElement(item progressItem) map[string]any {
	switch item.Kind {
	case progressThinking:
		return map[string]any{
			"tag":     "markdown",
			"content": "💭 **思考**\n" + formatProgressText(item.Text, false),
		}
	case progressToolUse:
		title := "🔧 **工具调用**"
		if item.ToolName != "" {
			title += " `" + escapeInlineCode(item.ToolName) + "`"
		}
		body := formatProgressText(summarizeLongText(item.Text, toolInputDisplayLimit), true)
		if body == "" {
			body = "_无输入_"
		}
		return map[string]any{
			"tag":     "markdown",
			"content": title + "\n" + body,
		}
	case progressToolResult:
		title := "🧾 **工具结果**"
		if item.ToolName != "" {
			title += " `" + escapeInlineCode(item.ToolName) + "`"
		}
		meta := progressResultMeta(item)
		body := formatProgressText(summarizeLongText(item.Text, toolResultDisplayLimit), true)
		if body == "" {
			body = "_无输出_"
		}
		content := title
		if meta != "" {
			content += "\n" + meta
		}
		content += "\n" + body
		return map[string]any{
			"tag":     "markdown",
			"content": content,
		}
	case progressError:
		return map[string]any{
			"tag":     "markdown",
			"content": "❌ **错误**\n" + formatProgressText(item.Text, false),
		}
	default:
		return map[string]any{
			"tag":     "markdown",
			"content": "📌 **更新**\n" + formatProgressText(item.Text, false),
		}
	}
}

func progressResultMeta(item progressItem) string {
	parts := make([]string, 0, 2)
	if item.Success != nil {
		if *item.Success {
			parts = append(parts, "状态: 成功")
		} else {
			parts = append(parts, "状态: 失败")
		}
	} else if item.Status != "" {
		parts = append(parts, "状态: "+item.Status)
	}
	if item.ExitCode != nil {
		parts = append(parts, fmt.Sprintf("退出码: `%d`", *item.ExitCode))
	}
	return strings.Join(parts, " | ")
}

func formatProgressText(text string, block bool) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.Contains(text, "```") {
		return text
	}
	if block || strings.Contains(text, "\n") || len([]rune(text)) > 160 {
		return "```text\n" + text + "\n```"
	}
	return text
}

func escapeInlineCode(text string) string {
	return strings.ReplaceAll(strings.TrimSpace(text), "`", "'")
}

func (f *FeishuBot) finalizeProgressTurn(sessionID string, turnID uint64) (feishuReplyContext, string, time.Time, string, bool, bool) {
	f.progressMu.Lock()
	defer f.progressMu.Unlock()
	state := f.progress[sessionID]
	if state == nil || state.turnID != turnID {
		return feishuReplyContext{}, "", time.Time{}, "", false, false
	}
	finalText := state.acc.finalOutput()
	rc := state.replyCtx
	progressMessageID := state.messageID
	startedAt := state.startedAt
	hasStructuredProgress := state.acc.hasStructuredProgress()
	finalText = feishuFinalizeText(finalText, state.acc.errorText != "")
	delete(f.progress, sessionID)
	return rc, progressMessageID, startedAt, finalText, finalText != "", hasStructuredProgress
}

func feishuFinalizeText(body string, failed bool) string {
	body = strings.TrimSpace(body)
	if failed {
		if body == "" {
			body = "会话执行失败。"
		}
		return "【本轮已结束，执行失败，可直接回复继续】\n" + body
	}
	if body == "" {
		body = "本轮处理已完成。"
	}
	return "【本轮已结束，可直接回复继续】\n" + body
}

// buildCommandCardJSON converts a commandResult into a Feishu interactive card JSON.
func buildCommandCardJSON(result commandResult) string {
	elements := []map[string]any{
		{"tag": "markdown", "content": result.Content},
	}
	if len(result.Actions) > 0 {
		buttons := make([]map[string]any, 0, len(result.Actions))
		for _, a := range result.Actions {
			buttons = append(buttons, map[string]any{
				"tag":   a.Tag,
				"text":  map[string]string{"tag": "plain_text", "content": a.Text},
				"type":  a.Type,
				"value": a.Value,
			})
		}
		elements = append(elements, map[string]any{
			"tag":     "action",
			"actions": buttons,
		})
	}
	card := map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"title":    map[string]string{"tag": "plain_text", "content": result.Title},
			"template": result.Template,
		},
		"elements": elements,
	}
	b, _ := json.Marshal(card)
	return string(b)
}
