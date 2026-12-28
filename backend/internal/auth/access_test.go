package auth

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"

	"github.com/cottand/ave/internal/config"
)

const (
	testIssuer   = "https://team.cloudflareaccess.com"
	testAudience = "aud-tag"
)

func signToken(t *testing.T, alg jose.SignatureAlgorithm, key any, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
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

func TestAccessEmail(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	access := newAccess(testIssuer, &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}, testAudience)
	claims := func(change func(map[string]any)) map[string]any {
		c := map[string]any{
			"iss":   testIssuer,
			"aud":   []string{testAudience},
			"sub":   "user-id",
			"email": "Someone@Example.com",
			"iat":   time.Now().Unix(),
			"exp":   time.Now().Add(time.Hour).Unix(),
		}
		if change != nil {
			change(c)
		}
		return c
	}

	email, err := access.Email(t.Context(), signToken(t, jose.RS256, key, claims(nil)))
	if err != nil {
		t.Fatal(err)
	}
	if email != "someone@example.com" {
		t.Fatalf("email %q, want it lowercased", email)
	}

	refused := map[string]string{
		"wrong audience": signToken(t, jose.RS256, key, claims(func(c map[string]any) { c["aud"] = []string{"other"} })),
		"wrong issuer":   signToken(t, jose.RS256, key, claims(func(c map[string]any) { c["iss"] = "https://other.cloudflareaccess.com" })),
		"expired":        signToken(t, jose.RS256, key, claims(func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() })),
		"no email":       signToken(t, jose.RS256, key, claims(func(c map[string]any) { delete(c, "email") })),
		"other key":      signToken(t, jose.RS256, other, claims(nil)),
		"HS256":          signToken(t, jose.HS256, []byte(strings.Repeat("k", 32)), claims(nil)),
		"not a token":    "nope",
	}
	for name, token := range refused {
		if email, err := access.Email(t.Context(), token); err == nil {
			t.Errorf("%s: accepted as %q", name, email)
		}
	}
}

func TestNewAccessNeedsTeamAndAudience(t *testing.T) {
	for _, cfg := range []config.CloudflareAccess{
		{Enabled: true, Audience: testAudience},
		{Enabled: true, TeamDomain: "team.cloudflareaccess.com"},
	} {
		if _, err := NewAccess(t.Context(), cfg); err == nil {
			t.Errorf("%+v: no error", cfg)
		}
	}
	if _, err := NewAccess(t.Context(), config.CloudflareAccess{Enabled: true, TeamDomain: "https://team.cloudflareaccess.com/", Audience: testAudience}); err != nil {
		t.Fatal(err)
	}
}
