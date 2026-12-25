package agent_test

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/schema"

	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/agent/models/fake"
)

func TestDelegateReturnsTheReport(t *testing.T) {
	lookup, err := utils.InferTool("lookup", "look something up", func(_ context.Context, in struct {
		Query string `json:"query"`
	}) (string, error) {
		return "otters sleep holding hands", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var task string
	helperModel := &fake.Scripted{Reply: func(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		if n == 1 {
			task = agent.Text(input[len(input)-1])
			return agent.ToolCallMessage("call_1", "lookup", `{"query":"otters"}`), nil
		}
		return agent.AssistantMessage("Report: " + agent.Text(input[len(input)-1])), nil
	}}
	helper, err := agent.New(t.Context(), agent.Options{Model: helperModel, Tools: []tool.BaseTool{lookup}, SystemPrompt: agent.ResearchPrompt, MaxIterations: 5})
	if err != nil {
		t.Fatal(err)
	}
	delegate, err := agent.NewDelegate(helper)
	if err != nil {
		t.Fatal(err)
	}

	var reported [][]agent.Step
	ctx := agent.WithProgress(t.Context(), func(steps []agent.Step) { reported = append(reported, steps) })
	out, err := delegate.InvokableRun(ctx, `{"task":"How do otters sleep?"}`)
	if err != nil {
		t.Fatal(err)
	}
	if task != "How do otters sleep?" {
		t.Fatalf("the helper should get the task, got %q", task)
	}
	if !strings.Contains(out, "Report: otters sleep holding hands") || !strings.Contains(out, "made 1 tool call.") {
		t.Fatalf("delegate = %q", out)
	}
	if len(reported) != 0 {
		t.Fatalf("the helper's steps aren't the parent turn's, got %+v", reported)
	}
	if _, err := delegate.InvokableRun(t.Context(), `{"task":"  "}`); err == nil {
		t.Fatal("an empty task should fail")
	}
}
