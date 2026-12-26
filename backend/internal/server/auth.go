package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/cottand/ave/internal/auth"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/store"
)

const (
	sessionCookie = "ave_session"
	sessionTTL    = 30 * 24 * time.Hour

	userKey = "ave.user"
)

// crossOrigin refuses state-changing requests from other sites, so a page
// the user visits can't act on ave through their browser. Session cookies
// are SameSite=Strict as well.
func crossOrigin() gin.HandlerFunc {
	protection := http.NewCrossOriginProtection()
	return func(c *gin.Context) {
		if err := protection.Check(c.Request); err != nil {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "cross-origin request refused"})
			return
		}
		c.Next()
	}
}

type loginRequest struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

type loginJSON struct {
	User   authorJSON `json:"user"`
	ChatID string     `json:"chatId"`
}

// login signs a user in with their name and password.
func (h *handlers) login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	user, err := h.store.UserByName(c.Request.Context(), req.Name)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		auth.CheckNothing(req.Password)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "wrong name or password"})
		return
	case err != nil:
		internalError(c, err)
		return
	case !auth.CheckPassword(user.PasswordHash, req.Password):
		c.JSON(http.StatusUnauthorized, gin.H{"error": "wrong name or password"})
		return
	}
	h.startSession(c, user)
}

type signupJSON struct {
	// Open is whether a new user can sign up now; FirstUser whether they
	// would be the first.
	Open      bool `json:"open"`
	FirstUser bool `json:"firstUser"`
}

// signupStatus says whether sign-ups are open: always for the first user,
// and for anyone when allowSignup is set.
func (h *handlers) signupStatus(c *gin.Context) {
	status, err := h.signupState(c)
	if err != nil {
		internalError(c, err)
		return
	}
	c.JSON(http.StatusOK, status)
}

// signup creates a user with their chat, and signs them in.
func (h *handlers) signup(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	status, err := h.signupState(c)
	if err != nil {
		internalError(c, err)
		return
	}
	if !status.Open {
		c.JSON(http.StatusForbidden, gin.H{"error": "sign-ups are closed"})
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	user, _, err := h.store.CreateUser(c.Request.Context(), req.Name, hash)
	switch {
	case errors.Is(err, store.ErrInvalidName):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	case errors.Is(err, store.ErrNameTaken):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	case err != nil:
		internalError(c, err)
		return
	}
	h.startSession(c, user)
}

func (h *handlers) signupState(c *gin.Context) (signupJSON, error) {
	users, err := h.store.CountUsers(c.Request.Context())
	return signupJSON{Open: h.allowSignup || users == 0, FirstUser: users == 0}, err
}

// startSession signs the browser in as user, answering with who they are.
func (h *handlers) startSession(c *gin.Context, user domain.User) {
	token, hash, err := auth.NewToken()
	if err != nil {
		internalError(c, err)
		return
	}
	if err := h.store.CreateSession(c.Request.Context(), user.ID, hash, time.Now().Add(sessionTTL)); err != nil {
		internalError(c, err)
		return
	}
	setSessionCookie(c, token, sessionTTL)
	h.writeMe(c, user)
}

func (h *handlers) logout(c *gin.Context) {
	if token, err := c.Cookie(sessionCookie); err == nil && token != "" {
		if err := h.store.DeleteSession(c.Request.Context(), auth.HashToken(token), time.Now()); err != nil {
			internalError(c, err)
			return
		}
	}
	setSessionCookie(c, "", -1)
	c.Status(http.StatusNoContent)
}

// me is the signed-in user and their chat.
func (h *handlers) me(c *gin.Context) {
	h.writeMe(c, currentUser(c))
}

func (h *handlers) writeMe(c *gin.Context, user domain.User) {
	chat, err := h.store.UserChat(c.Request.Context(), user.ID)
	if err != nil {
		internalError(c, err)
		return
	}
	c.JSON(http.StatusOK, loginJSON{User: authorJSON{ID: user.ID, Name: user.Name}, ChatID: chat.ID})
}

func setSessionCookie(c *gin.Context, token string, ttl time.Duration) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/api",
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		Secure:   c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https"),
		SameSite: http.SameSiteStrictMode,
	})
}

// requireUser lets only signed-in requests through, with their user.
func (h *handlers) requireUser(c *gin.Context) {
	token, err := c.Cookie(sessionCookie)
	if err != nil || token == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": store.ErrNoSession.Error()})
		return
	}
	user, err := h.store.SessionUser(c.Request.Context(), auth.HashToken(token), time.Now())
	switch {
	case errors.Is(err, store.ErrNoSession):
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	case err != nil:
		internalError(c, err)
		c.Abort()
		return
	}
	c.Set(userKey, user)
	c.Next()
}

// requireChat lets through only requests for a chat the user owns. Other
// users' chats are reported as missing.
func (h *handlers) requireChat(c *gin.Context) {
	chat, err := h.store.GetChat(c.Request.Context(), c.Param("id"))
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && chat.UserID != currentUser(c).ID):
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "chat not found"})
		return
	case err != nil:
		internalError(c, err)
		c.Abort()
		return
	}
	c.Next()
}

// currentUser is the signed-in user, set by requireUser.
func currentUser(c *gin.Context) domain.User {
	u, _ := c.Get(userKey)
	user, _ := u.(domain.User)
	return user
}
