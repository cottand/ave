// Package guard decides whether the agent's tool calls may run: by the chat's
// mode, its "always allow" rules, a list of dangerous patterns and, in auto
// mode, a classifier model. Calls that need the user pause the run until they
// answer.
package guard

import (
	"context"
	"encoding/json"
	"path"
	"regexp"
	"strings"
)

type Mode string

const (
	// ModeAsk asks before any tool that changes something.
	ModeAsk Mode = "ask"
	// ModeAuto lets a classifier allow what fits the user's request, asking
	// about the rest.
	ModeAuto Mode = "auto"
	// ModeYOLO never asks.
	ModeYOLO Mode = "yolo"
)

var Modes = []Mode{ModeAsk, ModeAuto, ModeYOLO}

// ModeSetting is the chat setting holding the mode.
const ModeSetting = "tools.approval.mode"

const DefaultMode = ModeAsk

func ParseMode(s string) (Mode, bool) {
	for _, m := range Modes {
		if string(m) == s {
			return m, true
		}
	}
	return "", false
}

// readOnly tools only look at things, so no mode asks about them.
var readOnly = map[string]bool{
	"web_search": true, "web_fetch": true, "read_file": true, "list_wakeups": true, "todo": true, "share_file": true,
	"ask_user": true, "chat_search": true,
	// The helper agent only has read-only tools.
	"delegate": true,
}

// readOnlyActions are the actions of multi-action tools that only look.
var readOnlyActions = map[string]map[string]bool{
	"browser": {"snapshot": true, "read": true, "get_text": true, "get_url": true, "screenshot": true},
	"memory":  {"read": true},
	"process": {"list": true, "output": true, "wait": true},
}

func isReadOnly(c Call) bool {
	if readOnly[c.Tool] {
		return true
	}
	if actions, ok := readOnlyActions[c.Tool]; ok {
		var args struct {
			Action string `json:"action"`
		}
		_ = json.Unmarshal([]byte(c.Arguments), &args)
		return actions[args.Action]
	}
	return false
}

// Rule allows a tool in a chat: every call, or only calls with exactly these
// arguments.
type Rule struct {
	Tool      string
	Arguments string
}

func (r Rule) Matches(c Call) bool {
	return r.Tool == c.Tool && (r.Arguments == "" || r.Arguments == NormalizeArguments(c.Arguments))
}

// NormalizeArguments makes equal JSON arguments compare equal.
func NormalizeArguments(args string) string {
	var v any
	if json.Unmarshal([]byte(args), &v) != nil {
		return strings.TrimSpace(args)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return strings.TrimSpace(args)
	}
	return string(b)
}

// Run is what a turn's tool calls are checked against.
type Run struct {
	ChatID string
	TurnID string
	Mode   Mode
	Rules  []Rule
	// Request is what the user asked for in this turn, for the classifier.
	Request string
}

type runKey struct{}

func WithRun(ctx context.Context, r Run) context.Context {
	return context.WithValue(ctx, runKey{}, r)
}

func RunFrom(ctx context.Context) (Run, bool) {
	r, ok := ctx.Value(runKey{}).(Run)
	return r, ok
}

type pattern struct {
	re     *regexp.Regexp
	reason string
}

// dangerous are shell commands auto mode always asks about: they reach outside
// the Sprite, can't be undone, or escalate privileges.
var dangerous = []pattern{
	{regexp.MustCompile(`\brm\s+(-[a-zA-Z]*[rf][a-zA-Z]*\s+)+(/|~|\*|\$HOME)(\s|/?$|/\*)`), "deletes the home or root directory"},
	{regexp.MustCompile(`(^|[;&|]\s*)(sudo|su|doas)\b`), "runs as another user"},
	{regexp.MustCompile(`\b(curl|wget)\b[^|]*\|\s*(sudo\s+)?(sh|bash|zsh|python3?)\b`), "runs a script downloaded from the internet"},
	{regexp.MustCompile(`\b(mkfs(\.\w+)?|fdisk|wipefs)\b|\bdd\s+[^|;]*\bof=`), "writes to a disk directly"},
	{regexp.MustCompile(`:\(\)\s*\{\s*:\|:&\s*\};:`), "is a fork bomb"},
	{regexp.MustCompile(`\b(chmod|chown)\s+(-[a-zA-Z]*R[a-zA-Z]*\s+)\S+\s+/(\s|$)`), "changes permissions of the whole filesystem"},
	{regexp.MustCompile(`\bgit\s+push\b[^;&|]*(--force\b|-f\b|--mirror\b|--delete\b)`), "force-pushes or deletes remote git history"},
	{regexp.MustCompile(`\bgit\s+push\b`), "pushes to a remote repository"},
	{regexp.MustCompile(`\b(ssh|scp|sftp|rsync)\b[^;&|]*\S+@\S+|\b(scp|rsync)\b[^;&|]*\s\S+:\S*`), "connects to another machine"},
	{regexp.MustCompile(`\b(crontab|systemctl|service)\b`), "changes services or scheduled jobs"},
	{regexp.MustCompile(`\bkill(all)?\s+(-\S+\s+)*-1\b|\bpkill\s+-\S*\s*\.`), "kills every process"},
	{regexp.MustCompile(`\b(nmap|masscan|hping3?|hydra)\b`), "scans or attacks other hosts"},
	{regexp.MustCompile(`(\.ssh/|\.aws/|\.config/gcloud|\.netrc|\.git-credentials)`), "touches credentials"},
}

// Dangerous reports why a call always needs the user in auto mode.
func Dangerous(c Call) (string, bool) {
	var args struct {
		Command string `json:"command"`
		Path    string `json:"path"`
	}
	_ = json.Unmarshal([]byte(c.Arguments), &args)

	switch c.Tool {
	case "shell":
		for _, p := range dangerous {
			if p.re.MatchString(args.Command) {
				return "the command " + p.reason, true
			}
		}
	case "write_file", "edit_file":
		if clean := path.Clean(args.Path); strings.HasPrefix(clean, "/") &&
			!strings.HasPrefix(clean, "/home/") && !strings.HasPrefix(clean, "/tmp/") {
			return "it changes a file outside the home directory", true
		}
	}
	return "", false
}

// Outcome is a decision made without the user.
type Outcome struct {
	Allow  bool
	By     string
	Reason string
}

// Decide applies the run's mode and rules to a call. A call that isn't
// allowed needs the user.
func Decide(ctx context.Context, run Run, call Call, classifier *Classifier) Outcome {
	switch {
	case run.Mode == ModeYOLO:
		return Outcome{Allow: true, By: "mode"}
	case isReadOnly(call):
		return Outcome{Allow: true, By: "mode", Reason: "read-only"}
	}
	for _, r := range run.Rules {
		if r.Matches(call) {
			return Outcome{Allow: true, By: "rule"}
		}
	}
	if run.Mode != ModeAuto {
		return Outcome{By: "mode", Reason: "ask mode"}
	}
	if reason, ok := Dangerous(call); ok {
		return Outcome{By: "pattern", Reason: reason}
	}
	if classifier == nil {
		return Outcome{By: "classifier", Reason: "no auto-approval model is available"}
	}
	allow, reason := classifier.Judge(ctx, run.Request, call)
	return Outcome{Allow: allow, By: "classifier", Reason: reason}
}
