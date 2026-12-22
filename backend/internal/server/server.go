package server

import (
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/store"
	"github.com/cottand/ave/internal/turns"
	"github.com/cottand/ave/web"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	maxMessageLen = 10_000
	sseHeartbeat  = 25 * time.Second
)

type Options struct {
	Dev   bool
	Store *store.Store
	// User authors every message sent through the API until there are accounts.
	User  domain.User
	Turns *turns.Runner
	Hub   *turns.Hub
}

func New(opts Options) *gin.Engine {
	if !opts.Dev {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())

	h := &handlers{store: opts.Store, user: opts.User, turns: opts.Turns, hub: opts.Hub}

	api := r.Group("/api")
	api.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	api.GET("/chats", h.listChats)
	api.GET("/chats/:id/messages", h.chatMessages)
	api.POST("/chats/:id/messages", h.sendMessage)
	api.GET("/chats/:id/turns", h.activeTurns)
	api.POST("/chats/:id/turns/:turnId/retry", h.retryTurn)
	api.GET("/chats/:id/events", h.events)

	if assets := web.FS(); assets != nil {
		r.NoRoute(spaHandler(assets))
	}

	return r
}

type handlers struct {
	store *store.Store
	user  domain.User
	turns *turns.Runner
	hub   *turns.Hub
}

type chatJSON struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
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
}

type turnJSON struct {
	ID        string            `json:"id"`
	Status    domain.TurnStatus `json:"status"`
	Error     string            `json:"error,omitempty"`
	CreatedAt time.Time         `json:"createdAt"`
}

func (h *handlers) listChats(c *gin.Context) {
	chats, err := h.store.ListChats(c)
	if err != nil {
		internalError(c, err)
		return
	}

	out := make([]chatJSON, len(chats))
	for i, chat := range chats {
		out[i] = chatJSON{ID: chat.ID, CreatedAt: chat.CreatedAt}
	}
	c.JSON(http.StatusOK, out)
}

func (h *handlers) chatMessages(c *gin.Context) {
	chatID := c.Param("id")
	if !h.chatExists(c, chatID) {
		return
	}

	msgs, err := h.store.ChatMessages(c, chatID)
	if err != nil {
		internalError(c, err)
		return
	}

	out := make([]messageJSON, len(msgs))
	for i, m := range msgs {
		out[i] = toMessageJSON(m)
	}
	c.JSON(http.StatusOK, out)
}

type sendMessageRequest struct {
	Text string `json:"text"`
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

	if !h.chatExists(c, chatID) {
		return
	}

	msg, err := h.store.AddUserMessage(c, chatID, h.user, text)
	if err != nil {
		internalError(c, err)
		return
	}
	h.hub.Publish(chatID)
	h.turns.Kick(chatID)
	c.JSON(http.StatusCreated, toMessageJSON(msg))
}

func (h *handlers) activeTurns(c *gin.Context) {
	chatID := c.Param("id")
	if !h.chatExists(c, chatID) {
		return
	}

	ts, err := h.store.ActiveTurns(c, chatID)
	if err != nil {
		internalError(c, err)
		return
	}
	out := make([]turnJSON, len(ts))
	for i, t := range ts {
		out[i] = turnJSON{ID: t.ID, Status: t.Status, Error: t.Error, CreatedAt: t.CreatedAt}
	}
	c.JSON(http.StatusOK, out)
}

func (h *handlers) retryTurn(c *gin.Context) {
	chatID := c.Param("id")
	err := h.store.RetryTurn(c, chatID, c.Param("turnId"))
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

// events streams a "changed" event whenever the chat's messages or turns change.
func (h *handlers) events(c *gin.Context) {
	chatID := c.Param("id")
	if !h.chatExists(c, chatID) {
		return
	}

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
			_, _ = c.Writer.WriteString(": ping\n\n")
		}
		c.Writer.Flush()
	}
}

// chatExists writes an error response and returns false if the chat cannot be found.
func (h *handlers) chatExists(c *gin.Context, chatID string) bool {
	_, err := h.store.GetChat(c, chatID)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "chat not found"})
		return false
	case err != nil:
		internalError(c, err)
		return false
	}
	return true
}

func toMessageJSON(m store.Message) messageJSON {
	out := messageJSON{ID: m.ID, Timestamp: m.Timestamp, Text: m.Text, Citations: m.Citations}
	if out.Citations == nil {
		out.Citations = []domain.Citation{}
	}
	if m.User != nil {
		out.Kind = "user"
		out.Author = authorJSON{ID: m.User.ID, Name: m.User.Name}
	} else {
		out.Kind = "bot"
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
