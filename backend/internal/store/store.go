package store

import (
	"cmp"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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
		Logger: logger.New(log.New(os.Stdout, "\r\n", log.LstdFlags), logger.Config{
			SlowThreshold:             200 * time.Millisecond,
			LogLevel:                  logger.Warn,
			IgnoreRecordNotFoundError: true,
			Colorful:                  true,
		}),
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
		&domain.Turn{},
		&domain.ChatSetting{},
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

// EnsureBot returns the bot with the given name, creating it if missing.
func (s *Store) EnsureBot(ctx context.Context, name string) (domain.Bot, error) {
	bot := domain.Bot{Name: name}
	err := s.db.WithContext(ctx).Where("name = ?", name).FirstOrCreate(&bot).Error
	return bot, err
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
	Citations []domain.Citation
	Steps     []domain.Step
	// Choice is what a user message asked for.
	Choice Choice
	// TurnID is the turn that answered (user) or produced (bot) the message;
	// empty for user messages no turn has claimed yet.
	TurnID string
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
		msgs = append(msgs, Message{ID: m.ID, Timestamp: m.Timestamp, Text: m.Text, User: &m.User, TurnID: deref(m.TurnID), Choice: Choice{Model: m.Model, Effort: m.Effort}})
	}
	for _, m := range botMsgs {
		msgs = append(msgs, Message{ID: m.ID, Timestamp: m.Timestamp, Text: m.Text, Bot: &m.Bot, Citations: m.Citations, Steps: m.Steps, TurnID: m.TurnID})
	}
	slices.SortFunc(msgs, func(a, b Message) int {
		return cmp.Or(a.Timestamp.Compare(b.Timestamp), cmp.Compare(a.ID, b.ID))
	})
	return msgs, nil
}

// Choice is the model and effort a user message asked for.
type Choice struct {
	Model  string
	Effort string
}

func (s *Store) AddUserMessage(ctx context.Context, chatID string, user domain.User, text string, choice Choice) (Message, error) {
	m := domain.UserMessage{
		Timestamp: time.Now().UTC(),
		Text:      text,
		ChatID:    chatID,
		UserID:    user.ID,
		Model:     choice.Model,
		Effort:    choice.Effort,
	}
	if err := s.db.WithContext(ctx).Create(&m).Error; err != nil {
		return Message{}, err
	}
	return Message{ID: m.ID, Timestamp: m.Timestamp, Text: m.Text, User: &user, Choice: choice}, nil
}

// TurnChoice is the choice of the newest message a turn answers.
func (s *Store) TurnChoice(ctx context.Context, turnID string) (Choice, error) {
	var m domain.UserMessage
	err := s.db.WithContext(ctx).Select("model", "effort").
		Where("turn_id = ?", turnID).Order("timestamp DESC, id DESC").First(&m).Error
	return Choice{Model: m.Model, Effort: m.Effort}, err
}

var ErrTurnNotRetryable = errors.New("turn is not failed")

// ClaimTurn returns the chat's next turn to run: a pending turn if there is one,
// otherwise a new pending turn claiming every unanswered user message. Claiming
// supersedes failed turns, since the new turn answers their messages too.
// It returns nil when there is nothing to answer.
func (s *Store) ClaimTurn(ctx context.Context, chatID string) (*domain.Turn, error) {
	var turn *domain.Turn
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var pending domain.Turn
		err := tx.Where("chat_id = ? AND status = ?", chatID, domain.TurnPending).Order("created_at, id").First(&pending).Error
		if err == nil {
			turn = &pending
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		var unclaimed int64
		if err := tx.Model(&domain.UserMessage{}).Where("chat_id = ? AND turn_id IS NULL", chatID).Count(&unclaimed).Error; err != nil {
			return err
		}
		if unclaimed == 0 {
			return nil
		}

		if err := tx.Model(&domain.Turn{}).
			Where("chat_id = ? AND status = ?", chatID, domain.TurnFailed).
			Update("status", domain.TurnSuperseded).Error; err != nil {
			return err
		}
		created := domain.Turn{ChatID: chatID, Status: domain.TurnPending}
		if err := tx.Create(&created).Error; err != nil {
			return err
		}
		if err := tx.Model(&domain.UserMessage{}).
			Where("chat_id = ? AND turn_id IS NULL", chatID).
			Update("turn_id", created.ID).Error; err != nil {
			return err
		}
		turn = &created
		return nil
	})
	return turn, err
}

// TurnAgent identifies the agent recorded on new turns.
type TurnAgent struct {
	Kind  string
	Model string
}

func (s *Store) StartTurn(ctx context.Context, turn *domain.Turn, info TurnAgent) error {
	now := time.Now().UTC()
	turn.Status = domain.TurnRunning
	turn.Attempts++
	turn.Agent = info.Kind
	turn.Model = info.Model
	turn.Error = ""
	turn.StartedAt = &now
	turn.FinishedAt = nil
	return s.db.WithContext(ctx).Select("status", "attempts", "agent", "model", "error", "started_at", "finished_at").Updates(turn).Error
}

// TurnOutput is what a successful turn produced.
type TurnOutput struct {
	Text      string
	Citations []domain.Citation
	Steps     []domain.Step
	Messages  string

	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
	WebSearches      int
}

// CompleteTurn stores the bot's reply and marks the turn succeeded.
func (s *Store) CompleteTurn(ctx context.Context, turn *domain.Turn, bot domain.Bot, out TurnOutput) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		msg := domain.BotMessage{
			Timestamp: now,
			Text:      out.Text,
			ChatID:    turn.ChatID,
			BotID:     bot.ID,
			TurnID:    turn.ID,
			Citations: out.Citations,
			Steps:     out.Steps,
		}
		if err := tx.Create(&msg).Error; err != nil {
			return err
		}
		turn.Status = domain.TurnSucceeded
		turn.FinishedAt = &now
		turn.Messages = out.Messages
		turn.InputTokens = out.InputTokens
		turn.OutputTokens = out.OutputTokens
		turn.CacheReadTokens = out.CacheReadTokens
		turn.CacheWriteTokens = out.CacheWriteTokens
		turn.WebSearches = out.WebSearches
		return tx.Select("status", "finished_at", "messages", "input_tokens", "output_tokens",
			"cache_read_tokens", "cache_write_tokens", "web_searches").Updates(turn).Error
	})
}

func (s *Store) FailTurn(ctx context.Context, turn *domain.Turn, cause error) error {
	now := time.Now().UTC()
	turn.Status = domain.TurnFailed
	turn.Error = cause.Error()
	turn.FinishedAt = &now
	return s.db.WithContext(ctx).Select("status", "error", "finished_at").Updates(turn).Error
}

// RetryTurn puts a failed turn back in the queue.
func (s *Store) RetryTurn(ctx context.Context, chatID, turnID string) error {
	res := s.db.WithContext(ctx).Model(&domain.Turn{}).
		Where("id = ? AND chat_id = ? AND status = ?", turnID, chatID, domain.TurnFailed).
		Update("status", domain.TurnPending)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrTurnNotRetryable
	}
	return nil
}

// RecoverTurns fails turns left running by a previous process and returns the
// chats that still have work to do.
func (s *Store) RecoverTurns(ctx context.Context) ([]string, error) {
	db := s.db.WithContext(ctx)
	now := time.Now().UTC()
	if err := db.Model(&domain.Turn{}).Where("status = ?", domain.TurnRunning).Updates(map[string]any{
		"status":      domain.TurnFailed,
		"error":       "interrupted by server restart",
		"finished_at": now,
	}).Error; err != nil {
		return nil, err
	}

	var pending, unclaimed []string
	if err := db.Model(&domain.Turn{}).Where("status = ?", domain.TurnPending).Distinct().Pluck("chat_id", &pending).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&domain.UserMessage{}).Where("turn_id IS NULL").Distinct().Pluck("chat_id", &unclaimed).Error; err != nil {
		return nil, err
	}
	chats := append(pending, unclaimed...)
	slices.Sort(chats)
	return slices.Compact(chats), nil
}

// ActiveTurns returns the chat's turns that have not succeeded or been superseded.
func (s *Store) ActiveTurns(ctx context.Context, chatID string) ([]domain.Turn, error) {
	var turns []domain.Turn
	err := s.db.WithContext(ctx).
		Where("chat_id = ? AND status IN ?", chatID, []domain.TurnStatus{domain.TurnPending, domain.TurnRunning, domain.TurnFailed}).
		Order("created_at, id").
		Find(&turns).Error
	return turns, err
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// TurnMessages returns the stored Eino messages of the chat's succeeded turns,
// by turn ID.
func (s *Store) TurnMessages(ctx context.Context, chatID string) (map[string]string, error) {
	var turns []domain.Turn
	err := s.db.WithContext(ctx).Select("id", "messages").
		Where("chat_id = ? AND status = ?", chatID, domain.TurnSucceeded).
		Find(&turns).Error
	out := make(map[string]string, len(turns))
	for _, t := range turns {
		out[t.ID] = t.Messages
	}
	return out, err
}

func (s *Store) GetTurn(ctx context.Context, id string) (domain.Turn, error) {
	var t domain.Turn
	err := s.db.WithContext(ctx).First(&t, "id = ?", id).Error
	return t, err
}

func (s *Store) ChatSettings(ctx context.Context, chatID string) (map[string]string, error) {
	var settings []domain.ChatSetting
	if err := s.db.WithContext(ctx).Where("chat_id = ?", chatID).Find(&settings).Error; err != nil {
		return nil, err
	}
	out := make(map[string]string, len(settings))
	for _, st := range settings {
		out[st.Key] = st.Value
	}
	return out, nil
}

// SetChatSettings creates or replaces the given settings of a chat.
func (s *Store) SetChatSettings(ctx context.Context, chatID string, settings map[string]string) error {
	if len(settings) == 0 {
		return nil
	}
	now := time.Now().UTC()
	rows := make([]domain.ChatSetting, 0, len(settings))
	for k, v := range settings {
		rows = append(rows, domain.ChatSetting{ChatID: chatID, Key: k, Value: v, UpdatedAt: now})
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "chat_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"setting_value", "updated_at"}),
	}).Create(&rows).Error
}
