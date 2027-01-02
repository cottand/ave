package store

import (
	"cmp"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/id"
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

// EnsureBot returns the bot with the given name, creating it if missing.
func (s *Store) EnsureBot(ctx context.Context, name string) (domain.Bot, error) {
	bot := domain.Bot{Name: name}
	err := s.db.WithContext(ctx).Where("name = ?", name).Attrs(domain.Bot{ID: id.New(domain.BotIDName)}).FirstOrCreate(&bot).Error
	return bot, err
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
	// Timezone is the IANA zone a user message was sent from; empty when
	// unknown.
	Timezone string
	Text      string
	User      *domain.User
	Bot       *domain.Bot
	Citations []domain.Citation
	Steps     []domain.Step
	// Choice is what a user message asked for.
	Choice domain.Choice
	// TurnID is the turn that answered (user) or produced (bot) the message;
	// empty for user messages no turn has claimed yet.
	TurnID string
	// WakeupID is the wakeup that posted a user message, empty when the user
	// wrote it.
	WakeupID string
	// Todo is the plan a bot message's turn kept.
	Todo []domain.TodoItem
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
		msgs = append(msgs, Message{ID: m.ID, Timestamp: m.Timestamp, Timezone: m.Timezone, Text: m.Text, User: &m.User, TurnID: deref(m.TurnID), WakeupID: deref(m.WakeupID), Choice: domain.Choice{Kind: m.Kind, Model: m.Model, Effort: m.Effort}})
	}
	for _, m := range botMsgs {
		msgs = append(msgs, Message{ID: m.ID, Timestamp: m.Timestamp, Text: m.Text, Bot: &m.Bot, Citations: m.Citations, Steps: m.Steps, TurnID: m.TurnID, Todo: m.Todo})
	}
	slices.SortFunc(msgs, func(a, b Message) int {
		return cmp.Or(a.Timestamp.Compare(b.Timestamp), cmp.Compare(a.ID, b.ID))
	})
	return msgs, nil
}

func (s *Store) AddUserMessage(ctx context.Context, chatID string, user domain.User, text, timezone string, choice domain.Choice) (Message, error) {
	m := domain.UserMessage{
		ID:        id.New(domain.UserMessageIDName),
		Timestamp: time.Now().UTC(),
		Text:      text,
		Timezone:  timezone,
		ChatID:    chatID,
		UserID:    user.ID,
		Kind:      choice.Kind,
		Model:     choice.Model,
		Effort:    choice.Effort,
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&m).Error; err != nil {
			return err
		}
		return index(tx, chatID, SearchEntry{SourceID: m.ID, Kind: SearchUser, At: m.Timestamp, Text: m.Text})
	})
	if err != nil {
		return Message{}, err
	}
	return Message{ID: m.ID, Timestamp: m.Timestamp, Timezone: m.Timezone, Text: m.Text, User: &user, Choice: choice}, nil
}

// TurnChoice is the choice of the newest message a turn answers.
func (s *Store) TurnChoice(ctx context.Context, turnID string) (domain.Choice, error) {
	var m domain.UserMessage
	err := s.db.WithContext(ctx).Select("kind", "model", "effort").
		Where("turn_id = ?", turnID).Order("timestamp DESC, id DESC").First(&m).Error
	return domain.Choice{Kind: m.Kind, Model: m.Model, Effort: m.Effort}, err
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

		var awaiting int64
		if err := tx.Model(&domain.Turn{}).Where("chat_id = ? AND status = ?", chatID, domain.TurnAwaiting).Count(&awaiting).Error; err != nil {
			return err
		}
		if awaiting > 0 {
			return nil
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
		created := domain.Turn{ID: id.New(domain.TurnIDName), ChatID: chatID, Status: domain.TurnPending}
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
	// ContextTokens is the prompt size of the turn's last model call.
	ContextTokens int
}

// CompleteTurn stores the bot's reply and marks the turn succeeded.
func (s *Store) CompleteTurn(ctx context.Context, turn *domain.Turn, bot domain.Bot, out TurnOutput) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		// The todo tool updates the plan on the row as the turn runs.
		var current domain.Turn
		if err := tx.Select("todo").First(&current, "id = ?", turn.ID).Error; err != nil {
			return err
		}
		msg := domain.BotMessage{
			ID:        id.New(domain.BotMessageIDName),
			Timestamp: now,
			Text:      out.Text,
			ChatID:    turn.ChatID,
			BotID:     bot.ID,
			TurnID:    turn.ID,
			Citations: out.Citations,
			Steps:     out.Steps,
			Todo:      current.Todo,
		}
		if err := tx.Create(&msg).Error; err != nil {
			return err
		}
		// Tool calls come before the reply they led to.
		started := now
		if turn.StartedAt != nil {
			started = *turn.StartedAt
		}
		entries := append(toolEntries(out.Messages, started), SearchEntry{SourceID: msg.ID, Kind: SearchBot, At: now, Text: msg.Text})
		for _, e := range entries {
			if err := index(tx, turn.ChatID, e); err != nil {
				return err
			}
		}
		turn.Status = domain.TurnSucceeded
		turn.FinishedAt = &now
		turn.Messages = out.Messages
		turn.InputTokens = out.InputTokens
		turn.OutputTokens = out.OutputTokens
		turn.CacheReadTokens = out.CacheReadTokens
		turn.CacheWriteTokens = out.CacheWriteTokens
		turn.WebSearches = out.WebSearches
		turn.ContextTokens = out.ContextTokens
		return tx.Select("status", "finished_at", "messages", "input_tokens", "output_tokens",
			"cache_read_tokens", "cache_write_tokens", "web_searches", "context_tokens").Updates(turn).Error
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
		Where("chat_id = ? AND status IN ?", chatID, []domain.TurnStatus{domain.TurnPending, domain.TurnRunning, domain.TurnFailed, domain.TurnAwaiting}).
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

var ErrApprovalNotPending = errors.New("approval is not pending")

func (s *Store) CreateApproval(ctx context.Context, a *domain.ToolApproval) error {
	return s.db.WithContext(ctx).Create(a).Error
}

// PauseTurn parks a turn until the user answers its approvals. messages are
// what the run produced so far; interrupts maps each pending approval to the
// Eino interrupt it resumes.
func (s *Store) PauseTurn(ctx context.Context, turn *domain.Turn, messages string, interrupts map[string]string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for approvalID, interruptID := range interrupts {
			if err := tx.Model(&domain.ToolApproval{}).Where("id = ?", approvalID).
				Update("interrupt_id", interruptID).Error; err != nil {
				return err
			}
		}
		turn.Status = domain.TurnAwaiting
		turn.Messages = messages
		return tx.Select("status", "messages").Updates(turn).Error
	})
}

// DecideApproval records the user's answer. When it was the turn's last
// pending approval the turn is queued to resume, and ready reports that.
func (s *Store) DecideApproval(ctx context.Context, chatID, approvalID string, allow bool, reason string) (turnID string, ready bool, err error) {
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var a domain.ToolApproval
		if err := tx.First(&a, "id = ? AND chat_id = ?", approvalID, chatID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrApprovalNotPending
			}
			return err
		}
		if a.Status != domain.ApprovalPending {
			return ErrApprovalNotPending
		}
		turnID = a.TurnID
		if err := decide(tx, tx.Where("id = ?", approvalID), allow, reason); err != nil {
			return err
		}
		ready, err = queueIfDecided(tx, turnID)
		return err
	})
	return turnID, ready, err
}

// ContinueAwaiting hands a new user message to the chat's turn awaiting
// approvals, if any: its pending calls are denied with the message as the
// reason, and the turn resumes with the message claimed by it.
func (s *Store) ContinueAwaiting(ctx context.Context, chatID, messageID, text string) (bool, error) {
	continued := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var turn domain.Turn
		err := tx.Where("chat_id = ? AND status = ?", chatID, domain.TurnAwaiting).First(&turn).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := tx.Model(&domain.UserMessage{}).Where("id = ?", messageID).Update("turn_id", turn.ID).Error; err != nil {
			return err
		}
		pending := tx.Where("turn_id = ? AND status = ?", turn.ID, domain.ApprovalPending)
		if err := decide(tx, pending, false, "the user replied instead: "+text); err != nil {
			return err
		}
		continued, err = queueIfDecided(tx, turn.ID)
		return err
	})
	return continued, err
}

func decide(tx *gorm.DB, approvals *gorm.DB, allow bool, reason string) error {
	status := domain.ApprovalDenied
	if allow {
		status = domain.ApprovalAllowed
	}
	return approvals.Model(&domain.ToolApproval{}).Updates(map[string]any{
		"status":     status,
		"decided_by": "user",
		"reason":     reason,
		"decided_at": time.Now().UTC(),
	}).Error
}

func queueIfDecided(tx *gorm.DB, turnID string) (bool, error) {
	var pending int64
	if err := tx.Model(&domain.ToolApproval{}).Where("turn_id = ? AND status = ?", turnID, domain.ApprovalPending).Count(&pending).Error; err != nil {
		return false, err
	}
	if pending > 0 {
		return false, nil
	}
	res := tx.Model(&domain.Turn{}).Where("id = ? AND status = ?", turnID, domain.TurnAwaiting).Update("status", domain.TurnPending)
	return res.RowsAffected > 0, res.Error
}

// ResumeDecisions returns the answers a paused turn resumes with, by Eino
// interrupt ID, and marks them used.
func (s *Store) ResumeDecisions(ctx context.Context, turnID string) (map[string]domain.Decision, error) {
	out := map[string]domain.Decision{}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var approvals []domain.ToolApproval
		if err := tx.Where("turn_id = ? AND interrupt_id <> '' AND status <> ?", turnID, domain.ApprovalPending).
			Find(&approvals).Error; err != nil {
			return err
		}
		for _, a := range approvals {
			out[a.InterruptID] = domain.Decision{Allow: a.Status == domain.ApprovalAllowed, Reason: a.Reason}
		}
		return tx.Model(&domain.ToolApproval{}).Where("turn_id = ? AND interrupt_id <> ''", turnID).
			Update("interrupt_id", "").Error
	})
	return out, err
}

func (s *Store) TurnApprovals(ctx context.Context, turnID string) ([]domain.ToolApproval, error) {
	var approvals []domain.ToolApproval
	err := s.db.WithContext(ctx).Where("turn_id = ?", turnID).Order("created_at, id").Find(&approvals).Error
	return approvals, err
}

// PendingApprovals returns the chat's approvals waiting for the user.
func (s *Store) PendingApprovals(ctx context.Context, chatID string) ([]domain.ToolApproval, error) {
	var approvals []domain.ToolApproval
	err := s.db.WithContext(ctx).Where("chat_id = ? AND status = ?", chatID, domain.ApprovalPending).
		Order("created_at, id").Find(&approvals).Error
	return approvals, err
}

func (s *Store) AddRule(ctx context.Context, rule domain.ToolRule) error {
	rule.CreatedAt = time.Now().UTC()
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&rule).Error
}

func (s *Store) ChatRules(ctx context.Context, chatID string) ([]domain.ToolRule, error) {
	var rules []domain.ToolRule
	err := s.db.WithContext(ctx).Where("chat_id = ?", chatID).Order("created_at").Find(&rules).Error
	return rules, err
}

func (s *Store) DeleteRule(ctx context.Context, chatID, tool, arguments string) error {
	return s.db.WithContext(ctx).Where("chat_id = ? AND tool = ? AND arguments = ?", chatID, tool, arguments).
		Delete(&domain.ToolRule{}).Error
}

// Checkpoints stores Eino checkpoints of paused turns, keyed by turn ID.
type Checkpoints struct {
	store *Store
}

func (s *Store) Checkpoints() *Checkpoints {
	return &Checkpoints{store: s}
}

func (c *Checkpoints) Set(ctx context.Context, key string, value []byte) error {
	cp := domain.TurnCheckpoint{TurnID: key, Data: value, UpdatedAt: time.Now().UTC()}
	return c.store.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "turn_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"data", "updated_at"}),
	}).Create(&cp).Error
}

func (c *Checkpoints) Get(ctx context.Context, key string) ([]byte, bool, error) {
	var cp domain.TurnCheckpoint
	err := c.store.db.WithContext(ctx).First(&cp, "turn_id = ?", key).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	return cp.Data, err == nil, err
}

func (c *Checkpoints) Delete(ctx context.Context, key string) error {
	return c.store.db.WithContext(ctx).Delete(&domain.TurnCheckpoint{}, "turn_id = ?", key).Error
}

func (c *Checkpoints) Has(ctx context.Context, key string) (bool, error) {
	var n int64
	err := c.store.db.WithContext(ctx).Model(&domain.TurnCheckpoint{}).Where("turn_id = ?", key).Count(&n).Error
	return n > 0, err
}

func (s *Store) GetApproval(ctx context.Context, chatID, approvalID string) (domain.ToolApproval, error) {
	var a domain.ToolApproval
	err := s.db.WithContext(ctx).First(&a, "id = ? AND chat_id = ?", approvalID, chatID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return a, ErrApprovalNotPending
	}
	return a, err
}

var (
	ErrInvalidName = errors.New("name must be between 1 and 64 characters")
	ErrNameTaken   = errors.New("that name is taken")
	ErrNoSession   = errors.New("not signed in")
	ErrEmailTaken  = errors.New("that email is linked to another user")
)

// CreateUser creates a user and their chat. Names are unique regardless of
// case. Each user has one chat for now.
func (s *Store) CreateUser(ctx context.Context, name, passwordHash string) (domain.User, domain.Chat, error) {
	return s.createUser(ctx, domain.User{Name: name, PasswordHash: passwordHash})
}

// CreateLinkedUser creates a user and their chat, with a verified email
// linked to the user.
func (s *Store) CreateLinkedUser(ctx context.Context, name, email, passwordHash string) (domain.User, domain.Chat, error) {
	return s.createUser(ctx, domain.User{Name: name, Email: email, PasswordHash: passwordHash})
}

func (s *Store) createUser(ctx context.Context, user domain.User) (domain.User, domain.Chat, error) {
	user.Name = strings.TrimSpace(user.Name)
	if user.Name == "" || utf8.RuneCountInString(user.Name) > 64 {
		return domain.User{}, domain.Chat{}, ErrInvalidName
	}
	user.ID = id.New(domain.UserIDName)
	var chat domain.Chat
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var taken int64
		if err := tx.Model(&domain.User{}).Where("LOWER(name) = LOWER(?)", user.Name).Count(&taken).Error; err != nil {
			return err
		}
		if taken > 0 {
			return ErrNameTaken
		}
		if err := tx.Create(&user).Error; err != nil {
			if emailTaken(err) {
				return ErrEmailTaken
			}
			return err
		}
		chat = domain.Chat{ID: id.New(domain.ChatIDName), UserID: user.ID}
		return tx.Create(&chat).Error
	})
	return user, chat, err
}

// UserByName finds a user by name, regardless of case.
func (s *Store) UserByName(ctx context.Context, name string) (domain.User, error) {
	var user domain.User
	err := s.db.WithContext(ctx).Where("LOWER(name) = LOWER(?)", strings.TrimSpace(name)).First(&user).Error
	return user, err
}

// UserByEmail finds the user an email is linked to. Users without a link
// have an empty email, which matches none.
func (s *Store) UserByEmail(ctx context.Context, email string) (domain.User, error) {
	var user domain.User
	if email == "" {
		return user, gorm.ErrRecordNotFound
	}
	err := s.db.WithContext(ctx).Where("email = ?", email).First(&user).Error
	return user, err
}

// LinkEmail links an email to a user who has none yet. A user's link is
// never replaced.
func (s *Store) LinkEmail(ctx context.Context, userID, email string) error {
	err := s.db.WithContext(ctx).Model(&domain.User{}).
		Where("id = ? AND email = ''", userID).Update("email", email).Error
	if emailTaken(err) {
		return ErrEmailTaken
	}
	return err
}

func emailTaken(err error) bool {
	return isUniqueViolation(err) && strings.Contains(err.Error(), "users.email")
}

// UserChat is the user's chat.
func (s *Store) UserChat(ctx context.Context, userID string) (domain.Chat, error) {
	var chat domain.Chat
	err := s.db.WithContext(ctx).Where("user_id = ?", userID).Order("created_at, id").First(&chat).Error
	return chat, err
}

func (s *Store) CountUsers(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&domain.User{}).Count(&n).Error
	return n, err
}

// CreateSession signs a browser in as the user until expires.
func (s *Store) CreateSession(ctx context.Context, userID, tokenHash string, expires time.Time) error {
	return s.db.WithContext(ctx).Create(&domain.Session{ID: tokenHash, UserID: userID, ExpiresAt: expires.UTC()}).Error
}

// SessionUser is the user an unexpired session belongs to.
func (s *Store) SessionUser(ctx context.Context, tokenHash string, now time.Time) (domain.User, error) {
	var sess domain.Session
	err := s.db.WithContext(ctx).Preload("User").
		Where("id = ? AND expires_at > ?", tokenHash, now.UTC()).First(&sess).Error
	if isNotFound(err) {
		return domain.User{}, ErrNoSession
	}
	return sess.User, err
}

// DeleteSession signs a browser out, and drops expired sessions.
func (s *Store) DeleteSession(ctx context.Context, tokenHash string, now time.Time) error {
	return s.db.WithContext(ctx).Where("id = ? OR expires_at <= ?", tokenHash, now.UTC()).Delete(&domain.Session{}).Error
}

func (s *Store) GetUser(ctx context.Context, id string) (domain.User, error) {
	var u domain.User
	err := s.db.WithContext(ctx).First(&u, "id = ?", id).Error
	return u, err
}
