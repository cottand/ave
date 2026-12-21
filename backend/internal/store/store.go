package store

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type Store struct {
	db *gorm.DB
}

// Open opens the SQLite database at cfg.Path, creating it if missing.
func Open(cfg config.Database) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(cfg.Path), 0o755); err != nil {
		return nil, err
	}
	db, err := gorm.Open(sqlite.Open(cfg.DSN()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	sqlDB, err := s.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// Migrate applies the start schema. There are no incremental migrations:
// schema changes are made here directly, wiping the database if needed.
func (s *Store) Migrate(ctx context.Context) error {
	return s.db.WithContext(ctx).AutoMigrate(
		&domain.Chat{},
		&domain.Bot{},
		&domain.User{},
		&domain.UserMessage{},
		&domain.BotMessage{},
	)
}

// EnsureDefaultChat returns the default chat, creating it if no chat exists.
func (s *Store) EnsureDefaultChat(ctx context.Context) (domain.Chat, error) {
	var chat domain.Chat
	err := s.db.WithContext(ctx).Order("created_at, id").First(&chat).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = s.db.WithContext(ctx).Create(&chat).Error
	}
	return chat, err
}

// EnsureDefaultUser returns the default user, creating it if no user exists.
func (s *Store) EnsureDefaultUser(ctx context.Context) (domain.User, error) {
	var user domain.User
	err := s.db.WithContext(ctx).Order("id").First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		user.Name = "user"
		err = s.db.WithContext(ctx).Create(&user).Error
	}
	return user, err
}

func (s *Store) ListChats(ctx context.Context) ([]domain.Chat, error) {
	var chats []domain.Chat
	err := s.db.WithContext(ctx).Order("created_at, id").Find(&chats).Error
	return chats, err
}

func (s *Store) GetChat(ctx context.Context, id string) (domain.Chat, error) {
	var chat domain.Chat
	err := s.db.WithContext(ctx).First(&chat, "id = ?", id).Error
	return chat, err
}

// Message is a user or bot message, with exactly one of User or Bot set.
type Message struct {
	ID        string
	Timestamp time.Time
	Text      string
	User      *domain.User
	Bot       *domain.Bot
}

// ChatMessages returns every message in a chat, oldest first.
func (s *Store) ChatMessages(ctx context.Context, chatID string) ([]Message, error) {
	db := s.db.WithContext(ctx)

	var userMsgs []domain.UserMessage
	if err := db.Preload("User").Where("chat_id = ?", chatID).Find(&userMsgs).Error; err != nil {
		return nil, err
	}
	var botMsgs []domain.BotMessage
	if err := db.Preload("Bot").Where("chat_id = ?", chatID).Find(&botMsgs).Error; err != nil {
		return nil, err
	}

	msgs := make([]Message, 0, len(userMsgs)+len(botMsgs))
	for _, m := range userMsgs {
		msgs = append(msgs, Message{ID: m.ID, Timestamp: m.Timestamp, Text: m.Text, User: &m.User})
	}
	for _, m := range botMsgs {
		msgs = append(msgs, Message{ID: m.ID, Timestamp: m.Timestamp, Text: m.Text, Bot: &m.Bot})
	}
	slices.SortFunc(msgs, func(a, b Message) int {
		return cmp.Or(a.Timestamp.Compare(b.Timestamp), cmp.Compare(a.ID, b.ID))
	})
	return msgs, nil
}

func (s *Store) AddUserMessage(ctx context.Context, chatID string, user domain.User, text string) (Message, error) {
	m := domain.UserMessage{
		Timestamp: time.Now().UTC(),
		Text:      text,
		ChatID:    chatID,
		UserID:    user.ID,
	}
	if err := s.db.WithContext(ctx).Create(&m).Error; err != nil {
		return Message{}, err
	}
	return Message{ID: m.ID, Timestamp: m.Timestamp, Text: m.Text, User: &user}, nil
}
