package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/agent/models/fake"
	"github.com/cottand/ave/internal/agent/tools"
	"github.com/cottand/ave/internal/sandbox"
	"github.com/cottand/ave/internal/sandbox/local"
)

type fakeSearch struct {
	queries []string
}

func (f *fakeSearch) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: tools.WebSearchName,
		Desc: "search",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"query": {Type: schema.String, Required: true},
		}),
	}, nil
}

func (f *fakeSearch) InvokableRun(_ context.Context, args string, _ ...tool.Option) (string, error) {
	var in struct{ Query string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	f.queries = append(f.queries, in.Query)
	return `{"message":"ok","results":[{"title":"Go 1.27 Release Notes","url":"https://go.dev/doc/go1.27","summary":"..."}]}`, nil
}

func withUsage(m *schema.AgenticMessage, prompt, completion int) *schema.AgenticMessage {
	m.ResponseMeta = &schema.AgenticResponseMeta{TokenUsage: &schema.TokenUsage{
		PromptTokens:       prompt,
		PromptTokenDetails: schema.PromptTokenDetails{CachedTokens: 2},
		CompletionTokens:   completion,
	}}
	return m
}

func TestReplyRunsToolLoop(t *testing.T) {
	search := &fakeSearch{}
	model := &fake.Scripted{Reply: func(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		if n == 1 {
			return withUsage(agent.ToolCallMessage("call_1", tools.WebSearchName, `{"query":"go release"}`), 10, 3), nil
		}
		if got := agent.Text(input[len(input)-1]); !strings.Contains(got, "go.dev/doc/go1.27") {
			return nil, errors.New("tool result missing from second call: " + got)
		}
		return withUsage(agent.AssistantMessage("Go 1.27 is out ([notes](https://go.dev/doc/go1.27))."), 20, 5), nil
	}}

	a, err := agent.New(t.Context(), agent.Options{Model: model, Tools: []tool.BaseTool{search}, SystemPrompt: "be nice", MaxIterations: 5})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Reply(t.Context(), []*schema.AgenticMessage{agent.UserMessage("what's new in go?")}, agent.Choice{}, "")
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(search.queries, []string{"go release"}) {
		t.Fatalf("search queries = %v", search.queries)
	}
	if res.Text != "Go 1.27 is out ([notes](https://go.dev/doc/go1.27))." {
		t.Fatalf("text = %q", res.Text)
	}
	if want := []agent.Step{{CallID: "call_1", Tool: tools.WebSearchName, Label: "go release"}}; !reflect.DeepEqual(res.Steps, want) {
		t.Fatalf("steps = %+v", res.Steps)
	}
	if want := []agent.Citation{{URL: "https://go.dev/doc/go1.27", Title: "Go 1.27 Release Notes"}}; !reflect.DeepEqual(res.Citations, want) {
		t.Fatalf("citations = %+v", res.Citations)
	}
	if want := (agent.Usage{InputTokens: 26, OutputTokens: 8, CacheReadTokens: 4, WebSearches: 1}); res.Usage != want {
		t.Fatalf("usage = %+v, want %+v", res.Usage, want)
	}
	if len(res.Messages) != 3 {
		t.Fatalf("expected tool call, tool result and answer, got %d messages", len(res.Messages))
	}

	calls := model.Calls()
	if system := agent.Text(calls[0][0]); calls[0][0].Role != schema.AgenticRoleTypeSystem ||
		!strings.HasPrefix(system, "be nice\n\n") || !strings.Contains(system, "<"+agent.MessageTag+">") {
		t.Fatalf("first model input should be the system prompt and the message format, got %+v", calls[0][0])
	}

	encoded, err := json.Marshal(res.Messages)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []*schema.AgenticMessage
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("messages must round-trip through JSON: %v", err)
	}
	if agent.Text(decoded[2]) != agent.Text(res.Messages[2]) {
		t.Fatal("final answer changed through JSON")
	}
}

func TestReplyReturnsModelError(t *testing.T) {
	model := &fake.Scripted{Reply: func(int, []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		return nil, errors.New("boom")
	}}
	a, err := agent.New(t.Context(), agent.Options{Model: model, MaxIterations: 5})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Reply(t.Context(), []*schema.AgenticMessage{agent.UserMessage("hi")}, agent.Choice{}, "")
	if err == nil || err.Error() != "boom" {
		t.Fatalf("expected the model error without Eino tags, got %q", err)
	}
}

func TestReplyRunsShellInChatSandbox(t *testing.T) {
	sandboxTools, err := tools.NewSandboxTools(&local.Provider{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	model := &fake.Scripted{Reply: func(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		if n == 1 {
			return agent.ToolCallMessage("call_1", tools.ShellName, `{"command":"echo $((6*7))"}`), nil
		}
		return agent.AssistantMessage("The shell said: " + agent.Text(input[len(input)-1])), nil
	}}
	a, err := agent.New(t.Context(), agent.Options{Model: model, Tools: sandboxTools, MaxIterations: 5})
	if err != nil {
		t.Fatal(err)
	}

	res, err := a.Reply(sandbox.WithChat(t.Context(), "chat_1"), []*schema.AgenticMessage{agent.UserMessage("compute")}, agent.Choice{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "exit code: 0\n42") {
		t.Fatalf("shell output didn't reach the model: %q", res.Text)
	}
	if want := []agent.Step{{CallID: "call_1", Tool: tools.ShellName, Label: "echo $((6*7))"}}; !reflect.DeepEqual(res.Steps, want) {
		t.Fatalf("steps = %+v", res.Steps)
	}
}

func TestToolErrorsReachTheModel(t *testing.T) {
	sandboxTools, err := tools.NewSandboxTools(&local.Provider{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	model := &fake.Scripted{Reply: func(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		if n == 1 {
			return agent.ToolCallMessage("call_1", tools.ReadFileName, `{"path":"missing.txt"}`), nil
		}
		return agent.AssistantMessage("saw: " + agent.Text(input[len(input)-1])), nil
	}}
	a, err := agent.New(t.Context(), agent.Options{Model: model, Tools: sandboxTools, MaxIterations: 5})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Reply(sandbox.WithChat(t.Context(), "chat_1"), []*schema.AgenticMessage{agent.UserMessage("read it")}, agent.Choice{}, "")
	if err != nil {
		t.Fatalf("a failing tool must not fail the turn: %v", err)
	}
	if !strings.HasPrefix(res.Text, "saw: error: ") || !strings.Contains(res.Text, "missing.txt") {
		t.Fatalf("the model should see the tool error, got %q", res.Text)
	}
}

func TestReplyPassesChoice(t *testing.T) {
	model := &fake.Scripted{Reply: func(int, []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		return agent.AssistantMessage("ok"), nil
	}}
	catalog := agent.Catalog{Kind: "claude-cli", Models: []agent.ModelChoice{{ID: "opus-5-6", Label: "Opus 5.6", Model: "claude-opus-5-6"}}}
	a, err := agent.New(t.Context(), agent.Options{Model: model, Catalog: catalog, MaxIterations: 5})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Reply(t.Context(), []*schema.AgenticMessage{agent.UserMessage("hi")}, agent.Choice{Model: "opus-5-6", Effort: "low"}, ""); err != nil {
		t.Fatal(err)
	}
	if got := model.Choices(); !reflect.DeepEqual(got, []agent.Choice{{Model: "claude-opus-5-6", Effort: "low"}}) {
		t.Fatalf("choices = %+v", got)
	}
}

func TestCatalogResolve(t *testing.T) {
	c := agent.Catalog{
		Models:        []agent.ModelChoice{{ID: "sonnet"}, {ID: "opus"}},
		DefaultModel:  "sonnet",
		Efforts:       []string{"low", "medium"},
		DefaultEffort: "medium",
	}
	if got, err := c.Resolve(agent.Choice{}); err != nil || got != (agent.Choice{Model: "sonnet", Effort: "medium"}) {
		t.Fatalf("defaults: %+v %v", got, err)
	}
	if _, err := c.Resolve(agent.Choice{Model: "gpt"}); err == nil {
		t.Fatal("unknown model must be rejected")
	}
	if _, err := c.Resolve(agent.Choice{Effort: "max"}); err == nil {
		t.Fatal("unknown effort must be rejected")
	}
	noEffort := agent.Catalog{Models: []agent.ModelChoice{{ID: "echo"}}, DefaultModel: "echo"}
	if got, _ := noEffort.Resolve(agent.Choice{Effort: "high"}); got.Effort != "" {
		t.Fatal("effort must be dropped when the catalog has none")
	}
}

func TestCatalogSettings(t *testing.T) {
	c := agent.Catalog{
		Kind:          "claude-cli",
		Models:        []agent.ModelChoice{{ID: "opus-5-6", Model: "claude-opus-5-6"}},
		DefaultModel:  "opus-5-6",
		Efforts:       []string{"low", "high"},
		DefaultEffort: "low",
	}
	if c.EffortSetting() != "models.claude-cli.effort.selected" || c.SelectedModel("opus-5-6") != "claude-cli/opus-5-6" {
		t.Fatalf("unexpected keys: %s %s", c.EffortSetting(), c.SelectedModel("opus-5-6"))
	}
	for _, ok := range [][2]string{{agent.ModelSetting, "claude-cli/opus-5-6"}, {"models.claude-cli.effort.selected", "high"}} {
		if err := c.ValidateSetting(ok[0], ok[1]); err != nil {
			t.Fatalf("%v should be valid: %v", ok, err)
		}
	}
	for _, bad := range [][2]string{
		{agent.ModelSetting, "opus-5-6"},
		{agent.ModelSetting, "claude/opus-5-6"},
		{agent.ModelSetting, "claude-cli/gpt-5"},
		{"models.claude-cli.effort.selected", "huge"},
		{"theme", "dark"},
	} {
		if err := c.ValidateSetting(bad[0], bad[1]); err == nil {
			t.Fatalf("%v should be rejected", bad)
		}
	}
}

func TestRegistry(t *testing.T) {
	newAgent := func(kind string) *agent.Agent {
		a, err := agent.New(t.Context(), agent.Options{
			Info: agent.Info{Kind: kind},
			Catalog: agent.Catalog{Kind: kind, Models: []agent.ModelChoice{{ID: "m1"}, {ID: "m2"}}, DefaultModel: "m1",
				Efforts: []string{"low", "high"}, DefaultEffort: "low"},
			Model: &fake.Scripted{},
		})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	r, err := agent.NewRegistry(newAgent("claude-cli"), newAgent("claude"))
	if err != nil {
		t.Fatal(err)
	}

	if got, err := r.Resolve(agent.Choice{}); err != nil || got != (agent.Choice{Kind: "claude-cli", Model: "m1", Effort: "low"}) {
		t.Fatalf("empty choice should use the default kind: %+v %v", got, err)
	}
	if got, err := r.Resolve(agent.Choice{Kind: "claude", Model: "m2", Effort: "high"}); err != nil || got.Kind != "claude" {
		t.Fatalf("explicit kind: %+v %v", got, err)
	}
	if _, err := r.Resolve(agent.Choice{Kind: "openai"}); err == nil {
		t.Fatal("an unavailable kind must be rejected")
	}
	if r.For("openai").Info().Kind != "claude-cli" {
		t.Fatal("For should fall back to the default kind")
	}

	for _, ok := range [][2]string{{agent.ModelSetting, "claude/m2"}, {"models.claude.effort.selected", "high"}, {"tools.approval.mode", "auto"}} {
		if err := r.ValidateSetting(ok[0], ok[1]); err != nil {
			t.Fatalf("%v should be valid: %v", ok, err)
		}
	}
	for _, bad := range [][2]string{{agent.ModelSetting, "openai/gpt-5"}, {agent.ModelSetting, "m2"}, {"models.openai.effort.selected", "high"}} {
		if err := r.ValidateSetting(bad[0], bad[1]); err == nil {
			t.Fatalf("%v should be rejected", bad)
		}
	}
}
