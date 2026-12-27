package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/cottand/ave/internal/browser"
	"github.com/cottand/ave/internal/sandbox"
)

const BrowserName = "browser"

const (
	browserTimeout = 60 * time.Second
	installTimeout = 10 * time.Minute
)

const browserDesc = "Drive a real browser on the chat's Linux machine. Typical flow: open a URL; use the returned " +
	"snapshot's refs (e.g. e3) to click, fill or select elements; read the page as markdown to see its content " +
	"and links, and open those links directly; take a screenshot only to look at layout or visuals. " +
	"Actions that change the page return a fresh snapshot, since refs go stale after the page changes."

// BrowserPrompt tells the agent how the browser fits with the user.
const BrowserPrompt = `You have a browser on the machine (the browser tool), which the user can watch live beside ` +
	`the chat. Prefer it over fetching pages with the shell when a page needs JavaScript, interaction or looking at. ` +
	`To read or search a page, use read rather than screenshots: it is faster and keeps the links. ` +
	`If a page needs the user, e.g. to log in or solve a captcha, ask them to take control of the browser and to ` +
	`hand it back when done. The browser closes when the machine idles, so reopen pages if it was reset; its ` +
	`cookies and logins are kept.`

// changesPage are actions after which a fresh snapshot is returned.
var changesPage = map[string]bool{
	"open": true, "back": true, "reload": true, "click": true, "fill": true, "type": true, "press": true,
	"select": true, "click_xy": true, "scroll": true,
}

type BrowserInput struct {
	Action     string `json:"action"`
	URL        string `json:"url,omitempty"`
	Ref        string `json:"ref,omitempty"`
	Text       string `json:"text,omitempty"`
	Key        string `json:"key,omitempty"`
	Expression string `json:"expression,omitempty"`
	X          int    `json:"x,omitempty"`
	Y          int    `json:"y,omitempty"`
	DX         int    `json:"dx,omitempty"`
	DY         int    `json:"dy,omitempty"`
	Annotate   bool   `json:"annotate,omitempty"`
	Offset     int    `json:"offset,omitempty"`
	MaxChars   int    `json:"max_chars,omitempty"`
	Whole      bool   `json:"whole,omitempty"`
	Images     bool   `json:"include_image_links,omitempty"`
}

// Browser is the agent's browser tool. It returns screenshots as images.
type Browser struct {
	provider sandbox.Provider
	lease    *browser.Lease
	setup    string

	mu        sync.Mutex
	installed map[string]bool
}

func NewBrowser(provider sandbox.Provider, lease *browser.Lease, opts browser.Options) *Browser {
	return &Browser{provider: provider, lease: lease, setup: browser.Setup(opts), installed: map[string]bool{}}
}

var _ tool.EnhancedInvokableTool = (*Browser)(nil)

func (b *Browser) Info(context.Context) (*schema.ToolInfo, error) {
	str := func(desc string) *schema.ParameterInfo { return &schema.ParameterInfo{Type: schema.String, Desc: desc} }
	num := func(desc string) *schema.ParameterInfo {
		return &schema.ParameterInfo{Type: schema.Integer, Desc: desc}
	}
	return &schema.ToolInfo{
		Name: BrowserName,
		Desc: browserDesc,
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"action": {
				Type: schema.String, Required: true,
				Desc: "open (url), back, reload, snapshot (interactive elements with refs and link URLs), read " +
					"(the page as markdown with links; offset, max_chars, whole, include_image_links), get_text (ref), " +
					"get_url, click " +
					"(ref), fill (ref, text: replaces the value), type (ref, text: " +
					"appends keystrokes), press (key, e.g. Enter), select (ref, text: option), click_xy (x, y in " +
					"CSS pixels, from a screenshot), scroll (dy, dx), screenshot (see the page; annotate labels " +
					"elements with their ref numbers), " +
					"eval (expression: JavaScript), close",
				Enum: []string{"open", "back", "reload", "snapshot", "read", "get_text", "get_url", "click", "fill", "type",
					"press", "select", "click_xy", "scroll", "screenshot", "eval", "close"},
			},
			"url":                 str("Page to open"),
			"ref":                 str("Element ref from a snapshot, e.g. e3"),
			"text":                str("Text to fill or type, or the option to select"),
			"key":                 str("Key to press, e.g. Enter or Control+a"),
			"expression":          str("JavaScript to evaluate in the page"),
			"x":                   num("X coordinate in CSS pixels"),
			"y":                   num("Y coordinate in CSS pixels"),
			"dx":                  num("Horizontal scroll in pixels"),
			"dy":                  num("Vertical scroll in pixels, positive scrolls down"),
			"annotate":            {Type: schema.Boolean, Desc: "Label elements with their ref numbers in the screenshot and list them. Busy pages become hard to read"},
			"offset":              num("Character to start reading from, to continue a long page"),
			"max_chars":           num("Characters to read. Default 15000, at most 60000"),
			"whole":               {Type: schema.Boolean, Desc: "Read the whole page, e.g. search results, listings or menus, instead of only its main content"},
			"include_image_links": {Type: schema.Boolean, Desc: "Keep images as markdown image links when reading. Off by default"},
		}),
	}, nil
}

func (b *Browser) InvokableRun(ctx context.Context, arg *schema.ToolArgument, _ ...tool.Option) (*schema.ToolResult, error) {
	var in BrowserInput
	if arg != nil {
		if err := json.Unmarshal([]byte(arg.Text), &in); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
	}
	chatID, err := sandbox.ChatFrom(ctx)
	if err != nil {
		return nil, err
	}
	if b.lease.Held(chatID) {
		return text("The user has taken control of the browser. Wait for them to hand it back, or ask them what to do."), nil
	}
	env, err := b.provider.For(ctx, chatID)
	if err != nil {
		return nil, err
	}
	if err := b.install(ctx, chatID, env); err != nil {
		return nil, err
	}

	switch in.Action {
	case "screenshot":
		return b.screenshot(ctx, env, in.Annotate)
	case "read":
		return b.read(ctx, env, in)
	}
	command, err := browserCommand(in)
	if err != nil {
		return nil, err
	}
	if changesPage[in.Action] {
		command += " && " + browser.Command("snapshot", "-i")
	}
	out, err := b.run(ctx, env, command)
	if err != nil {
		return nil, err
	}
	return text(out), nil
}

// browserCommand maps an action to its agent-browser command line.
func browserCommand(in BrowserInput) (string, error) {
	ref := "@" + strings.TrimPrefix(in.Ref, "@")
	need := func(field, value string) error {
		if value == "" {
			return fmt.Errorf("%s needs %s", in.Action, field)
		}
		return nil
	}
	switch in.Action {
	case "open":
		if err := need("url", in.URL); err != nil {
			return "", err
		}
		return browser.Command("open", "--", in.URL), nil
	case "back", "reload", "close", "snapshot":
		args := []string{in.Action}
		if in.Action == "snapshot" {
			args = append(args, "-i", "-u")
		}
		return browser.Command(args...), nil
	case "get_url":
		return browser.Command("get", "url"), nil
	case "get_text":
		if err := need("ref", in.Ref); err != nil {
			return "", err
		}
		return browser.Command("get", "text", ref), nil
	case "click":
		if err := need("ref", in.Ref); err != nil {
			return "", err
		}
		return browser.Command("click", ref), nil
	case "fill", "type", "select":
		if err := need("ref", in.Ref); err != nil {
			return "", err
		}
		return browser.Command(in.Action, ref, "--", in.Text), nil
	case "press":
		if err := need("key", in.Key); err != nil {
			return "", err
		}
		return browser.Command("press", "--", in.Key), nil
	case "click_xy":
		x, y := strconv.Itoa(in.X), strconv.Itoa(in.Y)
		return browser.Command("mouse", "move", x, y) + " && " + browser.Command("mouse", "down") + " && " +
			browser.Command("mouse", "up"), nil
	case "scroll":
		return browser.Command("mouse", "wheel", strconv.Itoa(in.DY), strconv.Itoa(in.DX)), nil
	case "eval":
		if err := need("expression", in.Expression); err != nil {
			return "", err
		}
		return evalCommand(in.Expression), nil
	default:
		return "", fmt.Errorf("unknown action %q", in.Action)
	}
}

// evalCommand passes the script as base64, which agent-browser recommends
// over shell-quoting arbitrary JavaScript.
func evalCommand(script string) string {
	return browser.Command("eval", "-b", base64.StdEncoding.EncodeToString([]byte(script)))
}

func (b *Browser) screenshot(ctx context.Context, env sandbox.Environment, annotate bool) (*schema.ToolResult, error) {
	path := fmt.Sprintf("%s/.ave/screenshots/%d.jpg", env.Workdir(), time.Now().UnixMilli())
	args := []string{"screenshot", "--screenshot-format", "jpeg", "--screenshot-quality", "70"}
	if annotate {
		args = append(args, "--annotate")
	}
	command := `mkdir -p "$(dirname ` + sandbox.Quote(path) + `)" && ` + browser.Command(append(args, "--", path)...)
	legend, err := b.run(ctx, env, command)
	if err != nil {
		return nil, err
	}
	img, err := env.ReadFile(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("reading screenshot: %w", err)
	}
	data := base64.StdEncoding.EncodeToString(img)
	return &schema.ToolResult{Parts: []schema.ToolOutputPart{
		{Type: schema.ToolPartTypeText, Text: legend},
		{Type: schema.ToolPartTypeImage, Image: &schema.ToolOutputImage{MessagePartCommon: schema.MessagePartCommon{
			Base64Data: &data,
			MIMEType:   "image/jpeg",
		}}},
	}}, nil
}

// pageScript returns the rendered page. agent-browser prints the result as
// JSON.
const pageScript = `({url: location.href, title: document.title, html: document.documentElement.outerHTML})`

// read returns the current page as markdown. The page goes through a file,
// since it is larger than a command's output can be.
func (b *Browser) read(ctx context.Context, env sandbox.Environment, in BrowserInput) (*schema.ToolResult, error) {
	path := env.Workdir() + "/.ave/page.json"
	command := `mkdir -p "$(dirname ` + sandbox.Quote(path) + `)" && ` + evalCommand(pageScript) + ` > ` + sandbox.Quote(path)
	if _, err := b.run(ctx, env, command); err != nil {
		return nil, err
	}
	data, err := env.ReadFile(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("reading the page: %w", err)
	}
	if len(data) > maxFetchBytes {
		return nil, fmt.Errorf("the page is larger than %d MB", maxFetchBytes>>20)
	}
	var p struct {
		URL   string `json:"url"`
		Title string `json:"title"`
		HTML  string `json:"html"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("reading the page: %w", err)
	}
	u, err := url.Parse(p.URL)
	if err != nil {
		return nil, fmt.Errorf("the page's URL %q: %w", p.URL, err)
	}
	_, md, err := htmlText(u, []byte(p.HTML), markdownOptions{whole: in.Whole, images: in.Images})
	if err != nil {
		return nil, err
	}
	return text(page(p.URL, p.Title, md, in.Offset, in.MaxChars)), nil
}

// run executes a browser command; a failure is an error the model sees.
func (b *Browser) run(ctx context.Context, env sandbox.Environment, command string) (string, error) {
	res, err := env.Exec(ctx, sandbox.ExecRequest{Command: b.setup + command, Env: browser.Env, Timeout: browserTimeout})
	if err != nil {
		return "", err
	}
	if res.TimedOut {
		return "", fmt.Errorf("browser command timed out after %s\n%s", browserTimeout, res.Output)
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("browser command failed (exit %d)\n%s", res.ExitCode, res.Output)
	}
	return res.Output, nil
}

// install sets up agent-browser in the chat's sandbox the first time.
func (b *Browser) install(ctx context.Context, chatID string, env sandbox.Environment) error {
	b.mu.Lock()
	done := b.installed[chatID]
	b.mu.Unlock()
	if done {
		return nil
	}
	res, err := env.Exec(ctx, sandbox.ExecRequest{Command: browser.InstallScript, Timeout: installTimeout})
	if err != nil {
		return err
	}
	if res.TimedOut || res.ExitCode != 0 {
		return errors.New("installing the browser failed:\n" + res.Output)
	}
	b.mu.Lock()
	b.installed[chatID] = true
	b.mu.Unlock()
	return nil
}

func text(s string) *schema.ToolResult {
	return &schema.ToolResult{Parts: []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: s}}}
}
