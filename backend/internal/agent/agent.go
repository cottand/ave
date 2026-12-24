// Package agent runs ave's bot on the Eino agent framework.
//
// Conversations are Eino AgenticMessages throughout; models and tools are
// ordinary Eino components, so any Eino model can back the bot.
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	"github.com/cottand/ave/internal/agent/sources"
	"github.com/cottand/ave/internal/agent/tools"
)

type Info struct {
	Kind    string
	Model   string
	BotName string
}

type Options struct {
	Info          Info
	Catalog       Catalog
	Model         model.AgenticModel
	Tools         []tool.BaseTool
	SystemPrompt  string
	MaxIterations int
}

type Agent struct {
	info    Info
	catalog Catalog
	agent   *adk.TypedChatModelAgent[*schema.AgenticMessage]
}

func New(ctx context.Context, opts Options) (*Agent, error) {
	cfg := &adk.TypedChatModelAgentConfig[*schema.AgenticMessage]{
		Name:          "ave",
		Description:   "ave's chat assistant",
		Model:         opts.Model,
		MaxIterations: opts.MaxIterations,
		GenModelInput: withSystemPrompt(opts.SystemPrompt),
	}
	if len(opts.Tools) > 0 {
		// A failing tool call becomes a result the model can react to (fix a
		// path, retry a search) rather than ending the turn.
		wrapped := make([]tool.BaseTool, len(opts.Tools))
		for i, t := range opts.Tools {
			wrapped[i] = utils.WrapToolWithErrorHandler(t, func(_ context.Context, err error) string {
				return "error: " + err.Error()
			})
		}
		cfg.ToolsConfig = adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{Tools: wrapped}}
	}
	a, err := adk.NewTypedChatModelAgent(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &Agent{info: opts.Info, catalog: opts.Catalog, agent: a}, nil
}

func (a *Agent) Info() Info {
	return a.info
}

func (a *Agent) Catalog() Catalog {
	return a.catalog
}

// withSystemPrompt prepends the system prompt and today's date. It replaces
// Eino's default, which formats the instruction as a template and would choke
// on literal braces.
func withSystemPrompt(prompt string) adk.TypedGenModelInput[*schema.AgenticMessage] {
	return func(_ context.Context, _ string, input *adk.TypedAgentInput[*schema.AgenticMessage]) ([]*schema.AgenticMessage, error) {
		system := "Current date: " + time.Now().UTC().Format("Monday, 2 January 2006") + "."
		if prompt != "" {
			system = prompt + "\n\n" + system
		}
		return append([]*schema.AgenticMessage{schema.SystemAgenticMessage(system)}, input.Messages...), nil
	}
}

type Citation = sources.Citation

// Step is a tool call made while producing a reply.
type Step struct {
	Tool  string `json:"tool"`
	Label string `json:"label"`
}

type Usage struct {
	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
	WebSearches      int
}

type Result struct {
	// Messages is everything the run added to the conversation: tool calls,
	// tool results and the final answer.
	Messages  []*schema.AgenticMessage
	Text      string
	Citations []Citation
	Steps     []Step
	Usage     Usage
}

// Reply runs the agent over a conversation, which must end with the user,
// with the chosen model and effort. A model the catalog doesn't know runs as
// the default.
func (a *Agent) Reply(ctx context.Context, history []*schema.AgenticMessage, choice Choice) (Result, error) {
	var modelOpts []model.Option
	if name := a.catalog.ModelName(choice.Model); name != "" {
		modelOpts = append(modelOpts, model.WithModel(name))
	}
	if choice.Effort != "" {
		modelOpts = append(modelOpts, WithEffort(choice.Effort))
	}
	runner := adk.NewTypedRunner(adk.TypedRunnerConfig[*schema.AgenticMessage]{Agent: a.agent})
	events := runner.Run(ctx, history, adk.WithChatModelOptions(modelOpts))

	var msgs []*schema.AgenticMessage
	for {
		ev, ok := events.Next()
		if !ok {
			break
		}
		if ev.Err != nil {
			return Result{}, cleanError(ev.Err)
		}
		if ev.Output == nil || ev.Output.MessageOutput == nil {
			continue
		}
		m, err := ev.Output.MessageOutput.GetMessage()
		if err != nil {
			return Result{}, err
		}
		msgs = append(msgs, m)
	}
	return summarize(msgs)
}

// einoErrorTag matches the "[NodeRunError] "-style prefixes Eino adds to
// errors as they cross graph nodes.
var einoErrorTag = regexp.MustCompile(`^(\[[A-Za-z]+\]\s*)+`)

// cleanError removes Eino's tags and its trailing "node path" section, leaving
// the cause's message for the user.
func cleanError(err error) error {
	msg, _, _ := strings.Cut(err.Error(), "\n------------------------")
	msg = strings.TrimSpace(einoErrorTag.ReplaceAllString(msg, ""))
	if msg == err.Error() {
		return err
	}
	return &cleanedError{msg: msg, err: err}
}

type cleanedError struct {
	msg string
	err error
}

func (e *cleanedError) Error() string { return e.msg }
func (e *cleanedError) Unwrap() error { return e.err }

func summarize(msgs []*schema.AgenticMessage) (Result, error) {
	res := Result{Messages: msgs}
	searched := map[string]string{}
	for _, m := range msgs {
		if m.Role == schema.AgenticRoleTypeAssistant {
			addUsage(&res.Usage, m.ResponseMeta)
		}
		for _, b := range m.ContentBlocks {
			switch {
			case b.FunctionToolCall != nil:
				res.Steps = append(res.Steps, step(b.FunctionToolCall))
				if b.FunctionToolCall.Name == tools.WebSearchName {
					res.Usage.WebSearches++
				}
			case b.FunctionToolResult != nil && b.FunctionToolResult.Name == tools.WebSearchName:
				for url, title := range tools.ParseWebSearchResult(toolResultText(b.FunctionToolResult)) {
					searched[url] = title
				}
			}
		}
	}

	if len(msgs) == 0 || msgs[len(msgs)-1].Role != schema.AgenticRoleTypeAssistant {
		return Result{}, fmt.Errorf("agent finished without a reply")
	}
	res.Text, res.Citations = sources.Extract(Text(msgs[len(msgs)-1]), searched)
	return res, nil
}

// step labels a tool call by its most telling argument.
func step(call *schema.FunctionToolCall) Step {
	var args map[string]any
	_ = json.Unmarshal([]byte(call.Arguments), &args)
	label := call.Name
	for _, key := range []string{"query", "command", "url", "path"} {
		if s, ok := args[key].(string); ok && strings.TrimSpace(s) != "" {
			label = s
			break
		}
	}
	return Step{Tool: call.Name, Label: label}
}

func addUsage(u *Usage, meta *schema.AgenticResponseMeta) {
	if meta == nil || meta.TokenUsage == nil {
		return
	}
	t := meta.TokenUsage
	cached := t.PromptTokenDetails.CachedTokens
	written := t.PromptTokenDetails.CacheWriteTokens
	u.InputTokens += max(t.PromptTokens-cached-written, 0)
	u.OutputTokens += t.CompletionTokens
	u.CacheReadTokens += cached
	u.CacheWriteTokens += written
}
