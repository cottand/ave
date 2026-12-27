package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/cottand/ave/internal/browser"
	"github.com/cottand/ave/internal/sandbox"
	"github.com/cottand/ave/internal/sandbox/local"
)

// fakeJPEG is the stand-in agent-browser's screenshot.
var fakeJPEG = []byte{0xff, 0xd8, 0xff, 0xe0, 'f', 'a', 'k', 'e'}

// fakePage is what the stand-in agent-browser's eval prints: a rendered page
// with relative links.
var fakePage, _ = json.Marshal(map[string]string{
	"url":   "https://example.com/otters",
	"title": "Otters",
	"html": `<html><head><title>Otters</title></head><body>
<nav><a href="/">Home</a> <a href="/about">About</a></nav>
<article><h1>Otters</h1><p>` + strings.Repeat("Otters hold hands while they sleep so they don't drift apart. ", 10) + `</p>
<p>See <a href="/more">more</a>.</p><p><img src="/otter.jpg" alt="otter"></p></article></body></html>`,
})

// fakeAgentBrowser installs a stand-in agent-browser under a fake HOME: it
// logs each invocation's arguments, one per line, writes a screenshot and
// evaluates scripts to fakePage.
func fakeAgentBrowser(t *testing.T) (log string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".ave", "agent-browser")
	bin := filepath.Join(dir, "node_modules", ".bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".installed"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	log = filepath.Join(home, "calls.log")
	jpeg := filepath.Join(home, "shot.jpg")
	if err := os.WriteFile(jpeg, fakeJPEG, 0o644); err != nil {
		t.Fatal(err)
	}
	pageJSON := filepath.Join(home, "page.json")
	if err := os.WriteFile(pageJSON, fakePage, 0o644); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
{ for a in "$@"; do printf '%s\n' "$a"; done; echo ---; } >> ` + log + `
printf 'profile=%s\nargs=%s\ntz=%s\n' "$AGENT_BROWSER_PROFILE" "$AGENT_BROWSER_ARGS" "$TZ" > ` + filepath.Join(home, "env.log") + `
case "$1" in
  snapshot) echo '- button "Go" [ref=e1]' ;;
  screenshot) for a in "$@"; do last="$a"; done; cp ` + jpeg + ` "$last"; echo '[1] button "Go"' ;;
  get) echo "https://example.com/" ;;
  eval) cat ` + pageJSON + ` ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "agent-browser"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return log
}

func newBrowserTool(t *testing.T) (*Browser, *browser.Lease, context.Context) {
	t.Helper()
	lease := browser.NewLease()
	opts := browser.Options{Locale: "fr-FR", Timezone: "Europe/Paris"}
	return NewBrowser(&local.Provider{Root: t.TempDir()}, lease, opts), lease, sandbox.WithChat(t.Context(), "chat_1")
}

func runBrowser(t *testing.T, b *Browser, ctx context.Context, in BrowserInput) *schema.ToolResult {
	t.Helper()
	args, _ := json.Marshal(in)
	res, err := b.InvokableRun(ctx, &schema.ToolArgument{Text: string(args)})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func calls(t *testing.T, log string) []string {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range strings.Split(strings.TrimSpace(string(b)), "---") {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, strings.ReplaceAll(c, "\n", " "))
		}
	}
	return out
}

func TestBrowserActions(t *testing.T) {
	log := fakeAgentBrowser(t)
	b, _, ctx := newBrowserTool(t)

	res := runBrowser(t, b, ctx, BrowserInput{Action: "open", URL: "https://example.com/?a=1&b='2'"})
	if got := res.Parts[0].Text; !strings.Contains(got, `[ref=e1]`) {
		t.Fatalf("open should return a fresh snapshot, got %q", got)
	}
	runBrowser(t, b, ctx, BrowserInput{Action: "click", Ref: "e3"})
	runBrowser(t, b, ctx, BrowserInput{Action: "fill", Ref: "@e2", Text: `it's "quoted"`})
	runBrowser(t, b, ctx, BrowserInput{Action: "click_xy", X: 120, Y: 340})
	runBrowser(t, b, ctx, BrowserInput{Action: "get_url"})

	want := []string{
		"open -- https://example.com/?a=1&b='2'", "snapshot -i",
		"click @e3", "snapshot -i",
		`fill @e2 -- it's "quoted"`, "snapshot -i",
		"mouse move 120 340", "mouse down", "mouse up", "snapshot -i",
		"get url",
	}
	if got := calls(t, log); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("agent-browser calls:\n%v\nwant\n%v", got, want)
	}
}

func TestBrowserScreenshot(t *testing.T) {
	fakeAgentBrowser(t)
	b, _, ctx := newBrowserTool(t)

	res := runBrowser(t, b, ctx, BrowserInput{Action: "screenshot", Annotate: true})
	if len(res.Parts) != 2 || !strings.Contains(res.Parts[0].Text, `button "Go"`) {
		t.Fatalf("screenshot should return the legend and an image, got %+v", res.Parts)
	}
	img := res.Parts[1].Image
	if res.Parts[1].Type != schema.ToolPartTypeImage || img == nil || img.MIMEType != "image/jpeg" {
		t.Fatalf("unexpected image part: %+v", res.Parts[1])
	}
	if data, _ := base64.StdEncoding.DecodeString(*img.Base64Data); string(data) != string(fakeJPEG) {
		t.Fatal("the image should be the screenshot file's contents")
	}
}

func TestBrowserRefusedWhileUserHasControl(t *testing.T) {
	log := fakeAgentBrowser(t)
	b, lease, ctx := newBrowserTool(t)
	lease.Take("chat_1", t)

	res := runBrowser(t, b, ctx, BrowserInput{Action: "click", Ref: "e1"})
	if !strings.Contains(res.Parts[0].Text, "taken control") {
		t.Fatalf("expected a refusal, got %q", res.Parts[0].Text)
	}
	if _, err := os.Stat(log); err == nil {
		t.Fatal("no browser command should run while the user has control")
	}

	lease.Release("chat_1", t)
	runBrowser(t, b, ctx, BrowserInput{Action: "snapshot"})
	if got := calls(t, log); len(got) != 1 || got[0] != "snapshot -i -u" {
		t.Fatalf("after handing back the agent can act again, got %v", got)
	}
}

func TestBrowserMissingArguments(t *testing.T) {
	fakeAgentBrowser(t)
	b, _, ctx := newBrowserTool(t)
	args, _ := json.Marshal(BrowserInput{Action: "open"})
	if _, err := b.InvokableRun(ctx, &schema.ToolArgument{Text: string(args)}); err == nil || !strings.Contains(err.Error(), "needs url") {
		t.Fatalf("open without a url should fail clearly, got %v", err)
	}
	args, _ = json.Marshal(BrowserInput{Action: "get_text"})
	if _, err := b.InvokableRun(ctx, &schema.ToolArgument{Text: string(args)}); err == nil || !strings.Contains(err.Error(), "needs ref") {
		t.Fatalf("get_text reads an element; the page is read with read, got %v", err)
	}
}

func TestBrowserRead(t *testing.T) {
	log := fakeAgentBrowser(t)
	b, _, ctx := newBrowserTool(t)

	out := runBrowser(t, b, ctx, BrowserInput{Action: "read"}).Parts[0].Text
	if !strings.Contains(out, "Title: Otters") || !strings.Contains(out, "URL: https://example.com/otters") ||
		!strings.Contains(out, "hold hands") || !strings.Contains(out, "[more](https://example.com/more)") {
		t.Fatalf("read should return the page as markdown with absolute links, got:\n%s", out)
	}
	if strings.Contains(out, "About") || strings.Contains(out, "otter.jpg") {
		t.Fatalf("read keeps the main content without images by default, got:\n%s", out)
	}
	if got := calls(t, log); len(got) != 1 || !strings.HasPrefix(got[0], "eval -b ") {
		t.Fatalf("read should evaluate the page once, got %v", got)
	}

	whole := runBrowser(t, b, ctx, BrowserInput{Action: "read", Whole: true}).Parts[0].Text
	if !strings.Contains(whole, "[About](https://example.com/about)") {
		t.Fatalf("a whole read keeps the navigation, got:\n%s", whole)
	}

	images := runBrowser(t, b, ctx, BrowserInput{Action: "read", Images: true}).Parts[0].Text
	if !strings.Contains(images, "![otter](https://example.com/otter.jpg)") {
		t.Fatalf("include_image_links keeps images, got:\n%s", images)
	}

	first := runBrowser(t, b, ctx, BrowserInput{Action: "read", MaxChars: 100}).Parts[0].Text
	if !strings.Contains(first, "call again with offset 100") {
		t.Fatalf("a long page should be paged, got:\n%s", first)
	}
}

func TestBrowserLaunchSettings(t *testing.T) {
	log := fakeAgentBrowser(t)
	b, _, ctx := newBrowserTool(t)
	runBrowser(t, b, ctx, BrowserInput{Action: "snapshot"})

	got, err := os.ReadFile(filepath.Join(filepath.Dir(log), "env.log"))
	if err != nil {
		t.Fatal(err)
	}
	want := "profile=" + filepath.Join(os.Getenv("HOME"), ".ave", "browser-profile") + "\n" +
		"args=--disable-blink-features=AutomationControlled\n--window-size=960,1087\n--screen-info={1920x1200}\n--lang=fr-FR\n--accept-lang=fr-FR,fr\n" +
		"tz=Europe/Paris\n"
	if string(got) != want {
		t.Fatalf("agent-browser env:\n%s\nwant\n%s", got, want)
	}
}
