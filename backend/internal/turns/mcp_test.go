package turns

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/id"
)

func TestTurnUsesChatMCPTools(t *testing.T) {
	const token = "tok-123"
	s := server.NewMCPServer("test", "1")
	s.AddTool(mcp.NewTool("whoami"), func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText("authorised as nico"), nil
	})
	handler := server.NewStreamableHTTPServer(s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Token") != "Token "+token {
			http.Error(w, "unauthorised", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	f := toolSetup(t, callThenEcho("demo__whoami", `{}`))
	ctx := t.Context()
	secret := &domain.ChatSecret{ID: id.New(domain.SecretIDName), ChatID: f.chat.ID, Name: "demo token", Value: token}
	if err := f.st.AddSecret(ctx, secret); err != nil {
		t.Fatal(err)
	}
	if err := f.st.CreateMCPServer(ctx, &domain.ChatMCPServer{
		ID: id.New(domain.MCPServerIDName), ChatID: f.chat.ID, Name: "demo", URL: srv.URL, Transport: domain.MCPStreamableHTTP,
		AuthHeader: "X-Token", AuthPrefix: "Token ", SecretID: &secret.ID,
	}); err != nil {
		t.Fatal(err)
	}

	f.start(t)
	f.send(t, "who am I?")
	f.runner.Wait()
	pending := f.pending(t)
	if len(pending) != 1 || pending[0].Tool != "demo__whoami" {
		t.Fatalf("MCP calls ask in Ask mode, got %+v", pending)
	}
	f.answer(t, pending[0].ID, true, "")
	f.runner.Wait()

	bot := f.lastBot(t)
	if !strings.Contains(bot.Text, "authorised as nico") {
		t.Fatalf("the MCP tool's result should reach the model, got %q", bot.Text)
	}
	calls := f.model.Calls()
	if system := calls[len(calls)-1][0]; !strings.Contains(agent.Text(system), "- demo: 1 tools") {
		t.Fatalf("the system prompt should list the server: %q", agent.Text(system))
	}
	turn, _ := f.st.GetTurn(ctx, bot.TurnID)
	for _, c := range calls {
		for _, m := range c {
			if strings.Contains(agent.Text(m), token) {
				t.Fatal("the secret must never reach the model")
			}
		}
	}
	if strings.Contains(turn.Messages, token) {
		t.Fatal("the secret must never be stored in the transcript")
	}
}

func TestTurnSurvivesABrokenMCPServer(t *testing.T) {
	f := toolSetup(t, func(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		return agent.AssistantMessage("fine"), nil
	})
	if err := f.st.CreateMCPServer(t.Context(), &domain.ChatMCPServer{
		ID: id.New(domain.MCPServerIDName), ChatID: f.chat.ID, Name: "down", URL: "http://127.0.0.1:1/mcp", Transport: domain.MCPStreamableHTTP,
	}); err != nil {
		t.Fatal(err)
	}
	f.start(t)
	f.send(t, "hi")
	f.runner.Wait()
	if bot := f.lastBot(t); bot.Text != "fine" {
		t.Fatalf("a broken server shouldn't break the turn, got %q", bot.Text)
	}
	calls := f.model.Calls()
	if system := agent.Text(calls[0][0]); !strings.Contains(system, "- down: could not connect") {
		t.Fatalf("the agent should be told the server is down: %q", system)
	}
}
