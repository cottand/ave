package domain

import (
	"time"

	"github.com/cottand/ave/internal/id"
	"gorm.io/gorm"
)

const (
	ChatIDName        = "chat"
	BotIDName         = "bot"
	UserIDName        = "user"
	UserMessageIDName = "usermsg"
	BotMessageIDName  = "botmsg"
	TurnIDName        = "turn"
)

type TurnStatus string

const (
	TurnPending    TurnStatus = "pending"
	TurnRunning    TurnStatus = "running"
	TurnSucceeded  TurnStatus = "succeeded"
	TurnFailed     TurnStatus = "failed"
	TurnSuperseded TurnStatus = "superseded"
)

type Chat struct {
	ID        string `gorm:"primaryKey;size:64"`
	CreatedAt time.Time
}

type Bot struct {
	ID   string `gorm:"primaryKey;size:64"`
	Name string `gorm:"size:255;not null"`
}

type User struct {
	ID   string `gorm:"primaryKey;size:64"`
	Name string `gorm:"size:255;not null"`
}

type UserMessage struct {
	ID        string    `gorm:"primaryKey;size:64"`
	Timestamp time.Time `gorm:"not null;index:idx_user_messages_chat_ts,priority:2"`
	Text      string    `gorm:"type:text;not null"`
	ChatID    string    `gorm:"size:64;not null;index:idx_user_messages_chat_ts,priority:1"`
	Chat      Chat
	UserID    string `gorm:"size:64;not null"`
	User      User
	// TurnID is the turn answering this message, nil until a turn claims it.
	TurnID *string `gorm:"size:64;index"`
}

type BotMessage struct {
	ID        string    `gorm:"primaryKey;size:64"`
	Timestamp time.Time `gorm:"not null;index:idx_bot_messages_chat_ts,priority:2"`
	Text      string    `gorm:"type:text;not null"`
	ChatID    string    `gorm:"size:64;not null;index:idx_bot_messages_chat_ts,priority:1"`
	Chat      Chat
	BotID     string `gorm:"size:64;not null"`
	Bot       Bot
	TurnID    string     `gorm:"size:64;not null;index"`
	Citations []Citation `gorm:"type:text;serializer:json"`
}

type Citation struct {
	URL       string `json:"url"`
	Title     string `json:"title"`
	CitedText string `json:"citedText"`
}

// Turn is one run of the agent, answering the user messages it claimed.
type Turn struct {
	ID         string `gorm:"primaryKey;size:64"`
	ChatID     string `gorm:"size:64;not null;index:idx_turns_chat_status,priority:1"`
	Chat       Chat
	Status     TurnStatus `gorm:"size:16;not null;index:idx_turns_chat_status,priority:2"`
	Error      string     `gorm:"type:text"`
	Attempts   int        `gorm:"not null"`
	Agent      string     `gorm:"size:64;not null"`
	Model      string     `gorm:"size:255;not null"`
	CreatedAt  time.Time
	StartedAt  *time.Time
	FinishedAt *time.Time

	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
	WebSearches      int
	// Raw is the agent's unprocessed output, kept for faithful replay later.
	Raw string `gorm:"type:text"`
}

func (m *Chat) BeforeCreate(*gorm.DB) error        { setID(&m.ID, ChatIDName); return nil }
func (m *Bot) BeforeCreate(*gorm.DB) error         { setID(&m.ID, BotIDName); return nil }
func (m *User) BeforeCreate(*gorm.DB) error        { setID(&m.ID, UserIDName); return nil }
func (m *UserMessage) BeforeCreate(*gorm.DB) error { setID(&m.ID, UserMessageIDName); return nil }
func (m *BotMessage) BeforeCreate(*gorm.DB) error  { setID(&m.ID, BotMessageIDName); return nil }
func (m *Turn) BeforeCreate(*gorm.DB) error        { setID(&m.ID, TurnIDName); return nil }

func setID(field *string, name string) {
	if *field == "" {
		*field = id.New(name)
	}
}
