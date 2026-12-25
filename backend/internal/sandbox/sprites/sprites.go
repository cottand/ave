// Package sprites is a sandbox Provider backed by Fly.io Sprites 2: each chat
// gets its own persistent microVM, created on first use. Commands run over the
// exec WebSocket, so a cancelled context kills them on the Sprite.
package sprites

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	sprites "github.com/superfly/sprites-go/v2"
	"golang.org/x/sync/singleflight"

	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/sandbox"
)

// maxReadBytes caps ReadFile, which goes through exec as base64; it allows
// files shared with the user.
const maxReadBytes = 10 << 20

// setupTimeout bounds creating or waking a Sprite.
const setupTimeout = 4 * time.Minute

type Provider struct {
	client *sprites.Client
	cfg    config.Sprites

	group singleflight.Group
	mu    sync.Mutex
	envs  map[string]*Environment
}

func New(cfg config.Sprites) (*Provider, error) {
	token := cfg.Token
	if token == "" {
		token = os.Getenv("SPRITES_TOKEN")
	}
	if token == "" {
		return nil, errors.New("no Sprites token configured: set SPRITES_TOKEN or sandbox.sprites.token")
	}
	return &Provider{
		client: sprites.NewClient(sprites.WithToken(token), sprites.WithUserAgent("ave")),
		cfg:    cfg,
		envs:   map[string]*Environment{},
	}, nil
}

// Name is the Sprite used for a chat. Sprite names allow only [a-z0-9-], so
// it's derived from a hash of the chat ID.
func Name(prefix, chatID string) string {
	sum := sha256.Sum256([]byte(chatID))
	enc := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:])
	return prefix + "-" + strings.ToLower(enc[:16])
}

func (p *Provider) For(ctx context.Context, chatID string) (sandbox.Environment, error) {
	p.mu.Lock()
	env, ok := p.envs[chatID]
	p.mu.Unlock()
	if ok {
		return env, nil
	}

	v, err, _ := p.group.Do(chatID, func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), setupTimeout)
		defer cancel()
		env, err := p.open(ctx, Name(p.cfg.NamePrefix, chatID))
		if err != nil {
			return nil, err
		}
		p.mu.Lock()
		p.envs[chatID] = env
		p.mu.Unlock()
		return env, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*Environment), nil
}

// open finds or creates the Sprite, then prepares its workspace.
func (p *Provider) open(ctx context.Context, name string) (*Environment, error) {
	_, err := p.client.Sprites.Get(ctx, name)
	if errors.Is(err, sprites.ErrNotFound) {
		_, err = p.client.Sprites.Create(ctx, sprites.SpriteCreateParams{
			Name: name,
			Config: sprites.SpriteConfigParams{
				MaxCPUs:       sprites.Some(int64(p.cfg.MaxCPUs)),
				MaxRAMGb:      sprites.Some(p.cfg.MaxRAMGb),
				IdleTimeoutMs: sprites.Some(p.cfg.IdleTimeout.Milliseconds()),
			},
		})
		var apiErr *sprites.Error
		if errors.As(err, &apiErr) && apiErr.Code == "already_exists" {
			err = nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("opening Sprite %s: %w", name, err)
	}

	env := &Environment{client: p.client, name: name}
	var out bytes.Buffer
	if _, err := env.run(ctx, `mkdir -p "$HOME/work" && cd "$HOME/work" && pwd`, "", nil, &out, &out); err != nil {
		return nil, fmt.Errorf("preparing Sprite %s: %w", name, err)
	}
	env.workdir = strings.TrimSpace(out.String())
	if !strings.HasPrefix(env.workdir, "/") {
		return nil, fmt.Errorf("preparing Sprite %s: unexpected workdir %q", name, env.workdir)
	}
	return env, nil
}

type Environment struct {
	client  *sprites.Client
	name    string
	workdir string
}

func (e *Environment) Workdir() string { return e.workdir }

func (e *Environment) Exec(ctx context.Context, req sandbox.ExecRequest) (sandbox.ExecResult, error) {
	runCtx := ctx
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	dir := req.Dir
	if dir == "" {
		dir = e.workdir
	}
	var out sandbox.CappedBuffer
	code, err := e.run(runCtx, req.Command, dir, req.Env, &out, &out)
	res := sandbox.ExecResult{Output: out.String(), ExitCode: code}
	switch {
	case ctx.Err() != nil:
		return res, ctx.Err()
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		res.TimedOut, res.ExitCode = true, 124
		return res, nil
	}
	return res, err
}

// run executes command with `sh -lc` and returns its exit code. A nonzero exit
// is not an error.
func (e *Environment) run(ctx context.Context, command, dir string, env map[string]string, stdout, stderr io.Writer) (int, error) {
	cmd := e.client.Sprites.Exec.Command(e.name, "sh", "-lc", command)
	cmd.Dir = dir
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr

	err := cmd.RunStreaming(ctx)
	var exitErr *sprites.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	if err != nil {
		return -1, err
	}
	return 0, nil
}

func (e *Environment) WriteFile(ctx context.Context, path string, data []byte) error {
	_, err := e.client.Sprites.Files.Write(ctx, e.name, sprites.FileWriteParams{
		Path:         path,
		MkdirParents: sprites.Some(true),
	}, bytes.NewReader(data))
	return err
}

// ReadFile reads through exec, since Sprites 2 has no file read API.
func (e *Environment) ReadFile(ctx context.Context, path string) ([]byte, error) {
	script := fmt.Sprintf(`f=%s
if [ ! -f "$f" ]; then echo "no such file: $f" >&2; exit 2; fi
if [ "$(wc -c < "$f")" -gt %d ]; then echo "file is larger than 10 MB" >&2; exit 3; fi
base64 < "$f" | tr -d '\n'`, sandbox.Quote(path), maxReadBytes)

	var stdout, stderr bytes.Buffer
	code, err := e.run(ctx, script, "", nil, &stdout, &stderr)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, errors.New(strings.TrimSpace(stderr.String()))
	}
	return base64.StdEncoding.DecodeString(strings.TrimSpace(stdout.String()))
}

// Stream runs a command over the exec WebSocket with stdin attached. Closing
// the stream cancels the session, which kills the command on the Sprite.
func (e *Environment) Stream(ctx context.Context, command string) (io.ReadWriteCloser, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd := e.client.Sprites.Exec.Command(e.name, "sh", "-lc", command)
	cmd.Dir = e.workdir
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(ctx); err != nil {
		cancel()
		return nil, err
	}
	return &sandbox.Stream{Reader: stdout, WriteCloser: stdin, Stop: func() {
		cancel()
		go func() { _ = cmd.Wait() }()
	}}, nil
}
