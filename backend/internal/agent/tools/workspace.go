package tools

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/guard"
	"github.com/cottand/ave/internal/id"
	"github.com/cottand/ave/internal/sandbox"
	"github.com/cottand/ave/internal/store"
)

const (
	ShareFileName = "share_file"
	ProcessName   = "process"

	maxSharedFile = 10 << 20
	// procDir keeps each background process's pid, log and exit code.
	procDir        = "$HOME/.ave/proc"
	maxProcOutput  = 16 << 10
	maxProcWait    = 5 * time.Minute
	defaultWaitFor = time.Minute
)

// NewShareFile returns the tool that gives the user a file from the chat's
// machine: ave keeps a copy and shows it in the chat.
func NewShareFile(p sandbox.Provider, st *store.Store) (tool.InvokableTool, error) {
	s := &sandboxTools{provider: p}
	return utils.InferTool(ShareFileName,
		"Give the user a file from the machine: a report, spreadsheet, image, archive or anything they asked for. "+
			"It appears in the chat, images inline and other files as a download. At most 10 MB; zip a folder first.",
		func(ctx context.Context, in ShareFileInput) (string, error) {
			run, ok := guard.RunFrom(ctx)
			if !ok {
				return "", errors.New("no turn in context")
			}
			env, err := s.env(ctx)
			if err != nil {
				return "", err
			}
			p := sandbox.Resolve(env, in.Path)
			data, err := env.ReadFile(ctx, p)
			if err != nil {
				return "", err
			}
			if len(data) > maxSharedFile {
				return "", fmt.Errorf("%s is larger than 10 MB", p)
			}
			name := strings.TrimSpace(in.Name)
			if name == "" {
				name = path.Base(p)
			}
			f := &domain.ChatFile{
				ID:       id.New(domain.FileIDName),
				ChatID:   run.ChatID,
				TurnID:   run.TurnID,
				CallID:   compose.GetToolCallID(ctx),
				Name:     name,
				MIMEType: mimeType(name, data),
				Size:     int64(len(data)),
				Data:     data,
			}
			if err := st.SaveChatFile(ctx, f); err != nil {
				return "", err
			}
			return fmt.Sprintf("Shared %s (%s, %d bytes) with the user; it shows in the chat.", name, f.MIMEType, f.Size), nil
		})
}

type ShareFileInput struct {
	Path string `json:"path" jsonschema:"description=The file on the machine, absolute or relative to ~/work"`
	Name string `json:"name,omitempty" jsonschema:"description=File name to show the user. Defaults to the file's own name"`
}

func mimeType(name string, data []byte) string {
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		return t
	}
	return http.DetectContentType(data)
}

// startBackground runs command detached on the machine, returning its id.
func startBackground(ctx context.Context, env sandbox.Environment, command, dir string) (string, error) {
	id := "p" + strconv.FormatInt(time.Now().UnixMilli()%(36*36*36*36*36*36), 36)
	base := procDir + "/" + id
	// setsid gives the process its own group, so kill stops its children too.
	script := `mkdir -p "` + procDir + `" && printf '%s' ` + sandbox.Quote(command) + ` > "` + base + `.cmd" && ` +
		`S=; command -v setsid >/dev/null && S=setsid; ` +
		`$S nohup sh -c 'sh -lc "$0"; echo $? > "$1"' ` + sandbox.Quote(command) + ` "` + base + `.exit" ` +
		`> "` + base + `.log" 2>&1 < /dev/null & echo $! > "` + base + `.pid"`
	res, err := env.Exec(ctx, sandbox.ExecRequest{Command: script, Dir: dir, Timeout: 30 * time.Second})
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("starting the process failed (exit %d)\n%s", res.ExitCode, res.Output)
	}
	return id, nil
}

type ProcessInput struct {
	Action         string `json:"action" jsonschema:"enum=list,enum=output,enum=wait,enum=kill,description=list all, read output, wait until done, or kill"`
	ID             string `json:"id,omitempty" jsonschema:"description=The process id from shell with background, for output, wait and kill"`
	Offset         int    `json:"offset,omitempty" jsonschema:"description=For output: byte offset to read from, to continue"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"description=For wait: seconds to wait at most. Default 60 and at most 300"`
}

var procID = regexp.MustCompile(`^p[0-9a-z]{1,8}$`)

func (s *sandboxTools) process(ctx context.Context, in ProcessInput) (string, error) {
	env, err := s.env(ctx)
	if err != nil {
		return "", err
	}
	if in.Action != "list" && !procID.MatchString(in.ID) {
		return "", fmt.Errorf("invalid process id %q: use an id from shell with background, or list", in.ID)
	}
	base := procDir + "/" + in.ID
	status := `if [ -f "` + base + `.exit" ]; then echo "exited with code $(cat "` + base + `.exit")"; ` +
		`elif kill -0 "$(cat "` + base + `.pid")" 2>/dev/null; then echo running; else echo "stopped"; fi`
	var script string
	timeout := 30 * time.Second
	switch in.Action {
	case "list":
		script = `cd "` + procDir + `" 2>/dev/null || { echo "No background processes."; exit 0; }
found=
for f in *.pid; do
  [ -e "$f" ] || continue; found=1; id="${f%.pid}"
  if [ -f "$id.exit" ]; then st="exited with code $(cat "$id.exit")"; elif kill -0 "$(cat "$f")" 2>/dev/null; then st=running; else st=stopped; fi
  printf '%s  %s  %s\n' "$id" "$st" "$(head -c 200 "$id.cmd")"
done
[ -n "$found" ] || echo "No background processes."`
	case "output":
		script = `[ -f "` + base + `.log" ] || { echo "no such process" >&2; exit 2; }
echo "status: $(` + status + `)"
echo "output bytes: $(wc -c < "` + base + `.log" | tr -d ' ')"
echo "---"
tail -c +` + strconv.Itoa(max(in.Offset, 0)+1) + ` "` + base + `.log" | head -c ` + strconv.Itoa(maxProcOutput)
	case "wait":
		wait := defaultWaitFor
		if in.TimeoutSeconds > 0 {
			wait = min(time.Duration(in.TimeoutSeconds)*time.Second, maxProcWait)
		}
		timeout = wait + 30*time.Second
		script = `[ -f "` + base + `.pid" ] || { echo "no such process" >&2; exit 2; }
i=0; while [ ! -f "` + base + `.exit" ] && kill -0 "$(cat "` + base + `.pid")" 2>/dev/null && [ $i -lt ` + strconv.Itoa(int(wait.Seconds())) + ` ]; do sleep 1; i=$((i+1)); done
echo "status: $(` + status + `)"
echo "--- last output:"
tail -c ` + strconv.Itoa(maxProcOutput) + ` "` + base + `.log"`
	case "kill":
		script = `[ -f "` + base + `.pid" ] || { echo "no such process" >&2; exit 2; }
pid=$(cat "` + base + `.pid")
kill -TERM -- "-$pid" 2>/dev/null || kill -TERM "$pid" 2>/dev/null
sleep 1
kill -0 "$pid" 2>/dev/null && { kill -KILL -- "-$pid" 2>/dev/null || kill -KILL "$pid"; }
[ -f "` + base + `.exit" ] || echo killed > "` + base + `.exit"
echo "status: $(` + status + `)"`
	default:
		return "", fmt.Errorf("unknown action %q: use list, output, wait or kill", in.Action)
	}
	res, err := env.Exec(ctx, sandbox.ExecRequest{Command: script, Timeout: timeout})
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("%s", strings.TrimSpace(res.Output))
	}
	return strings.TrimRight(res.Output, "\n"), nil
}
