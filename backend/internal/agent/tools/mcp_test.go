package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/cottand/ave/internal/domain"
)

const testSecret = "s3cret-token"

// mcpTestServer is a Streamable HTTP MCP server that wants testSecret as a
// bearer token, with a whoami tool and a tool whose name needs cleaning up.
func mcpTestServer(t *testing.T) string {
	t.Helper()
	s := server.NewMCPServer("test", "1")
	s.AddTool(mcp.NewTool("whoami", mcp.WithDescription("Who the caller is")), func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText("authorised as nico"), nil
	})
	s.AddTool(mcp.NewTool("issues.list", mcp.WithDescription("List issues"), mcp.WithString("repo", mcp.Required())),
		func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return mcp.NewToolResultText("issues in " + req.GetString("repo", "")), nil
		})
	handler := server.NewStreamableHTTPServer(s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testSecret {
			http.Error(w, "unauthorised", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/mcp"
}

func testMCPServer(url string) domain.ChatMCPServer {
	return domain.ChatMCPServer{Name: "demo", URL: url, Transport: domain.MCPStreamableHTTP, AuthHeader: "Authorization", AuthPrefix: "Bearer "}
}

func TestConnectMCP(t *testing.T) {
	ctx := t.Context()
	srv := testMCPServer(mcpTestServer(t))
	tools, closeFn, err := ConnectMCP(ctx, srv, testSecret, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFn()

	byName := map[string]bool{}
	for _, tl := range tools {
		info, _ := tl.Info(ctx)
		byName[info.Name] = true
		if !strings.HasPrefix(info.Desc, "[MCP server demo]") {
			t.Errorf("descriptions should name the server: %q", info.Desc)
		}
	}
	if !byName["demo__whoami"] || !byName["demo__issues_list"] {
		t.Fatalf("tools should be prefixed and cleaned up, got %v", byName)
	}
}

func TestMCPToolCalls(t *testing.T) {
	ctx := t.Context()
	srv := testMCPServer(mcpTestServer(t))
	tools, closeFn, err := ConnectMCP(ctx, srv, testSecret, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFn()
	for _, tl := range tools {
		info, _ := tl.Info(ctx)
		if info.Name != "demo__issues_list" {
			continue
		}
		out, err := tl.(tool.InvokableTool).InvokableRun(ctx, `{"repo":"cottand/ave"}`)
		if err != nil || !strings.Contains(out, "issues in cottand/ave") {
			t.Fatalf("call = %q, %v", out, err)
		}
		return
	}
	t.Fatal("issues tool not found")
}

func TestMCPAllowlistAndFailures(t *testing.T) {
	ctx := t.Context()
	url := mcpTestServer(t)
	srv := testMCPServer(url)
	srv.AllowedTools = []string{"whoami"}
	tools, closeFn, err := ConnectMCP(ctx, srv, testSecret, nil)
	if err != nil {
		t.Fatal(err)
	}
	closeFn()
	if len(tools) != 1 {
		t.Fatalf("only allowed tools should be offered, got %d", len(tools))
	}

	if _, _, err := ConnectMCP(ctx, testMCPServer(url), "wrong", nil); err == nil {
		t.Fatal("a wrong token should fail to connect")
	}
	bad := testMCPServer("http://127.0.0.1:1/mcp")
	if _, _, err := ConnectMCP(ctx, bad, testSecret, nil); err == nil {
		t.Fatal("an unreachable server should fail to connect")
	}
}
