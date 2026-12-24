package turns

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/agent/models/fake"
	"github.com/cottand/ave/internal/agent/tools"
	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/guard"
	"github.com/cottand/ave/internal/sandbox/local"
	"github.com/cottand/ave/internal/store"
)

// shellThenAnswer calls shell once per turn, then reports the tool's result.
func shellThenAnswer(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
	last := input[len(input)-1]
	if last.Role == schema.AgenticRoleTypeUser && last.ContentBlocks[0].FunctionToolResult == nil {
		return agent.ToolCallMessage("call_"+strings.Repeat("x", n), tools.ShellName, `{"command":"echo ran"}`), nil
	}
	return agent.AssistantMessage("tool said: " + agent.Text(last)), nil
}

func approvalSetup(t *testing.T, mode guard.Mode) *fixture {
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
	chat, _ := st.EnsureDefaultChat(ctx)
	user, _ := st.EnsureDefaultUser(ctx)
	bot, _ := st.EnsureBot(ctx, "Bot")
	if err := st.SetChatSettings(ctx, chat.ID, map[string]string{guard.ModeSetting: string(mode)}); err != nil {
		t.Fatal(err)
	}

	sandboxTools, err := tools.NewSandboxTools(&local.Provider{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	model := &fake.Scripted{Reply: shellThenAnswer}
	checkpoints := st.Checkpoints()
	ag, err := agent.New(ctx, agent.Options{
		Model:         model,
		Tools:         append([]tool.BaseTool(nil), sandboxTools...),
		MaxIterations: 5,
		Approver:      &guard.Service{Store: st},
		Checkpoints:   checkpoints,
	})
	if err != nil {
		t.Fatal(err)
	}
	agents, err := agent.NewRegistry(ag)
	if err != nil {
		t.Fatal(err)
	}
	r := New(Options{Store: st, Agents: agents, Bots: map[string]domain.Bot{ag.Info().Kind: bot}, Hub: NewHub(), Timeout: time.Minute, Checkpoints: checkpoints})
	return &fixture{st: st, chat: chat, user: user, runner: r, model: model}
}

func (f *fixture) pending(t *testing.T) []domain.ToolApproval {
	t.Helper()
	a, err := f.st.PendingApprovals(t.Context(), f.chat.ID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (f *fixture) answer(t *testing.T, approvalID string, allow bool, reason string) {
	t.Helper()
	_, ready, err := f.st.DecideApproval(t.Context(), f.chat.ID, approvalID, allow, reason)
	if err != nil {
		t.Fatal(err)
	}
	if ready {
		f.runner.Kick(f.chat.ID)
	}
}

func (f *fixture) lastBot(t *testing.T) store.Message {
	t.Helper()
	msgs := f.messages(t)
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Bot != nil {
			return msgs[i]
		}
	}
	t.Fatal("no bot message")
	return store.Message{}
}

func TestAskModeWaitsForApproval(t *testing.T) {
	f := approvalSetup(t, guard.ModeAsk)
	f.start(t)
	f.send(t, "run it")
	f.runner.Wait()

	ts := f.activeTurns(t)
	if len(ts) != 1 || ts[0].Status != domain.TurnAwaiting {
		t.Fatalf("turn should await approval, got %+v", ts)
	}
	pending := f.pending(t)
	if len(pending) != 1 || pending[0].Tool != tools.ShellName || pending[0].Reason != "ask mode" {
		t.Fatalf("unexpected pending approvals: %+v", pending)
	}

	// A restart leaves the turn waiting rather than failing it.
	if _, err := f.st.RecoverTurns(t.Context()); err != nil {
		t.Fatal(err)
	}
	if ts := f.activeTurns(t); ts[0].Status != domain.TurnAwaiting {
		t.Fatalf("restart must not touch awaiting turns, got %s", ts[0].Status)
	}

	f.answer(t, pending[0].ID, true, "")
	f.runner.Wait()

	if ts := f.activeTurns(t); len(ts) != 0 {
		t.Fatalf("turn should be done, got %+v", ts)
	}
	bot := f.lastBot(t)
	if !strings.Contains(bot.Text, "exit code: 0") || !strings.Contains(bot.Text, "ran") {
		t.Fatalf("approved command should have run, got %q", bot.Text)
	}
	if len(bot.Steps) != 1 || bot.Steps[0].Approval != "user" {
		t.Fatalf("step should record the user's approval, got %+v", bot.Steps)
	}
	if has, _ := f.st.Checkpoints().Has(t.Context(), bot.TurnID); has {
		t.Fatal("the checkpoint should be removed once the turn finishes")
	}
}

func TestDenyWithMessage(t *testing.T) {
	f := approvalSetup(t, guard.ModeAsk)
	f.start(t)
	f.send(t, "run it")
	f.runner.Wait()

	msg, err := f.st.AddUserMessage(t.Context(), f.chat.ID, f.user, "no, list files instead", store.Choice{})
	if err != nil {
		t.Fatal(err)
	}
	continued, err := f.st.ContinueAwaiting(t.Context(), f.chat.ID, msg.ID, msg.Text)
	if err != nil || !continued {
		t.Fatalf("message should continue the awaiting turn: %v %v", continued, err)
	}
	f.runner.Kick(f.chat.ID)
	f.runner.Wait()

	bot := f.lastBot(t)
	if bot.Text != "tool said: denied by the user: the user replied instead: no, list files instead" {
		t.Fatalf("the model should see the denial, got %q", bot.Text)
	}
	if bot.Steps[0].Approval != "denied" {
		t.Fatalf("step should be marked denied, got %+v", bot.Steps)
	}
	msgs := f.messages(t)
	if msgs[1].TurnID != bot.TurnID {
		t.Fatal("the reply should be claimed by the resumed turn, not start a new one")
	}
	if len(f.model.Calls()) != 2 {
		t.Fatalf("expected the tool call and the answer, got %d model calls", len(f.model.Calls()))
	}
}

func TestRulesAndYOLOSkipApproval(t *testing.T) {
	f := approvalSetup(t, guard.ModeAsk)
	if err := f.st.AddRule(t.Context(), domain.ToolRule{ChatID: f.chat.ID, Tool: tools.ShellName}); err != nil {
		t.Fatal(err)
	}
	f.start(t)
	f.send(t, "run it")
	f.runner.Wait()
	if bot := f.lastBot(t); bot.Steps[0].Approval != "rule" {
		t.Fatalf("an always-allow rule should allow the call, got %+v", bot.Steps)
	}

	y := approvalSetup(t, guard.ModeYOLO)
	y.start(t)
	y.send(t, "run it")
	y.runner.Wait()
	if bot := y.lastBot(t); bot.Steps[0].Approval != "mode" || len(y.pending(t)) != 0 {
		t.Fatalf("yolo should never ask, got %+v", bot.Steps)
	}
}
