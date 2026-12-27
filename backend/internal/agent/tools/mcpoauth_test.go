package tools

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/id"
	"github.com/cottand/ave/internal/store"
)

const redirectURI = "https://ave.example/api/oauth/callback"

// oauthMCP is an MCP server behind its own OAuth authorization server, which
// registers clients dynamically and hands out a new access token per
// refresh.
type oauthMCP struct {
	url, base string

	mu         sync.Mutex
	registered []string
	challenge  string
	access     string
}

func newOAuthMCP(t *testing.T) *oauthMCP {
	t.Helper()
	o := &oauthMCP{}
	s := server.NewMCPServer("test", "1")
	s.AddTool(mcp.NewTool("whoami"), func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText("signed in as nico"), nil
	})
	mcpHandler := server.NewStreamableHTTPServer(s)

	mux := http.NewServeMux()
	var base string
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token",
			"registration_endpoint": base + "/register", "response_types_supported": []string{"code"},
		})
	})
	// A Google-style authorization server that can't be discovered from the
	// MCP server's origin.
	mux.HandleFunc("/elsewhere/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": base, "authorization_endpoint": base + "/o/oauth2/v2/auth", "token_endpoint": base + "/token",
			"response_types_supported": []string{"code"},
		})
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RedirectURIs []string `json:"redirect_uris"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		o.mu.Lock()
		o.registered = append(o.registered, req.RedirectURIs...)
		o.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"client_id": "dyn-client"})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		o.mu.Lock()
		defer o.mu.Unlock()
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("code") != "the-code" || r.Form.Get("client_id") != "dyn-client" ||
				base64.RawURLEncoding.EncodeToString(sum[:]) != o.challenge {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
			o.access = "at-1"
		case "refresh_token":
			if r.Form.Get("refresh_token") != "rt" {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
			o.access = "at-2"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": o.access, "token_type": "bearer", "refresh_token": "rt", "expires_in": 3600,
		})
	})
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		o.mu.Lock()
		ok := o.access != "" && r.Header.Get("Authorization") == "Bearer "+o.access
		o.mu.Unlock()
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer`)
			http.Error(w, "unauthorised", http.StatusUnauthorized)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	base = srv.URL
	o.base, o.url = srv.URL, srv.URL+"/mcp"
	return o
}

func TestMCPOAuth(t *testing.T) {
	st, chat, _, ctx := workspaceSetup(t)
	fake := newOAuthMCP(t)
	srv := domain.ChatMCPServer{ID: id.New(domain.MCPServerIDName), ChatID: chat.ID, Name: "demo", URL: fake.url, Transport: domain.MCPStreamableHTTP, OAuth: true}
	if err := st.CreateMCPServer(ctx, &srv); err != nil {
		t.Fatal(err)
	}

	if _, prompt, closeFn := ChatMCP(ctx, st, chat.ID); !strings.Contains(prompt, "sign in") {
		t.Fatalf("a server before sign-in should be named as needing it, got %q", prompt)
	} else {
		closeFn()
	}

	authURL, err := StartMCPOAuth(ctx, st, srv, redirectURI)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	q := u.Query()
	if u.Path != "/authorize" || q.Get("client_id") != "dyn-client" || q.Get("redirect_uri") != redirectURI ||
		q.Get("code_challenge_method") != "S256" || q.Get("state") == "" {
		t.Fatalf("unexpected authorization URL %s", authURL)
	}
	if len(fake.registered) != 1 || fake.registered[0] != redirectURI {
		t.Fatalf("ave should register once for its redirect URI, got %v", fake.registered)
	}
	fake.challenge = q.Get("code_challenge")

	if _, err := FinishMCPOAuth(ctx, st, "forged", "the-code"); err != store.ErrOAuthStateInvalid {
		t.Fatalf("an unknown state must be refused, got %v", err)
	}
	signedIn, err := FinishMCPOAuth(ctx, st, q.Get("state"), "the-code")
	if err != nil {
		t.Fatal(err)
	}
	if signedIn.ID != srv.ID {
		t.Fatalf("finished the wrong server: %+v", signedIn)
	}
	if _, err := FinishMCPOAuth(ctx, st, q.Get("state"), "the-code"); err != store.ErrOAuthStateInvalid {
		t.Fatalf("a state must only work once, got %v", err)
	}

	whoami := func() string {
		t.Helper()
		tools, _, closeFn := ChatMCP(ctx, st, chat.ID)
		defer closeFn()
		if len(tools) != 1 {
			t.Fatalf("want the server's tool after signing in, got %d", len(tools))
		}
		out, err := tools[0].(tool.InvokableTool).InvokableRun(ctx, `{}`)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := whoami(); !strings.Contains(out, "signed in as nico") {
		t.Fatalf("whoami = %s", out)
	}

	past := time.Now().Add(-time.Minute)
	if err := st.SetMCPTokens(ctx, srv.ID, "at-1", "bearer", "rt", "", &past); err != nil {
		t.Fatal(err)
	}
	if out := whoami(); !strings.Contains(out, "signed in as nico") {
		t.Fatalf("whoami after expiry = %s", out)
	}
	o, err := st.MCPOAuth(ctx, chat.ID, srv.ID)
	if err != nil || o.AccessToken != "at-2" || o.ExpiresAt == nil || !o.ExpiresAt.After(time.Now()) {
		t.Fatalf("an expired token should be refreshed and kept, got %+v %v", o, err)
	}

	if _, err := StartMCPOAuth(ctx, st, srv, "https://elsewhere.example/api/oauth/callback"); err != nil {
		t.Fatal(err)
	}
	if len(fake.registered) != 2 {
		t.Fatalf("a new redirect URI needs a new registration, got %v", fake.registered)
	}
}

func TestMCPOAuthServerSettings(t *testing.T) {
	st, chat, _, ctx := workspaceSetup(t)
	fake := newOAuthMCP(t)
	srv := domain.ChatMCPServer{
		ID: id.New(domain.MCPServerIDName), ChatID: chat.ID, Name: "gmail", URL: fake.url, Transport: domain.MCPStreamableHTTP, OAuth: true,
		OAuthClientID: "my-client", OAuthScopes: "https://www.googleapis.com/auth/gmail.readonly",
		OAuthMetadataURL: fake.base + "/elsewhere/openid-configuration",
		OAuthAuthParams:  "access_type=offline&prompt=consent&client_id=forged",
	}
	if err := st.CreateMCPServer(ctx, &srv); err != nil {
		t.Fatal(err)
	}
	authURL, err := StartMCPOAuth(ctx, st, srv, redirectURI)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	q := u.Query()
	if u.Path != "/o/oauth2/v2/auth" {
		t.Fatalf("the configured metadata should name the authorization endpoint, got %s", authURL)
	}
	if q.Get("access_type") != "offline" || q.Get("prompt") != "consent" {
		t.Fatalf("the server's sign-in parameters should be added, got %s", authURL)
	}
	if q.Get("client_id") != "my-client" || q.Get("scope") != srv.OAuthScopes {
		t.Fatalf("sign-in parameters must not replace the client or scopes, got %s", authURL)
	}
	if len(fake.registered) != 0 {
		t.Fatalf("a configured client must not be registered again, got %v", fake.registered)
	}
}
