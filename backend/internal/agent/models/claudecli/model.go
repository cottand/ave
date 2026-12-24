// Package claudecli is an Eino model backed by the official Claude Code CLI on
// a Claude subscription.
//
// Each Generate runs `claude -p` for exactly one model call, so Eino keeps
// control of the agent loop, tools and middleware:
//   - the conversation is replayed through stdin stream-json frames;
//   - ave's tools reach the request through CLAUDE_CODE_EXTRA_BODY, and an inert
//     MCP server lets the CLI accept the model's calls to them without running
//     them;
//   - a loopback relay set as ANTHROPIC_BASE_URL forwards the CLI's single API
//     request, refuses any other, and keeps the streamed response, which is
//     the reply returned to Eino.
package claudecli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/config"
)

// minVersion is the oldest CLI known to support history replay over stdin.
var minVersion = [3]int{2, 1, 280}

type Model struct {
	cfg        config.ClaudeCLI
	workdir    string
	executable string
	slots      chan struct{}
}

func New(ctx context.Context, cfg config.ClaudeCLI) (*Model, error) {
	for _, name := range refusedEnv {
		if os.Getenv(name) != "" {
			return nil, fmt.Errorf("%s routes the claude CLI around ave's relay; unset it", name)
		}
	}
	if err := checkVersion(ctx, cfg.Command); err != nil {
		return nil, err
	}
	workdir, err := prepareWorkdir(cfg.Workdir)
	if err != nil {
		return nil, err
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return &Model{cfg: cfg, workdir: workdir, executable: executable, slots: make(chan struct{}, max(cfg.MaxConcurrent, 1))}, nil
}

func (m *Model) Generate(ctx context.Context, input []*schema.AgenticMessage, opts ...model.Option) (*schema.AgenticMessage, error) {
	o := model.GetCommonOptions(&model.Options{}, opts...)
	system, frames, err := buildFrames(input)
	if err != nil {
		return nil, err
	}
	defs, err := toolDefs(o.Tools)
	if err != nil {
		return nil, err
	}
	in := stepInput{system: system, frames: frames, tools: defs, model: m.cfg.Model, effort: agent.GetModelOptions(opts...).Effort}
	if o.Model != nil && *o.Model != "" {
		in.model = *o.Model
	}
	if o.MaxTokens != nil {
		in.maxTokens = *o.MaxTokens
	}

	select {
	case m.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-m.slots }()
	return m.step(ctx, in)
}

func (m *Model) Stream(ctx context.Context, input []*schema.AgenticMessage, opts ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	msg, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.AgenticMessage{msg}), nil
}

var versionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

func checkVersion(ctx context.Context, command string) error {
	out, err := exec.CommandContext(ctx, command, "--version").Output()
	if err != nil {
		return fmt.Errorf("running %s --version: %w (is Claude Code installed?)", command, err)
	}
	m := versionPattern.FindStringSubmatch(string(out))
	if m == nil {
		return fmt.Errorf("unrecognised claude CLI version %q", strings.TrimSpace(string(out)))
	}
	var got [3]int
	for i := range got {
		got[i], _ = strconv.Atoi(m[i+1])
	}
	for i := range got {
		if got[i] != minVersion[i] {
			if got[i] < minVersion[i] {
				return fmt.Errorf("claude CLI %s is too old; ave needs %d.%d.%d or newer", m[0], minVersion[0], minVersion[1], minVersion[2])
			}
			break
		}
	}
	return nil
}

// prepareWorkdir returns a private, stable working directory for the CLI,
// outside any git repository.
func prepareWorkdir(dir string) (string, error) {
	if dir == "" {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("ave-claude-cli-%d", os.Getuid()))
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("claude CLI workdir %s must not be accessible by other users", dir)
	}
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return "", fmt.Errorf("claude CLI workdir %s is inside a git repository", dir)
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if filepath.Dir(d) == d {
			return dir, nil
		}
	}
}

// LoggedIn reports whether the CLI can use a Claude subscription: a configured
// setup-token, or a subscription login (`claude auth login`). API keys don't
// count, as ave never passes them to the CLI.
func LoggedIn(ctx context.Context, cfg config.ClaudeCLI) (bool, error) {
	if cfg.OAuthToken != "" || os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") != "" {
		return true, nil
	}
	m := &Model{cfg: cfg}
	cmd := exec.CommandContext(ctx, cfg.Command, "auth", "status", "--json")
	cmd.Env = m.env("", 0)
	out, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("running %s auth status: %w", cfg.Command, err)
	}
	var status struct {
		LoggedIn   bool   `json:"loggedIn"`
		AuthMethod string `json:"authMethod"`
	}
	if err := json.Unmarshal(out, &status); err != nil {
		return false, fmt.Errorf("parsing %s auth status: %w", cfg.Command, err)
	}
	return status.LoggedIn && status.AuthMethod != "api_key", nil
}
