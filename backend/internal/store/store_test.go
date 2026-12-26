package store

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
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
	a, b := domain.Chat{}, domain.Chat{}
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
