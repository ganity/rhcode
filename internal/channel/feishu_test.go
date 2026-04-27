package channel

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/pty"
	runtimepkg "github.com/user/rhcode/internal/runtime"
	"github.com/user/rhcode/internal/session"
	"github.com/user/rhcode/internal/store"
)

func newFeishuTestBot(t *testing.T) *FeishuBot {
	t.Helper()

	s, err := store.NewSQLiteStore(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("failed to create sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	mgr := session.NewManager(session.Config{
		Store:    s,
		PTyMgr:   pty.NewManager(),
		HookBase: "http://localhost:8080",
	})

	return NewFeishuBot(FeishuConfig{
		AppID:      "cli_test",
		AppSecret:  "secret",
		EnableCard: true,
		SessMgr:    mgr,
	})
}

func TestFeishuHelpCommand(t *testing.T) {
	bot := NewFeishuBot(FeishuConfig{})
	reply := bot.handleCommandText("ou_test", "/help")
	if reply.Fallback == "" && reply.Content == "" {
		t.Fatal("expected help text")
	}
}

func TestFeishuNewSessionValidation(t *testing.T) {
	bot := NewFeishuBot(FeishuConfig{})
	reply := bot.handleCommandText("ou_test", "/new")
	if reply.Fallback == "" && reply.Content == "" {
		t.Fatal("expected usage message")
	}
}

func TestFeishuUnknownCommandWithNoSession(t *testing.T) {
	bot := NewFeishuBot(FeishuConfig{})
	reply := bot.handleCommandText("ou_test", "hello")
	if reply.Fallback == "" && reply.Content == "" {
		t.Fatal("expected error message")
	}
}

func TestFeishuListSessions(t *testing.T) {
	bot := newFeishuTestBot(t)

	if _, err := bot.config.SessMgr.CreateSession("demo", core.AgentCodex, t.TempDir()); err != nil {
		t.Fatalf("create session: %v", err)
	}

	reply := bot.handleCommandText("ou_test", "/list")
	if reply.Fallback == "" && reply.Content == "" {
		t.Fatal("expected session list")
	}
}

func TestFeishuBeginProgressTurnResetsState(t *testing.T) {
	bot := NewFeishuBot(FeishuConfig{EnableCard: true})

	first := bot.beginProgressTurn("sess-1", feishuReplyContext{
		chatID:    "chat-1",
		messageID: "msg-1",
		openID:    "ou-1",
	})
	bot.recordProgressEvent("sess-1", runtimepkg.Event{
		Type: runtimepkg.EventAssistantText,
		Text: "first",
	})

	second := bot.beginProgressTurn("sess-1", feishuReplyContext{
		chatID:    "chat-1",
		messageID: "msg-2",
		openID:    "ou-1",
	})

	if second <= first {
		t.Fatalf("second turn id = %d, want > %d", second, first)
	}

	snap, ok := bot.getProgressSnapshot("sess-1")
	if !ok {
		t.Fatal("expected progress snapshot")
	}
	if snap.turnID != second {
		t.Fatalf("turn id = %d, want %d", snap.turnID, second)
	}
	if snap.replyCtx.messageID != "msg-2" {
		t.Fatalf("message id = %q, want %q", snap.replyCtx.messageID, "msg-2")
	}
	if got := snap.acc.finalOutput(); got != "" {
		t.Fatalf("final text = %q, want empty", got)
	}
	if snap.mode != feishuReplyModeText {
		t.Fatalf("mode = %q, want %q", snap.mode, feishuReplyModeText)
	}
}

func TestFeishuSendFinalReplyDoesNotSuppressAssistantText(t *testing.T) {
	bot := NewFeishuBot(FeishuConfig{})
	turnID := bot.beginProgressTurn("sess-1", feishuReplyContext{
		chatID: "chat-1",
		openID: "ou-1",
	})

	bot.recordProgressEvent("sess-1", runtimepkg.Event{
		Type: runtimepkg.EventAssistantText,
		Text: "first chunk",
	})
	bot.recordProgressEvent("sess-1", runtimepkg.Event{
		Type: runtimepkg.EventAssistantText,
		Text: "second chunk",
	})
	bot.recordProgressEvent("sess-1", runtimepkg.Event{
		Type: runtimepkg.EventSessionDone,
	})

	rc, _, _, finalText, ok, hasStructuredProgress := bot.finalizeProgressTurn("sess-1", turnID)
	if !ok {
		t.Fatal("expected finalized turn")
	}
	if rc.chatID != "chat-1" {
		t.Fatalf("chat id = %q, want %q", rc.chatID, "chat-1")
	}
	if !strings.Contains(finalText, "本轮已结束，可直接回复继续") {
		t.Fatalf("final text missing marker: %q", finalText)
	}
	wantBody := "first chunk\nsecond chunk"
	if !strings.Contains(finalText, wantBody) {
		t.Fatalf("final text = %q, want body containing %q", finalText, wantBody)
	}
	if hasStructuredProgress {
		t.Fatal("expected no structured progress for assistant-text-only turn")
	}
	if _, ok := bot.getProgressSnapshot("sess-1"); ok {
		t.Fatal("expected progress state to be cleared")
	}
}

func TestFeishuShouldAwaitOutputExpires(t *testing.T) {
	bot := NewFeishuBot(FeishuConfig{})
	bot.awaitingMap["sess-1"] = time.Now().Add(-time.Second)

	if bot.shouldAwaitOutput("sess-1") {
		t.Fatal("expected expired awaiting output to be false")
	}
}

func TestBuildStructuredProgressCardJSON(t *testing.T) {
	cardJSON := buildStructuredProgressCardJSON("处理中", "blue", []progressItem{
		{Kind: progressThinking, Text: "分析项目结构"},
		{Kind: progressToolUse, ToolName: "Bash", Text: "rg -n feishu internal"},
	}, "这是预览文本", "本过程卡片已停止更新，完整答复见下一条消息。")

	for _, want := range []string{"处理中", "这是预览文本", "分析项目结构", "Bash", "完整答复见下一条消息"} {
		if !strings.Contains(cardJSON, want) {
			t.Fatalf("card json missing %q: %s", want, cardJSON)
		}
	}
}

func TestFeishuFinalizeTextMarksCompletion(t *testing.T) {
	got := feishuFinalizeText("最终答复", false)
	if !strings.Contains(got, "本轮已结束，可直接回复继续") {
		t.Fatalf("missing completion marker: %s", got)
	}
	if !strings.Contains(got, "最终答复") {
		t.Fatalf("missing body: %s", got)
	}
}

func TestFeishuBeginProgressTurnUsesTextModeWhenCardsDisabled(t *testing.T) {
	bot := NewFeishuBot(FeishuConfig{EnableCard: false})

	turnID := bot.beginProgressTurn("sess-1", feishuReplyContext{
		chatID:    "chat-1",
		messageID: "msg-1",
		openID:    "ou-1",
	})

	snap, ok := bot.getProgressSnapshot("sess-1")
	if !ok {
		t.Fatal("expected progress snapshot")
	}
	if snap.turnID != turnID {
		t.Fatalf("turn id = %d, want %d", snap.turnID, turnID)
	}
	if snap.mode != feishuReplyModeText {
		t.Fatalf("mode = %q, want %q", snap.mode, feishuReplyModeText)
	}
}

func TestFeishuRecoverFinalAssistantTextFromManagerBuffer(t *testing.T) {
	bot := newFeishuTestBot(t)
	startedAt := time.Now()
	manager := bot.config.SessMgr

	managerEvents := []runtimepkg.Event{
		{SessionID: "sess-1", Type: runtimepkg.EventAssistantText, Text: "before", Timestamp: startedAt.Add(-time.Second)},
		{SessionID: "sess-1", Type: runtimepkg.EventAssistantText, Text: "first chunk", Timestamp: startedAt.Add(time.Second)},
		{SessionID: "sess-1", Type: runtimepkg.EventAssistantText, Text: "second chunk", Timestamp: startedAt.Add(2 * time.Second)},
	}

	manager.SeedRuntimeEventsForTest("sess-1", managerEvents)

	got := bot.recoverFinalAssistantText("sess-1", startedAt)
	want := "first chunk\nsecond chunk"
	if got != want {
		t.Fatalf("recovered text = %q, want %q", got, want)
	}
}

func TestTurnAccumulatorHasStructuredProgress(t *testing.T) {
	var acc turnAccumulator
	acc.applyEvent(runtimepkg.Event{Type: runtimepkg.EventAssistantText, Text: "hello"}, 8)
	if acc.hasStructuredProgress() {
		t.Fatal("assistant text alone should not count as structured progress")
	}
	acc.applyEvent(runtimepkg.Event{Type: runtimepkg.EventToolUse, ToolName: "Bash", ToolInput: "pwd"}, 8)
	if !acc.hasStructuredProgress() {
		t.Fatal("tool use should count as structured progress")
	}
}

func TestRecordProgressEventAccumulatesPreviewText(t *testing.T) {
	bot := NewFeishuBot(FeishuConfig{EnableCard: true})
	turnID := bot.beginProgressTurn("sess-1", feishuReplyContext{chatID: "chat-1", messageID: "msg-1", openID: "ou-1"})
	bot.recordProgressEvent("sess-1", runtimepkg.Event{Type: runtimepkg.EventAssistantText, Text: "第一段"})
	bot.recordProgressEvent("sess-1", runtimepkg.Event{Type: runtimepkg.EventAssistantText, Text: "第二段"})

	snap, ok := bot.getProgressSnapshot("sess-1")
	if !ok {
		t.Fatal("expected progress snapshot")
	}
	if snap.turnID != turnID {
		t.Fatalf("turn id = %d, want %d", snap.turnID, turnID)
	}
	if snap.previewText != "第一段\n第二段" {
		t.Fatalf("preview text = %q", snap.previewText)
	}
}

func TestFeishuShouldSendTextProgressThrottlesDuplicates(t *testing.T) {
	bot := NewFeishuBot(FeishuConfig{EnableCard: false})
	turnID := bot.beginProgressTurn("sess-1", feishuReplyContext{chatID: "chat-1", messageID: "msg-1", openID: "ou-1"})

	if !bot.shouldSendTextProgress("sess-1", turnID, "处理中，正在调用 Bash ...", time.Minute) {
		t.Fatal("expected first progress message to be allowed")
	}
	if bot.shouldSendTextProgress("sess-1", turnID, "处理中，正在调用 Bash ...", time.Minute) {
		t.Fatal("expected duplicate progress message to be throttled")
	}
}

func TestSplitTextForLimit(t *testing.T) {
	long := strings.Repeat("a", feishuMessageLimit+120) + "\n" + strings.Repeat("b", 50)
	parts := splitTextForLimit(long, feishuMessageLimit)
	if len(parts) < 2 {
		t.Fatalf("expected multiple parts, got %d", len(parts))
	}
	for i, part := range parts {
		if len([]rune(part)) > feishuMessageLimit {
			t.Fatalf("part %d too long: %d", i, len([]rune(part)))
		}
	}
}

func TestFeishuReviewReturnsTextContent(t *testing.T) {
	bot := newFeishuTestBot(t)
	workspace := t.TempDir()
	sess, err := bot.config.SessMgr.CreateSession("demo", core.AgentCodex, workspace)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	bot.setActiveSession("ou_test", sess.ID)
	reply := bot.feishuHandleReview("ou_test", nil)
	if strings.TrimSpace(reply.Content) == "" {
		t.Fatal("expected non-empty content")
	}
	if strings.TrimSpace(reply.Fallback) == "" {
		t.Fatal("expected non-empty fallback")
	}
	if len(reply.Actions) != 0 {
		t.Fatalf("expected no actions, got %d", len(reply.Actions))
	}
}

func TestSplitCodeFenceAware(t *testing.T) {
	text := "```go\n" + strings.Repeat("fmt.Println(\"x\")\n", 200) + "```"
	parts := splitCodeFenceAware(text, feishuMessageLimit)
	if len(parts) < 2 {
		t.Fatalf("expected multiple code-fence-aware parts, got %d", len(parts))
	}
	for i, part := range parts {
		if len([]rune(part)) > feishuMessageLimit {
			t.Fatalf("part %d too long: %d", i, len([]rune(part)))
		}
		if strings.Count(part, "```") == 0 {
			t.Fatalf("part %d missing code fence: %q", i, part)
		}
	}
}

func TestBuildFinalMarkdownCardJSON(t *testing.T) {
	cardJSON := buildFinalMarkdownCardJSON("## Summary\n```go\nfmt.Println(\"ok\")\n```")
	for _, want := range []string{"本轮已结束", "Summary", "fmt.Println", "可直接继续回复下一轮问题"} {
		if !strings.Contains(cardJSON, want) {
			t.Fatalf("card json missing %q: %s", want, cardJSON)
		}
	}
}

func TestFeishuSwitchByIndex(t *testing.T) {
	bot := newFeishuTestBot(t)
	if _, err := bot.config.SessMgr.CreateSession("demo-a", core.AgentCodex, t.TempDir()); err != nil {
		t.Fatalf("create session a: %v", err)
	}
	if _, err := bot.config.SessMgr.CreateSession("demo-b", core.AgentClaude, t.TempDir()); err != nil {
		t.Fatalf("create session b: %v", err)
	}

	reply := bot.feishuHandleSwitch("ou_test", []string{"1"})
	if !strings.Contains(reply.Fallback, "已切换") && !strings.Contains(reply.Content, "已切换") {
		t.Fatalf("unexpected reply: %+v", reply)
	}
}

func TestFindSessionsByNameOrPrefix(t *testing.T) {
	sessions := []*core.Session{
		{ID: "sess-1234567890", Name: "demo", AgentType: core.AgentCodex},
		{ID: "sess-abcdef1234", Name: "demo", AgentType: core.AgentClaude},
		{ID: "sess-zzz999", Name: "other", AgentType: core.AgentCodex},
	}

	if got := findSessionsByNameOrPrefix("sess-123", sessions); len(got) != 1 || got[0].ID != "sess-1234567890" {
		t.Fatalf("prefix match failed: %#v", got)
	}
	if got := findSessionsByNameOrPrefix("demo", sessions); len(got) != 2 {
		t.Fatalf("name match failed: %#v", got)
	}
}

func TestDefaultPromptForAttachments(t *testing.T) {
	if got := defaultPromptForAttachments([]core.Attachment{{Kind: core.AttachmentImage}}); !strings.Contains(got, "图片") {
		t.Fatalf("image prompt = %q", got)
	}
	if got := defaultPromptForAttachments([]core.Attachment{{Kind: core.AttachmentFile}}); !strings.Contains(got, "文件") {
		t.Fatalf("file prompt = %q", got)
	}
}

func TestDownloadMessageAttachmentUnsupportedType(t *testing.T) {
	bot := NewFeishuBot(FeishuConfig{})
	_, err := bot.downloadMessageAttachment(context.Background(), "audio", "msg-1", "{}")
	if err == nil || !strings.Contains(err.Error(), "unsupported message type") {
		t.Fatalf("unexpected err: %v", err)
	}
}

func TestDownloadMessageAttachmentValidatesKeys(t *testing.T) {
	bot := NewFeishuBot(FeishuConfig{})
	imageContent, _ := json.Marshal(map[string]string{})
	_, err := bot.downloadMessageAttachment(context.Background(), "image", "msg-1", string(imageContent))
	if err == nil || !strings.Contains(err.Error(), "missing image_key") {
		t.Fatalf("unexpected image err: %v", err)
	}

	fileContent, _ := json.Marshal(map[string]string{})
	_, err = bot.downloadMessageAttachment(context.Background(), "file", "msg-1", string(fileContent))
	if err == nil || !strings.Contains(err.Error(), "missing file_key") {
		t.Fatalf("unexpected file err: %v", err)
	}
}

func TestExtractExistingFileRefs(t *testing.T) {
	dir := t.TempDir()
	imagePath := filepath.Join(dir, "a.png")
	filePath := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(imagePath, []byte("img"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("txt"), 0o600); err != nil {
		t.Fatal(err)
	}

	text := "生成结果在 " + imagePath + "，日志见 " + filePath + "。"
	refs := extractExistingFileRefs(text)
	if len(refs) != 2 {
		t.Fatalf("refs = %#v", refs)
	}
}
