// Package local is a sandbox Environment on the host, in a directory. It is
// for tests only: it does not isolate anything.
package local

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/cottand/ave/internal/sandbox"
)

type Environment struct {
	Dir string
}

func (e *Environment) Workdir() string { return e.Dir }

func (e *Environment) Exec(ctx context.Context, req sandbox.ExecRequest) (sandbox.ExecResult, error) {
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", req.Command)
	cmd.Dir = req.Dir
	if cmd.Dir == "" {
		cmd.Dir = e.Dir
	}
	cmd.Env = os.Environ()
	for k, v := range req.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	var out sandbox.CappedBuffer
	cmd.Stdout, cmd.Stderr = &out, &out

	err := cmd.Run()
	res := sandbox.ExecResult{Output: out.String()}
	var exitErr *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		res.TimedOut, res.ExitCode = true, 124
	case ctx.Err() != nil:
		return res, ctx.Err()
	case errors.As(err, &exitErr):
		res.ExitCode = exitErr.ExitCode()
	case err != nil:
		return res, err
	}
	return res, nil
}

func (e *Environment) WriteFile(_ context.Context, path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func (e *Environment) ReadFile(_ context.Context, path string) ([]byte, error) {
	return os.ReadFile(path)
}

// Provider gives every chat its own directory under Root.
type Provider struct {
	Root string
}

func (p *Provider) For(_ context.Context, chatID string) (sandbox.Environment, error) {
	dir := filepath.Join(p.Root, chatID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Environment{Dir: dir}, nil
}

func (e *Environment) Stream(ctx context.Context, command string) (io.ReadWriteCloser, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = e.Dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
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
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	return &sandbox.Stream{Reader: stdout, WriteCloser: stdin, Stop: func() {
		cancel()
		go func() { _ = cmd.Wait() }()
	}}, nil
}
