package claudecli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/config"
)

// The test binary doubles as a fake `claude` CLI when AVE_FAKE_CLAUDE is set.
func TestMain(m *testing.M) {
	if os.Getenv("AVE_FAKE_CLAUDE") != "" {
		os.Exit(fakeCLI())
	}
	os.Exit(m.Run())
}

type fakeRecord struct {
	Args          []string
	HasAPIKey     bool
	Entrypoint    string
	Settings      string
	System        string
	Frames        []json.RawMessage
	SecondStatus  int
	UpstreamError string
}

func fakeCLI() int {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("2.1.296 (Claude Code)")
		return 0
	}
	rec := fakeRecord{Args: os.Args[1:], Entrypoint: os.Getenv("CLAUDE_CODE_ENTRYPOINT")}
	_, rec.HasAPIKey = os.LookupEnv("ANTHROPIC_API_KEY")
	for i, a := range os.Args {
		switch a {
		case "--settings":
			b, _ := os.ReadFile(os.Args[i+1])
			rec.Settings = string(b)
		case "--system-prompt-file":
			b, _ := os.ReadFile(os.Args[i+1])
			rec.System = string(b)
		}
	}
	defer func() {
		b, _ := json.Marshal(rec)
		_ = os.WriteFile(os.Getenv("AVE_FAKE_CLAUDE_RECORD"), b, 0o600)
	}()

	out := json.NewEncoder(os.Stdout)
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		rec.Frames = append(rec.Frames, json.RawMessage(append([]byte(nil), in.Bytes()...)))
		var f frame
		_ = json.Unmarshal(in.Bytes(), &f)
		if f.ShouldQuery != nil && !*f.ShouldQuery {
			_ = out.Encode(map[string]any{"type": "result", "subtype": "success", "num_turns": 0})
		}
	}

	base := os.Getenv("ANTHROPIC_BASE_URL")
	post := func() (*http.Response, error) {
		req, _ := http.NewRequest(http.MethodPost, base+"/v1/messages?beta=true", strings.NewReader(`{"stream":true}`))
		req.Header.Set("Authorization", "Bearer oauth-token")
		return http.DefaultClient.Do(req)
	}
	resp, err := post()
	if err != nil {
		rec.UpstreamError = err.Error()
		return 1
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		rec.UpstreamError = string(body)
		_ = out.Encode(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true, "result": "API Error"})
		return 1
	}
	if second, err := post(); err == nil {
		rec.SecondStatus = second.StatusCode
		second.Body.Close()
	}
	if bytes.Contains(body, []byte(`"tool_use"`)) {
		_ = out.Encode(map[string]any{"type": "result", "subtype": "error_max_turns", "is_error": true, "num_turns": 2})
		return 1
	}
	_ = out.Encode(map[string]any{"type": "result", "subtype": "success", "num_turns": 1, "result": "done"})
	return 0
}

func sse(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		var probe struct{ Type string }
		_ = json.Unmarshal([]byte(e), &probe)
		fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", probe.Type, e)
	}
	return b.String()
}

var toolUseStream = sse(
	`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude","content":[],"stop_reason":null,"usage":{"input_tokens":3,"cache_read_input_tokens":100,"cache_creation_input_tokens":20,"output_tokens":1}}}`,
	`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Let me search."}}`,
	`{"type":"content_block_stop","index":0}`,
	`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_01","name":"mcp__ave__web_search","input":{}}}`,
	`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"query\":"}}`,
	`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"go release\"}"}}`,
	`{"type":"content_block_stop","index":1}`,
	`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":40}}`,
	`{"type":"message_stop"}`,
)

var textStream = sse(
	`{"type":"message_start","message":{"id":"msg_2","type":"message","role":"assistant","model":"claude","content":[],"stop_reason":null,"usage":{"input_tokens":5,"output_tokens":1}}}`,
	`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Go 1.27 is out."}}`,
	`{"type":"content_block_stop","index":0}`,
	`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`,
	`{"type":"message_stop"}`,
)

func searchTool() *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: "web_search",
		Desc: "Search the web.",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"query": {Type: schema.String, Required: true},
		}),
	}
}

type upstreamRequest struct {
	auth, acceptEncoding, query string
}

func newModel(t *testing.T, stream string, status int) (*Model, string, *[]upstreamRequest) {
	t.Helper()
	var seen []upstreamRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, upstreamRequest{r.Header.Get("Authorization"), r.Header.Get("Accept-Encoding"), r.URL.RawQuery})
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, stream)
	}))
	t.Cleanup(upstream.Close)

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(t.TempDir(), "record.json")
	t.Setenv("AVE_FAKE_CLAUDE", "1")
	t.Setenv("AVE_FAKE_CLAUDE_RECORD", record)
	t.Setenv("ANTHROPIC_API_KEY", "sk-must-not-leak")

	m, err := New(t.Context(), config.ClaudeCLI{
		Command:       exe,
		Model:         "sonnet",
		Workdir:       filepath.Join(t.TempDir(), "wd"),
		MaxConcurrent: 1,
		UpstreamURL:   upstream.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	return m, record, &seen
}

func readRecord(t *testing.T, path string) fakeRecord {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rec fakeRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestGenerateToolStep(t *testing.T) {
	m, record, seen := newModel(t, toolUseStream, http.StatusOK)
	input := []*schema.AgenticMessage{
		schema.SystemAgenticMessage("be nice"),
		agent.UserMessage("hello"),
		agent.AssistantMessage("hi"),
		agent.UserMessage("what's new in go?"),
	}
	msg, err := m.Generate(t.Context(), input, model.WithTools([]*schema.ToolInfo{searchTool()}),
		model.WithModel("opus"), agent.WithEffort("high"))
	if err != nil {
		t.Fatal(err)
	}

	if len(msg.ContentBlocks) != 2 || agent.Text(msg) != "Let me search." {
		t.Fatalf("unexpected message: %+v", msg)
	}
	call := msg.ContentBlocks[1].FunctionToolCall
	if call == nil || call.Name != "web_search" || call.CallID != "toolu_01" || call.Arguments != `{"query":"go release"}` {
		t.Fatalf("unexpected tool call: %+v", call)
	}
	usage := msg.ResponseMeta.TokenUsage
	if usage.PromptTokens != 123 || usage.PromptTokenDetails.CachedTokens != 100 || usage.CompletionTokens != 40 {
		t.Fatalf("unexpected usage: %+v", usage)
	}

	if len(*seen) != 1 {
		t.Fatalf("expected exactly one upstream request, got %d", len(*seen))
	}
	if got := (*seen)[0]; got.auth != "Bearer oauth-token" || got.acceptEncoding != "identity" || got.query != "beta=true" {
		t.Fatalf("upstream request not forwarded faithfully: %+v", got)
	}

	rec := readRecord(t, record)
	if rec.HasAPIKey {
		t.Fatal("API key must not reach the CLI")
	}
	if rec.Entrypoint != "ave" {
		t.Fatalf("entrypoint = %q", rec.Entrypoint)
	}
	if rec.SecondStatus != http.StatusBadRequest {
		t.Fatalf("second request should be refused, got %d", rec.SecondStatus)
	}
	if rec.System != "be nice" {
		t.Fatalf("system prompt = %q", rec.System)
	}
	if !strings.Contains(rec.Settings, `mcp__ave__web_search`) || !strings.Contains(rec.Settings, "CLAUDE_CODE_EXTRA_BODY") {
		t.Fatalf("tools missing from settings: %s", rec.Settings)
	}
	if args := strings.Join(rec.Args, " "); !strings.Contains(args, "--model opus") || !strings.Contains(args, "--effort high") {
		t.Fatalf("model and effort not passed: %v", rec.Args)
	}
	for _, flag := range []string{"--max-turns", "--input-format", "--tools"} {
		if !strings.Contains(strings.Join(rec.Args, " "), flag) {
			t.Fatalf("missing %s in %v", flag, rec.Args)
		}
	}
	if len(rec.Frames) != 3 || !strings.Contains(string(rec.Frames[0]), `"shouldQuery":false`) || strings.Contains(string(rec.Frames[2]), "shouldQuery") {
		t.Fatalf("unexpected frames: %s", rec.Frames)
	}
}

func TestGenerateTextStep(t *testing.T) {
	m, _, _ := newModel(t, textStream, http.StatusOK)
	msg, err := m.Generate(t.Context(), []*schema.AgenticMessage{agent.UserMessage("hi")})
	if err != nil {
		t.Fatal(err)
	}
	if agent.Text(msg) != "Go 1.27 is out." || msg.ResponseMeta.ClaudeExtension.StopReason != "end_turn" {
		t.Fatalf("unexpected message: %+v", msg)
	}
}

func TestGenerateUpstreamError(t *testing.T) {
	m, _, _ := newModel(t, "", http.StatusTooManyRequests)
	_, err := m.Generate(t.Context(), []*schema.AgenticMessage{agent.UserMessage("hi")})
	if err == nil || !strings.Contains(err.Error(), "429 rate_limit_error: slow down") {
		t.Fatalf("expected the upstream error, got %v", err)
	}
}

func TestBuildFrames(t *testing.T) {
	input := []*schema.AgenticMessage{
		schema.SystemAgenticMessage("sys"),
		agent.UserMessage("a"),
		agent.UserMessage("b"),
		agent.ToolCallMessage("call_x", "web_search", `{"query":"q"}`),
		{Role: schema.AgenticRoleTypeUser, ContentBlocks: []*schema.ContentBlock{schema.NewContentBlock(&schema.FunctionToolResult{
			CallID:  "call_x",
			Name:    "web_search",
			Content: []*schema.FunctionToolResultContentBlock{{Type: schema.FunctionToolResultContentBlockTypeText, Text: &schema.UserInputText{Text: "results"}}},
		})}},
	}
	system, frames, err := buildFrames(input)
	if err != nil {
		t.Fatal(err)
	}
	if system != "sys" || len(frames) != 3 {
		t.Fatalf("system %q, frames %+v", system, frames)
	}
	if got := frames[0].Message.Content; len(got) != 2 || got[1].Text != "b" {
		t.Fatalf("consecutive user messages should merge: %+v", got)
	}
	use, result := frames[1].Message.Content[0], frames[2].Message.Content[0]
	if use.Name != "mcp__ave__web_search" || !strings.HasPrefix(use.ID, "toolu_ave_") || result.ToolUseID != use.ID || result.Content != "results" {
		t.Fatalf("tool call and result must reference the same remapped id: %+v %+v", use, result)
	}
	if frames[0].ShouldQuery == nil || frames[2].ShouldQuery != nil {
		t.Fatal("only the last user frame may query the model")
	}

	if _, _, err := buildFrames([]*schema.AgenticMessage{agent.UserMessage("q"), agent.AssistantMessage("a")}); err == nil {
		t.Fatal("history ending with the assistant must be rejected")
	}
}

func TestInertMCP(t *testing.T) {
	defs, err := toolDefs([]*schema.ToolInfo{searchTool()})
	if err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(defs)
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"web_search","arguments":{"query":"x"}}}
`)
	var out bytes.Buffer
	if err := ServeInertMCP(t.Context(), manifest, json.NewDecoder(in), json.NewEncoder(&out)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 responses, got %q", out.String())
	}
	var list struct {
		Result struct {
			Tools []struct{ Name string }
		}
	}
	_ = json.Unmarshal([]byte(lines[1]), &list)
	if !reflect.DeepEqual(list.Result.Tools, []struct{ Name string }{{"web_search"}}) {
		t.Fatalf("tools/list should list unprefixed names: %s", lines[1])
	}
	if !strings.Contains(lines[2], `"isError":true`) {
		t.Fatalf("tools/call must be refused: %s", lines[2])
	}
}

func TestStripReminders(t *testing.T) {
	body := `{"model":"m","max_tokens":5,"messages":[` +
		`{"role":"user","content":[{"type":"text","text":"<system-reminder>\n# userEmail\nme@example.com\n</system-reminder>"},{"type":"text","text":"hi"}]},` +
		`{"role":"assistant","content":[{"type":"text","text":"<system-reminder>kept: not a user turn</system-reminder>"}]},` +
		`{"role":"user","content":[{"type":"text","text":"<system-reminder>only block</system-reminder>"}]}]}`
	var got struct {
		Model    string
		Messages []struct {
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal(stripReminders([]byte(body)), &got); err != nil {
		t.Fatal(err)
	}
	if got.Model != "m" || len(got.Messages[0].Content) != 1 || got.Messages[0].Content[0].Text != "hi" {
		t.Fatalf("reminder not stripped from the user turn: %+v", got)
	}
	if len(got.Messages[1].Content) != 1 || len(got.Messages[2].Content) != 1 {
		t.Fatalf("assistant turns and reminder-only turns must be left alone: %+v", got)
	}
	if string(stripReminders([]byte("not json"))) != "not json" {
		t.Fatal("unparseable bodies must pass through unchanged")
	}
}

func TestFramesCarryImages(t *testing.T) {
	result := &schema.AgenticMessage{Role: schema.AgenticRoleTypeUser, ContentBlocks: []*schema.ContentBlock{schema.NewContentBlock(&schema.FunctionToolResult{
		CallID: "toolu_1",
		Name:   "browser",
		Content: []*schema.FunctionToolResultContentBlock{
			{Type: schema.FunctionToolResultContentBlockTypeText, Text: &schema.UserInputText{Text: "legend"}},
			{Type: schema.FunctionToolResultContentBlockTypeImage, Image: &schema.UserInputImage{Base64Data: "AAAA", MIMEType: "image/jpeg"}},
		},
	})}}
	_, frames, err := buildFrames([]*schema.AgenticMessage{
		agent.UserMessage("look"),
		agent.ToolCallMessage("toolu_1", "browser", `{"action":"screenshot"}`),
		result,
	})
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(frames[2].Message.Content[0])
	want := `{"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"text","text":"legend"},{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"AAAA"}}]}`
	if string(encoded) != want {
		t.Fatalf("got  %s\nwant %s", encoded, want)
	}
}
