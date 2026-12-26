package server

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/cottand/ave/internal/auth"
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

// savePushSubscription sends the user's notifications to a device, until they
// sign out on it.
func (h *handlers) savePushSubscription(c *gin.Context) {
	var req pushSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	token, err := c.Cookie(sessionCookie)
	if err != nil {
		internalError(c, err)
		return
	}
	sub := domain.PushSubscription{
		Endpoint: req.Endpoint, UserID: currentUser(c).ID, SessionID: auth.HashToken(token),
		P256dh: req.Keys.P256dh, Auth: req.Keys.Auth,
	}
	if err := push.ValidateSubscription(sub); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.store.SavePushSubscription(c.Request.Context(), sub); err != nil {
		internalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// deletePushSubscription stops the user's notifications to a device.
func (h *handlers) deletePushSubscription(c *gin.Context) {
	var req pushSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Endpoint == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body must have an endpoint"})
		return
	}
	if err := h.store.DeleteUserPushSubscription(c.Request.Context(), currentUser(c).ID, req.Endpoint); err != nil {
		internalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
