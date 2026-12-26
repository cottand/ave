package store

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/cottand/ave/internal/domain"
)

// SaveSummary stores a chat's new summary and makes it searchable.
func (s *Store) SaveSummary(ctx context.Context, sum *domain.ChatSummary) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(sum).Error; err != nil {
			return err
		}
		return index(tx, sum.ChatID, SearchEntry{SourceID: sum.ID, Kind: SearchSummary, At: sum.CreatedAt, Text: sum.Text})
	})
}

// LatestSummary is the chat's newest summary, or nil when it has none.
func (s *Store) LatestSummary(ctx context.Context, chatID string) (*domain.ChatSummary, error) {
	var sum domain.ChatSummary
	err := s.db.WithContext(ctx).Where("chat_id = ?", chatID).Order("created_at DESC, id DESC").First(&sum).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &sum, err
}

// ChatSummaries lists the chat's summaries, oldest first.
func (s *Store) ChatSummaries(ctx context.Context, chatID string) ([]domain.ChatSummary, error) {
	var out []domain.ChatSummary
	return out, s.db.WithContext(ctx).Where("chat_id = ?", chatID).Order("created_at, id").Find(&out).Error
}

// LastTurn is the chat's newest finished turn (succeeded, failed or
// superseded), or nil.
func (s *Store) LastTurn(ctx context.Context, chatID string) (*domain.Turn, error) {
	var t domain.Turn
	err := s.db.WithContext(ctx).Select("id", "status", "error", "context_tokens", "finished_at").
		Where("chat_id = ? AND status IN ?", chatID, []domain.TurnStatus{domain.TurnSucceeded, domain.TurnFailed, domain.TurnSuperseded}).
		Order("created_at DESC, id DESC").First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &t, err
}
