package server

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/store"
)

type wakeupJSON struct {
	ID        string            `json:"id"`
	Cron      string            `json:"cron"`
	Timezone  string            `json:"timezone"`
	Mode      domain.WakeupMode `json:"mode"`
	Prompt    string            `json:"prompt"`
	NextRunAt *time.Time        `json:"nextRunAt,omitempty"`
	LastRunAt *time.Time        `json:"lastRunAt,omitempty"`
	CreatedAt time.Time         `json:"createdAt"`
}

// chatWakeups lists the chat's wakeups that will still fire.
func (h *handlers) chatWakeups(c *gin.Context) {
	ws, err := h.store.ChatWakeups(c.Request.Context(), c.Param("id"), false)
	if err != nil {
		internalError(c, err)
		return
	}
	out := make([]wakeupJSON, len(ws))
	for i, w := range ws {
		out[i] = toWakeupJSON(w)
	}
	c.JSON(http.StatusOK, out)
}

type updateWakeupRequest struct {
	Enabled *bool `json:"enabled"`
}

// updateWakeup lets the user stop (or restart) a wakeup.
func (h *handlers) updateWakeup(c *gin.Context) {
	chatID := c.Param("id")
	var req updateWakeupRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Enabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body must set enabled"})
		return
	}
	w, err := h.store.UpdateWakeup(c.Request.Context(), chatID, c.Param("wakeupId"), store.WakeupChange{Enabled: req.Enabled}, time.Now())
	switch {
	case errors.Is(err, store.ErrWakeupNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "wakeup not found"})
		return
	case errors.Is(err, store.ErrWakeupFinished):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	case err != nil:
		internalError(c, err)
		return
	}
	h.hub.Publish(chatID)
	c.JSON(http.StatusOK, toWakeupJSON(w))
}

func toWakeupJSON(w domain.ChatWakeup) wakeupJSON {
	return wakeupJSON{ID: w.ID, Cron: w.Cron, Timezone: w.Timezone, Mode: w.Mode, Prompt: w.Prompt, NextRunAt: w.NextRunAt, LastRunAt: w.LastRunAt, CreatedAt: w.CreatedAt}
}
