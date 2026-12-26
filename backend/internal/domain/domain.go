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
	ApprovalIDName    = "approval"
	WakeupIDName      = "wakeup"
	MemoryIDName      = "memory"
	FileIDName        = "file"
	SummaryIDName     = "summary"
	SecretIDName      = "secret"
	MCPServerIDName   = "mcp"
)

type TurnStatus string

const (
	TurnPending    TurnStatus = "pending"
	TurnRunning    TurnStatus = "running"
	TurnSucceeded  TurnStatus = "succeeded"
	TurnFailed     TurnStatus = "failed"
	TurnSuperseded TurnStatus = "superseded"
	// TurnAwaiting is a turn paused until the user answers its approvals.
	TurnAwaiting TurnStatus = "awaiting"
)

type Chat struct {
	ID string `gorm:"primaryKey;size:64"`
	// UserID owns the chat: they author its user messages.
	UserID    string `gorm:"size:64;not null;default:'';index"`
	CreatedAt time.Time
}

type Bot struct {
	ID   string `gorm:"primaryKey;size:64"`
	Name string `gorm:"size:255;not null"`
}

type User struct {
	ID   string `gorm:"primaryKey;size:64"`
	Name string `gorm:"size:255;not null;uniqueIndex"`
	// PasswordHash is an auth.HashPassword hash; empty matches no password.
	PasswordHash string `gorm:"size:255;not null;default:''"`
}

// Session is a signed-in browser. Its ID is the hash of the token in the
// browser's cookie.
type Session struct {
	ID        string `gorm:"primaryKey;size:64"`
	UserID    string `gorm:"size:64;not null;index"`
	User      User
	CreatedAt time.Time
	ExpiresAt time.Time `gorm:"not null;index"`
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
	// Kind, Model and Effort are what the user picked when sending.
	Kind   string `gorm:"size:64;not null;default:''"`
	Model  string `gorm:"size:255;not null;default:''"`
	Effort string `gorm:"size:32;not null;default:''"`
	// WakeupID is the wakeup that posted the message, nil when the user wrote it.
	WakeupID *string `gorm:"size:64;index"`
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
	// Todo is the plan the agent kept while writing the message.
	Todo []TodoItem `gorm:"type:text;serializer:json"`
}

type TodoStatus string

const (
	TodoPending    TodoStatus = "pending"
	TodoInProgress TodoStatus = "in_progress"
	TodoDone       TodoStatus = "done"
)

// TodoItem is one step of the agent's plan for a turn.
type TodoItem struct {
	Text   string     `json:"text"`
	Status TodoStatus `json:"status"`
}

// Step is a tool call the bot made while writing a message.
type Step struct {
	// CallID identifies the tool call within its turn.
	CallID string `json:"callId,omitempty"`
	Tool   string `json:"tool"`
	Label  string `json:"label"`
	// Approval is who allowed the call (mode, rule, classifier, user), or
	// "denied"; ApprovalReason says why.
	Approval       string `json:"approval,omitempty"`
	ApprovalReason string `json:"approvalReason,omitempty"`
}

// Choice is the agent kind, model and effort a message asked for. Empty fields
// mean the defaults.
type Choice struct {
	Kind   string
	Model  string
	Effort string
}

// Decision is the user's answer to a pending approval.
type Decision struct {
	Allow  bool
	Reason string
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
	// LiveSteps are the tool calls made so far, shown while the turn runs.
	LiveSteps []Step `gorm:"type:text;serializer:json"`
	// Todo is the agent's current plan, shown while the turn runs.
	Todo []TodoItem `gorm:"type:text;serializer:json"`
	// ContextTokens is the prompt size of the turn's last model call, which
	// decides when the chat is summarised.
	ContextTokens int `gorm:"not null;default:0"`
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

type ApprovalStatus string

const (
	ApprovalPending ApprovalStatus = "pending"
	ApprovalAllowed ApprovalStatus = "allowed"
	ApprovalDenied  ApprovalStatus = "denied"
)

// ToolApproval is a decision about one tool call: made automatically (by the
// mode, a rule, a pattern or the classifier) or by the user.
type ToolApproval struct {
	ID     string `gorm:"primaryKey;size:64"`
	ChatID string `gorm:"size:64;not null;index"`
	Chat   Chat
	TurnID string `gorm:"size:64;not null;index"`
	CallID string `gorm:"size:255;not null"`
	// InterruptID is Eino's id for the paused call, used to resume it.
	InterruptID string         `gorm:"size:512;not null;default:''"`
	Tool        string         `gorm:"size:64;not null"`
	Arguments   string         `gorm:"type:text;not null"`
	Status      ApprovalStatus `gorm:"size:16;not null;index"`
	// DecidedBy is user, mode, rule, pattern or classifier.
	DecidedBy string `gorm:"size:16;not null;default:''"`
	Reason    string `gorm:"type:text;not null;default:''"`
	CreatedAt time.Time
	DecidedAt *time.Time
}

// ToolRule always allows a tool in a chat: every call, or only calls with
// exactly these (normalized) arguments.
type ToolRule struct {
	ChatID    string `gorm:"primaryKey;size:64"`
	Chat      Chat
	Tool      string `gorm:"primaryKey;size:64"`
	Arguments string `gorm:"primaryKey;type:text"`
	CreatedAt time.Time
}

// TurnCheckpoint is Eino's saved state of a turn paused for approvals.
type TurnCheckpoint struct {
	TurnID    string `gorm:"primaryKey;size:64"`
	Data      []byte `gorm:"not null"`
	UpdatedAt time.Time
}

func (m *ToolApproval) BeforeCreate(*gorm.DB) error { setID(&m.ID, ApprovalIDName); return nil }

type WakeupMode string

const (
	// WakeupPeriodic fires at every match of its cron.
	WakeupPeriodic WakeupMode = "periodic"
	// WakeupPeriodicDisabled used to fire periodically and has been stopped.
	WakeupPeriodicDisabled WakeupMode = "periodic_disabled"
	// WakeupOneOffPending fires at the next match of its cron, then completes.
	WakeupOneOffPending   WakeupMode = "one_off_pending"
	WakeupOneOffCompleted WakeupMode = "one_off_completed"
	// WakeupOneOffCancelled was stopped before it fired.
	WakeupOneOffCancelled WakeupMode = "one_off_cancelled"
)

// Active is whether the wakeup will still fire.
func (m WakeupMode) Active() bool {
	return m == WakeupPeriodic || m == WakeupOneOffPending
}

// ChatWakeup makes the agent wake itself up in a chat: at its cron, Prompt is
// posted to the chat as a message and the agent answers it. Rows are kept
// after they stop firing.
type ChatWakeup struct {
	ID     string `gorm:"primaryKey;size:64"`
	ChatID string `gorm:"size:64;not null;index"`
	Chat   Chat
	// Cron is a 5-field cron or a descriptor such as @daily, in Timezone.
	Cron string `gorm:"size:255;not null"`
	// Timezone is the IANA zone the cron is in, e.g. Europe/Madrid.
	Timezone string     `gorm:"size:64;not null;default:'UTC'"`
	Mode     WakeupMode `gorm:"size:32;not null"`
	Prompt   string     `gorm:"type:text;not null"`
	// NextRunAt is when it fires next; nil once it no longer fires.
	NextRunAt *time.Time `gorm:"index"`
	LastRunAt *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (m *ChatWakeup) BeforeCreate(*gorm.DB) error { setID(&m.ID, WakeupIDName); return nil }

type MemoryKind string

const (
	// MemoryFact is short, and always in the agent's system prompt.
	MemoryFact MemoryKind = "fact"
	// MemorySkill is a longer how-to; only its title is in the system prompt,
	// and the agent reads it when needed.
	MemorySkill MemoryKind = "skill"
)

// UserMemory is something the agent remembers about a user, across chats.
type UserMemory struct {
	ID     string `gorm:"primaryKey;size:64"`
	UserID string `gorm:"size:64;not null;index"`
	User   User
	Kind   MemoryKind `gorm:"size:16;not null"`
	// Title names a skill; facts may leave it empty.
	Title     string `gorm:"size:255;not null;default:''"`
	Content   string `gorm:"type:text;not null"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ChatFile is a file the agent shared with the user in a chat, copied from
// its machine.
type ChatFile struct {
	ID     string `gorm:"primaryKey;size:64"`
	ChatID string `gorm:"size:64;not null;index"`
	Chat   Chat
	// TurnID and CallID are the tool call that shared it.
	TurnID    string `gorm:"size:64;not null;index:idx_chat_files_call,priority:1"`
	CallID    string `gorm:"size:255;not null;index:idx_chat_files_call,priority:2"`
	Name      string `gorm:"size:255;not null"`
	MIMEType  string `gorm:"size:255;not null"`
	Size      int64  `gorm:"not null"`
	Data      []byte `gorm:"not null"`
	CreatedAt time.Time
}

// ChatSummary stands in for a chat's history up to a turn when the history
// is replayed to the model. The messages it covers stay in the database.
type ChatSummary struct {
	ID     string `gorm:"primaryKey;size:64"`
	ChatID string `gorm:"size:64;not null;index"`
	Chat   Chat
	Text   string `gorm:"type:text;not null"`
	// ThroughTurnID is the last turn it covers, and ThroughAt the time of that
	// turn's last message: later messages are replayed as they are.
	ThroughTurnID string    `gorm:"size:64;not null"`
	ThroughAt     time.Time `gorm:"not null"`
	// TokensBefore is the context size that triggered it.
	TokensBefore int `gorm:"not null"`
	CreatedAt    time.Time
}

func (m *ChatSummary) BeforeCreate(*gorm.DB) error { setID(&m.ID, SummaryIDName); return nil }

// PushSubscription is a device a user gets push notifications on, as its
// browser's push service knows it.
type PushSubscription struct {
	Endpoint string `gorm:"primaryKey;type:text"`
	UserID   string `gorm:"size:64;not null;index"`
	User     User
	// SessionID is the sign-in it belongs to, and ends with.
	SessionID string `gorm:"size:64;not null;default:'';index"`
	// P256dh and Auth encrypt notifications so only the device can read them.
	P256dh    string `gorm:"column:p256dh;size:128;not null"`
	Auth      string `gorm:"size:64;not null"`
	CreatedAt time.Time
}

// PushKeys is the single row with the server's VAPID key pair, base64url
// encoded. Devices subscribe to the public key, so replacing the pair
// invalidates every subscription.
type PushKeys struct {
	ID      uint   `gorm:"primaryKey"`
	Public  string `gorm:"size:128;not null"`
	Private string `gorm:"size:64;not null"`
}

// ChatSecret is a credential the user stored for a chat's connectors. The
// agent never sees its value.
type ChatSecret struct {
	ID     string `gorm:"primaryKey;size:64"`
	ChatID string `gorm:"size:64;not null;uniqueIndex:idx_chat_secrets_name,priority:1"`
	Chat   Chat
	Name   string `gorm:"size:255;not null;uniqueIndex:idx_chat_secrets_name,priority:2"`
	// Value is stored in plain text for now.
	Value     string `gorm:"type:text;not null"`
	CreatedAt time.Time
}

type MCPTransport string

const (
	MCPStreamableHTTP MCPTransport = "streamable_http"
	MCPSSE            MCPTransport = "sse"
)

// ChatMCPServer is a remote MCP server whose tools the agent gets in a chat.
type ChatMCPServer struct {
	ID     string `gorm:"primaryKey;size:64"`
	ChatID string `gorm:"size:64;not null;uniqueIndex:idx_chat_mcp_servers_name,priority:1"`
	Chat   Chat
	// Name prefixes its tools, as <name>__<tool>.
	Name      string       `gorm:"size:16;not null;uniqueIndex:idx_chat_mcp_servers_name,priority:2"`
	URL       string       `gorm:"type:text;not null"`
	Transport MCPTransport `gorm:"size:32;not null"`
	// Headers are sent as they are; credentials go in the secret instead.
	Headers map[string]string `gorm:"type:text;serializer:json"`
	// AuthHeader carries the secret, as AuthPrefix followed by its value.
	AuthHeader string  `gorm:"size:255;not null;default:'Authorization'"`
	AuthPrefix string  `gorm:"size:255;not null;default:''"`
	SecretID   *string `gorm:"size:64;index"`
	// OAuth signs in to the server with OAuth (its state is a ChatMCPOAuth)
	// instead of sending the secret in AuthHeader. OAuthClientID is a client
	// the user registered with the server, with its client secret in SecretID;
	// empty registers one dynamically. OAuthScopes are space-separated.
	OAuth         bool   `gorm:"column:oauth;not null;default:false"`
	OAuthClientID string `gorm:"column:oauth_client_id;size:255;not null;default:''"`
	OAuthScopes   string `gorm:"column:oauth_scopes;size:1024;not null;default:''"`
	// OAuthMetadataURL is the authorization server's metadata, for servers
	// whose authorization server can't be discovered from their origin.
	// OAuthAuthParams is a query string added to the authorization URL, e.g.
	// access_type=offline for Google to give a refresh token.
	OAuthMetadataURL string `gorm:"column:oauth_metadata_url;type:text;not null;default:''"`
	OAuthAuthParams  string `gorm:"column:oauth_auth_params;type:text;not null;default:''"`
	Enabled          bool   `gorm:"not null;default:true"`
	// AllowedTools limits which of its tools the agent gets; empty is all.
	AllowedTools []string `gorm:"type:text;serializer:json"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ChatMCPOAuth is an OAuth MCP server's sign-in: the client ave uses, the
// user's tokens, and a sign-in in progress. Like secrets, it is stored in
// plain text for now and never returned by the API.
type ChatMCPOAuth struct {
	MCPServerID string `gorm:"primaryKey;size:64"`
	ChatID      string `gorm:"size:64;not null;index"`
	// ClientID and ClientSecret are the client ave signs in with, registered
	// for RedirectURI.
	ClientID     string `gorm:"size:255;not null;default:''"`
	ClientSecret string `gorm:"type:text;not null;default:''"`
	RedirectURI  string `gorm:"type:text;not null;default:''"`

	AccessToken  string `gorm:"type:text;not null;default:''"`
	TokenType    string `gorm:"size:32;not null;default:''"`
	RefreshToken string `gorm:"type:text;not null;default:''"`
	Scope        string `gorm:"type:text;not null;default:''"`
	ExpiresAt    *time.Time

	// State and CodeVerifier belong to a sign-in in progress, which the
	// callback must complete before StateExpiresAt.
	State          string `gorm:"size:128;not null;default:'';index"`
	CodeVerifier   string `gorm:"size:255;not null;default:''"`
	StateExpiresAt *time.Time
	UpdatedAt      time.Time
}

func (ChatMCPOAuth) TableName() string { return "chat_mcp_oauth" }

// SignedIn is whether the user has completed a sign-in.
func (o ChatMCPOAuth) SignedIn() bool {
	return o.AccessToken != "" || o.RefreshToken != ""
}

func (m *ChatSecret) BeforeCreate(*gorm.DB) error    { setID(&m.ID, SecretIDName); return nil }
func (m *ChatMCPServer) BeforeCreate(*gorm.DB) error { setID(&m.ID, MCPServerIDName); return nil }
func (m *UserMemory) BeforeCreate(*gorm.DB) error    { setID(&m.ID, MemoryIDName); return nil }
func (m *ChatFile) BeforeCreate(*gorm.DB) error      { setID(&m.ID, FileIDName); return nil }
