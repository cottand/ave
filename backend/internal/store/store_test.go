package store

import (
	"path/filepath"
	"reflect"
	"testing"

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

func TestLogin(t *testing.T) {
	ctx := t.Context()
	st, err := Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	alice, aliceChat, err := st.Login(ctx, "  Alice ")
	if err != nil {
		t.Fatal(err)
	}
	if alice.Name != "Alice" || aliceChat.UserID != alice.ID {
		t.Fatalf("unexpected login: %+v %+v", alice, aliceChat)
	}
	again, againChat, err := st.Login(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != alice.ID || againChat.ID != aliceChat.ID {
		t.Fatal("logging in again, in any case, must return the same user and chat")
	}
	_, bobChat, err := st.Login(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if bobChat.ID == aliceChat.ID {
		t.Fatal("a new user must get their own chat")
	}
	if _, _, err := st.Login(ctx, "   "); err != ErrInvalidName {
		t.Fatalf("blank names must be rejected, got %v", err)
	}

	orphan := domain.Chat{}
	if err := st.db.Create(&orphan).Error; err != nil {
		t.Fatal(err)
	}
	if err := st.AdoptOrphanChats(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetChat(ctx, orphan.ID); got.UserID != alice.ID {
		t.Fatalf("orphan chats go to the oldest user, got %q", got.UserID)
	}
}
