// Package agent runs ave's bot on the Eino agent framework.
//
// Conversations are Eino AgenticMessages throughout; models and tools are
// ordinary Eino components, so any Eino model can back the bot.
package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	"github.com/cottand/ave/internal/agent/sources"
	"github.com/cottand/ave/internal/agent/tools"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/guard"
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
	// Approver checks tool calls before they run; nil runs them all.
	Approver guard.Approver
	// Checkpoints keeps runs paused for an approval. It is required with an
	// Approver.
	Checkpoints adk.CheckPointStore
}

type Agent struct {
	opts        Options
	info        Info
	catalog     Catalog
	model       model.AgenticModel
	agent       *adk.TypedChatModelAgent[*schema.AgenticMessage]
	checkpoints adk.CheckPointStore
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
			w, err := wrapTool(t, opts.Approver)
			if err != nil {
				return nil, err
			}
			wrapped[i] = w
		}
		cfg.ToolsConfig = adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{Tools: wrapped}}
	}
	a, err := adk.NewTypedChatModelAgent(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if opts.Approver != nil && opts.Checkpoints == nil {
		return nil, fmt.Errorf("an approver needs a checkpoint store")
	}
	return &Agent{opts: opts, info: opts.Info, catalog: opts.Catalog, model: opts.Model, agent: a, checkpoints: opts.Checkpoints}, nil
}

// With is the agent with extra tools, e.g. a chat's MCP tools: Eino fixes an
// agent's tools when it's built, so this builds a sibling sharing its model.
func (a *Agent) With(ctx context.Context, extra []tool.BaseTool) (*Agent, error) {
	if len(extra) == 0 {
		return a, nil
	}
	opts := a.opts
	opts.Tools = append(slices.Clone(opts.Tools), extra...)
	return New(ctx, opts)
}

// wrapTool turns a failing call into a result the model can react to (fix a
// path, retry a search) rather than ending the turn, and gates it with the
// approver. The gate goes outside the error handling, which would otherwise
// turn its interrupt into a tool result.
func wrapTool(t tool.BaseTool, approver guard.Approver) (tool.BaseTool, error) {
	if _, ok := t.(Ungated); ok {
		approver = nil
	}
	if enhanced, ok := t.(tool.EnhancedInvokableTool); ok {
		var w tool.EnhancedInvokableTool = &enhancedErrors{enhanced}
		if approver != nil {
			w = guard.GateEnhanced(w, approver)
		}
		return w, nil
	}
	w := utils.WrapToolWithErrorHandler(t, func(_ context.Context, err error) string {
		return "error: " + err.Error()
	})
	if approver == nil {
		return w, nil
	}
	invokable, ok := w.(tool.InvokableTool)
	if !ok {
		return nil, fmt.Errorf("tool %T is not invokable and can't be gated", t)
	}
	return guard.Gate(invokable, approver), nil
}

// Ungated is a tool whose calls skip the approver, because the tool asks the
// user itself (ask_user).
type Ungated interface {
	Ungated()
}

// enhancedErrors is WrapToolWithErrorHandler for tools with rich results.
type enhancedErrors struct {
	tool.EnhancedInvokableTool
}

func (e *enhancedErrors) InvokableRun(ctx context.Context, arg *schema.ToolArgument, opts ...tool.Option) (*schema.ToolResult, error) {
	res, err := e.EnhancedInvokableTool.InvokableRun(ctx, arg, opts...)
	if err != nil {
		return &schema.ToolResult{Parts: []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: "error: " + err.Error()}}}, nil
	}
	return res, nil
}

func (a *Agent) Info() Info {
	return a.info
}

func (a *Agent) Catalog() Catalog {
	return a.catalog
}

// withSystemPrompt prepends the system prompt and how user messages are
// wrapped. It is the same on every turn, so that it can be cached. It replaces
// Eino's default, which formats the instruction as a template and would choke
// on literal braces.
func withSystemPrompt(prompt string) adk.TypedGenModelInput[*schema.AgenticMessage] {
	system := messageFormat
	if prompt != "" {
		system = prompt + "\n\n" + system
	}
	return func(ctx context.Context, _ string, input *adk.TypedAgentInput[*schema.AgenticMessage]) ([]*schema.AgenticMessage, error) {
		withMemory := system
		if memory, _ := ctx.Value(memoryKey{}).(string); memory != "" {
			withMemory += "\n\n" + memory
		}
		return append([]*schema.AgenticMessage{schema.SystemAgenticMessage(withMemory)}, input.Messages...), nil
	}
}

type memoryKey struct{}

// WithMemory adds what the agent remembers about the user to the system
// prompt. It changes only when the memory does, so the prompt stays cacheable.
func WithMemory(ctx context.Context, memory string) context.Context {
	return context.WithValue(ctx, memoryKey{}, memory)
}

type progressKey struct{}

// WithProgress has a run report its tool calls so far each time it makes one,
// so they can be shown while it runs. A nil fn reports nothing.
func WithProgress(ctx context.Context, fn func([]Step)) context.Context {
	return context.WithValue(ctx, progressKey{}, fn)
}

type choiceKey struct{}

// ChoiceFrom is the model choice of the run ctx belongs to.
func ChoiceFrom(ctx context.Context) Choice {
	ch, _ := ctx.Value(choiceKey{}).(Choice)
	return ch
}

type Citation = sources.Citation

// Step is a tool call made while producing a reply.
type Step = domain.Step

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
	// ContextTokens is the size of the run's last model call: its prompt and
	// reply, which the next turn starts from.
	ContextTokens int
	// Interrupted is set when the run paused for approvals; Messages then
	// holds what it produced so far.
	Interrupted *Interruption
}

// Reply runs the agent over a conversation, which must end with the user,
// with the chosen model and effort. A model the catalog doesn't know runs as
// the default. If a tool call needs approval the run pauses: the Result's
// Interrupted lists what it waits on, and Resume continues it from checkpoint.
func (a *Agent) Reply(ctx context.Context, history []*schema.AgenticMessage, choice Choice, checkpoint string) (Result, error) {
	ctx = context.WithValue(ctx, choiceKey{}, choice)
	runner := adk.NewTypedRunner(adk.TypedRunnerConfig[*schema.AgenticMessage]{Agent: a.agent, CheckPointStore: a.checkpoints})
	events := runner.Run(ctx, history, a.runOptions(choice, checkpoint)...)
	return collect(ctx, events, nil)
}

// Resume continues a run paused by Reply, giving each pending call's decision
// by interrupt ID. prior are the messages the run produced before pausing.
func (a *Agent) Resume(ctx context.Context, checkpoint string, choice Choice, decisions map[string]guard.Decision, prior []*schema.AgenticMessage) (Result, error) {
	ctx = context.WithValue(ctx, choiceKey{}, choice)
	runner := adk.NewTypedRunner(adk.TypedRunnerConfig[*schema.AgenticMessage]{Agent: a.agent, CheckPointStore: a.checkpoints})
	targets := make(map[string]any, len(decisions))
	for id, d := range decisions {
		targets[id] = d
	}
	events, err := runner.ResumeWithParams(ctx, checkpoint, &adk.ResumeParams{Targets: targets}, a.runOptions(choice, checkpoint)...)
	if err != nil {
		return Result{}, cleanError(err)
	}
	return collect(ctx, events, prior)
}

func (a *Agent) modelOptions(choice Choice) []model.Option {
	var opts []model.Option
	if name := a.catalog.ModelName(choice.Model); name != "" {
		opts = append(opts, model.WithModel(name))
	}
	if choice.Effort != "" {
		opts = append(opts, WithEffort(choice.Effort))
	}
	return opts
}

func (a *Agent) runOptions(choice Choice, checkpoint string) []adk.AgentRunOption {
	opts := []adk.AgentRunOption{adk.WithChatModelOptions(a.modelOptions(choice))}
	if a.checkpoints != nil && checkpoint != "" {
		opts = append(opts, adk.WithCheckPointID(checkpoint))
	}
	return opts
}

// Interruption is a run paused for approvals: the approval each paused tool
// call waits on, by interrupt ID.
type Interruption struct {
	Approvals map[string]string
}

func collect(ctx context.Context, events *adk.AsyncIterator[*adk.TypedAgentEvent[*schema.AgenticMessage]], prior []*schema.AgenticMessage) (Result, error) {
	progress, _ := ctx.Value(progressKey{}).(func([]Step))
	msgs := slices.Clone(prior)
	var paused *Interruption
	for {
		ev, ok := events.Next()
		if !ok {
			break
		}
		if ev.Err != nil {
			return Result{}, cleanError(ev.Err)
		}
		if ev.Action != nil && ev.Action.Interrupted != nil {
			paused = &Interruption{Approvals: map[string]string{}}
			for _, ic := range ev.Action.Interrupted.InterruptContexts {
				if info, ok := ic.Info.(guard.Interrupt); ok && ic.IsRootCause {
					paused.Approvals[ic.ID] = info.ApprovalID
				}
			}
		}
		if ev.Output == nil || ev.Output.MessageOutput == nil {
			continue
		}
		m, err := ev.Output.MessageOutput.GetMessage()
		if err != nil {
			return Result{}, err
		}
		msgs = append(msgs, m)
		if progress != nil && slices.ContainsFunc(m.ContentBlocks, func(b *schema.ContentBlock) bool { return b.FunctionToolCall != nil }) {
			progress(stepsOf(msgs))
		}
	}
	if paused != nil {
		return Result{Messages: msgs, Interrupted: paused}, nil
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

// stepsOf lists the tool calls in msgs.
func stepsOf(msgs []*schema.AgenticMessage) []Step {
	var steps []Step
	for _, m := range msgs {
		for _, b := range m.ContentBlocks {
			if b.FunctionToolCall != nil {
				steps = append(steps, step(b.FunctionToolCall))
			}
		}
	}
	return steps
}

func summarize(msgs []*schema.AgenticMessage) (Result, error) {
	res := Result{Messages: msgs}
	searched := map[string]string{}
	for _, m := range msgs {
		if m.Role == schema.AgenticRoleTypeAssistant {
			addUsage(&res.Usage, m.ResponseMeta)
			if m.ResponseMeta != nil && m.ResponseMeta.TokenUsage != nil {
				res.ContextTokens = m.ResponseMeta.TokenUsage.PromptTokens + m.ResponseMeta.TokenUsage.CompletionTokens
			}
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
	if call.Name == "browser" {
		return Step{CallID: call.CallID, Tool: call.Name, Label: browserLabel(args)}
	}
	if call.Name == "schedule_wakeup" {
		return Step{CallID: call.CallID, Tool: call.Name, Label: wakeupLabel(args)}
	}
	str := func(k string) string { s, _ := args[k].(string); return strings.TrimSpace(s) }
	switch call.Name {
	case "memory", "process":
		return Step{CallID: call.CallID, Tool: call.Name, Label: strings.TrimSpace(str("action") + " " + cmp.Or(str("title"), str("id"), str("kind")))}
	case "todo":
		items, _ := args["items"].([]any)
		done := 0
		for _, it := range items {
			if m, ok := it.(map[string]any); ok && m["status"] == "done" {
				done++
			}
		}
		return Step{CallID: call.CallID, Tool: call.Name, Label: fmt.Sprintf("%d/%d", done, len(items))}
	}
	label := call.Name
	for _, key := range []string{"query", "command", "url", "path", "question", "task", "id", "source_id"} {
		if s, ok := args[key].(string); ok && strings.TrimSpace(s) != "" {
			label = s
			break
		}
	}
	return Step{CallID: call.CallID, Tool: call.Name, Label: label}
}

// wakeupLabel is when a wakeup was scheduled for, e.g. "in 20m",
// "at 2026-12-25T18:00:00Z" or "every 0 9 * * * in Europe/Madrid".
func wakeupLabel(args map[string]any) string {
	str := func(k string) string { s, _ := args[k].(string); return strings.TrimSpace(s) }
	repeat, _ := args["repeat"].(bool)
	cron := str("cron")
	if tz := str("timezone"); tz != "" {
		cron += " in " + tz
	}
	switch {
	case repeat:
		return "every " + cron
	case str("delay") != "":
		return "in " + str("delay")
	case str("at") != "":
		return "at " + str("at")
	default:
		return "at " + cron
	}
}

// browserLabel is the action and its target, e.g. "open example.com" or
// "click e3".
func browserLabel(args map[string]any) string {
	action, _ := args["action"].(string)
	str := func(k string) string { s, _ := args[k].(string); return s }
	switch action {
	case "open":
		return "open " + str("url")
	case "click", "fill", "type", "select", "get_text":
		if ref := strings.TrimPrefix(str("ref"), "@"); ref != "" {
			return action + " " + ref
		}
	case "press":
		return "press " + str("key")
	case "click_xy":
		x, _ := args["x"].(float64)
		y, _ := args["y"].(float64)
		return fmt.Sprintf("click at %.0f,%.0f", x, y)
	}
	return action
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
