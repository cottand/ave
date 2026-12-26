package server

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/push"
)

// pushKey returns the key browsers subscribe to push notifications with.
func (h *handlers) pushKey(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"publicKey": h.pushPublicKey})
}

// pushSubscriptionRequest is a browser's PushSubscription, as it serializes.
type pushSubscriptionRequest struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

// savePushSubscription sends the chat owner's notifications to a device.
func (h *handlers) savePushSubscription(c *gin.Context) {
	chatID := c.Param("id")
	var req pushSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	sub := domain.PushSubscription{Endpoint: req.Endpoint, P256dh: req.Keys.P256dh, Auth: req.Keys.Auth}
	if err := push.ValidateSubscription(sub); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !h.chatExists(c, chatID) {
		return
	}
	owner, err := h.owner(c, chatID)
	if err != nil {
		internalError(c, err)
		return
	}
	sub.UserID = owner.ID
	if err := h.store.SavePushSubscription(c, sub); err != nil {
		internalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// deletePushSubscription stops notifications to a device, whoever they were
// for. Knowing the endpoint is enough: only the device has it.
func (h *handlers) deletePushSubscription(c *gin.Context) {
	var req pushSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Endpoint == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body must have an endpoint"})
		return
	}
	if err := h.store.DeletePushSubscription(c, req.Endpoint); err != nil {
		internalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
