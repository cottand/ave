package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/cottand/ave/internal/browser"
	"github.com/cottand/ave/internal/sandbox"
)

const (
	browserMaxFps = 10
	// browserRetry is how often a viewer waiting for the browser checks again,
	// besides whenever the chat changes.
	browserRetry = 15 * time.Second
	browserPing  = 30 * time.Second
)

// browserStatus is what ave adds to agent-browser's own stream messages.
// Its types are prefixed so they can't clash with agent-browser's.
type browserStatus struct {
	Type string `json:"type"`
	// Held is whether anyone has taken control; Mine whether this viewer has.
	Held bool `json:"held"`
	Mine bool `json:"mine"`
}

type viewerMessage struct {
	Type string `json:"type"`
}

// browserStream relays the chat's live browser to a viewer over a WebSocket.
// agent-browser's frames and page updates go down. The viewer sends
// "ave.take" and "ave.release" to take control, and its input_* events reach
// the browser while it holds control. Leaving releases control.
func (h *handlers) browserStream(c *gin.Context) {
	chatID := c.Param("id")
	if !h.chatExists(c, chatID) {
		return
	}
	if h.sandbox == nil || h.lease == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "no sandbox is configured"})
		return
	}
	ws, err := websocket.Accept(c.Writer, c.Request, &websocket.AcceptOptions{InsecureSkipVerify: h.dev})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(64 << 10)

	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	viewer := new(byte)
	defer h.lease.Release(chatID, viewer)

	send := func(v any) {
		b, _ := json.Marshal(v)
		_ = ws.Write(ctx, websocket.MessageText, b)
	}
	sendControl := func() {
		send(browserStatus{Type: "ave.control", Held: h.lease.Held(chatID), Mine: h.lease.HeldBy(chatID, viewer)})
	}

	inputs := make(chan []byte, 64)
	go func() {
		defer cancel()
		for {
			_, msg, err := ws.Read(ctx)
			if err != nil {
				return
			}
			var m viewerMessage
			if json.Unmarshal(msg, &m) != nil {
				continue
			}
			switch {
			case m.Type == "ave.take":
				h.lease.Take(chatID, viewer)
			case m.Type == "ave.release":
				h.lease.Release(chatID, viewer)
			case strings.HasPrefix(m.Type, "input_") && h.lease.HeldBy(chatID, viewer):
				select {
				case inputs <- msg:
				default:
				}
			}
		}
	}()

	wake := make(chan struct{}, 1)
	changes, unsubscribe := h.hub.Subscribe(chatID)
	defer unsubscribe()
	go func() {
		ping := time.NewTicker(browserPing)
		defer ping.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-changes:
				sendControl()
				select {
				case wake <- struct{}{}:
				default:
				}
			case <-ping.C:
				_ = ws.Ping(ctx)
			}
		}
	}()

	sendControl()
	for {
		up, err := h.dialBrowser(ctx, chatID)
		if err == nil {
			relayBrowser(ctx, ws, up, inputs)
			up.CloseNow()
		} else if !errors.Is(err, browser.ErrNotRunning) && ctx.Err() == nil {
			slog.Warn("opening browser stream", "chat", chatID, "err", err)
		}
		send(browserStatus{Type: "ave.unavailable"})

		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-time.After(browserRetry):
		}
	}
}

func (h *handlers) dialBrowser(ctx context.Context, chatID string) (*websocket.Conn, error) {
	env, err := h.sandbox.For(ctx, chatID)
	if err != nil {
		return nil, err
	}
	streamer, ok := env.(sandbox.Streamer)
	if !ok {
		return nil, errors.New("this sandbox can't stream")
	}
	return browser.Dial(ctx, streamer, h.browserPort, browserMaxFps)
}

// relayBrowser forwards the browser's messages to the viewer and the viewer's
// input to the browser, until either side goes away.
func relayBrowser(ctx context.Context, viewer, up *websocket.Conn, inputs <-chan []byte) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		defer cancel()
		for {
			typ, msg, err := up.Read(ctx)
			if err != nil {
				return
			}
			if err := viewer.Write(ctx, typ, msg); err != nil {
				return
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-inputs:
			if err := up.Write(ctx, websocket.MessageText, msg); err != nil {
				return
			}
		}
	}
}

// screenshot serves the image a turn's tool call returned, e.g. a browser
// screenshot, from the turn's stored messages.
func (h *handlers) screenshot(c *gin.Context) {
	turn, err := h.store.GetTurn(c, c.Param("turnId"))
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && turn.ChatID != c.Param("id")):
		c.JSON(http.StatusNotFound, gin.H{"error": "turn not found"})
		return
	case err != nil:
		internalError(c, err)
		return
	}
	var msgs []*schema.AgenticMessage
	_ = json.Unmarshal([]byte(turn.Messages), &msgs)
	for _, m := range msgs {
		for _, b := range m.ContentBlocks {
			r := b.FunctionToolResult
			if r == nil || r.CallID != c.Param("callId") {
				continue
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
		}
	}
	c.JSON(http.StatusNotFound, gin.H{"error": "no screenshot for that call"})
}
