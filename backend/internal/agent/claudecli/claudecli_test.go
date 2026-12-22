package claudecli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/config"
)

// stub writes a fake `claude` that records its arguments, environment and
// stdin, then prints out as its JSON result.
func stub(t *testing.T, out string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "claude")
	body := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > " + dir + "/args\n" +
		"env > " + dir + "/env\n" +
		"cat > " + dir + "/stdin\n" +
		"cat <<'EOF'\n" + out + "\nEOF\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, dir
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestReply(t *testing.T) {
	script, dir := stub(t, `{"type":"result","subtype":"success","is_error":false,"result":" hi there ",`+
		`"usage":{"input_tokens":5,"output_tokens":3,"server_tool_use":{"web_search_requests":2}}}`)
	t.Setenv("ANTHROPIC_API_KEY", "sk-should-not-leak")

	a := New(config.ClaudeCLI{Command: script, Model: "sonnet", OAuthToken: "oat-token"})
	res, err := a.Reply(t.Context(), agent.Request{
		System: "be nice",
		Messages: []agent.Message{
			{Role: agent.RoleUser, Text: "hello"},
			{Role: agent.RoleAssistant, Text: "hi"},
			{Role: agent.RoleUser, Text: "what's new?"},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "hi there" || res.Usage.InputTokens != 5 || res.Usage.WebSearches != 2 {
		t.Fatalf("unexpected result: %+v", res)
	}

	env := read(t, dir+"/env")
	if strings.Contains(env, "ANTHROPIC_API_KEY") {
		t.Fatal("API key must not reach the CLI")
	}
	if !strings.Contains(env, "CLAUDE_CODE_OAUTH_TOKEN=oat-token") {
		t.Fatal("OAuth token not passed to the CLI")
	}
	args := read(t, dir+"/args")
	for _, want := range []string{"--tools\nWebSearch\n", "--model\nsonnet\n", "be nice"} {
		if !strings.Contains(args, want) {
			t.Fatalf("args missing %q:\n%s", want, args)
		}
	}
	if stdin := read(t, dir+"/stdin"); !strings.Contains(stdin, "<assistant>\nhi\n</assistant>") ||
		!strings.HasSuffix(strings.TrimSpace(stdin), "<user>\nwhat's new?\n</user>") {
		t.Fatalf("unexpected prompt:\n%s", stdin)
	}
}

func TestReplyError(t *testing.T) {
	script, _ := stub(t, `{"type":"result","subtype":"success","is_error":true,"api_error_status":429,"result":"usage limit reached"}`)
	a := New(config.ClaudeCLI{Command: script, Model: "sonnet"})
	_, err := a.Reply(t.Context(), agent.Request{Messages: []agent.Message{{Role: agent.RoleUser, Text: "hi"}}}, nil)
	if err == nil || err.Error() != "claude CLI: 429 usage limit reached" {
		t.Fatalf("unexpected error: %v", err)
	}
}
