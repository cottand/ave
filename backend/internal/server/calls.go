package server

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/cloudwego/eino/schema"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// toolResult finds what a turn's tool call returned, in the turn's stored
// messages. Running turns store them only when they pause or finish.
func (h *handlers) toolResult(c *gin.Context) (*schema.FunctionToolResult, bool) {
	turn, err := h.store.GetTurn(c.Request.Context(), c.Param("turnId"))
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && turn.ChatID != c.Param("id")):
		c.JSON(http.StatusNotFound, gin.H{"error": "turn not found"})
		return nil, false
	case err != nil:
		internalError(c, err)
		return nil, false
	}
	var msgs []*schema.AgenticMessage
	_ = json.Unmarshal([]byte(turn.Messages), &msgs)
	for _, m := range msgs {
		for _, b := range m.ContentBlocks {
			if r := b.FunctionToolResult; r != nil && r.CallID == c.Param("callId") {
				return r, true
			}
		}
	}
	c.JSON(http.StatusNotFound, gin.H{"error": "no result for that call yet"})
	return nil, false
}

// screenshot serves the image a tool call returned, e.g. a browser
// screenshot.
func (h *handlers) screenshot(c *gin.Context) {
	r, ok := h.toolResult(c)
	if !ok {
		return
	}
	for _, part := range r.Content {
		if part.Image == nil || part.Image.Base64Data == "" {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(part.Image.Base64Data)
		if err != nil {
			internalError(c, err)
			return
		}
		c.Header("Cache-Control", "private, max-age=31536000, immutable")
		c.Data(http.StatusOK, part.Image.MIMEType, data)
		return
	}
	c.JSON(http.StatusNotFound, gin.H{"error": "no screenshot for that call"})
}

// toolOutput serves the text a tool call returned.
func (h *handlers) toolOutput(c *gin.Context) {
	r, ok := h.toolResult(c)
	if !ok {
		return
	}
	var text strings.Builder
	for _, part := range r.Content {
		if part.Text != nil {
			text.WriteString(part.Text.Text)
		}
	}
	if text.Len() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "the call returned no text"})
		return
	}
	c.Header("Cache-Control", "private, max-age=31536000, immutable")
	c.JSON(http.StatusOK, gin.H{"text": text.String()})
}
