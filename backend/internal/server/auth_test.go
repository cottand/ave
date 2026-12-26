package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/cottand/ave/internal/auth"
	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/store"
	"github.com/cottand/ave/internal/turns"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return st
}

// testAPI serves h's routes as New does.
func testAPI(h *handlers) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(crossOrigin())
	h.routes(r)
	return r
}

func request(r http.Handler, method, path string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// signIn logs in and returns the user's chat and session cookie.
func signIn(t *testing.T, r http.Handler, name, password string) (loginJSON, *http.Cookie) {
	t.Helper()
	return startSession(t, r, "/api/login", name, password)
}

// signUp creates a user and returns their chat and session cookie.
func signUp(t *testing.T, r http.Handler, name, password string) (loginJSON, *http.Cookie) {
	t.Helper()
	return startSession(t, r, "/api/signup", name, password)
}

func startSession(t *testing.T, r http.Handler, path, name, password string) (loginJSON, *http.Cookie) {
	t.Helper()
	w := request(r, http.MethodPost, path, loginRequest{Name: name, Password: password}, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("%s as %s = %d %s", path, name, w.Code, w.Body)
	}
	var out loginJSON
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie {
			return out, c
		}
	}
	t.Fatal("login set no session cookie")
	return out, nil
}

func TestAuth(t *testing.T) {
	st := testStore(t)
	r := testAPI(&handlers{store: st, hub: turns.NewHub()})

	if w := request(r, http.MethodGet, "/api/me", nil, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("me without a session = %d", w.Code)
	}
	signupOpen := func() signupJSON {
		t.Helper()
		var status signupJSON
		_ = json.Unmarshal(request(r, http.MethodGet, "/api/signup", nil, nil).Body.Bytes(), &status)
		return status
	}
	if got := signupOpen(); got != (signupJSON{Open: true, FirstUser: true}) {
		t.Fatalf("sign-up status with no users = %+v", got)
	}
	if w := request(r, http.MethodPost, "/api/login", loginRequest{Name: "alice", Password: "correct horse"}, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("logging in with an unknown name must not sign up, got %d", w.Code)
	}
	if w := request(r, http.MethodPost, "/api/signup", loginRequest{Name: "alice", Password: "short"}, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("signing up with a short password = %d", w.Code)
	}

	alice, cookie := signUp(t, r, "alice", "correct horse")
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/api" {
		t.Fatalf("session cookie = %+v", cookie)
	}
	w := request(r, http.MethodGet, "/api/me", nil, cookie)
	var me loginJSON
	_ = json.Unmarshal(w.Body.Bytes(), &me)
	if w.Code != http.StatusOK || me.ChatID != alice.ChatID || me.User.Name != "alice" {
		t.Fatalf("me = %d %s", w.Code, w.Body)
	}
	if again, _ := signIn(t, r, "ALICE", "correct horse"); again.ChatID != alice.ChatID {
		t.Fatal("signing in again, in any case, must reach the same chat")
	}
	if w := request(r, http.MethodPost, "/api/login", loginRequest{Name: "alice", Password: "wrong horse"}, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("a wrong password = %d", w.Code)
	}
	if got := signupOpen(); got.Open {
		t.Fatalf("sign-ups must close after the first user, got %+v", got)
	}
	if w := request(r, http.MethodPost, "/api/signup", loginRequest{Name: "mallory", Password: "correct horse"}, nil); w.Code != http.StatusForbidden {
		t.Fatalf("signing up after the first user = %d", w.Code)
	}

	hash, err := auth.HashPassword("battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateUser(t.Context(), "bob", hash); err != nil {
		t.Fatal(err)
	}
	bob, bobCookie := signIn(t, r, "bob", "battery staple")
	if w := request(r, http.MethodGet, "/api/chats/"+alice.ChatID+"/messages", nil, bobCookie); w.Code != http.StatusNotFound {
		t.Fatalf("another user's chat = %d", w.Code)
	}
	if w := request(r, http.MethodGet, "/api/chats/"+bob.ChatID+"/messages", nil, bobCookie); w.Code != http.StatusOK {
		t.Fatalf("own chat = %d %s", w.Code, w.Body)
	}
	if w := request(r, http.MethodGet, "/api/chats/"+bob.ChatID+"/messages", nil, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("a chat without a session = %d", w.Code)
	}

	for _, headers := range []map[string]string{
		{"Sec-Fetch-Site": "cross-site"},
		{"Origin": "https://evil.example"},
	} {
		req := httptest.NewRequest(http.MethodPut, "/api/chats/"+alice.ChatID+"/settings", bytes.NewBufferString(`{"tools.approval.mode":"yolo"}`))
		req.Header.Set("Content-Type", "text/plain")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("cross-origin request with %v = %d", headers, w.Code)
		}
	}

	if w := request(r, http.MethodPost, "/api/logout", nil, cookie); w.Code != http.StatusNoContent {
		t.Fatalf("logout = %d", w.Code)
	}
	if w := request(r, http.MethodGet, "/api/me", nil, cookie); w.Code != http.StatusUnauthorized {
		t.Fatalf("me after logout = %d", w.Code)
	}
}

func TestOpenSignup(t *testing.T) {
	r := testAPI(&handlers{store: testStore(t), hub: turns.NewHub(), allowSignup: true})
	a, _ := signUp(t, r, "alice", "correct horse")
	b, _ := signUp(t, r, "bob", "battery staple")
	if a.ChatID == b.ChatID {
		t.Fatal("each user must get their own chat")
	}
	if w := request(r, http.MethodPost, "/api/signup", loginRequest{Name: "Alice", Password: "correct horse"}, nil); w.Code != http.StatusConflict {
		t.Fatalf("signing up with a taken name = %d", w.Code)
	}
}
