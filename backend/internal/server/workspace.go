package server

import (
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/store"
)

// sharedFile serves a file the agent shared in a chat. Images, PDFs and
// plain text open in the browser; anything else downloads.
func (h *handlers) sharedFile(c *gin.Context) {
	f, err := h.store.CallFile(c, c.Param("id"), c.Param("turnId"), c.Param("callId"))
	switch {
	case errors.Is(err, store.ErrFileNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "file not found"})
		return
	case err != nil:
		internalError(c, err)
		return
	}
	disposition := "attachment"
	if inline(f.MIMEType) {
		disposition = "inline"
	}
	c.Header("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": f.Name}))
	c.Header("Content-Length", strconv.FormatInt(f.Size, 10))
	c.Header("Cache-Control", "private, max-age=31536000, immutable")
	// Shared files may be anything the agent made, e.g. HTML: never let them
	// run as part of ave's origin.
	c.Header("Content-Security-Policy", "sandbox")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, f.MIMEType, f.Data)
}

func inline(mimeType string) bool {
	return (strings.HasPrefix(mimeType, "image/") && mimeType != "image/svg+xml") ||
		mimeType == "application/pdf" || strings.HasPrefix(mimeType, "text/plain")
}

type memoryJSON struct {
	ID        string            `json:"id"`
	Kind      domain.MemoryKind `json:"kind"`
	Title     string            `json:"title"`
	Content   string            `json:"content"`
	UpdatedAt time.Time         `json:"updatedAt"`
}

type memoryRequest struct {
	Kind    domain.MemoryKind `json:"kind"`
	Title   string            `json:"title"`
	Content string            `json:"content"`
}

// chatMemory lists what the agent remembers about the chat's user.
func (h *handlers) chatMemory(c *gin.Context) {
	owner, ok := h.chatOwner(c)
	if !ok {
		return
	}
	mems, err := h.store.UserMemories(c, owner)
	if err != nil {
		internalError(c, err)
		return
	}
	out := make([]memoryJSON, len(mems))
	for i, m := range mems {
		out[i] = toMemoryJSON(m)
	}
	c.JSON(http.StatusOK, out)
}

func (h *handlers) addMemory(c *gin.Context) {
	owner, ok := h.chatOwner(c)
	if !ok {
		return
	}
	req, ok := bindMemory(c)
	if !ok {
		return
	}
	m := domain.UserMemory{UserID: owner, Kind: req.Kind, Title: req.Title, Content: req.Content}
	if err := h.store.AddMemory(c, &m); err != nil {
		internalError(c, err)
		return
	}
	c.JSON(http.StatusCreated, toMemoryJSON(m))
}

func (h *handlers) updateMemory(c *gin.Context) {
	owner, ok := h.chatOwner(c)
	if !ok {
		return
	}
	req, ok := bindMemory(c)
	if !ok {
		return
	}
	m, err := h.store.UpdateMemory(c, owner, c.Param("memoryId"), req.Title, req.Content)
	switch {
	case errors.Is(err, store.ErrMemoryNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "memory not found"})
	case err != nil:
		internalError(c, err)
	default:
		c.JSON(http.StatusOK, toMemoryJSON(m))
	}
}

func (h *handlers) deleteMemory(c *gin.Context) {
	owner, ok := h.chatOwner(c)
	if !ok {
		return
	}
	err := h.store.DeleteMemory(c, owner, c.Param("memoryId"))
	switch {
	case errors.Is(err, store.ErrMemoryNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "memory not found"})
	case err != nil:
		internalError(c, err)
	default:
		c.Status(http.StatusNoContent)
	}
}

func bindMemory(c *gin.Context) (memoryRequest, bool) {
	var req memoryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return req, false
	}
	req.Title, req.Content = strings.TrimSpace(req.Title), strings.TrimSpace(req.Content)
	switch {
	case req.Content == "":
		c.JSON(http.StatusBadRequest, gin.H{"error": "content can't be empty"})
		return req, false
	case req.Kind != "" && req.Kind != domain.MemoryFact && req.Kind != domain.MemorySkill:
		c.JSON(http.StatusBadRequest, gin.H{"error": `kind must be "fact" or "skill"`})
		return req, false
	case req.Kind == domain.MemorySkill && req.Title == "":
		c.JSON(http.StatusBadRequest, gin.H{"error": "a skill needs a title"})
		return req, false
	}
	if req.Kind == "" {
		req.Kind = domain.MemoryFact
	}
	return req, true
}

// chatOwner is the user who owns the chat in the request.
func (h *handlers) chatOwner(c *gin.Context) (string, bool) {
	chatID := c.Param("id")
	if !h.chatExists(c, chatID) {
		return "", false
	}
	owner, err := h.owner(c, chatID)
	if err != nil {
		internalError(c, err)
		return "", false
	}
	return owner.ID, true
}

func toMemoryJSON(m domain.UserMemory) memoryJSON {
	return memoryJSON{ID: m.ID, Kind: m.Kind, Title: m.Title, Content: m.Content, UpdatedAt: m.UpdatedAt}
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
