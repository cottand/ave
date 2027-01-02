package turns

import (
	"encoding/json"
	"reflect"
	"regexp"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/guard"
	"github.com/cottand/ave/internal/store"
)

var wrapped = regexp.MustCompile(`(?s)<` + agent.MessageTag + `[^>]*>\n(.*?)\n</` + agent.MessageTag + `>`)

// unwrap strips the tags around user messages, for tests about what the model
// sees rather than how.
func unwrap(text string) string {
	return wrapped.ReplaceAllString(text, "$1")
}

type line struct {
	Role schema.AgenticRoleType
	Text string
}

func lines(msgs []*schema.AgenticMessage) []line {
	out := make([]line, len(msgs))
	for i, m := range msgs {
		out[i] = line{m.Role, unwrap(agent.Text(m))}
	}
	return out
}

func TestTranscript(t *testing.T) {
	user := &domain.User{Name: "user"}
	bot := &domain.Bot{Name: "bot"}
	msgs := []store.Message{
		{Text: "hi", User: user, TurnID: "turn_1"},
		{Text: " there ", User: user, TurnID: "turn_1"},
		{Text: "hello", Bot: bot, TurnID: "turn_1"},
		{Text: "question", User: user, TurnID: "turn_2"},
		{Text: "sent while turn_2 ran", User: user, TurnID: "turn_3"},
		{Text: "answer", Bot: bot, TurnID: "turn_2"},
		{Text: "not claimed yet", User: user},
	}

	got := lines(Transcript(msgs, nil))
	want := []line{
		{schema.AgenticRoleTypeUser, "hi\n\nthere"},
		{schema.AgenticRoleTypeAssistant, "hello"},
		{schema.AgenticRoleTypeUser, "question"},
		{schema.AgenticRoleTypeAssistant, "answer"},
		{schema.AgenticRoleTypeUser, "sent while turn_2 ran"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestTranscriptReplaysStoredTurnMessages(t *testing.T) {
	user := &domain.User{Name: "user"}
	bot := &domain.Bot{Name: "bot"}
	stored, err := json.Marshal([]*schema.AgenticMessage{
		agent.ToolCallMessage("call_1", "web_search", `{"query":"go"}`),
		{Role: schema.AgenticRoleTypeUser, ContentBlocks: []*schema.ContentBlock{schema.NewContentBlock(&schema.FunctionToolResult{
			CallID:  "call_1",
			Name:    "web_search",
			Content: []*schema.FunctionToolResultContentBlock{{Type: schema.FunctionToolResultContentBlockTypeText, Text: &schema.UserInputText{Text: "results"}}},
		})}},
		agent.AssistantMessage("Go 1.27 is out."),
	})
	if err != nil {
		t.Fatal(err)
	}
	msgs := []store.Message{
		{Text: "what's new in go?", User: user, TurnID: "turn_1"},
		{Text: "Go 1.27 is out.", Bot: bot, TurnID: "turn_1"},
		{Text: "thanks", User: user, TurnID: "turn_2"},
	}

	got := Transcript(msgs, map[string]string{"turn_1": string(stored)})
	if len(got) != 5 {
		t.Fatalf("expected the stored tool call and result to be replayed, got %+v", lines(got))
	}
	if got[1].ContentBlocks[0].FunctionToolCall == nil || got[2].ContentBlocks[0].FunctionToolResult == nil {
		t.Fatalf("tool call/result not replayed: %+v", lines(got))
	}
	if want := (line{schema.AgenticRoleTypeUser, "thanks"}); lines(got)[4] != want {
		t.Fatalf("last line = %+v", lines(got)[4])
	}
}

func TestTranscriptDropsEarlierScreenshots(t *testing.T) {
	user := &domain.User{Name: "user"}
	bot := &domain.Bot{Name: "bot"}
	stored, _ := json.Marshal([]*schema.AgenticMessage{
		agent.ToolCallMessage("call_1", "browser", `{"action":"screenshot"}`),
		{Role: schema.AgenticRoleTypeUser, ContentBlocks: []*schema.ContentBlock{schema.NewContentBlock(&schema.FunctionToolResult{
			CallID: "call_1", Name: "browser",
			Content: []*schema.FunctionToolResultContentBlock{
				{Type: schema.FunctionToolResultContentBlockTypeImage, Image: &schema.UserInputImage{Base64Data: "AAAA", MIMEType: "image/jpeg"}},
			},
		})}},
		agent.AssistantMessage("I see a page."),
	})
	msgs := []store.Message{
		{Text: "look", User: user, TurnID: "turn_1"},
		{Text: "I see a page.", Bot: bot, TurnID: "turn_1"},
		{Text: "and now?", User: user, TurnID: "turn_2"},
	}
	got := Transcript(msgs, map[string]string{"turn_1": string(stored)})
	c := got[2].ContentBlocks[0].FunctionToolResult.Content[0]
	if c.Image != nil || c.Text == nil || c.Text.Text != "[screenshot from an earlier turn]" {
		t.Fatalf("earlier screenshots should be replaced by a note, got %+v", c)
	}
}

func TestTranscriptWrapsUserMessages(t *testing.T) {
	user := &domain.User{Name: "user"}
	at := time.Date(2026, 12, 25, 9, 0, 0, 0, time.FixedZone("CET", 3600))
	got := Transcript([]store.Message{
		{Text: " hi ", User: user, TurnID: "turn_1", Timestamp: at},
		{Text: "there", User: user, TurnID: "turn_1", Timestamp: at.Add(time.Minute)},
	}, nil)
	want := "<ave_msg_zzzz sent_at=\"2026-12-25T08:00:00Z\">\nhi\n</ave_msg_zzzz>\n\n" +
		"<ave_msg_zzzz sent_at=\"2026-12-25T08:01:00Z\">\nthere\n</ave_msg_zzzz>"
	if len(got) != 1 || agent.Text(got[0]) != want {
		t.Fatalf("got %q, want %q", agent.Text(got[0]), want)
	}
}

func TestTranscriptDatesMessagesInTheirTimezone(t *testing.T) {
	user := &domain.User{Name: "user"}
	at := time.Date(2026, 12, 25, 23, 30, 0, 0, time.UTC)
	got := Transcript([]store.Message{
		{Text: "hi", User: user, TurnID: "turn_1", Timestamp: at, Timezone: "Europe/Madrid"},
		{Text: "unknown zone", User: user, TurnID: "turn_1", Timestamp: at, Timezone: "Mars/Olympus"},
	}, nil)
	want := "<ave_msg_zzzz sent_at=\"2026-12-26T00:30:00+01:00\" timezone=\"Europe/Madrid\">\nhi\n</ave_msg_zzzz>\n\n" +
		"<ave_msg_zzzz sent_at=\"2026-12-25T23:30:00Z\">\nunknown zone\n</ave_msg_zzzz>"
	if len(got) != 1 || agent.Text(got[0]) != want {
		t.Fatalf("got %q, want %q", agent.Text(got[0]), want)
	}
}

func TestTranscriptMarksWakeups(t *testing.T) {
	user := &domain.User{Name: "user"}
	at := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	got := Transcript([]store.Message{
		{Text: "summarise the news", User: user, TurnID: "turn_1", WakeupID: "wakeup_1", Timestamp: at},
	}, nil)
	want := "<ave_msg_zzzz sent_at=\"2026-12-25T09:00:00Z\" source=\"wakeup\" wakeup_id=\"wakeup_1\">\nsummarise the news\n</ave_msg_zzzz>"
	if len(got) != 1 || agent.Text(got[0]) != want {
		t.Fatalf("got %q, want %q", agent.Text(got[0]), want)
	}
}

func TestTurnRequestLabelsWakeups(t *testing.T) {
	user := &domain.User{Name: "user"}
	got := turnRequest("turn_2", []store.Message{
		{Text: "earlier", User: user, TurnID: "turn_1"},
		{Text: " summarise the news ", User: user, TurnID: "turn_2", WakeupID: "wakeup_1"},
		{Text: "and the weather", User: user, TurnID: "turn_2"},
	})
	want := guard.WakeupLabel + " summarise the news\n\nand the weather"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
