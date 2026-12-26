package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"strings"
	"time"

	mcpadapter "github.com/cloudwego/eino-ext/components/tool/mcp"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/store"
)

const (
	// mcpSeparator joins a server's name and its tool's: <server>__<tool>.
	mcpSeparator   = "__"
	mcpConnectWait = 15 * time.Second
	mcpCallTimeout = 5 * time.Minute
	// maxToolName is what the Claude CLI accepts once it adds its own prefix.
	maxToolName = 54
)

var unsafeToolChars = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// ConnectMCP connects to an MCP server and returns its tools, named
// <server>__<tool>, and a func that disconnects. secret is the value of the
// server's secret, sent in its auth header.
func ConnectMCP(ctx context.Context, srv domain.ChatMCPServer, secret string) ([]tool.BaseTool, func(), error) {
	headers := maps.Clone(srv.Headers)
	if headers == nil {
		headers = map[string]string{}
	}
	if secret != "" {
		headers[cmp.Or(srv.AuthHeader, "Authorization")] = srv.AuthPrefix + secret
	}

	var c *client.Client
	var err error
	switch srv.Transport {
	case domain.MCPSSE:
		c, err = client.NewSSEMCPClient(srv.URL, client.WithHeaders(headers))
	case domain.MCPStreamableHTTP:
		c, err = client.NewStreamableHttpClient(srv.URL, transport.WithHTTPHeaders(headers), transport.WithHTTPTimeout(mcpCallTimeout))
	default:
		return nil, nil, fmt.Errorf("unknown transport %q", srv.Transport)
	}
	if err != nil {
		return nil, nil, err
	}
	closeClient := func() { _ = c.Close() }

	// The session lives for the whole turn; only setting it up is bounded.
	if err := c.Start(ctx); err != nil {
		closeClient()
		return nil, nil, fmt.Errorf("connecting: %w", err)
	}
	setup, cancel := context.WithTimeout(ctx, mcpConnectWait)
	defer cancel()
	_, err = c.Initialize(setup, mcp.InitializeRequest{Params: mcp.InitializeParams{
		ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcp.Implementation{Name: "ave", Version: "1"},
	}})
	if err != nil {
		closeClient()
		return nil, nil, fmt.Errorf("initialising: %w", err)
	}
	listed, err := mcpadapter.GetTools(setup, &mcpadapter.Config{Cli: c, ToolNameList: srv.AllowedTools})
	if err != nil {
		closeClient()
		return nil, nil, err
	}

	var out []tool.BaseTool
	for _, t := range listed {
		invokable, ok := t.(tool.InvokableTool)
		if !ok {
			continue
		}
		info, err := t.Info(ctx)
		if err != nil {
			continue
		}
		name := srv.Name + mcpSeparator + unsafeToolChars.ReplaceAllString(info.Name, "_")
		if len(name) > maxToolName {
			slog.Warn("skipping MCP tool with a name too long for the model", "server", srv.Name, "tool", info.Name)
			continue
		}
		out = append(out, &mcpTool{InvokableTool: invokable, name: name, server: srv.Name})
	}
	return out, closeClient, nil
}

// mcpTool is an MCP server's tool under its ave name.
type mcpTool struct {
	tool.InvokableTool
	name, server string
}

func (t *mcpTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	info, err := t.InvokableTool.Info(ctx)
	if err != nil {
		return nil, err
	}
	renamed := *info
	renamed.Name = t.name
	renamed.Desc = fmt.Sprintf("[MCP server %s] %s", t.server, info.Desc)
	return &renamed, nil
}

// ChatMCP connects to a chat's enabled MCP servers. It returns their tools,
// a system prompt section saying what's connected, and a func that
// disconnects them all. A server that fails is left out and named in the
// prompt.
func ChatMCP(ctx context.Context, st *store.Store, chatID string) ([]tool.BaseTool, string, func()) {
	servers, err := st.ChatMCPServers(ctx, chatID, true)
	if err != nil || len(servers) == 0 {
		if err != nil {
			slog.Warn("loading MCP servers", "chat", chatID, "err", err)
		}
		return nil, "", func() {}
	}
	var all []tool.BaseTool
	var closers []func()
	var lines []string
	for _, srv := range servers {
		tools, closeFn, err := connectChatServer(ctx, st, srv)
		if err != nil {
			slog.Warn("connecting to MCP server", "chat", chatID, "server", srv.Name, "err", err)
			lines = append(lines, fmt.Sprintf("- %s: could not connect (%s); tell the user if they ask for it", srv.Name, err))
			continue
		}
		closers = append(closers, closeFn)
		all = append(all, tools...)
		lines = append(lines, fmt.Sprintf("- %s: %d tools, named %s__<tool>", srv.Name, len(tools), srv.Name))
	}
	prompt := "<mcp>\nMCP servers the user connected to this chat. Their tools act on outside services with the " +
		"user's credentials, so use them for what the user asks and say what you did.\n" + strings.Join(lines, "\n") + "\n</mcp>"
	return all, prompt, func() {
		for _, c := range closers {
			c()
		}
	}
}

func connectChatServer(ctx context.Context, st *store.Store, srv domain.ChatMCPServer) ([]tool.BaseTool, func(), error) {
	secret := ""
	if srv.SecretID != nil {
		sec, err := st.GetSecret(ctx, srv.ChatID, *srv.SecretID)
		if err != nil {
			return nil, nil, fmt.Errorf("loading its secret: %w", err)
		}
		secret = sec.Value
	}
	return ConnectMCP(ctx, srv, secret)
}

// TestMCP connects to a chat's MCP server and lists its tools' names.
func TestMCP(ctx context.Context, st *store.Store, srv domain.ChatMCPServer) ([]string, error) {
	tools, closeFn, err := connectChatServer(ctx, st, srv)
	if err != nil {
		return nil, err
	}
	defer closeFn()
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		info, err := t.Info(ctx)
		if err != nil {
			return nil, err
		}
		names = append(names, strings.TrimPrefix(info.Name, srv.Name+mcpSeparator))
	}
	if len(names) == 0 {
		return nil, errors.New("connected, but the server offers no tools")
	}
	return names, nil
}
