package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/turns"
)

func TestToolOutput(t *testing.T) {
	st := testStore(t)
	r := testAPI(&handlers{store: st, hub: turns.NewHub(), allowSignup: true})
	me, cookie := signUp(t, r, "nico", "correct horse")
	_, other := signUp(t, r, "ana", "correct horse")

	user, err := st.UserByName(t.Context(), "nico")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddUserMessage(t.Context(), me.ChatID, user, "run it", "", domain.Choice{}); err != nil {
		t.Fatal(err)
	}
	turn, err := st.ClaimTurn(t.Context(), me.ChatID)
	if err != nil || turn == nil {
		t.Fatalf("claiming a turn: %v %v", turn, err)
	}
	path := "/api/chats/" + me.ChatID + "/turns/" + turn.ID + "/outputs/call_1"
	if w := request(r, http.MethodGet, path, nil, cookie); w.Code != http.StatusNotFound {
		t.Fatalf("a running turn's output isn't stored yet, got %d", w.Code)
	}

	msgs, _ := json.Marshal([]*schema.AgenticMessage{{Role: schema.AgenticRoleTypeUser, ContentBlocks: []*schema.ContentBlock{{
		Type: schema.ContentBlockTypeFunctionToolResult,
		FunctionToolResult: &schema.FunctionToolResult{CallID: "call_1", Name: "shell", Content: []*schema.FunctionToolResultContentBlock{
			{Type: schema.FunctionToolResultContentBlockTypeText, Text: &schema.UserInputText{Text: "hello\n"}},
		}},
	}}}})
	if err := st.PauseTurn(t.Context(), turn, string(msgs), nil); err != nil {
		t.Fatal(err)
	}

	w := request(r, http.MethodGet, path, nil, cookie)
	var out struct{ Text string }
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != http.StatusOK || out.Text != "hello\n" {
		t.Fatalf("output = %d %s", w.Code, w.Body)
	}
	if w := request(r, http.MethodGet, "/api/chats/"+me.ChatID+"/turns/"+turn.ID+"/outputs/call_2", nil, cookie); w.Code != http.StatusNotFound {
		t.Fatalf("an unknown call = %d", w.Code)
	}
	if w := request(r, http.MethodGet, path, nil, other); w.Code != http.StatusNotFound {
		t.Fatalf("another user's chat = %d", w.Code)
	}
}
