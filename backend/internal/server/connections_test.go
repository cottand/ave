package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/cottand/ave/internal/turns"
)

func TestConnectionsAPI(t *testing.T) {
	r := testAPI(&handlers{store: testStore(t), hub: turns.NewHub()})
	me, cookie := signUp(t, r, "nico", "correct horse")

	do := func(method, path string, body any) (int, string) {
		t.Helper()
		w := request(r, method, path, body, cookie)
		return w.Code, w.Body.String()
	}
	base := "/api/chats/" + me.ChatID

	code, body := do(http.MethodPost, base+"/secrets", map[string]string{"name": "GitHub token", "value": "ghp_supersecret"})
	if code != http.StatusCreated || strings.Contains(body, "ghp_supersecret") {
		t.Fatalf("add secret = %d %s", code, body)
	}
	var sec secretJSON
	_ = json.Unmarshal([]byte(body), &sec)
	if _, list := do(http.MethodGet, base+"/secrets", nil); strings.Contains(list, "ghp_supersecret") || !strings.Contains(list, "GitHub token") {
		t.Fatalf("listing secrets must not show values: %s", list)
	}
	if code, _ := do(http.MethodPost, base+"/secrets", map[string]string{"name": "GitHub token", "value": "x"}); code != http.StatusConflict {
		t.Fatalf("duplicate names = %d", code)
	}

	server := map[string]any{"name": "github", "url": "https://api.example.com/mcp", "transport": "streamable_http", "secretId": sec.ID, "enabled": true}
	code, body = do(http.MethodPost, base+"/mcp", server)
	if code != http.StatusCreated {
		t.Fatalf("add server = %d %s", code, body)
	}
	var created mcpJSON
	_ = json.Unmarshal([]byte(body), &created)
	if created.AuthHeader != "Authorization" || !created.Enabled {
		t.Fatalf("defaults: %+v", created)
	}
	for name, bad := range map[string]map[string]any{
		"bad name":      {"name": "Git Hub", "url": "https://x.example/mcp", "transport": "sse"},
		"plain http":    {"name": "x", "url": "http://x.example/mcp", "transport": "sse"},
		"bad transport": {"name": "x", "url": "https://x.example/mcp", "transport": "stdio"},
		"other secret":  {"name": "x", "url": "https://x.example/mcp", "transport": "sse", "secretId": "secret_nope"},
	} {
		if code, _ := do(http.MethodPost, base+"/mcp", bad); code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, code)
		}
	}
	if code, _ := do(http.MethodPost, base+"/mcp", map[string]any{"name": "local", "url": "http://127.0.0.1:9000/mcp", "transport": "sse"}); code != http.StatusCreated {
		t.Fatalf("http on loopback is allowed for development, got %d", code)
	}

	if code, _ := do(http.MethodDelete, base+"/secrets/"+sec.ID, nil); code != http.StatusConflict {
		t.Fatalf("a secret in use can't be deleted, got %d", code)
	}
	if code, _ := do(http.MethodDelete, base+"/mcp/"+created.ID, nil); code != http.StatusNoContent {
		t.Fatalf("delete server = %d", code)
	}
	if code, _ := do(http.MethodDelete, base+"/secrets/"+sec.ID, nil); code != http.StatusNoContent {
		t.Fatalf("an unused secret can be deleted, got %d", code)
	}
}
