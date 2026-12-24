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
	// Model and Effort are what the user picked when sending.
	Model  string `gorm:"size:255;not null;default:''"`
	Effort string `gorm:"size:32;not null;default:''"`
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
	Steps     []Step     `gorm:"type:text;serializer:json"`
}

// Step is a tool call the bot made while writing a message.
type Step struct {
	Tool  string `json:"tool"`
	Label string `json:"label"`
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
	// Messages is the JSON array of Eino messages the turn added to the
	// conversation (tool calls, tool results, final answer), replayed to the
	// model in later turns.
	Messages string `gorm:"type:text"`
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

// ChatSetting is one setting of a chat, such as the selected model. Keys are
// dotted paths, e.g. "model.selected" or "models.claude-cli.effort.selected".
type ChatSetting struct {
	ChatID    string `gorm:"primaryKey;size:64"`
	Chat      Chat
	Key       string `gorm:"column:setting_key;primaryKey;size:255"`
	Value     string `gorm:"column:setting_value;type:text;not null"`
	UpdatedAt time.Time
}

func (ChatSetting) TableName() string { return "chat_setting" }
