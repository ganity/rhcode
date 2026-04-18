package skill

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/store"
)

// Engine renders reusable skill definitions into executable prompts.
type Engine struct {
	store store.Store
}

func NewEngine(store store.Store) *Engine {
	return &Engine{store: store}
}

// RenderTaskPrompt resolves a task into a prompt, either directly from task input
// or by rendering the referenced skill.
func (e *Engine) RenderTaskPrompt(task *core.Task) (string, error) {
	if task == nil {
		return "", fmt.Errorf("task is nil")
	}
	if task.Kind == "" || task.Kind == "prompt" {
		if strings.TrimSpace(task.Input) != "" {
			return task.Input, nil
		}
		if strings.TrimSpace(task.Description) != "" {
			return task.Description, nil
		}
		return task.Title, nil
	}
	if task.Kind != "skill" {
		return "", fmt.Errorf("unsupported task kind: %s", task.Kind)
	}
	if task.SkillID == "" {
		return "", fmt.Errorf("task kind 'skill' requires skill_id")
	}

	skill, err := e.store.GetSkill(task.SkillID)
	if err != nil {
		return "", err
	}
	if skill == nil {
		return "", fmt.Errorf("skill %s not found", task.SkillID)
	}

	switch skill.Type {
	case "", "prompt", "prompt-template":
		return renderTemplate(skill.Content, map[string]any{
			"Task": task,
		})
	default:
		return "", fmt.Errorf("unsupported skill type: %s", skill.Type)
	}
}

func renderTemplate(src string, data any) (string, error) {
	tpl, err := template.New("skill").Parse(src)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return strings.TrimSpace(buf.String()), nil
}
