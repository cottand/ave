package config

import (
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/viper"
)

type Config struct {
	Listen   Listen   `mapstructure:"listen"`
	Database Database `mapstructure:"database"`
	Agent    Agent    `mapstructure:"agent"`
}

type Listen struct {
	Host string `mapstructure:"host"`
	Port int    `mapstructure:"port"`
}

func (l Listen) Addr() string {
	return net.JoinHostPort(l.Host, strconv.Itoa(l.Port))
}

type Database struct {
	// Path is the SQLite database file, created on startup if missing.
	Path string `mapstructure:"path"`
}

func (d Database) DSN() string {
	return "file:" + d.Path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
}

type Agent struct {
	// Kind selects the adapter: "claude", "claude-cli" or "fake".
	Kind         string        `mapstructure:"kind"`
	SystemPrompt string        `mapstructure:"system_prompt"`
	Timeout      time.Duration `mapstructure:"timeout"`
	Claude       Claude        `mapstructure:"claude"`
	ClaudeCLI    ClaudeCLI     `mapstructure:"claude_cli"`
}

type Claude struct {
	Model     string `mapstructure:"model"`
	MaxTokens int    `mapstructure:"max_tokens"`
	// APIKey falls back to ANTHROPIC_API_KEY when empty.
	APIKey string `mapstructure:"api_key"`
}

// ClaudeCLI runs the Claude Code CLI on a Claude subscription.
type ClaudeCLI struct {
	Command string `mapstructure:"command"`
	Model   string `mapstructure:"model"`
	// OAuthToken is a `claude setup-token` token. When empty, the CLI uses its
	// own login (`claude auth login`).
	OAuthToken string `mapstructure:"oauth_token"`
}

const defaultSystemPrompt = "You are ave, a helpful assistant in a chat app. Answer concisely and use web search when " +
	`the question needs current or external information.`

// New returns a viper instance with defaults set, reading overrides from
// AVE_-prefixed environment variables (e.g. AVE_DATABASE_PATH).
func New() *viper.Viper {
	v := viper.New()

	v.SetDefault("listen.host", "127.0.0.1")
	v.SetDefault("listen.port", 5955)

	v.SetDefault("database.path", "ave.db")

	v.SetDefault("agent.kind", "claude")
	v.SetDefault("agent.system_prompt", defaultSystemPrompt)
	v.SetDefault("agent.timeout", 5*time.Minute)
	v.SetDefault("agent.claude.model", "claude-sonnet-5-6")
	v.SetDefault("agent.claude.max_tokens", 8192)
	v.SetDefault("agent.claude.api_key", "")
	v.SetDefault("agent.claude_cli.command", "claude")
	v.SetDefault("agent.claude_cli.model", "sonnet")
	v.SetDefault("agent.claude_cli.oauth_token", "")

	v.SetEnvPrefix("ave")

	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	return v
}

func Load(v *viper.Viper) (Config, error) {
	var c Config
	err := v.Unmarshal(&c)
	return c, err
}
