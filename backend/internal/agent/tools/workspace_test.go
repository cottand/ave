package tools

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/guard"
	"github.com/cottand/ave/internal/sandbox"
	"github.com/cottand/ave/internal/sandbox/local"
	"github.com/cottand/ave/internal/store"
)

func workspaceSetup(t *testing.T) (*store.Store, domain.Chat, *local.Provider, context.Context) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	st, err := store.Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, chat, err := st.CreateUser(t.Context(), "nico", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := guard.WithRun(sandbox.WithChat(t.Context(), chat.ID), guard.Run{ChatID: chat.ID, TurnID: "turn_1"})
	return st, chat, &local.Provider{Root: t.TempDir()}, ctx
}

func TestShareFile(t *testing.T) {
	st, chat, p, ctx := workspaceSetup(t)
	env, _ := p.For(ctx, chat.ID)
	if err := os.WriteFile(filepath.Join(env.Workdir(), "report.csv"), []byte("a,b\n1,2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	share, err := NewShareFile(p, st)
	if err != nil {
		t.Fatal(err)
	}
	out, err := share.InvokableRun(ctx, `{"path":"report.csv"}`)
	if err != nil || !strings.Contains(out, "Shared report.csv") {
		t.Fatalf("share = %q, %v", out, err)
	}
	f, err := st.CallFile(t.Context(), chat.ID, "turn_1", "")
	if err != nil || f.Name != "report.csv" || string(f.Data) != "a,b\n1,2\n" || !strings.HasPrefix(f.MIMEType, "text/csv") {
		t.Fatalf("stored file = %+v, %v", f, err)
	}
	if _, err := share.InvokableRun(ctx, `{"path":"missing.txt"}`); err == nil {
		t.Fatal("sharing a missing file should fail")
	}
}

var startedID = regexp.MustCompile(`process (p[0-9a-z]+)`)

func TestBackgroundProcess(t *testing.T) {
	_, _, p, ctx := workspaceSetup(t)
	s := &sandboxTools{provider: p}

	out, err := s.shell(ctx, ShellInput{Command: "echo started; sleep 1; echo finished", Background: true})
	m := startedID.FindStringSubmatch(out)
	if err != nil || m == nil {
		t.Fatalf("start = %q, %v", out, err)
	}
	id := m[1]

	if out, err := s.process(ctx, ProcessInput{Action: "list"}); err != nil || !strings.Contains(out, id) || !strings.Contains(out, "echo started") {
		t.Fatalf("list = %q, %v", out, err)
	}
	out, err = s.process(ctx, ProcessInput{Action: "wait", ID: id, TimeoutSeconds: 10})
	if err != nil || !strings.Contains(out, "exited with code 0") || !strings.Contains(out, "finished") {
		t.Fatalf("wait = %q, %v", out, err)
	}
	out, err = s.process(ctx, ProcessInput{Action: "output", ID: id, Offset: len("started\n")})
	if err != nil || strings.Contains(out, "started") || !strings.Contains(out, "finished") {
		t.Fatalf("output from an offset = %q, %v", out, err)
	}

	out, _ = s.shell(ctx, ShellInput{Command: "sleep 60", Background: true})
	long := startedID.FindStringSubmatch(out)[1]
	start := time.Now()
	if out, err := s.process(ctx, ProcessInput{Action: "kill", ID: long}); err != nil || !strings.Contains(out, "killed") {
		t.Fatalf("kill = %q, %v", out, err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("kill should not wait for the process")
	}
	if _, err := s.process(ctx, ProcessInput{Action: "output", ID: "../../etc"}); err == nil {
		t.Fatal("ids are checked")
	}
}

func TestMemoryLimits(t *testing.T) {
	st, _, _, ctx := workspaceSetup(t)
	m := &memoryTool{store: st}
	if _, err := m.run(ctx, MemoryInput{Action: "add", Kind: "fact", Content: strings.Repeat("x", maxFactChars+1)}); err == nil {
		t.Fatal("facts are short")
	}
	if _, err := m.run(ctx, MemoryInput{Action: "add", Kind: "skill", Content: "steps"}); err == nil {
		t.Fatal("skills need a title")
	}
	out, err := m.run(ctx, MemoryInput{Action: "add", Kind: "skill", Title: "Weekly report", Content: "1. Gather numbers"})
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSuffix(strings.Fields(out)[2], ".")
	if out, err := m.run(ctx, MemoryInput{Action: "read", ID: id}); err != nil || !strings.Contains(out, "1. Gather numbers") {
		t.Fatalf("read = %q, %v", out, err)
	}
	prompt := MemoryPrompt(mustMemories(t, st, ctx))
	if !strings.Contains(prompt, "Weekly report") || strings.Contains(prompt, "Gather numbers") {
		t.Fatalf("only skill titles go in the prompt: %q", prompt)
	}
	if _, err := m.run(ctx, MemoryInput{Action: "remove", ID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.run(ctx, MemoryInput{Action: "read", ID: id}); err == nil {
		t.Fatal("removed memories are gone")
	}
}

func mustMemories(t *testing.T, st *store.Store, ctx context.Context) []domain.UserMemory {
	t.Helper()
	chatID, _ := sandbox.ChatFrom(ctx)
	chat, _ := st.GetChat(ctx, chatID)
	mems, err := st.UserMemories(ctx, chat.UserID)
	if err != nil {
		t.Fatal(err)
	}
	return mems
}

func TestChatSearchTool(t *testing.T) {
	st, chat, _, ctx := workspaceSetup(t)
	user, _ := st.GetUser(ctx, chat.UserID)
	msg, err := st.AddUserMessage(ctx, chat.ID, user, "my locker code is 4417", "", domain.Choice{})
	if err != nil {
		t.Fatal(err)
	}
	search, err := NewChatSearch(st)
	if err != nil {
		t.Fatal(err)
	}
	out, err := search.InvokableRun(ctx, `{"query":"locker code"}`)
	if err != nil || !strings.Contains(out, "source_id "+msg.ID) || !strings.Contains(out, "«locker» «code»") {
		t.Fatalf("search = %q, %v", out, err)
	}
	out, err = search.InvokableRun(ctx, `{"source_id":"`+msg.ID+`"}`)
	if err != nil || !strings.Contains(out, "my locker code is 4417") || !strings.Contains(out, "(the result)") {
		t.Fatalf("read = %q, %v", out, err)
	}
	if out, _ := search.InvokableRun(ctx, `{"query":"\"unbalanced OR"}`); !strings.Contains(out, "No matches") {
		t.Fatalf("odd queries are taken literally: %q", out)
	}
	if _, err := search.InvokableRun(ctx, `{}`); err == nil {
		t.Fatal("a query or source_id is needed")
	}
}
