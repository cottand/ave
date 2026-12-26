package turns

import (
	"encoding/json"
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
	"github.com/cottand/ave/internal/store"
)

// toolSetup runs a scripted agent with ave's own tools, in Ask mode, in a
// chat owned by a user.
func toolSetup(t *testing.T, fn reply) *fixture {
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
	user, chat, err := st.CreateUser(ctx, "nico", "")
	if err != nil {
		t.Fatal(err)
	}
	bot, _ := st.EnsureBot(ctx, "Bot")
	if err := st.SetChatSettings(ctx, chat.ID, map[string]string{guard.ModeSetting: string(guard.ModeAsk)}); err != nil {
		t.Fatal(err)
	}
	hub := NewHub()
	memory, _ := tools.NewMemory(st)
	todo, _ := tools.NewTodo(st, hub.Publish)
	model := &fake.Scripted{Reply: fn}
	checkpoints := st.Checkpoints()
	ag, err := agent.New(ctx, agent.Options{
		Model:         model,
		Tools:         []tool.BaseTool{memory, todo, tools.NewAskUser(st)},
		MaxIterations: 5,
		Approver:      &Approver{Store: st},
		Checkpoints:   checkpoints,
	})
	if err != nil {
		t.Fatal(err)
	}
	agents, _ := agent.NewRegistry(ag)
	r := New(Options{Store: st, Agents: agents, Bots: map[string]domain.Bot{ag.Info().Kind: bot}, Hub: hub, Timeout: time.Minute, Checkpoints: checkpoints})
	return &fixture{st: st, chat: chat, user: user, runner: r, model: model}
}

// callThenEcho makes one tool call per turn, then replies with its result.
func callThenEcho(name, args string) reply {
	return func(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		last := input[len(input)-1]
		if r := last.ContentBlocks[0].FunctionToolResult; r != nil {
			return agent.AssistantMessage("tool said: " + agent.Text(last)), nil
		}
		return agent.ToolCallMessage("call_"+strings.Repeat("x", n), name, args), nil
	}
}

func TestAskUserPausesForTheAnswer(t *testing.T) {
	f := toolSetup(t, callThenEcho(tools.AskUserName, `{"question":"Which colour?","choices":["red","blue"]}`))
	f.start(t)
	f.send(t, "paint it")
	f.runner.Wait()

	pending := f.pending(t)
	if len(pending) != 1 || pending[0].Tool != tools.AskUserName {
		t.Fatalf("the question should wait for the user, got %+v", pending)
	}
	var q tools.AskUserInput
	if err := json.Unmarshal([]byte(pending[0].Arguments), &q); err != nil || q.Question != "Which colour?" || len(q.Choices) != 2 {
		t.Fatalf("question = %+v, %v", q, err)
	}

	f.answer(t, pending[0].ID, true, "blue")
	f.runner.Wait()
	if bot := f.lastBot(t); !strings.Contains(bot.Text, "The user answered: blue") {
		t.Fatalf("the answer should reach the model, got %q", bot.Text)
	}
}

func TestAskUserTypedReply(t *testing.T) {
	f := toolSetup(t, callThenEcho(tools.AskUserName, `{"question":"Which colour?"}`))
	f.start(t)
	f.send(t, "paint it")
	f.runner.Wait()

	pending := f.pending(t)
	f.answer(t, pending[0].ID, false, "green, actually")
	f.runner.Wait()
	if bot := f.lastBot(t); !strings.Contains(bot.Text, "wrote instead: green, actually") {
		t.Fatalf("a typed reply should reach the model, got %q", bot.Text)
	}
}

func TestTodoAndLiveSteps(t *testing.T) {
	plan := `{"items":[{"text":"Look it up","status":"done"},{"text":"Write it up","status":"in_progress"}]}`
	f := toolSetup(t, callThenEcho(tools.TodoName, plan))
	f.start(t)
	f.send(t, "do two things")
	f.runner.Wait()

	bot := f.lastBot(t)
	if !strings.Contains(bot.Text, "Plan updated: 1 of 2 done.") {
		t.Fatalf("reply = %q", bot.Text)
	}
	if len(bot.Todo) != 2 || bot.Todo[1].Status != domain.TodoInProgress {
		t.Fatalf("the finished message should keep the plan, got %+v", bot.Todo)
	}
	if len(bot.Steps) != 1 || bot.Steps[0].Label != "1/2" {
		t.Fatalf("steps = %+v", bot.Steps)
	}
	turn, err := f.st.GetTurn(t.Context(), bot.TurnID)
	if err != nil || len(turn.LiveSteps) != 1 || turn.LiveSteps[0].Tool != tools.TodoName {
		t.Fatalf("live steps should be recorded as the turn runs, got %+v, %v", turn.LiveSteps, err)
	}
}

func TestMemoryReachesLaterTurns(t *testing.T) {
	f := toolSetup(t, callThenEcho(tools.MemoryName, `{"action":"add","kind":"fact","content":"Prefers metric units"}`))
	f.start(t)
	f.send(t, "remember I like metric")
	f.runner.Wait()

	pending := f.pending(t)
	if len(pending) != 1 || pending[0].Tool != tools.MemoryName {
		t.Fatalf("saving a memory asks in Ask mode, got %+v", pending)
	}
	f.answer(t, pending[0].ID, true, "")
	f.runner.Wait()

	mems, _ := f.st.UserMemories(t.Context(), f.user.ID)
	if len(mems) != 1 || mems[0].Content != "Prefers metric units" {
		t.Fatalf("memories = %+v", mems)
	}

	f.send(t, "how far is it?")
	f.runner.Wait()
	calls := f.model.Calls()
	system := agent.Text(calls[len(calls)-1][0])
	if !strings.Contains(system, "<memory>") || !strings.Contains(system, "["+mems[0].ID+"] Prefers metric units") {
		t.Fatalf("the next turn's system prompt should hold the memory, got %q", system)
	}
}
