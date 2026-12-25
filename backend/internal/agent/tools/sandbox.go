package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"

	"github.com/cottand/ave/internal/sandbox"
)

const (
	ShellName     = "shell"
	ReadFileName  = "read_file"
	WriteFileName = "write_file"
	EditFileName  = "edit_file"

	defaultShellTimeout = 2 * time.Minute
	// maxShellTimeout is the longest command Sprites runs.
	maxShellTimeout  = 10 * time.Minute
	defaultReadLimit = 2000
)

// SandboxPrompt tells the model about its machine.
const SandboxPrompt = "You have a persistent Linux machine for this chat. Its files and installed packages survive " +
	"between messages, and your working directory is ~/work. Use the shell tool to run commands (each one runs in a " +
	"fresh shell, so pass cwd instead of relying on cd), read_file and write_file for files, and edit_file to change " +
	"part of a file rather than rewriting it or using sed. Run servers and long jobs with shell's background option " +
	"and check on them with process. Use share_file to give the user a file you made. The machine stops when idle, " +
	"which also stops background processes."

// NewSandboxTools returns the tools that act on the chat's machine.
func NewSandboxTools(p sandbox.Provider) ([]tool.BaseTool, error) {
	s := &sandboxTools{provider: p}
	shell, err := utils.InferTool(ShellName,
		"Run a shell command on the chat's Linux machine and return its exit code and combined stdout and stderr. "+
			"Long output keeps only its start and end.", s.shell)
	if err != nil {
		return nil, err
	}
	read, err := utils.InferTool(ReadFileName,
		"Read a text file from the machine. Returns numbered lines.", s.readFile)
	if err != nil {
		return nil, err
	}
	write, err := utils.InferTool(WriteFileName,
		"Create or overwrite a file on the machine with the given content. Parent directories are created.", s.writeFile)
	if err != nil {
		return nil, err
	}
	edit, err := utils.InferTool(EditFileName,
		"Replace an exact string in a file on the machine. old_string must match exactly once unless replace_all is set.",
		s.editFile)
	if err != nil {
		return nil, err
	}
	process, err := utils.InferTool(ProcessName,
		"Check on processes started with shell's background option: list them, read their output (pass offset to "+
			"continue), wait for one to finish, or kill one. They keep running between messages while the machine "+
			"is awake.", s.process)
	if err != nil {
		return nil, err
	}
	return []tool.BaseTool{shell, read, write, edit, process}, nil
}

type sandboxTools struct {
	provider sandbox.Provider
}

func (s *sandboxTools) env(ctx context.Context) (sandbox.Environment, error) {
	chatID, err := sandbox.ChatFrom(ctx)
	if err != nil {
		return nil, err
	}
	return s.provider.For(ctx, chatID)
}

type ShellInput struct {
	Command        string `json:"command" jsonschema:"description=The command to run with sh -lc"`
	Cwd            string `json:"cwd,omitempty" jsonschema:"description=Working directory. Defaults to ~/work"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"description=Seconds before the command is killed. Default 120 and at most 600"`
	Background     bool   `json:"background,omitempty" jsonschema:"description=Run it in the background and return a process id at once, for servers, long builds or downloads. Check on it with the process tool"`
}

func (s *sandboxTools) shell(ctx context.Context, in ShellInput) (string, error) {
	if strings.TrimSpace(in.Command) == "" {
		return "", errors.New("command is empty")
	}
	env, err := s.env(ctx)
	if err != nil {
		return "", err
	}
	timeout := defaultShellTimeout
	if in.TimeoutSeconds > 0 {
		timeout = min(time.Duration(in.TimeoutSeconds)*time.Second, maxShellTimeout)
	}
	req := sandbox.ExecRequest{Command: in.Command, Timeout: timeout}
	if in.Cwd != "" {
		req.Dir = sandbox.Resolve(env, in.Cwd)
	}
	if in.Background {
		id, err := startBackground(ctx, env, in.Command, req.Dir)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("started in the background as process %s; check on it with the process tool", id), nil
	}
	res, err := env.Exec(ctx, req)
	if err != nil {
		return "", err
	}
	if res.TimedOut {
		return fmt.Sprintf("command timed out after %s and was killed\n%s", timeout, res.Output), nil
	}
	return fmt.Sprintf("exit code: %d\n%s", res.ExitCode, res.Output), nil
}

type ReadFileInput struct {
	Path   string `json:"path" jsonschema:"description=File path. Relative paths are under ~/work"`
	Offset int    `json:"offset,omitempty" jsonschema:"description=First line to return (1-based)"`
	Limit  int    `json:"limit,omitempty" jsonschema:"description=Maximum number of lines. Default 2000"`
}

func (s *sandboxTools) readFile(ctx context.Context, in ReadFileInput) (string, error) {
	env, err := s.env(ctx)
	if err != nil {
		return "", err
	}
	data, err := env.ReadFile(ctx, sandbox.Resolve(env, in.Path))
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	start := max(in.Offset, 1) - 1
	if start >= len(lines) {
		return fmt.Sprintf("the file has %d lines", len(lines)), nil
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultReadLimit
	}
	end := min(start+limit, len(lines))

	var b strings.Builder
	for i := start; i < end; i++ {
		fmt.Fprintf(&b, "%6d\t%s\n", i+1, lines[i])
	}
	if end < len(lines) {
		fmt.Fprintf(&b, "[%d more lines; read again with offset %d]\n", len(lines)-end, end+1)
	}
	return b.String(), nil
}

type WriteFileInput struct {
	Path    string `json:"path" jsonschema:"description=File path. Relative paths are under ~/work"`
	Content string `json:"content" jsonschema:"description=The full file content"`
}

func (s *sandboxTools) writeFile(ctx context.Context, in WriteFileInput) (string, error) {
	env, err := s.env(ctx)
	if err != nil {
		return "", err
	}
	path := sandbox.Resolve(env, in.Path)
	if err := env.WriteFile(ctx, path, []byte(in.Content)); err != nil {
		return "", err
	}
	return fmt.Sprintf("wrote %d bytes to %s", len(in.Content), path), nil
}

type EditFileInput struct {
	Path       string `json:"path" jsonschema:"description=File path. Relative paths are under ~/work"`
	OldString  string `json:"old_string" jsonschema:"description=The exact text to replace"`
	NewString  string `json:"new_string" jsonschema:"description=The replacement text"`
	ReplaceAll bool   `json:"replace_all,omitempty" jsonschema:"description=Replace every occurrence instead of exactly one"`
}

func (s *sandboxTools) editFile(ctx context.Context, in EditFileInput) (string, error) {
	if in.OldString == "" {
		return "", errors.New("old_string is empty; use write_file to create a file")
	}
	env, err := s.env(ctx)
	if err != nil {
		return "", err
	}
	path := sandbox.Resolve(env, in.Path)
	data, err := env.ReadFile(ctx, path)
	if err != nil {
		return "", err
	}
	content := string(data)
	n := strings.Count(content, in.OldString)
	switch {
	case n == 0:
		return "", fmt.Errorf("old_string not found in %s", path)
	case n > 1 && !in.ReplaceAll:
		return "", fmt.Errorf("old_string matches %d times in %s; add context to make it unique or set replace_all", n, path)
	}
	if in.ReplaceAll {
		content = strings.ReplaceAll(content, in.OldString, in.NewString)
	} else {
		content = strings.Replace(content, in.OldString, in.NewString, 1)
	}
	if err := env.WriteFile(ctx, path, []byte(content)); err != nil {
		return "", err
	}
	return fmt.Sprintf("replaced %d occurrence(s) in %s", n, path), nil
}
