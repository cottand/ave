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
	Auth     Auth     `mapstructure:"auth"`
	Database Database `mapstructure:"database"`
	Agent    Agent    `mapstructure:"agent"`
	Tools    Tools    `mapstructure:"tools"`
	Sandbox  Sandbox  `mapstructure:"sandbox"`
}

type Listen struct {
	Host string `mapstructure:"host"`
	Port int    `mapstructure:"port"`
}

func (l Listen) Addr() string {
	return net.JoinHostPort(l.Host, strconv.Itoa(l.Port))
}

type Auth struct {
	// AllowSignup lets anyone sign up with a new name. Otherwise only the
	// first user can sign up.
	AllowSignup      bool             `mapstructure:"allow_signup"`
	CloudflareAccess CloudflareAccess `mapstructure:"cloudflare_access"`
}

// CloudflareAccess signs in requests that come through a Cloudflare Access
// application as the user with the token's email.
type CloudflareAccess struct {
	Enabled bool `mapstructure:"enabled"`
	// TeamDomain is the Zero Trust team's domain, e.g.
	// myteam.cloudflareaccess.com.
	TeamDomain string `mapstructure:"team_domain"`
	// Audience is the Access application's AUD tag.
	Audience string `mapstructure:"audience"`
}

type Database struct {
	// Path is the SQLite database file, created on startup if missing.
	Path string `mapstructure:"path"`
}

func (d Database) DSN() string {
	return "file:" + d.Path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
}

type Agent struct {
	// DefaultKind is the agent kind for chats that haven't picked a model. When
	// empty, the first available of claude-cli, claude and fake.
	DefaultKind  string        `mapstructure:"default_kind"`
	SystemPrompt string        `mapstructure:"system_prompt"`
	Timeout      time.Duration `mapstructure:"timeout"`
	// MaxIterations bounds the model calls in one turn's tool loop.
	MaxIterations int       `mapstructure:"max_iterations"`
	Claude        Claude    `mapstructure:"claude"`
	ClaudeCLI     ClaudeCLI `mapstructure:"claude_cli"`
	Fake          Fake      `mapstructure:"fake"`
	Summarize     Summarize `mapstructure:"summarize"`
}

// Summarize is when a chat's older history is summarised for the model.
type Summarize struct {
	// ThresholdTokens is the context size that triggers a summary before the
	// next turn; 0 never summarises.
	ThresholdTokens int `mapstructure:"threshold_tokens"`
}

// Fake is the echo agent, for development without credentials.
type Fake struct {
	Enabled bool `mapstructure:"enabled"`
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
	// Workdir is the CLI's working directory. It must be private and stable,
	// since the CLI sends it with every request and a change breaks caching.
	Workdir       string `mapstructure:"workdir"`
	MaxConcurrent int    `mapstructure:"max_concurrent"`
	UpstreamURL   string `mapstructure:"upstream_url"`
}

// Sandbox is the machine the agent runs commands on, one per chat.
type Sandbox struct {
	// Kind is "none" or "sprites".
	Kind    string  `mapstructure:"kind"`
	Sprites Sprites `mapstructure:"sprites"`
	Browser Browser `mapstructure:"browser"`
}

// Browser shapes how the agent's browser presents itself to sites.
type Browser struct {
	// Locale is the browser's language, e.g. en-US.
	Locale string `mapstructure:"locale"`
	// Timezone is an IANA zone, e.g. Europe/London; empty keeps the machine's
	// (UTC on Sprites). Matching where the traffic appears to come from looks
	// less automated.
	Timezone string `mapstructure:"timezone"`
}

type Sprites struct {
	// Token falls back to SPRITES_TOKEN when empty.
	Token string `mapstructure:"token"`
	// NamePrefix starts every Sprite's name, keeping deployments apart.
	NamePrefix  string        `mapstructure:"name_prefix"`
	MaxCPUs     int           `mapstructure:"max_cpus"`
	MaxRAMGb    float64       `mapstructure:"max_ram_gb"`
	IdleTimeout time.Duration `mapstructure:"idle_timeout"`
}

type Tools struct {
	WebSearch WebSearch `mapstructure:"web_search"`
	Approval  Approval  `mapstructure:"approval"`
}

type Approval struct {
	// ClassifierModel is the catalog model auto mode uses to judge calls.
	ClassifierModel string `mapstructure:"classifier_model"`
}

type WebSearch struct {
	MaxResults int `mapstructure:"max_results"`
}

const defaultSystemPrompt = "You are ave, a helpful assistant in a chat app. Answer concisely. Use the web_search " +
	"tool when the question needs current or external information, and cite the pages you rely on inline as markdown " +
	"links rather than in a list at the end: the app lists sources under your reply.\n\n" +
	"Your replies render as GitHub-flavoured Markdown: headings, lists, task lists, tables, code blocks with syntax " +
	"highlighting, footnotes, strikethrough and callouts such as > [!NOTE]. HTML shows as literal text, and neither " +
	"LaTeX math nor Mermaid diagrams are rendered (they show as code), so write formulas in plain text and lay out " +
	"diagrams as lists or tables."

// New returns a viper instance with defaults set, reading overrides from
// AVE_-prefixed environment variables (e.g. AVE_DATABASE_PATH).
func New() *viper.Viper {
	v := viper.New()

	v.SetDefault("listen.host", "127.0.0.1")
	v.SetDefault("listen.port", 5955)

	v.SetDefault("auth.allow_signup", false)
	v.SetDefault("auth.cloudflare_access.enabled", false)
	v.SetDefault("auth.cloudflare_access.team_domain", "")
	v.SetDefault("auth.cloudflare_access.audience", "")

	v.SetDefault("database.path", "ave.db")

	v.SetDefault("agent.default_kind", "")
	v.SetDefault("agent.fake.enabled", false)
	v.SetDefault("agent.system_prompt", defaultSystemPrompt)
	v.SetDefault("agent.timeout", 30*time.Minute)
	v.SetDefault("agent.summarize.threshold_tokens", 500000)
	v.SetDefault("agent.claude.model", "claude-sonnet-5-6")
	v.SetDefault("agent.claude.max_tokens", 8192)
	v.SetDefault("agent.claude.api_key", "")
	v.SetDefault("agent.claude_cli.command", "claude")
	v.SetDefault("agent.claude_cli.model", "claude-sonnet-5-6")
	v.SetDefault("agent.claude_cli.oauth_token", "")
	v.SetDefault("agent.claude_cli.workdir", "")
	v.SetDefault("agent.claude_cli.max_concurrent", 2)
	v.SetDefault("agent.claude_cli.upstream_url", "https://api.anthropic.com")
	v.SetDefault("agent.max_iterations", 40)

	v.SetDefault("tools.web_search.max_results", 5)
	v.SetDefault("tools.approval.classifier_model", "haiku-5-5")

	v.SetDefault("sandbox.kind", "none")
	v.SetDefault("sandbox.sprites.token", "")
	v.SetDefault("sandbox.sprites.name_prefix", "ave")
	v.SetDefault("sandbox.sprites.max_cpus", 2)
	v.SetDefault("sandbox.sprites.max_ram_gb", 4)
	v.SetDefault("sandbox.sprites.idle_timeout", time.Minute)
	v.SetDefault("sandbox.browser.locale", "en-US")
	v.SetDefault("sandbox.browser.timezone", "")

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
