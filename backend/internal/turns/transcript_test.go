package turns

import (
	"reflect"
	"testing"

	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/store"
)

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

	got := Transcript("be nice", msgs)
	want := agent.Request{
		System: "be nice",
		Messages: []agent.Message{
			{Role: agent.RoleUser, Text: "hi\n\nthere"},
			{Role: agent.RoleAssistant, Text: "hello"},
			{Role: agent.RoleUser, Text: "question"},
			{Role: agent.RoleAssistant, Text: "answer"},
			{Role: agent.RoleUser, Text: "sent while turn_2 ran"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}
