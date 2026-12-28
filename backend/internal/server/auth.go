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

	accessLogoutURL = "/cdn-cgi/access/logout"
)

var errUnlinked = errors.New("no ave account is linked to this Cloudflare Access email yet")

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
	User   userJSON `json:"user"`
	ChatID string   `json:"chatId"`
}

// userJSON is the signed-in user, with the Cloudflare Access email linked
// to them, if any.
type userJSON struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

func toUserJSON(u domain.User) userJSON {
	return userJSON{ID: u.ID, Name: u.Name, Email: u.Email}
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

// signup creates a user with their chat, and signs them in. Through
// Cloudflare Access the user is linked to its email, and needs a password
// only to sign in without Access.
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
	email, err := h.accessEmail(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid Cloudflare Access token"})
		return
	}
	var hash string
	if email == "" || req.Password != "" {
		if hash, err = auth.HashPassword(req.Password); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	user, _, err := h.store.CreateLinkedUser(c.Request.Context(), req.Name, email, hash)
	switch {
	case errors.Is(err, store.ErrInvalidName):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	case errors.Is(err, store.ErrNameTaken), errors.Is(err, store.ErrEmailTaken):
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
// A request through Cloudflare Access also links its email to the user.
func (h *handlers) startSession(c *gin.Context, user domain.User) {
	if email, err := h.accessEmail(c); err == nil && email != "" {
		err := h.store.LinkEmail(c.Request.Context(), user.ID, email)
		switch {
		case errors.Is(err, store.ErrEmailTaken):
			c.JSON(http.StatusConflict, gin.H{"error": "your Cloudflare Access email is linked to another user"})
			return
		case err != nil:
			internalError(c, err)
			return
		}
	}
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
	// Cloudflare would sign the browser straight back in, so it has to sign
	// out there too.
	if email, err := h.accessEmail(c); err == nil && email != "" {
		c.JSON(http.StatusOK, gin.H{"logoutUrl": accessLogoutURL})
		return
	}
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
	c.JSON(http.StatusOK, loginJSON{User: toUserJSON(user), ChatID: chat.ID})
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

// requireUser lets only signed-in requests through, with their user. A
// request through Cloudflare Access is signed in by its token; others need a
// session.
func (h *handlers) requireUser(c *gin.Context) {
	email, err := h.accessEmail(c)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid Cloudflare Access token"})
		return
	}
	var user domain.User
	if email != "" {
		user, err = h.accessUser(c, email)
	} else {
		user, err = h.sessionUser(c)
	}
	switch {
	case errors.Is(err, errUnlinked):
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": err.Error(), "accessEmail": email})
		return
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

// accessEmail is the verified email of the request's Cloudflare Access
// token, or empty when Access is off or the request has no token.
func (h *handlers) accessEmail(c *gin.Context) (string, error) {
	token := c.GetHeader(auth.AccessHeader)
	if h.access == nil || token == "" {
		return "", nil
	}
	return h.access.Email(c.Request.Context(), token)
}

// accessUser is the user email is linked to. An unlinked email is linked to
// the browser's signed-in user, if any.
func (h *handlers) accessUser(c *gin.Context, email string) (domain.User, error) {
	ctx := c.Request.Context()
	user, err := h.store.UserByEmail(ctx, email)
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return user, err
	}
	user, err = h.sessionUser(c)
	switch {
	case errors.Is(err, store.ErrNoSession):
		return user, errUnlinked
	case err != nil:
		return user, err
	}
	if err := h.store.LinkEmail(ctx, user.ID, email); err != nil {
		return user, err
	}
	if user.Email == "" {
		user.Email = email
	}
	return user, nil
}

// sessionUser is the user the browser's session cookie signs in.
func (h *handlers) sessionUser(c *gin.Context) (domain.User, error) {
	token, err := c.Cookie(sessionCookie)
	if err != nil || token == "" {
		return domain.User{}, store.ErrNoSession
	}
	return h.store.SessionUser(c.Request.Context(), auth.HashToken(token), time.Now())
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
