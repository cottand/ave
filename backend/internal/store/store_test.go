package store

import (
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm/schema"

	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/id"
)

func TestChatSettings(t *testing.T) {
	ctx := t.Context()
	st, err := Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	a, b := domain.Chat{ID: id.New(domain.ChatIDName)}, domain.Chat{ID: id.New(domain.ChatIDName)}
	for _, c := range []*domain.Chat{&a, &b} {
		if err := st.db.Create(c).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := st.SetChatSettings(ctx, a.ID, map[string]string{"model.selected": "claude-cli/opus-5-6", "models.claude-cli.effort.selected": "high"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetChatSettings(ctx, a.ID, map[string]string{"models.claude-cli.effort.selected": "xhigh"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetChatSettings(ctx, b.ID, map[string]string{"model.selected": "claude-cli/haiku-5-5"}); err != nil {
		t.Fatal(err)
	}

	got, err := st.ChatSettings(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"model.selected": "claude-cli/opus-5-6", "models.claude-cli.effort.selected": "xhigh"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("settings = %v, want %v", got, want)
	}
	var rows int64
	st.db.Model(&domain.ChatSetting{}).Where("chat_id = ?", a.ID).Count(&rows)
	if rows != 2 {
		t.Fatalf("an update must replace the row, got %d rows", rows)
	}
	if other, _ := st.ChatSettings(ctx, b.ID); other["model.selected"] != "claude-cli/haiku-5-5" || len(other) != 1 {
		t.Fatalf("chats must not share settings: %v", other)
	}
}

func TestUsersAndSessions(t *testing.T) {
	ctx := t.Context()
	st, err := Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	alice, aliceChat, err := st.CreateUser(ctx, "  Alice ", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if alice.Name != "Alice" || aliceChat.UserID != alice.ID {
		t.Fatalf("unexpected user: %+v %+v", alice, aliceChat)
	}
	if _, _, err := st.CreateUser(ctx, "alice", ""); err != ErrNameTaken {
		t.Fatalf("names must be unique in any case, got %v", err)
	}
	if found, err := st.UserByName(ctx, "ALICE"); err != nil || found.ID != alice.ID || found.PasswordHash != "hash" {
		t.Fatalf("lookup by name = %+v %v", found, err)
	}
	if chat, err := st.UserChat(ctx, alice.ID); err != nil || chat.ID != aliceChat.ID {
		t.Fatalf("user chat = %+v %v", chat, err)
	}
	_, bobChat, err := st.CreateUser(ctx, "bob", "")
	if err != nil {
		t.Fatal(err)
	}
	if bobChat.ID == aliceChat.ID {
		t.Fatal("a new user must get their own chat")
	}
	if _, _, err := st.CreateUser(ctx, "   ", ""); err != ErrInvalidName {
		t.Fatalf("blank names must be rejected, got %v", err)
	}

	now := time.Now()
	if err := st.CreateSession(ctx, alice.ID, "live", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession(ctx, alice.ID, "stale", now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if u, err := st.SessionUser(ctx, "live", now); err != nil || u.ID != alice.ID {
		t.Fatalf("session user = %+v %v", u, err)
	}
	if _, err := st.SessionUser(ctx, "stale", now); err != ErrNoSession {
		t.Fatalf("expired sessions must not sign in, got %v", err)
	}
	if err := st.DeleteSession(ctx, "live", now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SessionUser(ctx, "live", now); err != ErrNoSession {
		t.Fatalf("deleted sessions must not sign in, got %v", err)
	}
}

func TestLinkEmail(t *testing.T) {
	ctx := t.Context()
	st := openStore(t)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	alice, _, err := st.CreateUser(ctx, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	bob, _, err := st.CreateUser(ctx, "bob", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UserByEmail(ctx, ""); err == nil {
		t.Fatal("an empty email must match no user")
	}
	if err := st.LinkEmail(ctx, alice.ID, "alice@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := st.LinkEmail(ctx, alice.ID, "other@example.com"); err != nil {
		t.Fatal(err)
	}
	if found, err := st.UserByEmail(ctx, "alice@example.com"); err != nil || found.ID != alice.ID {
		t.Fatalf("a link must not be replaced, got %+v %v", found, err)
	}
	if err := st.LinkEmail(ctx, bob.ID, "alice@example.com"); err != ErrEmailTaken {
		t.Fatalf("linking a taken email = %v", err)
	}
	if _, _, err := st.CreateLinkedUser(ctx, "carol", "alice@example.com", ""); err != ErrEmailTaken {
		t.Fatalf("creating a user with a taken email = %v", err)
	}
	carol, _, err := st.CreateLinkedUser(ctx, "carol", "carol@example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	if found, err := st.UserByEmail(ctx, "carol@example.com"); err != nil || found.ID != carol.ID {
		t.Fatalf("a linked user = %+v %v", found, err)
	}
}

func TestIDPrefixes(t *testing.T) {
	st, err := Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}

	prefixes := map[any]string{
		&domain.Chat{}:          domain.ChatIDName,
		&domain.Bot{}:           domain.BotIDName,
		&domain.User{}:          domain.UserIDName,
		&domain.UserMessage{}:   domain.UserMessageIDName,
		&domain.BotMessage{}:    domain.BotMessageIDName,
		&domain.Turn{}:          domain.TurnIDName,
		&domain.ToolApproval{}:  domain.ApprovalIDName,
		&domain.ChatWakeup{}:    domain.WakeupIDName,
		&domain.UserMemory{}:    domain.MemoryIDName,
		&domain.ChatFile{}:      domain.FileIDName,
		&domain.ChatSummary{}:   domain.SummaryIDName,
		&domain.ChatSecret{}:    domain.SecretIDName,
		&domain.ChatMCPServer{}: domain.MCPServerIDName,
	}
	for model, prefix := range prefixes {
		s, err := schema.Parse(model, &sync.Map{}, st.db.NamingStrategy)
		if err != nil {
			t.Fatal(err)
		}
		want := "id GLOB '" + prefix + "_?*'"
		found := false
		for _, c := range s.ParseCheckConstraints() {
			found = found || (c.Field != nil && c.Field.DBName == "id" && c.Constraint == want)
		}
		if !found {
			t.Errorf("%s.id should be checked with %q", s.Table, want)
		}
	}

	for _, bad := range []string{"", "chat_", id.New(domain.TurnIDName)} {
		if err := st.db.Create(&domain.Chat{ID: bad}).Error; err == nil {
			t.Errorf("a chat with ID %q should be refused", bad)
		}
	}
	if err := st.db.Create(&domain.Chat{ID: id.New(domain.ChatIDName)}).Error; err != nil {
		t.Fatal(err)
	}
}

func TestDisabledMCPServer(t *testing.T) {
	st, err := Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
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
	m := domain.ChatMCPServer{ID: id.New(domain.MCPServerIDName), ChatID: chat.ID, Name: "off", URL: "https://mcp.example/mcp", Transport: domain.MCPSSE, Disabled: true}
	if err := st.CreateMCPServer(t.Context(), &m); err != nil {
		t.Fatal(err)
	}
	if on, err := st.ChatMCPServers(t.Context(), chat.ID, true); err != nil || len(on) != 0 {
		t.Fatalf("a server added disabled must stay disabled, got %+v %v", on, err)
	}
	m.Disabled = false
	if err := st.UpdateMCPServer(t.Context(), &m); err != nil {
		t.Fatal(err)
	}
	if on, err := st.ChatMCPServers(t.Context(), chat.ID, true); err != nil || len(on) != 1 {
		t.Fatalf("an enabled server should be listed, got %+v %v", on, err)
	}
}
