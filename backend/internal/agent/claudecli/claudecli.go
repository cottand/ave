// Package claudecli implements agent.Agent by running the official Claude Code
// CLI (`claude -p`), which authenticates with the user's Claude subscription
// (`claude auth login` or a `claude setup-token` token).
package claudecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/config"
)

// apiCredentialEnv is removed from the CLI's environment so turns always run on
// the subscription rather than silently falling back to API billing.
var apiCredentialEnv = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_FOUNDRY_API_KEY"}

type Agent struct {
	command    string
	model      string
	oauthToken string
}

func New(cfg config.ClaudeCLI) *Agent {
	return &Agent{command: cfg.Command, model: cfg.Model, oauthToken: cfg.OAuthToken}
}

func (a *Agent) Info() agent.Info {
	return agent.Info{Kind: "claude-cli", Model: a.model, BotName: "Claude"}
}

type result struct {
	Type           string `json:"type"`
	Subtype        string `json:"subtype"`
	IsError        bool   `json:"is_error"`
	Result         string `json:"result"`
	APIErrorStatus *int   `json:"api_error_status"`
	Usage          struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		ServerToolUse            struct {
			WebSearchRequests int `json:"web_search_requests"`
		} `json:"server_tool_use"`
	} `json:"usage"`
}

func (a *Agent) Reply(ctx context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
	// An empty working directory keeps project files and CLAUDE.md out of reach.
	dir, err := os.MkdirTemp("", "ave-claude-cli-")
	if err != nil {
		return agent.Result{}, err
	}
	defer os.RemoveAll(dir)

	args := []string{
		"-p",
		"--output-format", "json",
		"--model", a.model,
		"--tools", "WebSearch",
		"--allowedTools", "WebSearch",
		"--setting-sources", "",
		"--strict-mcp-config",
		"--no-session-persistence",
		"--disable-slash-commands",
		"--system-prompt", systemPrompt(req),
	}
	cmd := exec.CommandContext(ctx, a.command, args...)
	cmd.Dir = dir
	cmd.Env = a.env()
	cmd.Stdin = strings.NewReader(prompt(req.Messages))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	if ctx.Err() != nil {
		return agent.Result{}, ctx.Err()
	}

	var res result
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		if runErr != nil {
			return agent.Result{}, fmt.Errorf("claude CLI: %w: %s", runErr, lastLine(stderr.String()))
		}
		return agent.Result{}, fmt.Errorf("claude CLI: unexpected output: %w", err)
	}
	if res.IsError || res.Subtype != "success" {
		msg := strings.TrimSpace(res.Result)
		if msg == "" {
			msg = res.Subtype
		}
		if res.APIErrorStatus != nil {
			msg = fmt.Sprintf("%d %s", *res.APIErrorStatus, msg)
		}
		return agent.Result{}, errors.New("claude CLI: " + msg)
	}

	return agent.Result{
		Text: strings.TrimSpace(res.Result),
		Raw:  json.RawMessage(bytes.TrimSpace(stdout.Bytes())),
		Usage: agent.Usage{
			InputTokens:      res.Usage.InputTokens,
			OutputTokens:     res.Usage.OutputTokens,
			CacheReadTokens:  res.Usage.CacheReadInputTokens,
			CacheWriteTokens: res.Usage.CacheCreationInputTokens,
			WebSearches:      res.Usage.ServerToolUse.WebSearchRequests,
		},
	}, nil
}

func (a *Agent) env() []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(apiCredentialEnv, name) {
			env = append(env, kv)
		}
	}
	if a.oauthToken != "" {
		env = append(env, "CLAUDE_CODE_OAUTH_TOKEN="+a.oauthToken)
	}
	return env
}

func systemPrompt(req agent.Request) string {
	date := "Current date: " + time.Now().UTC().Format("Monday, 2 January 2006") + "."
	parts := []string{}
	if req.System != "" {
		parts = append(parts, req.System)
	}
	if len(req.Messages) > 1 {
		parts = append(parts, "The prompt is the chat so far, as <user> and <assistant> turns. "+
			"Reply to the last <user> turn with the assistant's next message only, without tags.")
	}
	return strings.Join(append(parts, date), "\n\n")
}

// prompt renders the transcript as a single CLI prompt, since `claude -p`
// takes one input rather than a message history.
func prompt(msgs []agent.Message) string {
	if len(msgs) == 1 {
		return msgs[0].Text
	}
	var b strings.Builder
	for _, m := range msgs {
		fmt.Fprintf(&b, "<%s>\n%s\n</%s>\n\n", m.Role, m.Text, m.Role)
	}
	return b.String()
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}
