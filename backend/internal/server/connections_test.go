package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/id"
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

	server := map[string]any{"name": "github", "url": "https://api.example.com/mcp", "transport": "streamable_http", "secretId": sec.ID}
	code, body = do(http.MethodPost, base+"/mcp", server)
	if code != http.StatusCreated {
		t.Fatalf("add server = %d %s", code, body)
	}
	var created mcpJSON
	_ = json.Unmarshal([]byte(body), &created)
	if created.AuthHeader != "Authorization" || created.Disabled {
		t.Fatalf("defaults: %+v", created)
	}
	for name, bad := range map[string]map[string]any{
		"bad name":                   {"name": "Git Hub", "url": "https://x.example/mcp", "transport": "sse"},
		"plain http":                 {"name": "x", "url": "http://x.example/mcp", "transport": "sse"},
		"bad transport":              {"name": "x", "url": "https://x.example/mcp", "transport": "stdio"},
		"other secret":               {"name": "x", "url": "https://x.example/mcp", "transport": "sse", "secretId": "secret_nope"},
		"reserved sign-in parameter": {"name": "x", "url": "https://x.example/mcp", "transport": "sse", "oauth": true, "oauthAuthParams": "redirect_uri=https://evil.example"},
		"plain http metadata":        {"name": "x", "url": "https://x.example/mcp", "transport": "sse", "oauth": true, "oauthMetadataUrl": "http://evil.example/meta"},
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

func TestOAuthCallback(t *testing.T) {
	st := testStore(t)
	r := testAPI(&handlers{store: st, hub: turns.NewHub()})
	me, cookie := signUp(t, r, "nico", "correct horse")

	w := request(r, http.MethodGet, "/api/oauth/callback?state=forged&code=x", nil, nil)
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/?mcp_error=") {
		t.Fatalf("an unknown state = %d %s", w.Code, loc)
	}

	srv := domain.ChatMCPServer{ID: id.New(domain.MCPServerIDName), ChatID: me.ChatID, Name: "demo", URL: "https://mcp.example/mcp", Transport: domain.MCPStreamableHTTP, OAuth: true}
	if err := st.CreateMCPServer(t.Context(), &srv); err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Minute)
	if err := st.SaveMCPOAuth(t.Context(), &domain.ChatMCPOAuth{MCPServerID: srv.ID, ChatID: me.ChatID, State: "st8", StateExpiresAt: &expires}); err != nil {
		t.Fatal(err)
	}
	w = request(r, http.MethodGet, "/api/oauth/callback?state=st8&error=access_denied", nil, nil)
	loc, _ := url.Parse(w.Header().Get("Location"))
	if w.Code != http.StatusSeeOther || loc.Path != "/chats/"+me.ChatID || loc.Query().Get("mcp") != "demo" ||
		!strings.Contains(loc.Query().Get("mcp_error"), "access_denied") {
		t.Fatalf("a refused sign-in = %d %s", w.Code, loc)
	}
	if o, _ := st.MCPOAuth(t.Context(), me.ChatID, srv.ID); o.State != "" {
		t.Fatal("a refused sign-in must end it")
	}

	plain := domain.ChatMCPServer{ID: id.New(domain.MCPServerIDName), ChatID: me.ChatID, Name: "plain", URL: "https://mcp.example/mcp", Transport: domain.MCPStreamableHTTP}
	if err := st.CreateMCPServer(t.Context(), &plain); err != nil {
		t.Fatal(err)
	}
	if w := request(r, http.MethodPost, "/api/chats/"+me.ChatID+"/mcp/"+plain.ID+"/oauth", nil, cookie); w.Code != http.StatusBadRequest {
		t.Fatalf("signing in to a server without OAuth = %d", w.Code)
	}
}
