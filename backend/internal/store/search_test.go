package store

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/id"
)

func TestMatchQuery(t *testing.T) {
	for in, want := range map[string]string{
		`otters sleep`:            `"otters" "sleep"`,
		`"hold hands" otters`:     `"hold hands" "otters"`,
		`NEAR(a b) OR -x * col:y`: `"NEAR(a" "b)" "OR" "-x" "*" "col:y"`,
		`it's "unclosed`:          `"it's" "unclosed"`,
		`a"b`:                     `"a" "b"`,
		`   `:                     ``,
	} {
		if got := MatchQuery(in); got != want {
			t.Errorf("MatchQuery(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestSearchIndex(t *testing.T) {
	ctx := t.Context()
	st, chat := wakeupStore(t)
	user, _ := st.GetUser(ctx, chat.UserID)
	bot, _ := st.EnsureBot(ctx, "Bot")
	if _, err := st.AddUserMessage(ctx, chat.ID, user, "what's the wifi password at the cabin?", "", domain.Choice{}); err != nil {
		t.Fatal(err)
	}
	turn, err := st.ClaimTurn(ctx, chat.ID)
	if err != nil {
		t.Fatal(err)
	}
	messages, _ := json.Marshal([]*schema.AgenticMessage{
		{Role: schema.AgenticRoleTypeAssistant, ContentBlocks: []*schema.ContentBlock{schema.NewContentBlock(&schema.FunctionToolCall{
			CallID: "call_1", Name: "read_file", Arguments: `{"path":"cabin.txt"}`,
		})}},
		{Role: schema.AgenticRoleTypeUser, ContentBlocks: []*schema.ContentBlock{schema.NewContentBlock(&schema.FunctionToolResult{
			CallID: "call_1", Name: "read_file",
			Content: []*schema.FunctionToolResultContentBlock{{Type: schema.FunctionToolResultContentBlockTypeText, Text: &schema.UserInputText{Text: "wifi: otter-burrow-42"}}},
		})}},
	})
	if err := st.CompleteTurn(ctx, turn, bot, TurnOutput{Text: "It's in cabin.txt.", Messages: string(messages)}); err != nil {
		t.Fatal(err)
	}

	hits, err := st.Search(ctx, chat.ID, "otter burrow", SearchFilter{})
	if err != nil || len(hits) != 1 || hits[0].Kind != SearchTool || hits[0].SourceID != "call_1" || !strings.Contains(hits[0].Snippet, "«") {
		t.Fatalf("tool results should be searchable, got %+v, %v", hits, err)
	}
	if hits, _ := st.Search(ctx, chat.ID, "wifi", SearchFilter{Kind: SearchUser}); len(hits) != 1 || hits[0].Kind != SearchUser {
		t.Fatalf("kind filter: %+v", hits)
	}
	if hits, _ := st.Search(ctx, "chat_other", "wifi", SearchFilter{}); len(hits) != 0 {
		t.Fatal("search is scoped to the chat")
	}
	if hits, _ := st.Search(ctx, chat.ID, "wifi", SearchFilter{After: time.Now().Add(time.Hour)}); len(hits) != 0 {
		t.Fatal("time filter")
	}

	entries, at, err := st.Around(ctx, chat.ID, "call_1", 3)
	if err != nil || len(entries) != 3 || entries[at].SourceID != "call_1" || at != 1 || entries[0].Kind != SearchUser || entries[2].Kind != SearchBot {
		t.Fatalf("around = %+v at %d, %v", entries, at, err)
	}

	if err := st.SaveSummary(ctx, &domain.ChatSummary{ID: id.New(domain.SummaryIDName), ChatID: chat.ID, Text: "The user asked about the cabin wifi.", ThroughTurnID: turn.ID, ThroughAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if hits, _ := st.Search(ctx, chat.ID, "cabin", SearchFilter{Kind: SearchSummary}); len(hits) != 1 {
		t.Fatalf("summaries are searchable: %+v", hits)
	}

	// A database from before the index is backfilled on startup.
	if err := st.db.Exec(`DELETE FROM chat_search_index`).Error; err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if hits, _ := st.Search(ctx, chat.ID, "wifi", SearchFilter{}); len(hits) != 3 {
		t.Fatalf("backfill should index everything again, got %d: %+v", len(hits), hits)
	}
}
