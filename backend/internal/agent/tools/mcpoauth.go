package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/client/transport"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/store"
)

// oauthSignInTime is how long the user has to finish signing in.
const oauthSignInTime = 10 * time.Minute

// oauthHTTP is the client for authorization servers.
var oauthHTTP = &http.Client{Timeout: 30 * time.Second}

// StartMCPOAuth begins signing in to an OAuth MCP server: it finds the
// server's authorization server, registers ave as a client when the user
// configured none, and returns the URL to send the user to. The authorization
// server sends them back to redirectURI, where FinishMCPOAuth completes it.
func StartMCPOAuth(ctx context.Context, st *store.Store, srv domain.ChatMCPServer, redirectURI string) (string, error) {
	if !srv.OAuth {
		return "", errors.New("this server doesn't use OAuth")
	}
	secret, err := serverSecret(ctx, st, srv)
	if err != nil {
		return "", err
	}
	o, err := st.MCPOAuth(ctx, srv.ChatID, srv.ID)
	if err != nil {
		return "", err
	}
	// A dynamically registered client is only valid for the redirect URI it
	// was registered with.
	if srv.OAuthClientID == "" && o.RedirectURI != redirectURI {
		o.ClientID, o.ClientSecret = "", ""
	}
	o.RedirectURI = redirectURI

	h, err := oauthHandler(srv, o, secret)
	if err != nil {
		return "", err
	}
	if srv.OAuthClientID == "" && o.ClientID == "" {
		if err := h.RegisterClient(ctx, "ave"); err != nil {
			return "", fmt.Errorf("registering ave with the server's sign-in: %w", err)
		}
		o.ClientID, o.ClientSecret = h.GetClientID(), h.GetClientSecret()
	}

	verifier, err := transport.GenerateCodeVerifier()
	if err != nil {
		return "", err
	}
	state, err := transport.GenerateState()
	if err != nil {
		return "", err
	}
	authURL, err := h.GetAuthorizationURL(ctx, state, transport.GenerateCodeChallenge(verifier))
	if err != nil {
		return "", fmt.Errorf("finding the server's sign-in: %w", err)
	}
	if authURL, err = withAuthParams(authURL, srv.OAuthAuthParams); err != nil {
		return "", err
	}
	expires := time.Now().UTC().Add(oauthSignInTime)
	o.State, o.CodeVerifier, o.StateExpiresAt = state, verifier, &expires
	if err := st.SaveMCPOAuth(ctx, &o); err != nil {
		return "", err
	}
	return authURL, nil
}

// FinishMCPOAuth completes the sign-in that state belongs to, trading the
// authorization code for tokens. It returns the server signed in to.
func FinishMCPOAuth(ctx context.Context, st *store.Store, state, code string) (domain.ChatMCPServer, error) {
	o, err := st.TakeMCPOAuthState(ctx, state, time.Now())
	if err != nil {
		return domain.ChatMCPServer{}, err
	}
	srv, err := st.GetMCPServer(ctx, o.ChatID, o.MCPServerID)
	if err != nil {
		return domain.ChatMCPServer{}, err
	}
	secret, err := serverSecret(ctx, st, srv)
	if err != nil {
		return srv, err
	}
	cfg := oauthConfig(srv, o, secret)
	cfg.TokenStore = &mcpTokens{store: st, chatID: srv.ChatID, serverID: srv.ID}
	h, err := newOAuthHandler(srv, cfg)
	if err != nil {
		return srv, err
	}
	h.SetExpectedState(state)
	if err := h.ProcessAuthorizationResponse(ctx, code, state, o.CodeVerifier); err != nil {
		return srv, fmt.Errorf("signing in: %w", err)
	}
	return srv, nil
}

// AbandonMCPOAuth ends the sign-in that state belongs to, e.g. when the user
// declined it, returning its server.
func AbandonMCPOAuth(ctx context.Context, st *store.Store, state string) (domain.ChatMCPServer, error) {
	o, err := st.TakeMCPOAuthState(ctx, state, time.Now())
	if err != nil {
		return domain.ChatMCPServer{}, err
	}
	return st.GetMCPServer(ctx, o.ChatID, o.MCPServerID)
}

// ReservedAuthParams are the authorization URL's own parameters, which a
// server's OAuthAuthParams can't replace.
var ReservedAuthParams = []string{"response_type", "client_id", "redirect_uri", "state", "scope", "code_challenge", "code_challenge_method"}

// withAuthParams adds a server's extra parameters to its authorization URL.
func withAuthParams(authURL, extra string) (string, error) {
	if extra == "" {
		return authURL, nil
	}
	params, err := url.ParseQuery(extra)
	if err != nil {
		return "", fmt.Errorf("the server's sign-in parameters: %w", err)
	}
	u, err := url.Parse(authURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	for k, vs := range params {
		if !slices.Contains(ReservedAuthParams, k) {
			q[k] = vs
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func oauthConfig(srv domain.ChatMCPServer, o domain.ChatMCPOAuth, secret string) transport.OAuthConfig {
	cfg := transport.OAuthConfig{
		ClientID:              cmp.Or(srv.OAuthClientID, o.ClientID),
		ClientSecret:          o.ClientSecret,
		RedirectURI:           o.RedirectURI,
		Scopes:                strings.Fields(srv.OAuthScopes),
		AuthServerMetadataURL: srv.OAuthMetadataURL,
		PKCEEnabled:           true,
		HTTPClient:            oauthHTTP,
	}
	if srv.OAuthClientID != "" {
		cfg.ClientSecret = secret
	}
	return cfg
}

func oauthHandler(srv domain.ChatMCPServer, o domain.ChatMCPOAuth, secret string) (*transport.OAuthHandler, error) {
	return newOAuthHandler(srv, oauthConfig(srv, o, secret))
}

// newOAuthHandler is a handler that discovers its authorization server from
// the MCP server's origin, as the MCP transports do.
func newOAuthHandler(srv domain.ChatMCPServer, cfg transport.OAuthConfig) (*transport.OAuthHandler, error) {
	u, err := url.Parse(srv.URL)
	if err != nil {
		return nil, err
	}
	h := transport.NewOAuthHandler(cfg)
	h.SetBaseURL(u.Scheme + "://" + u.Host)
	return h, nil
}

// mcpTokens keeps an MCP server's OAuth tokens in the database, so that
// tokens refreshed during a turn are kept.
type mcpTokens struct {
	store            *store.Store
	chatID, serverID string
}

func (t *mcpTokens) GetToken(ctx context.Context) (*transport.Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	o, err := t.store.MCPOAuth(ctx, t.chatID, t.serverID)
	if err != nil {
		return nil, err
	}
	if !o.SignedIn() {
		return nil, transport.ErrNoToken
	}
	tok := &transport.Token{AccessToken: o.AccessToken, TokenType: cmp.Or(o.TokenType, "Bearer"), RefreshToken: o.RefreshToken, Scope: o.Scope}
	if o.ExpiresAt != nil {
		tok.ExpiresAt = *o.ExpiresAt
	}
	return tok, nil
}

func (t *mcpTokens) SaveToken(ctx context.Context, tok *transport.Token) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var expires *time.Time
	if !tok.ExpiresAt.IsZero() {
		at := tok.ExpiresAt.UTC()
		expires = &at
	}
	return t.store.SetMCPTokens(ctx, t.serverID, tok.AccessToken, tok.TokenType, tok.RefreshToken, tok.Scope, expires)
}
