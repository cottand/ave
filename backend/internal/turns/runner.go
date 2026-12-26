// Package turns runs the agent over a chat's unanswered user messages, one turn
// at a time per chat.
package turns

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/agent/tools"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/guard"
	"github.com/cottand/ave/internal/push"
	"github.com/cottand/ave/internal/sandbox"
	"github.com/cottand/ave/internal/store"
)

type Options struct {
	Store *store.Store
	// Agents has an agent per available kind; each turn uses its message's.
	Agents *agent.Registry
	// Bots is the bot that replies for each kind.
	Bots    map[string]domain.Bot
	Hub     *Hub
	Timeout time.Duration
	// Checkpoints holds turns paused for approvals; nil when the agent never
	// asks.
	Checkpoints *store.Checkpoints
	// SummarizeThreshold is the context size, in tokens, at which a chat's
	// older history is summarised before its next turn; 0 never summarises.
	SummarizeThreshold int
	// Notify tells the chat's user that a turn replied, failed, needs approval
	// or asks a question; nil for no notifications.
	Notify func(chatID string, n push.Notification)
}

type Runner struct {
	opts Options
	ctx  context.Context
	wg   sync.WaitGroup

	mu sync.Mutex
	// running holds chats with a live worker; true means the worker must look
	// for more work before exiting.
	running map[string]bool
}

func New(opts Options) *Runner {
	return &Runner{opts: opts, running: map[string]bool{}}
}

// Start recovers turns interrupted by a previous process and resumes pending
// work. Cancelling ctx stops the runner; Wait blocks until workers exit.
func (r *Runner) Start(ctx context.Context) error {
	r.mu.Lock()
	r.ctx = ctx
	r.mu.Unlock()
	chats, err := r.opts.Store.RecoverTurns(ctx)
	if err != nil {
		return err
	}
	for _, chatID := range chats {
		r.Kick(chatID)
	}
	return nil
}

func (r *Runner) Wait() {
	r.wg.Wait()
}

// Kick makes sure a worker answers the chat's unanswered messages. Kicks before
// Start are dropped: Start resumes every chat with unanswered messages.
func (r *Runner) Kick(chatID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx == nil {
		return
	}
	if _, ok := r.running[chatID]; ok {
		r.running[chatID] = true
		return
	}
	r.running[chatID] = false
	r.wg.Add(1)
	go r.work(chatID)
}

func (r *Runner) work(chatID string) {
	defer r.wg.Done()
	for {
		for r.runNext(chatID) {
		}
		r.mu.Lock()
		if !r.running[chatID] || r.ctx.Err() != nil {
			delete(r.running, chatID)
			r.mu.Unlock()
			return
		}
		r.running[chatID] = false
		r.mu.Unlock()
	}
}

// runNext runs one turn and reports whether there may be more work.
func (r *Runner) runNext(chatID string) bool {
	if r.ctx.Err() != nil {
		return false
	}
	log := slog.With("chat", chatID)

	turn, err := r.opts.Store.ClaimTurn(r.ctx, chatID)
	if err != nil {
		log.Error("claiming turn", "err", err)
		return false
	}
	if turn == nil {
		return false
	}
	log = log.With("turn", turn.ID)

	choice, err := r.opts.Store.TurnChoice(r.ctx, turn.ID)
	if err != nil {
		log.Error("loading turn choice", "err", err)
		return false
	}
	paused := false
	if r.opts.Checkpoints != nil {
		if paused, err = r.opts.Checkpoints.Has(r.ctx, turn.ID); err != nil {
			log.Error("loading checkpoint", "err", err)
			return false
		}
	}
	// A paused turn resumes on the agent that paused it: the checkpoint is its
	// state. Otherwise the turn uses the newest message's kind.
	kind := choice.Kind
	if paused && turn.Agent != "" {
		kind = turn.Agent
	}
	ag := r.opts.Agents.For(kind)
	info := ag.Info()
	// StartTurn clears a retried turn's error, which may call for a summary.
	retriedErr := turn.Error
	bot := r.opts.Bots[info.Kind]
	modelName := cmp.Or(ag.Catalog().ModelName(choice.Model), info.Model)
	if err := r.opts.Store.StartTurn(r.ctx, turn, store.TurnAgent{Kind: info.Kind, Model: modelName}); err != nil {
		log.Error("starting turn", "err", err)
		return false
	}
	r.opts.Hub.Publish(chatID)
	defer r.opts.Hub.Publish(chatID)

	res, err := r.reply(turn, ag, paused, agent.Choice{Kind: info.Kind, Model: choice.Model, Effort: choice.Effort}, retriedErr)
	// Persist the outcome even when the runner is shutting down.
	saveCtx := context.WithoutCancel(r.ctx)
	if err == nil && res.Interrupted != nil {
		if err := r.pause(saveCtx, turn, res); err != nil {
			log.Error("pausing turn", "err", err)
			return false
		}
		log.Info("turn awaiting approval", "approvals", len(res.Interrupted.Approvals))
		r.notifyApproval(saveCtx, chatID, bot)
		return true
	}
	var out store.TurnOutput
	if err == nil {
		out, err = r.output(saveCtx, turn.ID, res)
	}
	if r.opts.Checkpoints != nil {
		if err := r.opts.Checkpoints.Delete(saveCtx, turn.ID); err != nil {
			log.Warn("deleting checkpoint", "err", err)
		}
	}
	if err != nil {
		if r.ctx.Err() != nil {
			err = errors.New("interrupted by server shutdown")
		}
		log.Warn("turn failed", "err", err)
		if err := r.opts.Store.FailTurn(saveCtx, turn, err); err != nil {
			log.Error("saving failed turn", "err", err)
			return false
		}
		if r.ctx.Err() == nil {
			r.notify(chatID, bot.Name+" couldn't reply", err.Error())
		}
		return true
	}

	if err := r.opts.Store.CompleteTurn(saveCtx, turn, bot, out); err != nil {
		log.Error("saving turn", "err", err)
		return false
	}
	log.Info("turn succeeded", "steps", len(res.Steps), "inputTokens", res.Usage.InputTokens, "outputTokens", res.Usage.OutputTokens)
	r.notify(chatID, bot.Name, out.Text)
	return true
}

func (r *Runner) notify(chatID, title, body string) {
	if r.opts.Notify != nil {
		r.opts.Notify(chatID, push.Notification{Title: title, Body: body})
	}
}

// notifyApproval says what a paused turn waits for: the agent's question, or
// the tools it asks to use. It leaves out the tools' arguments, since
// notifications show on lock screens.
func (r *Runner) notifyApproval(ctx context.Context, chatID string, bot domain.Bot) {
	title := bot.Name + " needs your approval"
	pending, err := r.opts.Store.PendingApprovals(ctx, chatID)
	if err != nil {
		slog.Warn("loading approvals to notify about", "chat", chatID, "err", err)
		r.notify(chatID, title, "")
		return
	}
	if len(pending) == 0 {
		// Answered while the turn was pausing.
		return
	}
	var names []string
	for _, a := range pending {
		if a.Tool == tools.AskUserName {
			var q tools.AskUserInput
			if err := json.Unmarshal([]byte(a.Arguments), &q); err != nil {
				slog.Warn("reading a question to notify about", "approval", a.ID, "err", err)
			}
			r.notify(chatID, bot.Name+" has a question", q.Question)
			return
		}
		if !slices.Contains(names, a.Tool) {
			names = append(names, a.Tool)
		}
	}
	r.notify(chatID, title, "It wants to use "+strings.Join(names, ", "))
}

// reply runs a turn, resuming it from its checkpoint when it was paused for
// approvals.
func (r *Runner) reply(turn *domain.Turn, ag *agent.Agent, paused bool, choice agent.Choice, retriedErr string) (agent.Result, error) {
	chatID := turn.ChatID
	msgs, err := r.opts.Store.ChatMessages(r.ctx, chatID)
	if err != nil {
		return agent.Result{}, fmt.Errorf("loading messages: %w", err)
	}
	run, err := r.policy(turn, msgs)
	if err != nil {
		return agent.Result{}, err
	}
	memory, err := r.memory(chatID)
	if err != nil {
		return agent.Result{}, err
	}
	ctx := agent.WithMemory(guard.WithRun(sandbox.WithChat(r.ctx, chatID), run), memory)
	ctx = agent.WithProgress(ctx, func(steps []agent.Step) {
		live := make([]domain.Step, len(steps))
		for i, st := range steps {
			live[i] = domain.Step{CallID: st.CallID, Tool: st.Tool, Label: st.Label}
		}
		if err := r.opts.Store.SetTurnLiveSteps(context.WithoutCancel(r.ctx), turn.ID, live); err != nil {
			slog.Warn("saving live steps", "turn", turn.ID, "err", err)
			return
		}
		r.opts.Hub.Publish(chatID)
	})
	ctx, cancel := context.WithTimeout(ctx, r.opts.Timeout)
	defer cancel()

	if paused {
		return r.resume(ctx, turn, ag, choice)
	}
	turnMsgs, err := r.opts.Store.TurnMessages(r.ctx, chatID)
	if err != nil {
		return agent.Result{}, fmt.Errorf("loading turn messages: %w", err)
	}
	summary, err := r.summarize(ctx, turn, ag, choice, msgs, turnMsgs, retriedErr)
	if err != nil {
		// Carry on with the full history: the turn may still fit.
		slog.Warn("summarising chat", "chat", chatID, "turn", turn.ID, "err", err)
	}
	return ag.Reply(ctx, TranscriptFrom(msgs, turnMsgs, summary), choice, turn.ID)
}

// keepTurns are the latest turns a summary leaves word for word.
const keepTurns = 3

// contextError matches model errors about a prompt over the context limit.
var contextError = regexp.MustCompile(`(?i)prompt is too long|context (length|window|limit)|too many (input )?tokens`)

// summarize returns the chat's latest summary, writing a new one first when
// the previous turn's context reached the threshold or overflowed it. The
// new summary covers everything but the last keepTurns turns.
func (r *Runner) summarize(ctx context.Context, turn *domain.Turn, ag *agent.Agent, choice agent.Choice, msgs []store.Message, turnMsgs map[string]string, retriedErr string) (*domain.ChatSummary, error) {
	prior, err := r.opts.Store.LatestSummary(ctx, turn.ChatID)
	if err != nil || r.opts.SummarizeThreshold <= 0 {
		return prior, err
	}
	last, err := r.opts.Store.LastTurn(ctx, turn.ChatID)
	if err != nil {
		return prior, err
	}
	due := contextError.MatchString(retriedErr) ||
		(last != nil && (last.ContextTokens >= r.opts.SummarizeThreshold || contextError.MatchString(last.Error)))
	if !due {
		return prior, nil
	}

	// The turns since the previous summary, oldest first, without this one.
	var order []string
	seen := map[string]bool{}
	covered := prior != nil
	for _, m := range msgs {
		if m.TurnID == "" || m.TurnID == turn.ID || seen[m.TurnID] {
			continue
		}
		seen[m.TurnID] = true
		if covered {
			if m.TurnID == prior.ThroughTurnID {
				covered = false
			}
			continue
		}
		order = append(order, m.TurnID)
	}
	if len(order) < 2 {
		return prior, nil
	}
	summarised := order[:len(order)-min(keepTurns, len(order)-1)]
	in := map[string]bool{}
	for _, id := range summarised {
		in[id] = true
	}
	var old []store.Message
	var through time.Time
	for _, m := range msgs {
		if in[m.TurnID] {
			old = append(old, m)
			if m.Timestamp.After(through) {
				through = m.Timestamp
			}
		}
	}

	if err := r.opts.Store.SetTurnLiveSteps(ctx, turn.ID, []domain.Step{{Tool: "summarize", Label: "conversation"}}); err == nil {
		r.opts.Hub.Publish(turn.ChatID)
	}
	priorText := ""
	if prior != nil {
		priorText = prior.Text
	}
	text, err := ag.Summarize(ctx, priorText, Transcript(old, turnMsgs), choice)
	if err != nil {
		return prior, err
	}
	tokens := 0
	if last != nil {
		tokens = last.ContextTokens
	}
	sum := &domain.ChatSummary{ChatID: turn.ChatID, Text: text, ThroughTurnID: summarised[len(summarised)-1], ThroughAt: through, TokensBefore: tokens}
	if err := r.opts.Store.SaveSummary(context.WithoutCancel(ctx), sum); err != nil {
		return prior, err
	}
	slog.Info("chat summarised", "chat", turn.ChatID, "turns", len(summarised), "tokensBefore", tokens)
	r.opts.Hub.Publish(turn.ChatID)
	return sum, nil
}

// memory is what the agent remembers about the chat's user, for its prompt.
func (r *Runner) memory(chatID string) (string, error) {
	chat, err := r.opts.Store.GetChat(r.ctx, chatID)
	if err != nil {
		return "", fmt.Errorf("loading chat: %w", err)
	}
	if chat.UserID == "" {
		return "", nil
	}
	mems, err := r.opts.Store.UserMemories(r.ctx, chat.UserID)
	if err != nil {
		return "", fmt.Errorf("loading memory: %w", err)
	}
	return tools.MemoryPrompt(mems), nil
}

func (r *Runner) resume(ctx context.Context, turn *domain.Turn, ag *agent.Agent, choice agent.Choice) (agent.Result, error) {
	decisions, err := r.opts.Store.ResumeDecisions(ctx, turn.ID)
	if err != nil {
		return agent.Result{}, fmt.Errorf("loading decisions: %w", err)
	}
	var prior []*schema.AgenticMessage
	if turn.Messages != "" {
		if err := json.Unmarshal([]byte(turn.Messages), &prior); err != nil {
			return agent.Result{}, fmt.Errorf("decoding paused messages: %w", err)
		}
	}
	targets := make(map[string]guard.Decision, len(decisions))
	for interruptID, d := range decisions {
		targets[interruptID] = guard.Decision{Allow: d.Allow, Reason: d.Reason}
	}
	return ag.Resume(ctx, turn.ID, choice, targets, prior)
}

// policy is what the turn's tool calls are checked against: the chat's mode
// and rules, and the request the turn answers.
func (r *Runner) policy(turn *domain.Turn, msgs []store.Message) (guard.Run, error) {
	settings, err := r.opts.Store.ChatSettings(r.ctx, turn.ChatID)
	if err != nil {
		return guard.Run{}, fmt.Errorf("loading settings: %w", err)
	}
	mode, ok := guard.ParseMode(settings[guard.ModeSetting])
	if !ok {
		mode = guard.DefaultMode
	}
	rules, err := r.opts.Store.ChatRules(r.ctx, turn.ChatID)
	if err != nil {
		return guard.Run{}, fmt.Errorf("loading rules: %w", err)
	}
	return guard.Run{
		ChatID:  turn.ChatID,
		TurnID:  turn.ID,
		Mode:    mode,
		Rules:   guard.Rules(rules),
		Request: turnRequest(turn.ID, msgs),
	}, nil
}

// turnRequest is what a turn's messages ask for, for the classifier. Messages
// a wakeup posted are labelled, since the agent wrote them when it scheduled
// the wakeup and the user didn't type them now.
func turnRequest(turnID string, msgs []store.Message) string {
	var request []string
	for _, m := range msgs {
		if m.User == nil || m.TurnID != turnID {
			continue
		}
		text := strings.TrimSpace(m.Text)
		if m.WakeupID != "" {
			text = guard.WakeupLabel + " " + text
		}
		request = append(request, text)
	}
	return strings.Join(request, "\n\n")
}

func (r *Runner) pause(ctx context.Context, turn *domain.Turn, res agent.Result) error {
	messages, err := json.Marshal(res.Messages)
	if err != nil {
		return err
	}
	interrupts := make(map[string]string, len(res.Interrupted.Approvals))
	for interruptID, approvalID := range res.Interrupted.Approvals {
		interrupts[approvalID] = interruptID
	}
	return r.opts.Store.PauseTurn(ctx, turn, string(messages), interrupts)
}

// output adds each step's approval to the turn's result.
func (r *Runner) output(ctx context.Context, turnID string, res agent.Result) (store.TurnOutput, error) {
	out, err := toOutput(res)
	if err != nil {
		return out, err
	}
	approvals, err := r.opts.Store.TurnApprovals(ctx, turnID)
	if err != nil {
		return out, err
	}
	byCall := map[string]domain.ToolApproval{}
	for _, a := range approvals {
		byCall[a.CallID] = a
	}
	for i, st := range res.Steps {
		a, ok := byCall[st.CallID]
		if !ok {
			continue
		}
		out.Steps[i].Approval = a.DecidedBy
		if a.Status == domain.ApprovalDenied {
			out.Steps[i].Approval = "denied"
		}
		out.Steps[i].ApprovalReason = a.Reason
	}
	return out, nil
}

// Transcript builds the agent's input for a chat's history (oldest first).
// Messages are grouped by turn, each turn's user messages before its reply,
// since users may keep writing while a reply is produced. A turn's reply is
// replayed from its stored Eino messages, so the model sees its earlier tool
// calls and results. User messages not yet claimed by a turn are left for the
// next turn, and consecutive user messages are merged.
func Transcript(msgs []store.Message, turnMsgs map[string]string) []*schema.AgenticMessage {
	return TranscriptFrom(msgs, turnMsgs, nil)
}

// TranscriptFrom is Transcript starting from a summary: it stands in for the
// turns it covers, and later messages follow as they are.
func TranscriptFrom(msgs []store.Message, turnMsgs map[string]string, summary *domain.ChatSummary) []*schema.AgenticMessage {
	if summary != nil {
		covered := map[string]bool{}
		for _, m := range msgs {
			if m.TurnID == "" {
				continue
			}
			covered[m.TurnID] = true
			if m.TurnID == summary.ThroughTurnID {
				break
			}
		}
		if !covered[summary.ThroughTurnID] {
			covered = nil
		}
		var rest []store.Message
		for _, m := range msgs {
			if !covered[m.TurnID] {
				rest = append(rest, m)
			}
		}
		msgs = rest
	}
	turnOrder := map[string]int{}
	var claimed []store.Message
	for _, m := range msgs {
		if m.TurnID == "" {
			continue
		}
		if _, ok := turnOrder[m.TurnID]; !ok {
			turnOrder[m.TurnID] = len(turnOrder)
		}
		claimed = append(claimed, m)
	}
	slices.SortStableFunc(claimed, func(a, b store.Message) int {
		return cmp.Or(
			cmp.Compare(turnOrder[a.TurnID], turnOrder[b.TurnID]),
			cmp.Compare(boolInt(a.Bot != nil), boolInt(b.Bot != nil)),
		)
	})

	var out []*schema.AgenticMessage
	var pending []string
	if summary != nil {
		pending = append(pending, agent.WrapUserText(summary.Text,
			agent.Attr{Name: "source", Value: "summary"},
			agent.Attr{Name: "through", Value: summary.ThroughAt.UTC().Format(time.RFC3339)}))
	}
	flush := func() {
		if len(pending) > 0 {
			out = append(out, agent.UserMessage(strings.Join(pending, "\n\n")))
			pending = nil
		}
	}
	for _, m := range claimed {
		if m.User != nil {
			pending = append(pending, userText(m))
			continue
		}
		flush()
		var stored []*schema.AgenticMessage
		if json.Unmarshal([]byte(turnMsgs[m.TurnID]), &stored) == nil && len(stored) > 0 {
			out = append(out, withoutImages(stored)...)
		} else {
			out = append(out, agent.AssistantMessage(m.Text))
		}
	}
	flush()
	return out
}

// userText is a user message as the model sees it, with when it was sent. A
// wakeup's message says so, since the user didn't just write it. It depends
// only on the stored message, so that replayed history stays cacheable.
func userText(m store.Message) string {
	attrs := []agent.Attr{{Name: "sent_at", Value: m.Timestamp.UTC().Format(time.RFC3339)}}
	if m.WakeupID != "" {
		attrs = append(attrs, agent.Attr{Name: "source", Value: "wakeup"}, agent.Attr{Name: "wakeup_id", Value: m.WakeupID})
	}
	return agent.WrapUserText(strings.TrimSpace(m.Text), attrs...)
}

func toOutput(res agent.Result) (store.TurnOutput, error) {
	messages, err := json.Marshal(res.Messages)
	if err != nil {
		return store.TurnOutput{}, fmt.Errorf("encoding turn messages: %w", err)
	}
	citations := make([]domain.Citation, len(res.Citations))
	for i, c := range res.Citations {
		citations[i] = domain.Citation{URL: c.URL, Title: c.Title, CitedText: c.CitedText}
	}
	steps := make([]domain.Step, len(res.Steps))
	for i, st := range res.Steps {
		steps[i] = domain.Step{CallID: st.CallID, Tool: st.Tool, Label: st.Label}
	}
	return store.TurnOutput{
		Text:             res.Text,
		Citations:        citations,
		Steps:            steps,
		Messages:         string(messages),
		InputTokens:      res.Usage.InputTokens,
		OutputTokens:     res.Usage.OutputTokens,
		CacheReadTokens:  res.Usage.CacheReadTokens,
		CacheWriteTokens: res.Usage.CacheWriteTokens,
		WebSearches:      res.Usage.WebSearches,
		ContextTokens:    res.ContextTokens,
	}, nil
}

// withoutImages replaces images in tool results (e.g. screenshots) with a
// note: they matter to the turn that took them, and would fill the context if
// replayed every turn after.
func withoutImages(msgs []*schema.AgenticMessage) []*schema.AgenticMessage {
	for _, m := range msgs {
		for _, b := range m.ContentBlocks {
			r := b.FunctionToolResult
			if r == nil {
				continue
			}
			for i, c := range r.Content {
				if c.Image != nil {
					r.Content[i] = &schema.FunctionToolResultContentBlock{
						Type: schema.FunctionToolResultContentBlockTypeText,
						Text: &schema.UserInputText{Text: "[screenshot from an earlier turn]"},
					}
				}
			}
		}
	}
	return msgs
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
