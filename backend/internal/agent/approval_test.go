package agent_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/agent/models/fake"
	"github.com/cottand/ave/internal/agent/tools"
	"github.com/cottand/ave/internal/guard"
	"github.com/cottand/ave/internal/sandbox"
	"github.com/cottand/ave/internal/sandbox/local"
)

type memCheckpoints struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (m *memCheckpoints) Set(_ context.Context, key string, value []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = value
	return nil
}

func (m *memCheckpoints) Get(_ context.Context, key string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.data[key]
	return v, ok, nil
}

// askShell asks for every shell call and allows everything else.
type askShell struct {
	calls []guard.Call
}

func (a *askShell) Check(_ context.Context, call guard.Call) (guard.Verdict, error) {
	a.calls = append(a.calls, call)
	if call.Tool == tools.ShellName {
		return guard.Verdict{Pending: true, ApprovalID: "approval_1", By: "mode"}, nil
	}
	return guard.Verdict{Allow: true, By: "mode"}, nil
}

func approvalAgent(t *testing.T) (*agent.Agent, *askShell) {
	t.Helper()
	sandboxTools, err := tools.NewSandboxTools(&local.Provider{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	model := &fake.Scripted{Reply: func(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		if n == 1 {
			return agent.ToolCallMessage("call_1", tools.ShellName, `{"command":"echo approved-run"}`), nil
		}
		return agent.AssistantMessage("result: " + agent.Text(input[len(input)-1])), nil
	}}
	approver := &askShell{}
	a, err := agent.New(t.Context(), agent.Options{
		Model:         model,
		Tools:         sandboxTools,
		MaxIterations: 5,
		Approver:      approver,
		Checkpoints:   &memCheckpoints{data: map[string][]byte{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return a, approver
}

func pause(t *testing.T, a *agent.Agent, ctx context.Context) agent.Result {
	t.Helper()
	res, err := a.Reply(ctx, []*schema.AgenticMessage{agent.UserMessage("run it")}, agent.Choice{}, "turn_1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Interrupted == nil || len(res.Interrupted.Approvals) != 1 {
		t.Fatalf("expected the run to pause on one approval, got %+v", res)
	}
	for _, approvalID := range res.Interrupted.Approvals {
		if approvalID != "approval_1" {
			t.Fatalf("approval id = %q", approvalID)
		}
	}
	if len(res.Messages) != 1 || res.Messages[0].ContentBlocks[0].FunctionToolCall == nil {
		t.Fatalf("the paused run should hold the tool call, got %d messages", len(res.Messages))
	}
	return res
}

func decide(res agent.Result, d guard.Decision) map[string]guard.Decision {
	out := map[string]guard.Decision{}
	for interruptID := range res.Interrupted.Approvals {
		out[interruptID] = d
	}
	return out
}

func TestApprovalPausesAndResumes(t *testing.T) {
	a, approver := approvalAgent(t)
	ctx := sandbox.WithChat(t.Context(), "chat_1")

	paused := pause(t, a, ctx)
	res, err := a.Resume(ctx, "turn_1", agent.Choice{}, decide(paused, guard.Decision{Allow: true}), paused.Messages)
	if err != nil {
		t.Fatal(err)
	}
	if res.Interrupted != nil || !strings.Contains(res.Text, "approved-run") {
		t.Fatalf("the approved command should have run, got %+v", res)
	}
	if len(res.Steps) != 1 || len(res.Messages) != 3 {
		t.Fatalf("the result should cover the whole run, got %d steps, %d messages", len(res.Steps), len(res.Messages))
	}
	if len(approver.calls) != 1 || approver.calls[0].CallID != "call_1" {
		t.Fatalf("the approver should be asked once with the call id, got %+v", approver.calls)
	}
}

func TestApprovalDenied(t *testing.T) {
	a, _ := approvalAgent(t)
	ctx := sandbox.WithChat(t.Context(), "chat_1")

	paused := pause(t, a, ctx)
	res, err := a.Resume(ctx, "turn_1", agent.Choice{}, decide(paused, guard.Decision{Reason: "use ls instead"}), paused.Messages)
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "result: denied by the user: use ls instead" {
		t.Fatalf("the model should see the denial, got %q", res.Text)
	}
}

type imageTool struct{}

func (imageTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "snap", Desc: "screenshot"}, nil
}

func (imageTool) InvokableRun(context.Context, *schema.ToolArgument, ...tool.Option) (*schema.ToolResult, error) {
	data := "AAAA"
	return &schema.ToolResult{Parts: []schema.ToolOutputPart{
		{Type: schema.ToolPartTypeText, Text: "legend"},
		{Type: schema.ToolPartTypeImage, Image: &schema.ToolOutputImage{MessagePartCommon: schema.MessagePartCommon{Base64Data: &data, MIMEType: "image/jpeg"}}},
	}}, nil
}

func TestToolImagesReachTheModel(t *testing.T) {
	var sawImage bool
	model := &fake.Scripted{Reply: func(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		if n == 1 {
			return agent.ToolCallMessage("call_1", "snap", `{}`), nil
		}
		for _, b := range input[len(input)-1].ContentBlocks {
			if r := b.FunctionToolResult; r != nil {
				for _, c := range r.Content {
					if c.Image != nil && c.Image.Base64Data == "AAAA" && c.Image.MIMEType == "image/jpeg" {
						sawImage = true
					}
				}
			}
		}
		return agent.AssistantMessage("seen"), nil
	}}
	a, err := agent.New(t.Context(), agent.Options{
		Model:         model,
		Tools:         []tool.BaseTool{imageTool{}},
		MaxIterations: 5,
		Approver:      &askShell{},
		Checkpoints:   &memCheckpoints{data: map[string][]byte{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Reply(sandbox.WithChat(t.Context(), "chat_1"), []*schema.AgenticMessage{agent.UserMessage("look")}, agent.Choice{}, "turn_1")
	if err != nil {
		t.Fatal(err)
	}
	if !sawImage || res.Text != "seen" {
		t.Fatalf("the model should receive the tool's image, got %+v", res)
	}
}
