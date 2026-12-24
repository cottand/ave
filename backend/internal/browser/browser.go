// Package browser runs agent-browser in the chat's sandbox: the agent's
// browser tool drives it, and its stream server gives the UI a live view.
package browser

import (
	"strings"
	"sync"

	"github.com/cottand/ave/internal/sandbox"
)

const (
	// Version is the agent-browser release installed in sandboxes.
	Version = "0.45.0"
	// StreamPort is where agent-browser's stream server listens inside the
	// sandbox, on loopback.
	StreamPort = 9223
	home       = "$HOME/.ave/agent-browser"
	// Bin is the agent-browser binary inside the sandbox.
	Bin = home + "/node_modules/.bin/agent-browser"
)

// Env configures agent-browser for every command, so the stream server
// always listens on StreamPort with frames small enough to relay.
var Env = map[string]string{
	"AGENT_BROWSER_STREAM_PORT":       "9223",
	"AGENT_BROWSER_STREAM_MAX_WIDTH":  "1280",
	"AGENT_BROWSER_STREAM_MAX_HEIGHT": "1280",
	"AGENT_BROWSER_STREAM_QUALITY":    "70",
}

// InstallScript installs agent-browser and its browser into the sandbox's
// home once. System libraries need passwordless sudo; without it the browser
// is installed alone and may lack some.
var InstallScript = `set -e
if [ ! -x "` + Bin + `" ]; then
  command -v npm >/dev/null || { echo "npm is not installed in the sandbox" >&2; exit 3; }
  npm install --silent --no-fund --no-audit --prefix "` + home + `" agent-browser@` + Version + `
fi
if [ ! -f "` + home + `/.installed" ]; then
  if command -v sudo >/dev/null && sudo -n true 2>/dev/null; then
    "` + Bin + `" install --with-deps
  else
    "` + Bin + `" install
  fi
  touch "` + home + `/.installed"
fi`

// Command builds an agent-browser invocation with every argument quoted.
func Command(args ...string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = sandbox.Quote(a)
	}
	return `"` + Bin + `" ` + strings.Join(quoted, " ")
}

// Lease tracks which viewer, if any, has taken control of each chat's
// browser. While a chat's lease is held, the agent's browser actions are
// refused. The latest viewer to take control holds it.
type Lease struct {
	// OnChange is called after a chat's lease is taken or released.
	OnChange func(chatID string)

	mu      sync.Mutex
	holders map[string]any
}

func NewLease() *Lease {
	return &Lease{holders: map[string]any{}}
}

func (l *Lease) Take(chatID string, holder any) {
	l.mu.Lock()
	l.holders[chatID] = holder
	l.mu.Unlock()
	l.changed(chatID)
}

// Release gives control back, if holder still has it.
func (l *Lease) Release(chatID string, holder any) {
	l.mu.Lock()
	held := l.holders[chatID] == holder
	if held {
		delete(l.holders, chatID)
	}
	l.mu.Unlock()
	if held {
		l.changed(chatID)
	}
}

func (l *Lease) Held(chatID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.holders[chatID] != nil
}

func (l *Lease) HeldBy(chatID string, holder any) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.holders[chatID] == holder
}

func (l *Lease) changed(chatID string) {
	if l.OnChange != nil {
		l.OnChange(chatID)
	}
}
