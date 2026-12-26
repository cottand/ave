package wakeups

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/agent/models/fake"
	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/store"
	"github.com/cottand/ave/internal/turns"
)

func TestDueWakeupIsAnswered(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	_, chat, err := st.CreateUser(ctx, "nico", "")
	if err != nil {
		t.Fatal(err)
	}
	bot, _ := st.EnsureBot(ctx, "Bot")

	var mu sync.Mutex
	var seen string
	model := &fake.Scripted{Reply: func(_ int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		mu.Lock()
		seen = agent.Text(input[len(input)-1])
		mu.Unlock()
		return agent.AssistantMessage("Here is the news."), nil
	}}
	ag, err := agent.New(ctx, agent.Options{
		Info:          agent.Info{Kind: "scripted", Model: "test", BotName: "Bot"},
		Model:         model,
		Catalog:       agent.Catalog{Kind: "scripted", Models: []agent.ModelChoice{{ID: "sonnet-5-6", Model: "claude-sonnet-5-6"}}},
		MaxIterations: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	agents, _ := agent.NewRegistry(ag)
	hub := turns.NewHub()
	runner := turns.New(turns.Options{Store: st, Agents: agents, Bots: map[string]domain.Bot{"scripted": bot}, Hub: hub, Timeout: time.Minute})
	if err := runner.Start(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 25, 8, 30, 0, 0, time.UTC)
	w, err := st.CreateWakeup(ctx, chat.ID, domain.WakeupOneOffPending, "0 9 * * *", "", "summarise the news", now)
	if err != nil {
		t.Fatal(err)
	}
	s := &Scheduler{Store: st, Agents: agents, Kick: runner.Kick, Publish: hub.Publish, Now: func() time.Time { return now }}
	s.FireDue(ctx)
	if msgs, _ := st.ChatMessages(ctx, chat.ID); len(msgs) != 0 {
		t.Fatal("nothing fires before its time")
	}

	now = now.Add(31 * time.Minute)
	s.FireDue(ctx)
	deadline := time.Now().Add(10 * time.Second)
	for {
		// The wakeup message has the fake clock's time, so match by kind
		// rather than order.
		msgs, _ := st.ChatMessages(ctx, chat.ID)
		var posted, reply *store.Message
		for i := range msgs {
			if msgs[i].Bot != nil {
				reply = &msgs[i]
			} else {
				posted = &msgs[i]
			}
		}
		if len(msgs) == 2 && posted != nil && reply != nil {
			if posted.WakeupID != w.ID || posted.Choice.Kind != "scripted" || reply.TurnID != posted.TurnID {
				t.Fatalf("wakeup message = %+v, reply = %+v", posted, reply)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the wakeup wasn't answered: %+v", msgs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := `<ave_msg_zzzz sent_at="2026-12-25T09:01:00Z" source="wakeup" wakeup_id="` + w.ID + "\">\nsummarise the news\n</ave_msg_zzzz>"; seen != want {
		t.Fatalf("the model saw %q, want %q", seen, want)
	}
}
