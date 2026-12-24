package claudecli

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/cloudwego/eino/schema"
)

// toolPrefix is how the CLI names tools served by an MCP server called "ave".
const toolPrefix = "mcp__ave__"

var toolName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,54}$`)

// toolDef is a tool in the Messages API's request format.
type toolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

func toolDefs(infos []*schema.ToolInfo) ([]toolDef, error) {
	defs := make([]toolDef, 0, len(infos))
	for _, info := range infos {
		if !toolName.MatchString(info.Name) {
			return nil, fmt.Errorf("tool name %q is not allowed", info.Name)
		}
		inputSchema := json.RawMessage(`{"type":"object","properties":{}}`)
		if info.ParamsOneOf != nil {
			js, err := info.ParamsOneOf.ToJSONSchema()
			if err != nil {
				return nil, fmt.Errorf("tool %s: %w", info.Name, err)
			}
			if inputSchema, err = json.Marshal(js); err != nil {
				return nil, fmt.Errorf("tool %s: %w", info.Name, err)
			}
		}
		defs = append(defs, toolDef{Name: toolPrefix + info.Name, Description: info.Desc, InputSchema: inputSchema})
	}
	return defs, nil
}

// settings is the CLI's --settings file. It carries the tools in
// CLAUDE_CODE_EXTRA_BODY, which the CLI merges into its API request.
func settings(defs []toolDef) ([]byte, error) {
	env := map[string]string{}
	if len(defs) > 0 {
		body, err := json.Marshal(map[string]any{"tools": defs})
		if err != nil {
			return nil, err
		}
		env["CLAUDE_CODE_EXTRA_BODY"] = string(body)
	}
	return json.Marshal(map[string]any{"env": env})
}

// mcpConfig points the CLI at the inert MCP server, so it knows the injected
// tools exist. With no tools there is no server.
func mcpConfig(executable, manifestPath string, defs []toolDef) ([]byte, error) {
	servers := map[string]any{}
	if len(defs) > 0 {
		servers["ave"] = map[string]any{
			"command": executable,
			"args":    []string{InertMCPCommand, manifestPath},
		}
	}
	return json.Marshal(map[string]any{"mcpServers": servers})
}

// InertMCPCommand is the hidden `ave` subcommand that runs ServeInertMCP.
const InertMCPCommand = "claude-inert-mcp"

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		ProtocolVersion string `json:"protocolVersion"`
	} `json:"params"`
}

// ServeInertMCP is a stdio MCP server that lists the manifest's tools and
// refuses to run them: ave runs tools itself, between model steps.
func ServeInertMCP(ctx context.Context, manifest []byte, in *json.Decoder, out *json.Encoder) error {
	var defs []toolDef
	if err := json.Unmarshal(manifest, &defs); err != nil {
		return err
	}
	tools := make([]map[string]any, len(defs))
	for i, d := range defs {
		tools[i] = map[string]any{
			"name":        strings.TrimPrefix(d.Name, toolPrefix),
			"description": d.Description,
			"inputSchema": d.InputSchema,
		}
	}

	for ctx.Err() == nil {
		var req rpcRequest
		if err := in.Decode(&req); err != nil {
			return nil
		}
		if len(req.ID) == 0 {
			continue
		}
		var result any
		switch req.Method {
		case "initialize":
			version := req.Params.ProtocolVersion
			if version == "" {
				version = "2025-06-18"
			}
			result = map[string]any{
				"protocolVersion": version,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "ave", "version": "0"},
			}
		case "tools/list":
			result = map[string]any{"tools": tools}
		case "tools/call":
			result = map[string]any{
				"isError": true,
				"content": []map[string]any{{"type": "text", "text": "Denied: only ave executes tools."}},
			}
		default:
			result = map[string]any{}
		}
		if err := out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}); err != nil {
			return err
		}
	}
	return ctx.Err()
}
