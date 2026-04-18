package skill

import (
	"testing"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/store"
)

func TestRenderTaskPromptPromptKind(t *testing.T) {
	s, _ := store.NewSQLiteStore(t.TempDir() + "/test.db")
	defer s.Close()
	e := NewEngine(s)

	task := &core.Task{Title: "hello", Kind: "prompt", Input: "run this"}
	got, err := e.RenderTaskPrompt(task)
	if err != nil {
		t.Fatalf("RenderTaskPrompt: %v", err)
	}
	if got != "run this" {
		t.Fatalf("got %q, want %q", got, "run this")
	}
}

func TestRenderTaskPromptSkillTemplate(t *testing.T) {
	s, _ := store.NewSQLiteStore(t.TempDir() + "/test.db")
	defer s.Close()
	skill := &core.Skill{
		ID:        "sk-1",
		Name:      "Review",
		Type:      "prompt-template",
		Content:   "Task: {{ .Task.Title }}\nDesc: {{ .Task.Description }}",
		CreatedAt: time.Now().Unix(),
	}
	if err := s.SaveSkill(skill); err != nil {
		t.Fatalf("SaveSkill: %v", err)
	}
	e := NewEngine(s)

	task := &core.Task{Title: "review code", Description: "check bugs", Kind: "skill", SkillID: "sk-1"}
	got, err := e.RenderTaskPrompt(task)
	if err != nil {
		t.Fatalf("RenderTaskPrompt: %v", err)
	}
	if got == "" {
		t.Fatal("expected rendered prompt")
	}
}
