package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/cottand/ave/internal/domain"
)

var (
	ErrSecretNotFound = errors.New("secret not found")
	ErrSecretInUse    = errors.New("an MCP server uses this secret; change or delete the server first")
	ErrSecretExists   = errors.New("a secret with this name already exists in this chat")
	ErrMCPNotFound    = errors.New("MCP server not found")
	ErrMCPExists      = errors.New("an MCP server with this name already exists in this chat")
)

// ChatSecrets lists a chat's secrets, by name.
func (s *Store) ChatSecrets(ctx context.Context, chatID string) ([]domain.ChatSecret, error) {
	var out []domain.ChatSecret
	return out, s.db.WithContext(ctx).Where("chat_id = ?", chatID).Order("name").Find(&out).Error
}

func (s *Store) AddSecret(ctx context.Context, sec *domain.ChatSecret) error {
	err := s.db.WithContext(ctx).Create(sec).Error
	if isUniqueViolation(err) {
		return ErrSecretExists
	}
	return err
}

func (s *Store) GetSecret(ctx context.Context, chatID, secretID string) (domain.ChatSecret, error) {
	var sec domain.ChatSecret
	err := s.db.WithContext(ctx).Where("chat_id = ? AND id = ?", chatID, secretID).First(&sec).Error
	if isNotFound(err) {
		return sec, ErrSecretNotFound
	}
	return sec, err
}

// DeleteSecret deletes a secret no MCP server uses.
func (s *Store) DeleteSecret(ctx context.Context, chatID, secretID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var users int64
		if err := tx.Model(&domain.ChatMCPServer{}).Where("chat_id = ? AND secret_id = ?", chatID, secretID).Count(&users).Error; err != nil {
			return err
		}
		if users > 0 {
			return ErrSecretInUse
		}
		res := tx.Where("chat_id = ? AND id = ?", chatID, secretID).Delete(&domain.ChatSecret{})
		if res.Error == nil && res.RowsAffected == 0 {
			return ErrSecretNotFound
		}
		return res.Error
	})
}

// ChatMCPServers lists a chat's MCP servers by name; only enabled ones when
// enabledOnly.
func (s *Store) ChatMCPServers(ctx context.Context, chatID string, enabledOnly bool) ([]domain.ChatMCPServer, error) {
	q := s.db.WithContext(ctx).Where("chat_id = ?", chatID)
	if enabledOnly {
		q = q.Where("disabled = ?", false)
	}
	var out []domain.ChatMCPServer
	return out, q.Order("name").Find(&out).Error
}

func (s *Store) GetMCPServer(ctx context.Context, chatID, mcpID string) (domain.ChatMCPServer, error) {
	var m domain.ChatMCPServer
	err := s.db.WithContext(ctx).Where("chat_id = ? AND id = ?", chatID, mcpID).First(&m).Error
	if isNotFound(err) {
		return m, ErrMCPNotFound
	}
	return m, err
}

func (s *Store) CreateMCPServer(ctx context.Context, m *domain.ChatMCPServer) error {
	err := s.db.WithContext(ctx).Create(m).Error
	if isUniqueViolation(err) {
		return ErrMCPExists
	}
	return err
}

func (s *Store) UpdateMCPServer(ctx context.Context, m *domain.ChatMCPServer) error {
	// Save would leave out a false Enabled; select every column.
	err := s.db.WithContext(ctx).Select("*").Omit("created_at").Updates(m).Error
	if isUniqueViolation(err) {
		return ErrMCPExists
	}
	return err
}

// DeleteMCPServer deletes an MCP server with its OAuth sign-in.
func (s *Store) DeleteMCPServer(ctx context.Context, chatID, mcpID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("chat_id = ? AND id = ?", chatID, mcpID).Delete(&domain.ChatMCPServer{})
		if res.Error == nil && res.RowsAffected == 0 {
			return ErrMCPNotFound
		}
		if res.Error != nil {
			return res.Error
		}
		return tx.Where("mcp_server_id = ?", mcpID).Delete(&domain.ChatMCPOAuth{}).Error
	})
}

var ErrOAuthStateInvalid = errors.New("this sign-in link is unknown or has expired; start the sign-in again")

// MCPOAuth is an MCP server's OAuth sign-in; a server that has none gets an
// empty one for it.
func (s *Store) MCPOAuth(ctx context.Context, chatID, mcpID string) (domain.ChatMCPOAuth, error) {
	var o domain.ChatMCPOAuth
	err := s.db.WithContext(ctx).Where("chat_id = ? AND mcp_server_id = ?", chatID, mcpID).First(&o).Error
	if isNotFound(err) {
		return domain.ChatMCPOAuth{MCPServerID: mcpID, ChatID: chatID}, nil
	}
	return o, err
}

// ChatMCPSignIns reports which of a chat's servers the user has signed in to.
func (s *Store) ChatMCPSignIns(ctx context.Context, chatID string) (map[string]bool, error) {
	var rows []domain.ChatMCPOAuth
	err := s.db.WithContext(ctx).Select("mcp_server_id", "access_token", "refresh_token").
		Where("chat_id = ?", chatID).Find(&rows).Error
	out := make(map[string]bool, len(rows))
	for _, o := range rows {
		out[o.MCPServerID] = o.SignedIn()
	}
	return out, err
}

func (s *Store) SaveMCPOAuth(ctx context.Context, o *domain.ChatMCPOAuth) error {
	o.UpdatedAt = time.Now().UTC()
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(o).Error
}

// TakeMCPOAuthState returns the sign-in in progress with this state and ends
// it, so a state is only ever used once.
func (s *Store) TakeMCPOAuthState(ctx context.Context, state string, now time.Time) (domain.ChatMCPOAuth, error) {
	var o domain.ChatMCPOAuth
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if state == "" {
			return ErrOAuthStateInvalid
		}
		if err := tx.Where("state = ?", state).First(&o).Error; err != nil {
			if isNotFound(err) {
				return ErrOAuthStateInvalid
			}
			return err
		}
		if err := tx.Model(&domain.ChatMCPOAuth{}).Where("mcp_server_id = ?", o.MCPServerID).
			Updates(map[string]any{"state": "", "code_verifier": "", "state_expires_at": nil}).Error; err != nil {
			return err
		}
		if o.StateExpiresAt == nil || !o.StateExpiresAt.After(now) {
			return ErrOAuthStateInvalid
		}
		return nil
	})
	return o, err
}

// SetMCPTokens replaces an MCP server's OAuth tokens.
func (s *Store) SetMCPTokens(ctx context.Context, mcpID, accessToken, tokenType, refreshToken, scope string, expires *time.Time) error {
	return s.db.WithContext(ctx).Model(&domain.ChatMCPOAuth{}).Where("mcp_server_id = ?", mcpID).Updates(map[string]any{
		"access_token": accessToken, "token_type": tokenType, "refresh_token": refreshToken, "scope": scope,
		"expires_at": expires, "updated_at": time.Now().UTC(),
	}).Error
}

// DeleteMCPOAuth signs out of an MCP server and forgets its client.
func (s *Store) DeleteMCPOAuth(ctx context.Context, chatID, mcpID string) error {
	return s.db.WithContext(ctx).Where("chat_id = ? AND mcp_server_id = ?", chatID, mcpID).Delete(&domain.ChatMCPOAuth{}).Error
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
