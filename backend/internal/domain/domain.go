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
}

type BotMessage struct {
	ID        string    `gorm:"primaryKey;size:64"`
	Timestamp time.Time `gorm:"not null;index:idx_bot_messages_chat_ts,priority:2"`
	Text      string    `gorm:"type:text;not null"`
	ChatID    string    `gorm:"size:64;not null;index:idx_bot_messages_chat_ts,priority:1"`
	Chat      Chat
	BotID     string `gorm:"size:64;not null"`
	Bot       Bot
}

func (m *Chat) BeforeCreate(*gorm.DB) error        { setID(&m.ID, ChatIDName); return nil }
func (m *Bot) BeforeCreate(*gorm.DB) error         { setID(&m.ID, BotIDName); return nil }
func (m *User) BeforeCreate(*gorm.DB) error        { setID(&m.ID, UserIDName); return nil }
func (m *UserMessage) BeforeCreate(*gorm.DB) error { setID(&m.ID, UserMessageIDName); return nil }
func (m *BotMessage) BeforeCreate(*gorm.DB) error  { setID(&m.ID, BotMessageIDName); return nil }

func setID(field *string, name string) {
	if *field == "" {
		*field = id.New(name)
	}
}
