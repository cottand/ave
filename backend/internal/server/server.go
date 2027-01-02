package server

import (
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/auth"
	"github.com/cottand/ave/internal/browser"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/guard"
	"github.com/cottand/ave/internal/sandbox"
	"github.com/cottand/ave/internal/store"
	"github.com/cottand/ave/internal/turns"
	"github.com/cottand/ave/web"
	"github.com/gin-gonic/gin"
)

const (
	maxMessageLen = 10_000
	sseHeartbeat  = 25 * time.Second
)

type Options struct {
	Dev    bool
	Store  *store.Store
	Turns  *turns.Runner
	Hub    *turns.Hub
	Agents *agent.Registry
	// Sandbox and Lease enable the live browser view; nil without a sandbox.
	Sandbox sandbox.Provider
	Lease   *browser.Lease
	// AllowSignup lets anyone sign up; otherwise only the first user can.
	AllowSignup bool
	// Access signs in requests through Cloudflare Access; nil when off.
	Access *auth.Access
}

func init() {
	// Go doesn't know the web app manifest's type, which browsers check.
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

func New(opts Options) *gin.Engine {
	if !opts.Dev {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery(), crossOrigin())

	h := &handlers{
		dev: opts.Dev, store: opts.Store, turns: opts.Turns, hub: opts.Hub, agents: opts.Agents,
		sandbox: opts.Sandbox, lease: opts.Lease, browserPort: browser.StreamPort, allowSignup: opts.AllowSignup,
		access: opts.Access,
	}
	h.routes(r)

	if assets := web.FS(); assets != nil {
		r.NoRoute(spaHandler(assets))
	}

	return r
}

func (h *handlers) routes(r *gin.Engine) {
	api := r.Group("/api")
	api.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	api.POST("/login", h.login)
	api.GET("/signup", h.signupStatus)
	api.POST("/signup", h.signup)
	api.POST("/logout", h.logout)
	api.GET("/oauth/callback", h.oauthCallback)

	signedIn := api.Group("", h.requireUser)
	signedIn.GET("/me", h.me)
	signedIn.GET("/agent", h.agentInfo)

	chat := signedIn.Group("/chats/:id", h.requireChat)
	chat.GET("", h.getChat)
	chat.GET("/messages", h.chatMessages)
	chat.POST("/messages", h.sendMessage)
	chat.GET("/turns", h.activeTurns)
	chat.GET("/settings", h.chatSettings)
	chat.POST("/approvals/:approvalId", h.answerApproval)
	chat.GET("/rules", h.chatRules)
	chat.DELETE("/rules", h.deleteRule)
	chat.PUT("/settings", h.setChatSettings)
	chat.POST("/turns/:turnId/retry", h.retryTurn)
	chat.GET("/events", h.events)
	chat.GET("/browser/stream", h.browserStream)
	chat.GET("/wakeups", h.chatWakeups)
	chat.GET("/turns/:turnId/files/:callId", h.sharedFile)
	chat.GET("/secrets", h.chatSecrets)
	chat.POST("/secrets", h.addSecret)
	chat.DELETE("/secrets/:secretId", h.deleteSecret)
	chat.GET("/mcp", h.chatMCPServers)
	chat.POST("/mcp", h.addMCPServer)
	chat.PUT("/mcp/:mcpId", h.updateMCPServer)
	chat.DELETE("/mcp/:mcpId", h.deleteMCPServer)
	chat.POST("/mcp/:mcpId/test", h.testMCPServer)
	chat.POST("/mcp/:mcpId/oauth", h.startMCPOAuth)
	chat.DELETE("/mcp/:mcpId/oauth", h.signOutMCP)
	chat.GET("/memory", h.chatMemory)
	chat.POST("/memory", h.addMemory)
	chat.PUT("/memory/:memoryId", h.updateMemory)
	chat.DELETE("/memory/:memoryId", h.deleteMemory)
	chat.PATCH("/wakeups/:wakeupId", h.updateWakeup)
	chat.GET("/turns/:turnId/screenshots/:callId", h.screenshot)
	chat.GET("/turns/:turnId/outputs/:callId", h.toolOutput)
}

func (h *handlers) agentInfo(c *gin.Context) {
	out := agentJSON{
		DefaultKind:  h.agents.Default().Info().Kind,
		ModelSetting: agent.ModelSetting,
		ModeSetting:  guard.ModeSetting,
		Modes:        guard.Modes,
		DefaultMode:  guard.DefaultMode,
		Browser:      h.sandbox != nil,
	}
	for _, a := range h.agents.All() {
		out.Kinds = append(out.Kinds, kindJSON{Catalog: a.Catalog(), EffortSetting: a.Catalog().EffortSetting()})
	}
	c.JSON(http.StatusOK, out)
}

type handlers struct {
	dev     bool
	store   *store.Store
	turns   *turns.Runner
	hub     *turns.Hub
	agents  *agent.Registry
	sandbox sandbox.Provider
	lease   *browser.Lease
	// browserPort is agent-browser's stream port inside the sandbox.
	browserPort int
	allowSignup bool
	access      *auth.Access
}

// agentJSON is what the pickers offer: every available agent kind with its
// models and efforts, and the chat setting keys they save to.
type agentJSON struct {
	Kinds        []kindJSON `json:"kinds"`
	DefaultKind  string     `json:"defaultKind"`
	ModelSetting string     `json:"modelSetting"`
	// ModeSetting is the chat setting key for the tool approval mode.
	ModeSetting string       `json:"modeSetting"`
	Modes       []guard.Mode `json:"modes"`
	DefaultMode guard.Mode   `json:"defaultMode"`
	// Browser is whether chats have a browser the UI can show live.
	Browser bool `json:"browser"`
}

type kindJSON struct {
	agent.Catalog
	EffortSetting string `json:"effortSetting"`
}

type authorJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type messageJSON struct {
	ID        string            `json:"id"`
	Kind      string            `json:"kind"`
	Timestamp time.Time         `json:"timestamp"`
	Text      string            `json:"text"`
	Author    authorJSON        `json:"author"`
	Citations []domain.Citation `json:"citations"`
	Steps     []domain.Step     `json:"steps"`
	// TurnID is the turn that produced a bot message.
	TurnID string `json:"turnId,omitempty"`
	// WakeupID is the wakeup that posted a "wakeup" message.
	WakeupID string `json:"wakeupId,omitempty"`
	// Todo is the plan a bot message's turn kept.
	Todo []domain.TodoItem `json:"todo,omitempty"`
	// AgentKind, Model and Effort are what a user message asked for.
	AgentKind string `json:"agentKind,omitempty"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
}

type turnJSON struct {
	ID        string            `json:"id"`
	Status    domain.TurnStatus `json:"status"`
	Error     string            `json:"error,omitempty"`
	CreatedAt time.Time         `json:"createdAt"`
	// Approvals are the calls an awaiting turn waits on.
	Approvals []approvalJSON `json:"approvals,omitempty"`
	// Steps and Todo show a running turn's progress.
	Steps []domain.Step     `json:"steps"`
	Todo  []domain.TodoItem `json:"todo"`
}

type approvalJSON struct {
	ID        string `json:"id"`
	Tool      string `json:"tool"`
	Arguments string `json:"arguments"`
	By        string `json:"by"`
	Reason    string `json:"reason"`
}

type ruleJSON struct {
	Tool      string `json:"tool"`
	Arguments string `json:"arguments"`
}

func (h *handlers) chatMessages(c *gin.Context) {
	chatID := c.Param("id")

	msgs, err := h.store.ChatMessages(c.Request.Context(), chatID)
	if err != nil {
		internalError(c, err)
		return
	}

	summaries, err := h.store.ChatSummaries(c.Request.Context(), chatID)
	if err != nil {
		internalError(c, err)
		return
	}

	// A summary goes where it cuts the history: after the last message it
	// covers, so the messages above it are what the model sees summarised.
	out := make([]messageJSON, 0, len(msgs)+len(summaries))
	next := 0
	for _, m := range msgs {
		for next < len(summaries) && summaries[next].ThroughAt.Before(m.Timestamp) {
			out = append(out, toSummaryJSON(summaries[next]))
			next++
		}
		out = append(out, toMessageJSON(m))
	}
	for ; next < len(summaries); next++ {
		out = append(out, toSummaryJSON(summaries[next]))
	}
	c.JSON(http.StatusOK, out)
}

func toSummaryJSON(s domain.ChatSummary) messageJSON {
	return messageJSON{ID: s.ID, Kind: "summary", Timestamp: s.CreatedAt, Text: s.Text, Citations: []domain.Citation{}, Steps: []domain.Step{}}
}

type chatDetailJSON struct {
	ID   string    `json:"id"`
	User *userJSON `json:"user"`
}

func (h *handlers) getChat(c *gin.Context) {
	u := toUserJSON(currentUser(c))
	c.JSON(http.StatusOK, chatDetailJSON{ID: c.Param("id"), User: &u})
}

type sendMessageRequest struct {
	Text string `json:"text"`
	// Model is "<kind>/<model id>"; a bare id means the default kind's.
	Model  string `json:"model"`
	Effort string `json:"effort"`
	// Timezone is the browser's IANA zone.
	Timezone string `json:"timezone"`
}

func (h *handlers) sendMessage(c *gin.Context) {
	chatID := c.Param("id")

	var req sendMessageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" || utf8.RuneCountInString(text) > maxMessageLen {
		c.JSON(http.StatusBadRequest, gin.H{"error": "text must be between 1 and 10000 characters"})
		return
	}

	kind, model, qualified := agent.ParseSelectedModel(req.Model)
	if !qualified {
		kind, model = "", req.Model
	}
	choice, err := h.agents.Resolve(agent.Choice{Kind: kind, Model: model, Effort: req.Effort})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// An unknown zone is dropped rather than refused: it only dates the
	// message for the model.
	timezone := req.Timezone
	if _, err := time.LoadLocation(timezone); err != nil || timezone == "Local" {
		timezone = ""
	}
	msg, err := h.store.AddUserMessage(c.Request.Context(), chatID, currentUser(c), text, timezone, choice)
	if err != nil {
		internalError(c, err)
		return
	}
	// A message sent while the agent waits for approval denies the pending
	// calls and continues that turn.
	if _, err := h.store.ContinueAwaiting(c.Request.Context(), chatID, msg.ID, text); err != nil {
		internalError(c, err)
		return
	}
	h.hub.Publish(chatID)
	h.turns.Kick(chatID)
	c.JSON(http.StatusCreated, toMessageJSON(msg))
}

func (h *handlers) activeTurns(c *gin.Context) {
	chatID := c.Param("id")

	ts, err := h.store.ActiveTurns(c.Request.Context(), chatID)
	if err != nil {
		internalError(c, err)
		return
	}
	pending, err := h.store.PendingApprovals(c.Request.Context(), chatID)
	if err != nil {
		internalError(c, err)
		return
	}
	byTurn := map[string][]approvalJSON{}
	for _, a := range pending {
		byTurn[a.TurnID] = append(byTurn[a.TurnID], approvalJSON{ID: a.ID, Tool: a.Tool, Arguments: a.Arguments, By: a.DecidedBy, Reason: a.Reason})
	}
	out := make([]turnJSON, len(ts))
	for i, t := range ts {
		out[i] = turnJSON{
			ID: t.ID, Status: t.Status, Error: t.Error, CreatedAt: t.CreatedAt, Approvals: byTurn[t.ID],
			Steps: nonNil(t.LiveSteps), Todo: nonNil(t.Todo),
		}
	}
	c.JSON(http.StatusOK, out)
}

func (h *handlers) chatSettings(c *gin.Context) {
	chatID := c.Param("id")
	settings, err := h.store.ChatSettings(c.Request.Context(), chatID)
	if err != nil {
		internalError(c, err)
		return
	}
	c.JSON(http.StatusOK, settings)
}

// setChatSettings saves the settings in the body, leaving others unchanged.
func (h *handlers) setChatSettings(c *gin.Context) {
	chatID := c.Param("id")
	var req map[string]string
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body must be an object of setting keys to string values"})
		return
	}
	for k, v := range req {
		if err := h.agents.ValidateSetting(k, v); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	if err := h.store.SetChatSettings(c.Request.Context(), chatID, req); err != nil {
		internalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

type answerRequest struct {
	Decision string `json:"decision"`
	// Remember is "none", "tool" (always allow the tool in this chat) or
	// "exact" (always allow exactly this call).
	Remember string `json:"remember"`
	Message  string `json:"message"`
}

func (h *handlers) answerApproval(c *gin.Context) {
	chatID := c.Param("id")
	var req answerRequest
	if err := c.ShouldBindJSON(&req); err != nil || (req.Decision != "allow" && req.Decision != "deny") {
		c.JSON(http.StatusBadRequest, gin.H{"error": `decision must be "allow" or "deny"`})
		return
	}
	a, err := h.store.GetApproval(c.Request.Context(), chatID, c.Param("approvalId"))
	if errors.Is(err, store.ErrApprovalNotPending) {
		c.JSON(http.StatusNotFound, gin.H{"error": "approval not found"})
		return
	} else if err != nil {
		internalError(c, err)
		return
	}

	allow := req.Decision == "allow"
	if allow && req.Remember != "" && req.Remember != "none" {
		rule := domain.ToolRule{ChatID: chatID, Tool: a.Tool}
		switch req.Remember {
		case "tool":
		case "exact":
			rule.Arguments = guard.NormalizeArguments(a.Arguments)
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": `remember must be "none", "tool" or "exact"`})
			return
		}
		if err := h.store.AddRule(c.Request.Context(), rule); err != nil {
			internalError(c, err)
			return
		}
	}

	_, ready, err := h.store.DecideApproval(c.Request.Context(), chatID, a.ID, allow, strings.TrimSpace(req.Message))
	if errors.Is(err, store.ErrApprovalNotPending) {
		c.JSON(http.StatusConflict, gin.H{"error": "approval is no longer pending"})
		return
	} else if err != nil {
		internalError(c, err)
		return
	}
	h.hub.Publish(chatID)
	if ready {
		h.turns.Kick(chatID)
	}
	c.Status(http.StatusNoContent)
}

func (h *handlers) chatRules(c *gin.Context) {
	chatID := c.Param("id")
	rules, err := h.store.ChatRules(c.Request.Context(), chatID)
	if err != nil {
		internalError(c, err)
		return
	}
	out := make([]ruleJSON, len(rules))
	for i, r := range rules {
		out[i] = ruleJSON{Tool: r.Tool, Arguments: r.Arguments}
	}
	c.JSON(http.StatusOK, out)
}

func (h *handlers) deleteRule(c *gin.Context) {
	var req ruleJSON
	if err := c.ShouldBindJSON(&req); err != nil || req.Tool == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body must name a tool"})
		return
	}
	if err := h.store.DeleteRule(c.Request.Context(), c.Param("id"), req.Tool, req.Arguments); err != nil {
		internalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handlers) retryTurn(c *gin.Context) {
	chatID := c.Param("id")
	err := h.store.RetryTurn(c.Request.Context(), chatID, c.Param("turnId"))
	switch {
	case errors.Is(err, store.ErrTurnNotRetryable):
		c.JSON(http.StatusConflict, gin.H{"error": "turn cannot be retried"})
		return
	case err != nil:
		internalError(c, err)
		return
	}
	h.hub.Publish(chatID)
	h.turns.Kick(chatID)
	c.Status(http.StatusAccepted)
}

// events streams a "changed" event whenever the chat's messages or turns
// change, and a "ping" every sseHeartbeat.
func (h *handlers) events(c *gin.Context) {
	chatID := c.Param("id")

	changes, unsubscribe := h.hub.Subscribe(chatID)
	defer unsubscribe()
	heartbeat := time.NewTicker(sseHeartbeat)
	defer heartbeat.Stop()

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	c.Writer.Flush()

	for {
		select {
		case <-c.Request.Context().Done():
			return
		case <-changes:
			c.SSEvent("changed", "")
		case <-heartbeat.C:
			// A named event rather than a comment, so the page can tell a
			// quiet stream from a dead one.
			c.SSEvent("ping", "")
		}
		c.Writer.Flush()
	}
}

func toMessageJSON(m store.Message) messageJSON {
	out := messageJSON{ID: m.ID, Timestamp: m.Timestamp, Text: m.Text, Citations: m.Citations, Steps: m.Steps}
	if out.Citations == nil {
		out.Citations = []domain.Citation{}
	}
	if out.Steps == nil {
		out.Steps = []domain.Step{}
	}
	if m.User != nil {
		out.Kind = "user"
		if m.WakeupID != "" {
			out.Kind, out.WakeupID = "wakeup", m.WakeupID
		}
		out.AgentKind, out.Model, out.Effort = m.Choice.Kind, m.Choice.Model, m.Choice.Effort
		out.Author = authorJSON{ID: m.User.ID, Name: m.User.Name}
	} else {
		out.Kind = "bot"
		out.TurnID, out.Todo = m.TurnID, m.Todo
		out.Author = authorJSON{ID: m.Bot.ID, Name: m.Bot.Name}
	}
	return out
}

func internalError(c *gin.Context, err error) {
	c.Error(err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
}

// spaHandler serves files from the embedded SvelteKit build, falling back to
// index.html so client-side routing works on deep links.
func spaHandler(assets fs.FS) gin.HandlerFunc {
	fileServer := http.FileServerFS(assets)
	return func(c *gin.Context) {
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			c.Status(http.StatusNotFound)
			return
		}
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}

		name := strings.TrimPrefix(path.Clean(c.Request.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if stat, err := fs.Stat(assets, name); err != nil || stat.IsDir() {
			c.FileFromFS("/", http.FS(assets))
			return
		}

		if strings.HasPrefix(name, "_app/immutable/") {
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
		}
		fileServer.ServeHTTP(c.Writer, c.Request)
	}
}
