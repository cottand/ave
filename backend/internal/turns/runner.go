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
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/sandbox"
	"github.com/cottand/ave/internal/store"
)

type Options struct {
	Store   *store.Store
	Agent   *agent.Agent
	Bot     domain.Bot
	Hub     *Hub
	Timeout time.Duration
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
	info := r.opts.Agent.Info()
	modelName := cmp.Or(r.opts.Agent.Catalog().ModelName(choice.Model), info.Model)
	if err := r.opts.Store.StartTurn(r.ctx, turn, store.TurnAgent{Kind: info.Kind, Model: modelName}); err != nil {
		log.Error("starting turn", "err", err)
		return false
	}
	r.opts.Hub.Publish(chatID)
	defer r.opts.Hub.Publish(chatID)

	res, err := r.reply(chatID, agent.Choice{Model: choice.Model, Effort: choice.Effort})
	var out store.TurnOutput
	if err == nil {
		out, err = toOutput(res)
	}
	// Persist the outcome even when the runner is shutting down.
	saveCtx := context.WithoutCancel(r.ctx)
	if err != nil {
		if r.ctx.Err() != nil {
			err = errors.New("interrupted by server shutdown")
		}
		log.Warn("turn failed", "err", err)
		if err := r.opts.Store.FailTurn(saveCtx, turn, err); err != nil {
			log.Error("saving failed turn", "err", err)
			return false
		}
		return true
	}

	if err := r.opts.Store.CompleteTurn(saveCtx, turn, r.opts.Bot, out); err != nil {
		log.Error("saving turn", "err", err)
		return false
	}
	log.Info("turn succeeded", "steps", len(res.Steps), "inputTokens", res.Usage.InputTokens, "outputTokens", res.Usage.OutputTokens)
	return true
}

func (r *Runner) reply(chatID string, choice agent.Choice) (agent.Result, error) {
	msgs, err := r.opts.Store.ChatMessages(r.ctx, chatID)
	if err != nil {
		return agent.Result{}, fmt.Errorf("loading messages: %w", err)
	}
	turnMsgs, err := r.opts.Store.TurnMessages(r.ctx, chatID)
	if err != nil {
		return agent.Result{}, fmt.Errorf("loading turn messages: %w", err)
	}
	ctx, cancel := context.WithTimeout(sandbox.WithChat(r.ctx, chatID), r.opts.Timeout)
	defer cancel()
	return r.opts.Agent.Reply(ctx, Transcript(msgs, turnMsgs), choice)
}

// Transcript builds the agent's input for a chat's history (oldest first).
// Messages are grouped by turn, each turn's user messages before its reply,
// since users may keep writing while a reply is produced. A turn's reply is
// replayed from its stored Eino messages, so the model sees its earlier tool
// calls and results. User messages not yet claimed by a turn are left for the
// next turn, and consecutive user messages are merged.
func Transcript(msgs []store.Message, turnMsgs map[string]string) []*schema.AgenticMessage {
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
	flush := func() {
		if len(pending) > 0 {
			out = append(out, agent.UserMessage(strings.Join(pending, "\n\n")))
			pending = nil
		}
	}
	for _, m := range claimed {
		if m.User != nil {
			pending = append(pending, strings.TrimSpace(m.Text))
			continue
		}
		flush()
		var stored []*schema.AgenticMessage
		if json.Unmarshal([]byte(turnMsgs[m.TurnID]), &stored) == nil && len(stored) > 0 {
			out = append(out, stored...)
		} else {
			out = append(out, agent.AssistantMessage(m.Text))
		}
	}
	flush()
	return out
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
		steps[i] = domain.Step{Tool: st.Tool, Label: st.Label}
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
	}, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
