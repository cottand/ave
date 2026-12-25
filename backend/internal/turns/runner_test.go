package turns

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/agent/models/fake"
	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/store"
)

type reply = func(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error)

func lastText(input []*schema.AgenticMessage) string {
	return unwrap(agent.Text(input[len(input)-1]))
}

type fixture struct {
	st     *store.Store
	chat   domain.Chat
	user   domain.User
	runner *Runner
	model  *fake.Scripted
}

func setup(t *testing.T, fn reply) *fixture {
	t.Helper()
	ctx := t.Context()
	st, err := store.Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	chat, err := st.EnsureDefaultChat(ctx)
	if err != nil {
		t.Fatal(err)
	}
	user, err := st.EnsureDefaultUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bot, err := st.EnsureBot(ctx, "Bot")
	if err != nil {
		t.Fatal(err)
	}
	model := &fake.Scripted{Reply: fn}
	ag, err := agent.New(ctx, agent.Options{
		Info:  agent.Info{Kind: "scripted", Model: "test", BotName: "Bot"},
		Model: model,
		Catalog: agent.Catalog{Kind: "scripted", Models: []agent.ModelChoice{
			{ID: "sonnet-5-6", Model: "claude-sonnet-5-6"},
			{ID: "opus-5-6", Model: "claude-opus-5-6"},
		}},
		MaxIterations: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	agents, err := agent.NewRegistry(ag)
	if err != nil {
		t.Fatal(err)
	}
	r := New(Options{Store: st, Agents: agents, Bots: map[string]domain.Bot{ag.Info().Kind: bot}, Hub: NewHub(), Timeout: time.Minute})
	return &fixture{st: st, chat: chat, user: user, runner: r, model: model}
}

func (f *fixture) start(t *testing.T) {
	t.Helper()
	if err := f.runner.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) send(t *testing.T, text string) {
	t.Helper()
	if _, err := f.st.AddUserMessage(t.Context(), f.chat.ID, f.user, text, store.Choice{}); err != nil {
		t.Fatal(err)
	}
	f.runner.Kick(f.chat.ID)
}

func (f *fixture) messages(t *testing.T) []store.Message {
	t.Helper()
	msgs, err := f.st.ChatMessages(t.Context(), f.chat.ID)
	if err != nil {
		t.Fatal(err)
	}
	return msgs
}

func (f *fixture) activeTurns(t *testing.T) []domain.Turn {
	t.Helper()
	ts, err := f.st.ActiveTurns(t.Context(), f.chat.ID)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

func echo(_ int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
	return agent.AssistantMessage("re: " + lastText(input)), nil
}

func TestReplies(t *testing.T) {
	f := setup(t, echo)
	f.start(t)
	f.send(t, "hello")
	f.runner.Wait()

	msgs := f.messages(t)
	if len(msgs) != 2 || msgs[1].Bot == nil || msgs[1].Text != "re: hello" {
		t.Fatalf("unexpected messages: %+v", msgs)
	}
	if msgs[0].TurnID == "" || msgs[0].TurnID != msgs[1].TurnID {
		t.Fatalf("messages not linked to the same turn: %q %q", msgs[0].TurnID, msgs[1].TurnID)
	}
	if ts := f.activeTurns(t); len(ts) != 0 {
		t.Fatalf("expected no active turns, got %+v", ts)
	}
}

func TestBatchesMessagesSentDuringTurn(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	f := setup(t, func(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		if n == 1 {
			close(started)
			<-release
		}
		return echo(n, input)
	})
	f.start(t)

	f.send(t, "first")
	<-started
	f.send(t, "second")
	f.send(t, "third")
	close(release)
	f.runner.Wait()

	reqs := f.model.Calls()
	if len(reqs) != 2 {
		t.Fatalf("expected 2 agent calls, got %d", len(reqs))
	}
	if got := lastText(reqs[1]); got != "second\n\nthird" {
		t.Fatalf("second turn should answer the batch, got %q", got)
	}
	if got := len(f.messages(t)); got != 5 {
		t.Fatalf("expected 3 user + 2 bot messages, got %d", got)
	}
}

func TestRetryFailedTurn(t *testing.T) {
	f := setup(t, func(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		if n == 1 {
			return nil, errors.New("boom")
		}
		return echo(n, input)
	})
	f.start(t)
	f.send(t, "hello")
	f.runner.Wait()

	ts := f.activeTurns(t)
	if len(ts) != 1 || ts[0].Status != domain.TurnFailed || ts[0].Error != "boom" {
		t.Fatalf("expected one failed turn, got %+v", ts)
	}

	if err := f.st.RetryTurn(t.Context(), f.chat.ID, ts[0].ID); err != nil {
		t.Fatal(err)
	}
	f.runner.Kick(f.chat.ID)
	f.runner.Wait()

	if ts := f.activeTurns(t); len(ts) != 0 {
		t.Fatalf("expected retry to succeed, got %+v", ts)
	}
	msgs := f.messages(t)
	if len(msgs) != 2 || msgs[1].Text != "re: hello" || msgs[1].TurnID != ts[0].ID {
		t.Fatalf("unexpected messages after retry: %+v", msgs)
	}
	if err := f.st.RetryTurn(t.Context(), f.chat.ID, ts[0].ID); !errors.Is(err, store.ErrTurnNotRetryable) {
		t.Fatalf("retrying a succeeded turn should fail, got %v", err)
	}
}

func TestNewMessageSupersedesFailedTurn(t *testing.T) {
	f := setup(t, func(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		if n == 1 {
			return nil, errors.New("boom")
		}
		return echo(n, input)
	})
	f.start(t)
	f.send(t, "first")
	f.runner.Wait()
	failed := f.activeTurns(t)[0]

	f.send(t, "second")
	f.runner.Wait()

	if ts := f.activeTurns(t); len(ts) != 0 {
		t.Fatalf("failed turn should be superseded, got %+v", ts)
	}
	if got := lastText(f.model.Calls()[1]); got != "first\n\nsecond" {
		t.Fatalf("new turn should see both messages, got %q", got)
	}
	if err := f.st.RetryTurn(t.Context(), f.chat.ID, failed.ID); !errors.Is(err, store.ErrTurnNotRetryable) {
		t.Fatalf("superseded turn should not be retryable, got %v", err)
	}
}

func TestStartRecoversTurns(t *testing.T) {
	f := setup(t, echo)
	ctx := t.Context()

	f.send(t, "left running")
	running, err := f.st.ClaimTurn(ctx, f.chat.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.StartTurn(ctx, running, store.TurnAgent{Kind: "scripted", Model: "test"}); err != nil {
		t.Fatal(err)
	}

	f.start(t)
	f.runner.Wait()

	ts := f.activeTurns(t)
	if len(ts) != 1 || ts[0].ID != running.ID || ts[0].Status != domain.TurnFailed {
		t.Fatalf("running turn should be failed after restart, got %+v", ts)
	}
	if len(f.model.Calls()) != 0 {
		t.Fatal("interrupted turn must not be re-run automatically")
	}

	if err := f.st.RetryTurn(ctx, f.chat.ID, running.ID); err != nil {
		t.Fatal(err)
	}
	f.runner.Kick(f.chat.ID)
	f.runner.Wait()
	if ts := f.activeTurns(t); len(ts) != 0 {
		t.Fatalf("expected pending turn to run, got %+v", ts)
	}
}

func TestStartResumesUnansweredMessages(t *testing.T) {
	f := setup(t, echo)
	if _, err := f.st.AddUserMessage(t.Context(), f.chat.ID, f.user, "sent before restart", store.Choice{}); err != nil {
		t.Fatal(err)
	}
	f.start(t)
	f.runner.Wait()

	msgs := f.messages(t)
	if len(msgs) != 2 || msgs[1].Text != "re: sent before restart" {
		t.Fatalf("unexpected messages: %+v", msgs)
	}
}

func TestTurnUsesNewestMessagesChoice(t *testing.T) {
	f := setup(t, echo)
	ctx := t.Context()
	for _, c := range []store.Choice{{Model: "sonnet-5-6", Effort: "low"}, {Model: "opus-5-6", Effort: "high"}} {
		if _, err := f.st.AddUserMessage(ctx, f.chat.ID, f.user, "msg", c); err != nil {
			t.Fatal(err)
		}
	}
	f.start(t)
	f.runner.Wait()

	if got := f.model.Choices(); !reflect.DeepEqual(got, []agent.Choice{{Model: "claude-opus-5-6", Effort: "high"}}) {
		t.Fatalf("the batched turn should use the newest message's choice, got %+v", got)
	}
	turnID := f.messages(t)[0].TurnID
	turn, err := f.st.GetTurn(ctx, turnID)
	if err != nil {
		t.Fatal(err)
	}
	if turn.Model != "claude-opus-5-6" {
		t.Fatalf("turn.Model = %q", turn.Model)
	}
}

func TestTurnUsesMessagesAgentKind(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	chat, _ := st.EnsureDefaultChat(ctx)
	user, _ := st.EnsureDefaultUser(ctx)
	bot, _ := st.EnsureBot(ctx, "Bot")

	models := map[string]*fake.Scripted{}
	var list []*agent.Agent
	for _, kind := range []string{"first", "second"} {
		m := &fake.Scripted{Reply: func(int, []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
			return agent.AssistantMessage("from " + kind), nil
		}}
		models[kind] = m
		a, err := agent.New(ctx, agent.Options{
			Info:    agent.Info{Kind: kind, BotName: "Bot"},
			Catalog: agent.Catalog{Kind: kind, Models: []agent.ModelChoice{{ID: "m", Model: "m-" + kind}}, DefaultModel: "m"},
			Model:   m, MaxIterations: 5,
		})
		if err != nil {
			t.Fatal(err)
		}
		list = append(list, a)
	}
	agents, err := agent.NewRegistry(list...)
	if err != nil {
		t.Fatal(err)
	}
	r := New(Options{Store: st, Agents: agents, Bots: map[string]domain.Bot{"first": bot, "second": bot}, Hub: NewHub(), Timeout: time.Minute})
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}

	send := func(kind string) string {
		if _, err := st.AddUserMessage(ctx, chat.ID, user, "hi", store.Choice{Kind: kind, Model: "m"}); err != nil {
			t.Fatal(err)
		}
		r.Kick(chat.ID)
		r.Wait()
		msgs, _ := st.ChatMessages(ctx, chat.ID)
		return msgs[len(msgs)-1].Text
	}
	if got := send("second"); got != "from second" {
		t.Fatalf("the message's kind should answer, got %q", got)
	}
	if got := send("gone"); got != "from first" {
		t.Fatalf("an unavailable kind should fall back to the default, got %q", got)
	}
}
