package channel

import (
	"strings"

	runtimepkg "github.com/user/rhcode/internal/runtime"
)

type progressItemKind string

const (
	progressInfo       progressItemKind = "info"
	progressThinking   progressItemKind = "thinking"
	progressToolUse    progressItemKind = "tool_use"
	progressToolResult progressItemKind = "tool_result"
	progressError      progressItemKind = "error"
)

type progressItem struct {
	Kind     progressItemKind
	Text     string
	ToolName string
	Status   string
	ExitCode *int
	Success  *bool
}

type turnAccumulator struct {
	items     []progressItem
	finalText string
	errorText string
	done      bool
}

func (a *turnAccumulator) hasStructuredProgress() bool {
	for _, item := range a.items {
		switch item.Kind {
		case progressThinking, progressToolUse, progressToolResult, progressError:
			return true
		}
	}
	return false
}

func (a *turnAccumulator) applyEvent(evt runtimepkg.Event, maxItems int) {
	if item, ok := progressItemFromEvent(evt); ok {
		a.items = append(a.items, item)
		if maxItems > 0 && len(a.items) > maxItems {
			a.items = a.items[len(a.items)-maxItems:]
		}
	}
	if evt.Type == runtimepkg.EventAssistantText && evt.Text != "" {
		a.finalText = appendAssistantText(a.finalText, evt.Text)
	}
	if evt.Type == runtimepkg.EventSessionError && evt.Err != nil {
		a.errorText = evt.Err.Error()
	}
	if evt.Type == runtimepkg.EventSessionDone || evt.Type == runtimepkg.EventSessionError {
		a.done = true
	}
}

func (a *turnAccumulator) finalOutput() string {
	finalText := strings.TrimSpace(a.finalText)
	if finalText != "" {
		return finalText
	}
	for i := len(a.items) - 1; i >= 0; i-- {
		item := a.items[i]
		if item.Kind == progressToolResult {
			text := strings.TrimSpace(item.Text)
			if text != "" {
				return text
			}
		}
	}
	if a.errorText != "" {
		return "会话错误: " + strings.TrimSpace(a.errorText)
	}
	if a.done {
		return "已完成。"
	}
	return ""
}

func progressItemFromEvent(evt runtimepkg.Event) (progressItem, bool) {
	switch evt.Type {
	case runtimepkg.EventAssistantText:
		// Assistant text is NOT shown in the progress card — it can be very long
		// and is delivered separately in the final reply card.
		return progressItem{}, false
	case runtimepkg.EventAssistantThinking:
		text := strings.TrimSpace(evt.Text)
		if text == "" {
			return progressItem{}, false
		}
		return progressItem{Kind: progressThinking, Text: text}, true
	case runtimepkg.EventToolUse:
		return progressItem{
			Kind:     progressToolUse,
			Text:     strings.TrimSpace(evt.ToolInput),
			ToolName: strings.TrimSpace(evt.ToolName),
		}, true
	case runtimepkg.EventToolResult:
		text := strings.TrimSpace(evt.ToolResult)
		if text == "" && strings.TrimSpace(evt.ToolStatus) == "" {
			return progressItem{}, false
		}
		return progressItem{
			Kind:     progressToolResult,
			Text:     text,
			ToolName: strings.TrimSpace(evt.ToolName),
			Status:   strings.TrimSpace(evt.ToolStatus),
			ExitCode: evt.ToolExitCode,
			Success:  evt.ToolSuccess,
		}, true
	case runtimepkg.EventSessionDone:
		return progressItem{Kind: progressInfo, Text: "已完成"}, true
	case runtimepkg.EventSessionError:
		if evt.Err != nil {
			return progressItem{Kind: progressError, Text: evt.Err.Error()}, true
		}
		return progressItem{Kind: progressError, Text: "会话错误"}, true
	default:
		return progressItem{}, false
	}
}

func appendAssistantText(dst string, text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return dst
	}
	if strings.TrimSpace(dst) == "" {
		return text
	}
	return dst + "\n" + text
}
