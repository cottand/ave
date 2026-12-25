package store

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/cottand/ave/internal/domain"
)

// SetTurnLiveSteps records the tool calls a running turn has made so far.
func (s *Store) SetTurnLiveSteps(ctx context.Context, turnID string, steps []domain.Step) error {
	return s.db.WithContext(ctx).Model(&domain.Turn{ID: turnID}).Select("live_steps").
		Updates(&domain.Turn{LiveSteps: steps}).Error
}

// SetTurnTodo replaces a turn's plan.
func (s *Store) SetTurnTodo(ctx context.Context, turnID string, items []domain.TodoItem) error {
	return s.db.WithContext(ctx).Model(&domain.Turn{ID: turnID}).Select("todo").
		Updates(&domain.Turn{Todo: items}).Error
}

var ErrMemoryNotFound = errors.New("memory not found")

// UserMemories lists what the agent remembers about a user, oldest first.
func (s *Store) UserMemories(ctx context.Context, userID string) ([]domain.UserMemory, error) {
	var out []domain.UserMemory
	err := s.db.WithContext(ctx).Where("user_id = ?", userID).Order("created_at, id").Find(&out).Error
	return out, err
}

func (s *Store) AddMemory(ctx context.Context, m *domain.UserMemory) error {
	return s.db.WithContext(ctx).Create(m).Error
}

func (s *Store) GetMemory(ctx context.Context, userID, memoryID string) (domain.UserMemory, error) {
	var m domain.UserMemory
	err := s.db.WithContext(ctx).Where("user_id = ? AND id = ?", userID, memoryID).First(&m).Error
	if err != nil && isNotFound(err) {
		return m, ErrMemoryNotFound
	}
	return m, err
}

// UpdateMemory changes a memory's title and content.
func (s *Store) UpdateMemory(ctx context.Context, userID, memoryID, title, content string) (domain.UserMemory, error) {
	m, err := s.GetMemory(ctx, userID, memoryID)
	if err != nil {
		return m, err
	}
	m.Title, m.Content = title, content
	return m, s.db.WithContext(ctx).Save(&m).Error
}

func (s *Store) DeleteMemory(ctx context.Context, userID, memoryID string) error {
	res := s.db.WithContext(ctx).Where("user_id = ? AND id = ?", userID, memoryID).Delete(&domain.UserMemory{})
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrMemoryNotFound
	}
	return res.Error
}

var ErrFileNotFound = errors.New("file not found")

func (s *Store) SaveChatFile(ctx context.Context, f *domain.ChatFile) error {
	return s.db.WithContext(ctx).Create(f).Error
}

// CallFile is the file a tool call shared in a chat.
func (s *Store) CallFile(ctx context.Context, chatID, turnID, callID string) (domain.ChatFile, error) {
	var f domain.ChatFile
	err := s.db.WithContext(ctx).Where("chat_id = ? AND turn_id = ? AND call_id = ?", chatID, turnID, callID).First(&f).Error
	if err != nil && isNotFound(err) {
		return f, ErrFileNotFound
	}
	return f, err
}

func isNotFound(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound)
}
