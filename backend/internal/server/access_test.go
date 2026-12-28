package server

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"

	"github.com/cottand/ave/internal/auth"
	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/turns"
)

const testAudience = "aud-tag"

// testAccess is a Cloudflare Access team served locally, and a way to sign
// its users' tokens.
func testAccess(t *testing.T) (*auth.Access, func(email string) string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	certs := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cdn-cgi/access/certs" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(certs)
	}))
	t.Cleanup(srv.Close)
	team := strings.TrimPrefix(srv.URL, "https://")
	access, err := auth.NewAccess(oidc.ClientContext(t.Context(), srv.Client()), config.CloudflareAccess{
		Enabled: true, TeamDomain: team, Audience: testAudience,
	})
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	return access, func(email string) string {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{
			"iss": srv.URL, "aud": []string{testAudience}, "email": email,
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		})
		jws, err := signer.Sign(payload)
		if err != nil {
			t.Fatal(err)
		}
		token, err := jws.CompactSerialize()
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
}

func accessRequest(r http.Handler, method, path string, body any, token string, cookie *http.Cookie) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set(auth.AccessHeader, token)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func me(t *testing.T, w *httptest.ResponseRecorder) userJSON {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("me = %d %s", w.Code, w.Body)
	}
	var me loginJSON
	_ = json.Unmarshal(w.Body.Bytes(), &me)
	return me.User
}

func unlinked(t *testing.T, w *httptest.ResponseRecorder, email string) {
	t.Helper()
	var refused struct{ AccessEmail string }
	_ = json.Unmarshal(w.Body.Bytes(), &refused)
	if w.Code != http.StatusUnauthorized || refused.AccessEmail != email {
		t.Fatalf("an unlinked email = %d %s", w.Code, w.Body)
	}
}

func TestAccessSignup(t *testing.T) {
	access, sign := testAccess(t)
	r := testAPI(&handlers{store: testStore(t), hub: turns.NewHub(), access: access})

	unlinked(t, accessRequest(r, http.MethodGet, "/api/me", nil, sign("First@Example.com"), nil), "first@example.com")
	if w := accessRequest(r, http.MethodGet, "/api/me", nil, "not a token", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("an invalid token = %d", w.Code)
	}

	if w := accessRequest(r, http.MethodPost, "/api/signup", loginRequest{Name: "first"}, sign("first@example.com"), nil); w.Code != http.StatusOK {
		t.Fatalf("signing up through Access without a password = %d %s", w.Code, w.Body)
	}
	if got := me(t, accessRequest(r, http.MethodGet, "/api/me", nil, sign("first@example.com"), nil)); got.Name != "first" || got.Email != "first@example.com" {
		t.Fatalf("the new user must be linked to their email, got %+v", got)
	}
	if w := request(r, http.MethodPost, "/api/login", loginRequest{Name: "first", Password: ""}, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("a user without a password must not sign in with none, got %d", w.Code)
	}
	if w := request(r, http.MethodPost, "/api/signup", loginRequest{Name: "second"}, nil); w.Code != http.StatusForbidden {
		t.Fatalf("signing up after the first user = %d", w.Code)
	}

	open := testAPI(&handlers{store: testStore(t), hub: turns.NewHub(), access: access, allowSignup: true})
	if w := request(open, http.MethodPost, "/api/signup", loginRequest{Name: "nopass"}, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("signing up without Access or a password = %d", w.Code)
	}
	if w := accessRequest(open, http.MethodPost, "/api/signup", loginRequest{Name: "a", Password: "correct horse"}, sign("a@example.com"), nil); w.Code != http.StatusOK {
		t.Fatalf("signing up through Access with a password = %d %s", w.Code, w.Body)
	}
	if w := accessRequest(open, http.MethodPost, "/api/signup", loginRequest{Name: "b"}, sign("a@example.com"), nil); w.Code != http.StatusConflict {
		t.Fatalf("signing up with a linked email = %d %s", w.Code, w.Body)
	}

	w := accessRequest(r, http.MethodPost, "/api/logout", nil, sign("first@example.com"), nil)
	var logout struct{ LogoutURL string }
	_ = json.Unmarshal(w.Body.Bytes(), &logout)
	if w.Code != http.StatusOK || logout.LogoutURL != accessLogoutURL {
		t.Fatalf("logout through Access = %d %s", w.Code, w.Body)
	}
}

func TestAccessLinking(t *testing.T) {
	access, sign := testAccess(t)
	st := testStore(t)
	r := testAPI(&handlers{store: st, hub: turns.NewHub(), access: access})
	_, aliceCookie := signUp(t, r, "alice", "correct horse")
	hash, err := auth.HashPassword("battery staple")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bob", "carol"} {
		if _, _, err := st.CreateUser(t.Context(), name, hash); err != nil {
			t.Fatal(err)
		}
	}

	if got := me(t, accessRequest(r, http.MethodGet, "/api/me", nil, sign("alice@example.com"), aliceCookie)); got.Name != "alice" || got.Email != "alice@example.com" {
		t.Fatalf("an unlinked email with a session = %+v", got)
	}
	if got := me(t, accessRequest(r, http.MethodGet, "/api/me", nil, sign("alice@example.com"), nil)); got.Name != "alice" {
		t.Fatalf("the session must have linked the email, got %+v", got)
	}
	if w := accessRequest(r, http.MethodGet, "/api/me", nil, "not a token", aliceCookie); w.Code != http.StatusUnauthorized {
		t.Fatalf("an invalid token with a session = %d", w.Code)
	}

	unlinked(t, accessRequest(r, http.MethodGet, "/api/me", nil, sign("bob@example.com"), nil), "bob@example.com")
	if w := accessRequest(r, http.MethodPost, "/api/login", loginRequest{Name: "bob", Password: "battery staple"}, sign("bob@example.com"), nil); w.Code != http.StatusOK {
		t.Fatalf("login through Access = %d %s", w.Code, w.Body)
	}
	if got := me(t, accessRequest(r, http.MethodGet, "/api/me", nil, sign("bob@example.com"), nil)); got.Name != "bob" {
		t.Fatalf("login must have linked the email, got %+v", got)
	}
	if w := accessRequest(r, http.MethodPost, "/api/login", loginRequest{Name: "carol", Password: "battery staple"}, sign("alice@example.com"), nil); w.Code != http.StatusConflict {
		t.Fatalf("login with another user's email = %d %s", w.Code, w.Body)
	}
}

func TestAccessOff(t *testing.T) {
	_, sign := testAccess(t)
	r := testAPI(&handlers{store: testStore(t), hub: turns.NewHub()})
	if w := accessRequest(r, http.MethodGet, "/api/me", nil, sign("first@example.com"), nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("with Access off the token must be ignored, got %d", w.Code)
	}
	if w := accessRequest(r, http.MethodPost, "/api/logout", nil, sign("first@example.com"), nil); w.Code != http.StatusNoContent {
		t.Fatalf("logout with Access off = %d", w.Code)
	}
}
