package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/guard"
	"github.com/cottand/ave/internal/id"
	"github.com/cottand/ave/internal/store"
)

const (
	TodoName    = "todo"
	AskUserName = "ask_user"

	maxTodoItems  = 20
	maxAskChoices = 6
)

// NewTodo returns the tool that keeps the agent's plan for the current turn,
// which the user sees live. publish tells the chat's viewers it changed.
func NewTodo(st *store.Store, publish func(chatID string)) (tool.InvokableTool, error) {
	return utils.InferTool(TodoName,
		"Keep a short plan for the current task, which the user sees live as a checklist. Use it for tasks with "+
			"several steps: write the steps first, then update their status as you go, with one in_progress at a "+
			"time. Each call replaces the whole list. Skip it for quick answers.",
		func(ctx context.Context, in TodoInput) (string, error) {
			run, ok := guard.RunFrom(ctx)
			if !ok {
				return "", errors.New("no turn in context")
			}
			if len(in.Items) > maxTodoItems {
				return "", fmt.Errorf("a plan can have at most %d items", maxTodoItems)
			}
			done := 0
			for i, it := range in.Items {
				in.Items[i].Text = strings.TrimSpace(it.Text)
				switch it.Status {
				case domain.TodoDone:
					done++
				case domain.TodoPending, domain.TodoInProgress:
				default:
					return "", fmt.Errorf("item %d has unknown status %q: use pending, in_progress or done", i+1, it.Status)
				}
				if in.Items[i].Text == "" {
					return "", fmt.Errorf("item %d has no text", i+1)
				}
			}
			if err := st.SetTurnTodo(ctx, run.TurnID, in.Items); err != nil {
				return "", err
			}
			publish(run.ChatID)
			return fmt.Sprintf("Plan updated: %d of %d done.", done, len(in.Items)), nil
		})
}

type TodoInput struct {
	Items []domain.TodoItem `json:"items" jsonschema:"description=The whole plan, in order. Each item has text and a status: pending, in_progress or done"`
}

// AskUser asks the user a question and pauses the turn until they answer.
// It records the question as a pending approval, so it shows and resumes
// like one; it skips the approval gate (see agent.Ungated).
type AskUser struct {
	store *store.Store
}

func NewAskUser(st *store.Store) *AskUser {
	return &AskUser{store: st}
}

func (*AskUser) Ungated() {}

var _ tool.InvokableTool = (*AskUser)(nil)

type AskUserInput struct {
	Question    string   `json:"question"`
	Choices     []string `json:"choices,omitempty"`
	MultiSelect bool     `json:"multi_select,omitempty"`
}

func (*AskUser) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: AskUserName,
		Desc: "Ask the user a question and wait for their answer, e.g. to choose between approaches or confirm a " +
			"decision you can't make for them. Offer choices when there are a few clear options; the user can also " +
			"write their own answer. Don't use it for things you can find out yourself.",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"question": {Type: schema.String, Required: true, Desc: "The question, as you'd ask it in conversation"},
			"choices": {Type: schema.Array, ElemInfo: &schema.ParameterInfo{Type: schema.String},
				Desc: "Up to 6 short answers to pick from, best first. Leave out for an open question"},
			"multi_select": {Type: schema.Boolean, Desc: "Let the user pick several choices"},
		}),
	}, nil
}

func (a *AskUser) InvokableRun(ctx context.Context, args string, _ ...tool.Option) (string, error) {
	if interrupted, _, approvalID := compose.GetInterruptState[string](ctx); interrupted {
		resumed, hasAnswer, answer := compose.GetResumeContext[guard.Decision](ctx)
		if !resumed || !hasAnswer {
			return "", tool.StatefulInterrupt(ctx, guard.Interrupt{ApprovalID: approvalID}, approvalID)
		}
		switch {
		case answer.Allow:
			return "The user answered: " + answer.Reason, nil
		case answer.Reason != "":
			return "The user didn't pick an answer and wrote instead: " + answer.Reason, nil
		default:
			return "The user skipped the question.", nil
		}
	}

	var in AskUserInput
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	if strings.TrimSpace(in.Question) == "" {
		return "", errors.New("the question can't be empty")
	}
	if len(in.Choices) > maxAskChoices {
		return "", fmt.Errorf("offer at most %d choices", maxAskChoices)
	}
	run, ok := guard.RunFrom(ctx)
	if !ok {
		return "", errors.New("no turn in context")
	}
	q := &domain.ToolApproval{
		ID:        id.New(domain.ApprovalIDName),
		ChatID:    run.ChatID,
		TurnID:    run.TurnID,
		CallID:    compose.GetToolCallID(ctx),
		Tool:      AskUserName,
		Arguments: args,
		Status:    domain.ApprovalPending,
	}
	if err := a.store.CreateApproval(context.WithoutCancel(ctx), q); err != nil {
		return "", err
	}
	return "", tool.StatefulInterrupt(ctx, guard.Interrupt{ApprovalID: q.ID}, q.ID)
}
