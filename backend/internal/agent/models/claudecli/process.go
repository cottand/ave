package claudecli

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
)

// drainTimeout is how long the CLI gets to exit after its final result.
const drainTimeout = 10 * time.Second

// droppedEnv never reaches the CLI: API credentials would bill an API account
// instead of the subscription, and the others would change its requests.
var droppedEnv = []string{
	"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_FOUNDRY_API_KEY", "ANTHROPIC_BASE_URL",
	"CLAUDE_CODE_EXTRA_BODY", "CLAUDE_CODE_EFFORT_LEVEL", "CLAUDE_CODE_OAUTH_TOKEN",
}

// refusedEnv routes the CLI to another provider, bypassing the relay.
var refusedEnv = []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"}

var stepEnv = map[string]string{
	// The CLI names its caller in the billing header and user agent.
	"CLAUDE_CODE_ENTRYPOINT":                   "ave",
	"CLAUDE_CODE_DISABLE_ARTIFACT":             "1",
	"ENABLE_TOOL_SEARCH":                       "false",
	"CLAUDE_CODE_MAX_RETRIES":                  "0",
	"DISABLE_AUTO_COMPACT":                     "1",
	"DISABLE_COMPACT":                          "1",
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
	"DISABLE_TELEMETRY":                        "1",
	"DISABLE_ERROR_REPORTING":                  "1",
	"DISABLE_AUTOUPDATER":                      "1",
	"DISABLE_FEEDBACK_COMMAND":                 "1",
	"CLAUDE_CODE_DISABLE_TERMINAL_TITLE":       "1",
	"CLAUDE_CODE_DISABLE_AUTO_MEMORY":          "1",
	"CLAUDE_CODE_DISABLE_CLAUDE_MDS":           "1",
	"CLAUDE_CODE_DISABLE_FILE_MENTIONS":        "1",
	"CLAUDE_CODE_TOTAL_TOKENS_REMINDER":        "off",
}

// event is the subset of a stream-json output line ave reads.
type event struct {
	Type           string `json:"type"`
	Subtype        string `json:"subtype"`
	IsError        bool   `json:"is_error"`
	NumTurns       int    `json:"num_turns"`
	Result         string `json:"result"`
	APIErrorStatus *int   `json:"api_error_status"`
}

type stepInput struct {
	system    string
	frames    []frame
	tools     []toolDef
	model     string
	effort    string
	maxTokens int
}

// step runs the CLI for exactly one model call and returns the captured reply.
func (m *Model) step(ctx context.Context, in stepInput) (*schema.AgenticMessage, error) {
	tmp, err := os.MkdirTemp("", "ave-claude-step-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)

	settingsJSON, err := settings(in.tools)
	if err != nil {
		return nil, err
	}
	manifest, err := json.Marshal(in.tools)
	if err != nil {
		return nil, err
	}
	manifestPath := filepath.Join(tmp, "tools.json")
	mcp, err := mcpConfig(m.executable, manifestPath, in.tools)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{"system.md": []byte(in.system), "settings.json": settingsJSON, "tools.json": manifest}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(tmp, name), data, 0o600); err != nil {
			return nil, err
		}
	}

	rl, err := startRelay(m.cfg.UpstreamURL)
	if err != nil {
		return nil, err
	}
	defer rl.close()

	cmd := exec.Command(m.cfg.Command, m.args(tmp, string(mcp), in)...)
	cmd.Dir = m.workdir
	cmd.Env = m.env(rl.url, in.maxTokens)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &tail{max: 40}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting claude CLI: %w", err)
	}
	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(exited)
	}()
	defer killGroup(cmd, exited)
	stop := context.AfterFunc(ctx, func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	defer stop()

	final, err := converse(json.NewEncoder(stdin), stdin, bufio.NewReader(stdout), in.frames)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	select {
	case <-exited:
	case <-time.After(drainTimeout):
	}
	rl.close()

	res := rl.result()
	slog.Info("claude CLI step", "upstreamRequests", res.admitted, "refused", res.denied, "status", res.status, "result", final.Subtype)
	if res.admitted == 0 {
		if err == nil {
			err = resultError(final)
		}
		return nil, fmt.Errorf("claude CLI made no model request: %w (stderr: %s, exit: %v)", err, stderr.last(), waitErr)
	}
	if res.status != 200 {
		return nil, errors.New("claude: " + friendlyAPIError(res.status, res.errBody))
	}
	msg, capErr := res.capture.message()
	if capErr != nil {
		return nil, capErr
	}
	// The CLI stops with error_max_turns after the model asks for a tool it
	// cannot run: that is the normal end of a tool step.
	if err != nil {
		return nil, err
	}
	if final.Subtype != "success" && !(final.Subtype == "error_max_turns" && res.capture.hasToolUse()) {
		return nil, resultError(final)
	}
	return msg, nil
}

// converse writes the history frames and returns the CLI's final result.
// Frames that must not query the model are acknowledged by the CLI with a
// zero-turn result before the next one is sent.
func converse(enc *json.Encoder, stdin io.Closer, out *bufio.Reader, frames []frame) (event, error) {
	for _, f := range frames {
		if err := enc.Encode(f); err != nil {
			return event{}, fmt.Errorf("writing history: %w", err)
		}
		if f.ShouldQuery == nil {
			continue
		}
		ack, err := nextResult(out)
		if err != nil {
			return event{}, err
		}
		if ack.NumTurns != 0 || ack.IsError {
			return event{}, errors.New("claude CLI rejected history replay; this CLI version may not support it")
		}
	}
	if err := stdin.Close(); err != nil {
		return event{}, err
	}
	return nextResult(out)
}

func nextResult(out *bufio.Reader) (event, error) {
	for {
		line, err := out.ReadBytes('\n')
		if len(line) > 0 {
			var ev event
			if json.Unmarshal(line, &ev) == nil && ev.Type == "result" {
				return ev, nil
			}
		}
		if err != nil {
			return event{}, fmt.Errorf("claude CLI exited without a result: %w", err)
		}
	}
}

func resultError(ev event) error {
	msg := strings.TrimSpace(ev.Result)
	if msg == "" {
		msg = ev.Subtype
	}
	if ev.APIErrorStatus != nil {
		msg = fmt.Sprintf("%d %s", *ev.APIErrorStatus, msg)
	}
	return errors.New("claude CLI: " + msg)
}

func friendlyAPIError(status int, body []byte) string {
	msg := apiErrorMessage(status, body)
	if strings.Contains(strings.ToLower(msg), "third-party apps now draw from") {
		return msg + " (the subscription's included usage for third-party apps is used up)"
	}
	return msg
}

func (m *Model) args(tmp, mcp string, in stepInput) []string {
	first, _ := json.Marshal(in.frames[0])
	sessionID := uuid.NewHash(sha256.New(), uuid.NameSpaceOID, append([]byte(in.system), first...), 5)
	args := []string{
		"-p",
		"--model", in.model,
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--tools", "",
		"--system-prompt-file", filepath.Join(tmp, "system.md"),
		"--settings", filepath.Join(tmp, "settings.json"),
		"--setting-sources", "",
		"--strict-mcp-config",
		"--mcp-config", mcp,
		"--disable-slash-commands",
		"--max-turns", "1",
		"--permission-mode", "dontAsk",
		"--no-session-persistence",
		"--session-id", sessionID.String(),
	}
	if in.effort != "" {
		args = append(args, "--effort", in.effort)
	}
	return args
}

func (m *Model) env(baseURL string, maxTokens int) []string {
	env := make([]string, 0, len(os.Environ())+len(stepEnv)+4)
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if _, overridden := stepEnv[name]; !overridden && !slices.Contains(droppedEnv, name) {
			env = append(env, kv)
		}
	}
	for k, v := range stepEnv {
		env = append(env, k+"="+v)
	}
	if baseURL != "" {
		env = append(env, "ANTHROPIC_BASE_URL="+baseURL)
	}
	if m.cfg.OAuthToken != "" {
		env = append(env, "CLAUDE_CODE_OAUTH_TOKEN="+m.cfg.OAuthToken)
	}
	if maxTokens > 0 {
		env = append(env, fmt.Sprintf("CLAUDE_CODE_MAX_OUTPUT_TOKENS=%d", maxTokens))
	}
	// The CLI reports itself logged out without USER.
	if os.Getenv("USER") == "" {
		if u, err := user.Current(); err == nil {
			env = append(env, "USER="+u.Username, "LOGNAME="+u.Username)
		}
	}
	return env
}

func killGroup(cmd *exec.Cmd, exited <-chan struct{}) {
	select {
	case <-exited:
		return
	default:
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	<-exited
}

// tail keeps the last lines written to it.
type tail struct {
	mu    sync.Mutex
	max   int
	lines []string
	part  string
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	parts := strings.Split(t.part+string(p), "\n")
	t.part = parts[len(parts)-1]
	t.lines = append(t.lines, parts[:len(parts)-1]...)
	if len(t.lines) > t.max {
		t.lines = t.lines[len(t.lines)-t.max:]
	}
	return len(p), nil
}

func (t *tail) last() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.lines) == 0 {
		return strings.TrimSpace(t.part)
	}
	return strings.TrimSpace(t.lines[len(t.lines)-1])
}
