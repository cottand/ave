package server

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cottand/ave/internal/agent/tools"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/id"
	"github.com/cottand/ave/internal/store"
)

// secretJSON never carries a secret's value.
type secretJSON struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

func (h *handlers) chatSecrets(c *gin.Context) {
	chatID := c.Param("id")
	secrets, err := h.store.ChatSecrets(c.Request.Context(), chatID)
	if err != nil {
		internalError(c, err)
		return
	}
	out := make([]secretJSON, len(secrets))
	for i, s := range secrets {
		out[i] = secretJSON{ID: s.ID, Name: s.Name, CreatedAt: s.CreatedAt}
	}
	c.JSON(http.StatusOK, out)
}

func (h *handlers) addSecret(c *gin.Context) {
	chatID := c.Param("id")
	var req struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Name) == "" || req.Value == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "a secret needs a name and a value"})
		return
	}
	sec := domain.ChatSecret{ID: id.New(domain.SecretIDName), ChatID: chatID, Name: strings.TrimSpace(req.Name), Value: req.Value}
	err := h.store.AddSecret(c.Request.Context(), &sec)
	switch {
	case errors.Is(err, store.ErrSecretExists):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case err != nil:
		internalError(c, err)
	default:
		c.JSON(http.StatusCreated, secretJSON{ID: sec.ID, Name: sec.Name, CreatedAt: sec.CreatedAt})
	}
}

func (h *handlers) deleteSecret(c *gin.Context) {
	err := h.store.DeleteSecret(c.Request.Context(), c.Param("id"), c.Param("secretId"))
	switch {
	case errors.Is(err, store.ErrSecretNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, store.ErrSecretInUse):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case err != nil:
		internalError(c, err)
	default:
		c.Status(http.StatusNoContent)
	}
}

type mcpJSON struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	URL          string              `json:"url"`
	Transport    domain.MCPTransport `json:"transport"`
	Headers      map[string]string   `json:"headers"`
	AuthHeader   string              `json:"authHeader"`
	AuthPrefix   string              `json:"authPrefix"`
	SecretID     *string             `json:"secretId"`
	OAuth        bool                `json:"oauth"`
	OAuthClient  string              `json:"oauthClientId"`
	OAuthScopes  string              `json:"oauthScopes"`
	OAuthMeta    string              `json:"oauthMetadataUrl"`
	OAuthParams  string              `json:"oauthAuthParams"`
	Disabled     bool                `json:"disabled"`
	AllowedTools []string            `json:"allowedTools"`
	// SignedIn is whether the user has signed in to an OAuth server; the
	// server ignores it in requests.
	SignedIn bool `json:"signedIn"`
}

func toMCPJSON(m domain.ChatMCPServer, signedIn bool) mcpJSON {
	return mcpJSON{
		ID: m.ID, Name: m.Name, URL: m.URL, Transport: m.Transport, Headers: nonNilMap(m.Headers),
		AuthHeader: m.AuthHeader, AuthPrefix: m.AuthPrefix, SecretID: m.SecretID,
		OAuth: m.OAuth, OAuthClient: m.OAuthClientID, OAuthScopes: m.OAuthScopes,
		OAuthMeta: m.OAuthMetadataURL, OAuthParams: m.OAuthAuthParams, Disabled: m.Disabled,
		AllowedTools: nonNil(m.AllowedTools), SignedIn: m.OAuth && signedIn,
	}
}

func (h *handlers) chatMCPServers(c *gin.Context) {
	chatID := c.Param("id")
	servers, err := h.store.ChatMCPServers(c.Request.Context(), chatID, false)
	if err != nil {
		internalError(c, err)
		return
	}
	signedIn, err := h.store.ChatMCPSignIns(c.Request.Context(), chatID)
	if err != nil {
		internalError(c, err)
		return
	}
	out := make([]mcpJSON, len(servers))
	for i, s := range servers {
		out[i] = toMCPJSON(s, signedIn[s.ID])
	}
	c.JSON(http.StatusOK, out)
}

var mcpName = regexp.MustCompile(`^[a-z0-9-]{1,16}$`)

// bindMCP reads and checks MCP server mcpID of chatID from the request.
func (h *handlers) bindMCP(c *gin.Context, chatID, mcpID string) (domain.ChatMCPServer, bool) {
	var req mcpJSON
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return domain.ChatMCPServer{}, false
	}
	fail := func(msg string) (domain.ChatMCPServer, bool) {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return domain.ChatMCPServer{}, false
	}
	if !mcpName.MatchString(req.Name) {
		return fail("the name must be 1 to 16 lowercase letters, digits or dashes")
	}
	u, err := url.Parse(strings.TrimSpace(req.URL))
	if err != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname()))) {
		return fail("the URL must be https (or http on localhost)")
	}
	if req.Transport != domain.MCPStreamableHTTP && req.Transport != domain.MCPSSE {
		return fail(`transport must be "streamable_http" or "sse"`)
	}
	if meta := strings.TrimSpace(req.OAuthMeta); meta != "" {
		if mu, err := url.Parse(meta); err != nil || mu.Host == "" || (mu.Scheme != "https" && !(mu.Scheme == "http" && isLoopback(mu.Hostname()))) {
			return fail("the authorization server metadata URL must be https (or http on localhost)")
		}
	}
	req.OAuthParams = strings.TrimPrefix(strings.TrimSpace(req.OAuthParams), "?")
	if params, err := url.ParseQuery(req.OAuthParams); err != nil {
		return fail("sign-in parameters must be a query string, e.g. access_type=offline&prompt=consent")
	} else {
		for k := range params {
			if slices.Contains(tools.ReservedAuthParams, k) {
				return fail("sign-in parameters can't set " + k)
			}
		}
	}
	if req.SecretID != nil && *req.SecretID == "" {
		req.SecretID = nil
	}
	if req.SecretID != nil {
		if _, err := h.store.GetSecret(c.Request.Context(), chatID, *req.SecretID); err != nil {
			return fail("that secret doesn't exist in this chat")
		}
	}
	return domain.ChatMCPServer{
		ID: mcpID, ChatID: chatID, Name: req.Name, URL: u.String(), Transport: req.Transport, Headers: req.Headers,
		AuthHeader: cmp.Or(strings.TrimSpace(req.AuthHeader), "Authorization"), AuthPrefix: req.AuthPrefix,
		SecretID: req.SecretID, OAuth: req.OAuth, OAuthClientID: strings.TrimSpace(req.OAuthClient),
		OAuthScopes:      strings.Join(strings.Fields(req.OAuthScopes), " "),
		OAuthMetadataURL: strings.TrimSpace(req.OAuthMeta), OAuthAuthParams: req.OAuthParams,
		Disabled: req.Disabled, AllowedTools: req.AllowedTools,
	}, true
}

func (h *handlers) addMCPServer(c *gin.Context) {
	chatID := c.Param("id")
	m, ok := h.bindMCP(c, chatID, id.New(domain.MCPServerIDName))
	if !ok {
		return
	}
	h.saveMCP(c, &m, h.store.CreateMCPServer, http.StatusCreated)
}

func (h *handlers) updateMCPServer(c *gin.Context) {
	chatID := c.Param("id")
	existing, err := h.store.GetMCPServer(c.Request.Context(), chatID, c.Param("mcpId"))
	if errors.Is(err, store.ErrMCPNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	} else if err != nil {
		internalError(c, err)
		return
	}
	m, ok := h.bindMCP(c, chatID, existing.ID)
	if !ok {
		return
	}
	m.CreatedAt = existing.CreatedAt
	// A sign-in is for one server and client: changing either signs out.
	if existing.URL != m.URL || existing.OAuth != m.OAuth || existing.OAuthClientID != m.OAuthClientID ||
		existing.OAuthMetadataURL != m.OAuthMetadataURL {
		if err := h.store.DeleteMCPOAuth(c.Request.Context(), chatID, m.ID); err != nil {
			internalError(c, err)
			return
		}
	}
	h.saveMCP(c, &m, h.store.UpdateMCPServer, http.StatusOK)
}

func (h *handlers) saveMCP(c *gin.Context, m *domain.ChatMCPServer, save func(context.Context, *domain.ChatMCPServer) error, status int) {
	err := save(c.Request.Context(), m)
	switch {
	case errors.Is(err, store.ErrMCPExists):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	case err != nil:
		internalError(c, err)
		return
	}
	o, err := h.store.MCPOAuth(c.Request.Context(), m.ChatID, m.ID)
	if err != nil {
		internalError(c, err)
		return
	}
	c.JSON(status, toMCPJSON(*m, o.SignedIn()))
}

// startMCPOAuth begins signing in to an OAuth MCP server, returning the URL
// the browser goes to. The server's sign-in returns to oauthCallback.
func (h *handlers) startMCPOAuth(c *gin.Context) {
	m, err := h.store.GetMCPServer(c.Request.Context(), c.Param("id"), c.Param("mcpId"))
	if errors.Is(err, store.ErrMCPNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	} else if err != nil {
		internalError(c, err)
		return
	}
	if !m.OAuth {
		c.JSON(http.StatusBadRequest, gin.H{"error": "this server doesn't use OAuth"})
		return
	}
	authURL, err := tools.StartMCPOAuth(c.Request.Context(), h.store, m, publicOrigin(c)+oauthCallbackPath)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"url": authURL})
}

func (h *handlers) signOutMCP(c *gin.Context) {
	if err := h.store.DeleteMCPOAuth(c.Request.Context(), c.Param("id"), c.Param("mcpId")); err != nil {
		internalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

const oauthCallbackPath = "/api/oauth/callback"

// oauthCallback is where an MCP server's sign-in sends the browser back. It
// needs no session, since the browser arrives from another site without
// ave's SameSite cookie: the single-use state ties it to the sign-in a
// signed-in user started. It then returns to the chat, saying how it went.
func (h *handlers) oauthCallback(c *gin.Context) {
	ctx := c.Request.Context()
	var srv domain.ChatMCPServer
	var err error
	if denied := c.Query("error"); denied != "" {
		srv, _ = tools.AbandonMCPOAuth(ctx, h.store, c.Query("state"))
		err = errors.New("the sign-in was refused: " + cmp.Or(c.Query("error_description"), denied))
	} else {
		srv, err = tools.FinishMCPOAuth(ctx, h.store, c.Query("state"), c.Query("code"))
	}
	target, q := "/", url.Values{}
	if srv.ChatID != "" {
		target = "/chats/" + srv.ChatID
		q.Set("mcp", srv.Name)
	}
	if err != nil {
		q.Set("mcp_error", err.Error())
	}
	c.Header("Referrer-Policy", "no-referrer")
	c.Redirect(http.StatusSeeOther, target+"?"+q.Encode())
}

// publicOrigin is ave's origin as the browser sees it: the request's Origin,
// which reverse proxies keep, or else its scheme and host.
func publicOrigin(c *gin.Context) string {
	if o := c.GetHeader("Origin"); o != "" && o != "null" {
		return o
	}
	scheme := "http"
	if c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + c.Request.Host
}

func (h *handlers) deleteMCPServer(c *gin.Context) {
	err := h.store.DeleteMCPServer(c.Request.Context(), c.Param("id"), c.Param("mcpId"))
	switch {
	case errors.Is(err, store.ErrMCPNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case err != nil:
		internalError(c, err)
	default:
		c.Status(http.StatusNoContent)
	}
}

// testMCPServer connects to a server and lists its tools.
func (h *handlers) testMCPServer(c *gin.Context) {
	m, err := h.store.GetMCPServer(c.Request.Context(), c.Param("id"), c.Param("mcpId"))
	if errors.Is(err, store.ErrMCPNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	} else if err != nil {
		internalError(c, err)
		return
	}
	// Every tool, so the allowlist can be picked from them.
	m.AllowedTools = nil
	names, err := tools.TestMCP(c.Request.Context(), h.store, m)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"tools": names})
}

func isLoopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func nonNilMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}
