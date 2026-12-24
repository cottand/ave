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
	// Profile is the browser's persistent profile inside the sandbox.
	Profile = "$HOME/.ave/browser-profile"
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
// home once. System libraries and Xvfb (for headed mode) need passwordless
// sudo; without it the browser is installed alone, may lack some libraries,
// and runs headless.
var InstallScript = `set -e
if [ ! -x "` + Bin + `" ]; then
  command -v npm >/dev/null || { echo "npm is not installed in the sandbox" >&2; exit 3; }
  npm install --silent --no-fund --no-audit --prefix "` + home + `" agent-browser@` + Version + `
fi
sudo_ok() { command -v sudo >/dev/null && sudo -n true 2>/dev/null; }
if [ ! -f "` + home + `/.installed" ]; then
  if sudo_ok; then
    "` + Bin + `" install --with-deps
  else
    "` + Bin + `" install
  fi
  touch "` + home + `/.installed"
fi
if [ ! -f "` + home + `/.xvfb" ]; then
  if ! command -v Xvfb >/dev/null && command -v apt-get >/dev/null && sudo_ok; then
    sudo -n env DEBIAN_FRONTEND=noninteractive apt-get install -y -qq xvfb xauth >/dev/null ||
      echo "installing Xvfb failed; the browser runs headless" >&2
  fi
  touch "` + home + `/.xvfb"
fi`

// Options shape how the browser presents itself to sites.
type Options struct {
	// Locale is the browser's language, e.g. en-US.
	Locale string
	// Timezone is an IANA zone, e.g. Europe/London; empty keeps the machine's.
	Timezone string
}

// Setup is the shell prelude of every agent-browser command. It makes the
// browser look less automated: headed under Xvfb when available (headless
// Chrome announces itself in its User-Agent), without the webdriver flag, with
// a plausible screen, and with a persistent profile so cookies and logins
// carry over between turns. These apply when the browser launches.
func Setup(o Options) string {
	args := []string{
		"--disable-blink-features=AutomationControlled",
		// Chrome's toolbar takes 87px, so this leaves a 960×1000 page, which
		// fits the live view beside the chat. Headless Chrome reports an
		// 800×600 screen unless told otherwise, smaller than the window.
		"--window-size=960,1087",
		"--screen-info={1920x1200}",
	}
	if o.Locale != "" {
		// --lang alone doesn't reach navigator.languages or Accept-Language
		// everywhere; --accept-lang does.
		accept := o.Locale
		if base, _, ok := strings.Cut(o.Locale, "-"); ok {
			accept += "," + base
		}
		args = append(args, "--lang="+o.Locale, "--accept-lang="+accept)
	}
	s := `export AGENT_BROWSER_PROFILE="` + Profile + `"
export AGENT_BROWSER_ARGS=` + sandbox.Quote(strings.Join(args, "\n")) + `
if [ -n "$DISPLAY" ] || command -v Xvfb >/dev/null; then export AGENT_BROWSER_HEADED=1; fi
`
	if o.Timezone != "" {
		s += "export TZ=" + sandbox.Quote(o.Timezone) + "\n"
	}
	return s
}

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
