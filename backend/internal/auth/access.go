package auth

import (
	"context"
	"errors"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/cottand/ave/internal/config"
)

// AccessHeader carries the JWT Cloudflare Access adds to each request it
// lets through.
const AccessHeader = "Cf-Access-Jwt-Assertion"

// Access verifies Cloudflare Access tokens for one Access application.
type Access struct {
	verifier *oidc.IDTokenVerifier
}

// NewAccess verifies tokens with the team's signing keys, which it fetches
// when it first needs them and again when they rotate.
func NewAccess(ctx context.Context, cfg config.CloudflareAccess) (*Access, error) {
	team := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(cfg.TeamDomain), "https://"), "/")
	if team == "" || strings.TrimSpace(cfg.Audience) == "" {
		return nil, errors.New("cloudflare access needs auth.cloudflare_access.team_domain and auth.cloudflare_access.audience")
	}
	issuer := "https://" + team
	return newAccess(issuer, oidc.NewRemoteKeySet(ctx, issuer+"/cdn-cgi/access/certs"), strings.TrimSpace(cfg.Audience)), nil
}

func newAccess(issuer string, keys oidc.KeySet, audience string) *Access {
	return &Access{verifier: oidc.NewVerifier(issuer, keys, &oidc.Config{
		ClientID:             audience,
		SupportedSigningAlgs: []string{oidc.RS256},
	})}
}

// Email is the verified email of the user token was issued to. Service
// tokens have none, and are refused.
func (a *Access) Email(ctx context.Context, token string) (string, error) {
	t, err := a.verifier.Verify(ctx, token)
	if err != nil {
		return "", err
	}
	var claims struct {
		Email string `json:"email"`
	}
	if err := t.Claims(&claims); err != nil {
		return "", err
	}
	email := strings.ToLower(strings.TrimSpace(claims.Email))
	if email == "" {
		return "", errors.New("the token has no email")
	}
	return email, nil
}
