package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/id"
	"github.com/cottand/ave/internal/sandbox"
	"github.com/cottand/ave/internal/store"
)

const (
	MemoryName = "memory"

	maxFactChars  = 500
	maxFactsChars = 4000
	maxSkillChars = 20000
	maxSkills     = 30
)

// NewMemory returns the tool that keeps what the agent remembers about the
// chat's user, across chats.
func NewMemory(st *store.Store) (tool.InvokableTool, error) {
	m := &memoryTool{store: st}
	return utils.InferTool(MemoryName,
		"Remember things about the user across chats. Facts are short and always in your system prompt: who they "+
			"are, their time zone, preferences, ongoing projects. Skills are longer notes on how to do a recurring "+
			"kind of task the way the user likes; only their titles are in your prompt, so read one before doing "+
			"that task. Actions: add (kind, content, and a title for skills), replace (id, content, title), remove "+
			"(id), read (id). Save what will matter later, not what only matters now, and keep facts up to date "+
			"rather than piling up new ones.", m.run)
}

type memoryTool struct {
	store *store.Store
}

type MemoryInput struct {
	Action  string `json:"action" jsonschema:"enum=add,enum=replace,enum=remove,enum=read,description=What to do"`
	Kind    string `json:"kind,omitempty" jsonschema:"enum=fact,enum=skill,description=For add: fact (short, always remembered) or skill (a longer how-to)"`
	ID      string `json:"id,omitempty" jsonschema:"description=For replace, remove and read: the memory's id"`
	Title   string `json:"title,omitempty" jsonschema:"description=A skill's title, e.g. Writing the weekly report"`
	Content string `json:"content,omitempty" jsonschema:"description=For add and replace: what to remember"`
}

func (m *memoryTool) run(ctx context.Context, in MemoryInput) (string, error) {
	userID, err := m.owner(ctx)
	if err != nil {
		return "", err
	}
	switch in.Action {
	case "add":
		mem := domain.UserMemory{ID: id.New(domain.MemoryIDName), UserID: userID, Kind: domain.MemoryKind(in.Kind), Title: strings.TrimSpace(in.Title), Content: strings.TrimSpace(in.Content)}
		if err := m.check(ctx, mem, ""); err != nil {
			return "", err
		}
		if err := m.store.AddMemory(ctx, &mem); err != nil {
			return "", err
		}
		return fmt.Sprintf("Remembered %s %s.", mem.Kind, mem.ID), nil
	case "replace":
		old, err := m.store.GetMemory(ctx, userID, in.ID)
		if err != nil {
			return "", err
		}
		title := cmp.Or(strings.TrimSpace(in.Title), old.Title)
		updated := domain.UserMemory{UserID: userID, Kind: old.Kind, Title: title, Content: strings.TrimSpace(in.Content)}
		if err := m.check(ctx, updated, old.ID); err != nil {
			return "", err
		}
		if _, err := m.store.UpdateMemory(ctx, userID, old.ID, updated.Title, updated.Content); err != nil {
			return "", err
		}
		return fmt.Sprintf("Updated %s %s.", old.Kind, old.ID), nil
	case "remove":
		if err := m.store.DeleteMemory(ctx, userID, in.ID); err != nil {
			return "", err
		}
		return "Forgotten.", nil
	case "read":
		mem, err := m.store.GetMemory(ctx, userID, in.ID)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s %s: %s\n\n%s", mem.Kind, mem.ID, mem.Title, mem.Content), nil
	default:
		return "", fmt.Errorf("unknown action %q: use add, replace, remove or read", in.Action)
	}
}

// check applies the size limits to a new or changed memory; replacing is
// the memory's id when it replaces one.
func (m *memoryTool) check(ctx context.Context, mem domain.UserMemory, replacing string) error {
	if mem.Content == "" {
		return errors.New("content can't be empty")
	}
	all, err := m.store.UserMemories(ctx, mem.UserID)
	if err != nil {
		return err
	}
	switch mem.Kind {
	case domain.MemoryFact:
		if utf8.RuneCountInString(mem.Content) > maxFactChars {
			return fmt.Errorf("a fact can be at most %d characters; save longer notes as a skill", maxFactChars)
		}
		total := utf8.RuneCountInString(mem.Content)
		for _, other := range all {
			if other.Kind == domain.MemoryFact && other.ID != replacing {
				total += utf8.RuneCountInString(other.Content)
			}
		}
		if total > maxFactsChars {
			return fmt.Errorf("facts can total at most %d characters; replace or remove some first", maxFactsChars)
		}
	case domain.MemorySkill:
		if mem.Title == "" {
			return errors.New("a skill needs a title")
		}
		if utf8.RuneCountInString(mem.Content) > maxSkillChars {
			return fmt.Errorf("a skill can be at most %d characters", maxSkillChars)
		}
		skills := 0
		for _, other := range all {
			if other.Kind == domain.MemorySkill && other.ID != replacing {
				skills++
			}
		}
		if skills >= maxSkills {
			return fmt.Errorf("there can be at most %d skills; remove one first", maxSkills)
		}
	default:
		return fmt.Errorf("unknown kind %q: use fact or skill", mem.Kind)
	}
	return nil
}

func (m *memoryTool) owner(ctx context.Context) (string, error) {
	chatID, err := sandbox.ChatFrom(ctx)
	if err != nil {
		return "", err
	}
	chat, err := m.store.GetChat(ctx, chatID)
	if err != nil {
		return "", err
	}
	if chat.UserID == "" {
		return "", errors.New("this chat has no user to remember things about")
	}
	return chat.UserID, nil
}

// MemoryPrompt is what the agent remembers, for its system prompt.
func MemoryPrompt(mems []domain.UserMemory) string {
	var facts, skills []string
	for _, m := range mems {
		switch m.Kind {
		case domain.MemoryFact:
			facts = append(facts, fmt.Sprintf("- [%s] %s", m.ID, m.Content))
		case domain.MemorySkill:
			skills = append(skills, fmt.Sprintf("- [%s] %s", m.ID, m.Title))
		}
	}
	if len(facts) == 0 && len(skills) == 0 {
		return "<memory>\nYou don't remember anything about the user yet. Save what will matter later with the memory tool.\n</memory>"
	}
	var b strings.Builder
	b.WriteString("<memory>\nWhat you remember about the user, saved with the memory tool. The user can see and edit it.\n")
	if len(facts) > 0 {
		b.WriteString("\nFacts:\n" + strings.Join(facts, "\n") + "\n")
	}
	if len(skills) > 0 {
		b.WriteString("\nSkills (read one with the memory tool before doing that kind of task):\n" + strings.Join(skills, "\n") + "\n")
	}
	b.WriteString("</memory>")
	return b.String()
}
