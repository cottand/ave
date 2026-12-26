package store

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"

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
		q = q.Where("enabled = ?", true)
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

// SaveMCPServer creates or updates an MCP server.
func (s *Store) SaveMCPServer(ctx context.Context, m *domain.ChatMCPServer) error {
	var err error
	if m.ID == "" {
		err = s.db.WithContext(ctx).Create(m).Error
	} else {
		// Save would leave out a false Enabled; select every column.
		err = s.db.WithContext(ctx).Select("*").Omit("created_at").Updates(m).Error
	}
	if isUniqueViolation(err) {
		return ErrMCPExists
	}
	return err
}

func (s *Store) DeleteMCPServer(ctx context.Context, chatID, mcpID string) error {
	res := s.db.WithContext(ctx).Where("chat_id = ? AND id = ?", chatID, mcpID).Delete(&domain.ChatMCPServer{})
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrMCPNotFound
	}
	return res.Error
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
