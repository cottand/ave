package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"

	"github.com/cottand/ave/internal/sandbox"
	"github.com/cottand/ave/internal/sandbox/local"
)

func sandboxTool(t *testing.T) (map[string]tool.InvokableTool, context.Context, string) {
	t.Helper()
	root := t.TempDir()
	list, err := NewSandboxTools(&local.Provider{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]tool.InvokableTool{}
	for _, tl := range list {
		info, err := tl.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		byName[info.Name] = tl.(tool.InvokableTool)
	}
	return byName, sandbox.WithChat(t.Context(), "chat_1"), filepath.Join(root, "chat_1")
}

func call(t *testing.T, tl tool.InvokableTool, ctx context.Context, args any) (string, error) {
	t.Helper()
	b, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return tl.InvokableRun(ctx, string(b))
}

func TestShell(t *testing.T) {
	tools, ctx, dir := sandboxTool(t)

	out, err := call(t, tools[ShellName], ctx, map[string]any{"command": "pwd; echo oops >&2; exit 3"})
	if err != nil {
		t.Fatal(err)
	}
	realDir, _ := filepath.EvalSymlinks(dir)
	if !strings.HasPrefix(out, "exit code: 3\n") || !strings.Contains(out, "oops") || !strings.Contains(out, realDir) {
		t.Fatalf("unexpected output: %q", out)
	}

	out, err = call(t, tools[ShellName], ctx, map[string]any{"command": "head -c 100000 /dev/zero | tr '\\0' a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > sandbox.MaxOutput+200 || !strings.Contains(out, "bytes omitted") {
		t.Fatalf("long output should be capped, got %d bytes", len(out))
	}

	out, err = call(t, tools[ShellName], ctx, map[string]any{"command": "sleep 5", "timeout_seconds": 1})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "command timed out after 1s") {
		t.Fatalf("expected a timeout, got %q", out)
	}

	if _, err := call(t, tools[ShellName], context.Background(), map[string]any{"command": "true"}); err == nil {
		t.Fatal("a call without a chat in the context must fail")
	}
}

func TestFiles(t *testing.T) {
	tools, ctx, dir := sandboxTool(t)

	if _, err := call(t, tools[WriteFileName], ctx, map[string]any{"path": "src/a.txt", "content": "one\ntwo\nthree\ntwo\n"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "src/a.txt")); string(b) != "one\ntwo\nthree\ntwo\n" {
		t.Fatalf("write_file wrote %q", b)
	}

	out, err := call(t, tools[ReadFileName], ctx, map[string]any{"path": "src/a.txt", "offset": 2, "limit": 2})
	if err != nil {
		t.Fatal(err)
	}
	if want := "     2\ttwo\n     3\tthree\n[1 more lines; read again with offset 4]\n"; out != want {
		t.Fatalf("read_file = %q, want %q", out, want)
	}

	if _, err := call(t, tools[EditFileName], ctx, map[string]any{"path": "src/a.txt", "old_string": "two", "new_string": "2"}); err == nil ||
		!strings.Contains(err.Error(), "matches 2 times") {
		t.Fatalf("ambiguous edit should fail, got %v", err)
	}
	if _, err := call(t, tools[EditFileName], ctx, map[string]any{"path": "src/a.txt", "old_string": "four", "new_string": "4"}); err == nil ||
		!strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing string should fail, got %v", err)
	}
	if _, err := call(t, tools[EditFileName], ctx, map[string]any{"path": "src/a.txt", "old_string": "three", "new_string": "3"}); err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, tools[EditFileName], ctx, map[string]any{"path": "src/a.txt", "old_string": "two", "new_string": "2", "replace_all": true}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "src/a.txt")); string(b) != "one\n2\n3\n2\n" {
		t.Fatalf("edits produced %q", b)
	}
}

func TestSchemas(t *testing.T) {
	tools, _, _ := sandboxTool(t)
	info, err := tools[ShellName].Info(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	js, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(js)
	if !strings.Contains(string(b), `"required":["command"]`) || !strings.Contains(string(b), "Default 120 and at most 600") {
		t.Fatalf("unexpected shell schema: %s", b)
	}
}
