package turns

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/store"
)

type scriptedAgent struct {
	mu    sync.Mutex
	calls []agent.Request
	reply func(n int, req agent.Request) (agent.Result, error)
}

func (a *scriptedAgent) Info() agent.Info {
	return agent.Info{Kind: "scripted", Model: "test", BotName: "Bot"}
}

func (a *scriptedAgent) Reply(_ context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
	a.mu.Lock()
	a.calls = append(a.calls, req)
	n := len(a.calls)
	a.mu.Unlock()
	return a.reply(n, req)
}

func (a *scriptedAgent) requests() []agent.Request {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]agent.Request(nil), a.calls...)
}

func lastText(req agent.Request) string {
	return req.Messages[len(req.Messages)-1].Text
}

type fixture struct {
	st     *store.Store
	chat   domain.Chat
	user   domain.User
	runner *Runner
	agent  *scriptedAgent
}

func setup(t *testing.T, reply func(n int, req agent.Request) (agent.Result, error)) *fixture {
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
	ag := &scriptedAgent{reply: reply}
	r := New(Options{Store: st, Agent: ag, Bot: bot, Hub: NewHub(), Timeout: time.Minute})
	return &fixture{st: st, chat: chat, user: user, runner: r, agent: ag}
}

func (f *fixture) start(t *testing.T) {
	t.Helper()
	if err := f.runner.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) send(t *testing.T, text string) {
	t.Helper()
	if _, err := f.st.AddUserMessage(t.Context(), f.chat.ID, f.user, text); err != nil {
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

func echo(_ int, req agent.Request) (agent.Result, error) {
	return agent.Result{Text: "re: " + lastText(req), Usage: agent.Usage{InputTokens: 3, OutputTokens: 2}}, nil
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
	f := setup(t, func(n int, req agent.Request) (agent.Result, error) {
		if n == 1 {
			close(started)
			<-release
		}
		return echo(n, req)
	})
	f.start(t)

	f.send(t, "first")
	<-started
	f.send(t, "second")
	f.send(t, "third")
	close(release)
	f.runner.Wait()

	reqs := f.agent.requests()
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
	f := setup(t, func(n int, req agent.Request) (agent.Result, error) {
		if n == 1 {
			return agent.Result{}, errors.New("boom")
		}
		return echo(n, req)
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
	f := setup(t, func(n int, req agent.Request) (agent.Result, error) {
		if n == 1 {
			return agent.Result{}, errors.New("boom")
		}
		return echo(n, req)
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
	if got := lastText(f.agent.requests()[1]); got != "first\n\nsecond" {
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
	if len(f.agent.requests()) != 0 {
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
	if _, err := f.st.AddUserMessage(t.Context(), f.chat.ID, f.user, "sent before restart"); err != nil {
		t.Fatal(err)
	}
	f.start(t)
	f.runner.Wait()

	msgs := f.messages(t)
	if len(msgs) != 2 || msgs[1].Text != "re: sent before restart" {
		t.Fatalf("unexpected messages: %+v", msgs)
	}
}
