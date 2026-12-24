// Package sandbox gives the agent a machine to run commands on. An Environment
// is one machine; a Provider hands out one per chat.
package sandbox

import (
	"context"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"time"
)

type Environment interface {
	// Workdir is where relative paths and commands without a Dir resolve.
	Workdir() string
	Exec(ctx context.Context, req ExecRequest) (ExecResult, error)
	WriteFile(ctx context.Context, path string, data []byte) error
	ReadFile(ctx context.Context, path string) ([]byte, error)
}

type ExecRequest struct {
	// Command runs with `sh -lc`.
	Command string
	Dir     string
	Env     map[string]string
	Timeout time.Duration
}

// ExecResult is a finished command. A nonzero exit is a result, not an error;
// errors mean the command couldn't be run or its outcome is unknown.
type ExecResult struct {
	// Output is stdout and stderr interleaved, capped at MaxOutput.
	Output   string
	ExitCode int
	TimedOut bool
}

// Streamer is an Environment that can run a long-lived command whose stdin and
// stdout carry raw bytes, e.g. to tunnel a connection into the machine.
// Closing the stream kills the command.
type Streamer interface {
	Stream(ctx context.Context, command string) (io.ReadWriteCloser, error)
}

// Stream joins a command's stdout (reads) and stdin (writes).
type Stream struct {
	io.Reader
	io.WriteCloser
	// Stop ends the command after stdin is closed.
	Stop func()
}

func (s *Stream) Close() error {
	err := s.WriteCloser.Close()
	s.Stop()
	return err
}

type Provider interface {
	// For returns the chat's environment, creating it on first use.
	For(ctx context.Context, chatID string) (Environment, error)
}

type chatKey struct{}

// WithChat records which chat a run belongs to, so tools reach its machine.
func WithChat(ctx context.Context, chatID string) context.Context {
	return context.WithValue(ctx, chatKey{}, chatID)
}

func ChatFrom(ctx context.Context) (string, error) {
	id, _ := ctx.Value(chatKey{}).(string)
	if id == "" {
		return "", fmt.Errorf("sandbox: no chat in context")
	}
	return id, nil
}

// Resolve makes p absolute against the environment's workdir.
func Resolve(env Environment, p string) string {
	if strings.HasPrefix(p, "/") {
		return path.Clean(p)
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		p = strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/")
	}
	return path.Join(env.Workdir(), p)
}

// Quote quotes s for a POSIX shell.
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// MaxOutput caps a command's output; the middle is dropped.
const MaxOutput = 32 << 10

// CappedBuffer keeps the head and tail of what is written to it. It is safe
// for concurrent writers, so stdout and stderr can share one.
type CappedBuffer struct {
	mu      sync.Mutex
	head    []byte
	tail    []byte
	dropped int
}

func (b *CappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if room := MaxOutput/2 - len(b.head); room > 0 {
		take := min(room, len(p))
		b.head = append(b.head, p[:take]...)
		p = p[take:]
	}
	b.tail = append(b.tail, p...)
	if over := len(b.tail) - MaxOutput/2; over > 0 {
		b.dropped += over
		b.tail = append(b.tail[:0], b.tail[over:]...)
	}
	return n, nil
}

func (b *CappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dropped == 0 {
		return string(b.head) + string(b.tail)
	}
	return fmt.Sprintf("%s\n[… %d bytes omitted …]\n%s", b.head, b.dropped, b.tail)
}
