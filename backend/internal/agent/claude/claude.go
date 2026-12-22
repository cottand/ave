// Package claude implements agent.Agent with the Claude Messages API and its
// server-side web search tool.
package claude

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/config"
)

// maxContinuations bounds how often a turn paused by the server (pause_turn)
// is resumed before giving up.
const maxContinuations = 5

var ErrNoAPIKey = errors.New("no Claude API key configured: set ANTHROPIC_API_KEY or agent.claude.api_key")

type Agent struct {
	client    anthropic.Client
	model     string
	maxTokens int64
	hasKey    bool
}

func New(cfg config.Claude) *Agent {
	key := cfg.APIKey
	if key == "" {
		key = os.Getenv("ANTHROPIC_API_KEY")
	}
	return &Agent{
		client:    anthropic.NewClient(option.WithAPIKey(key)),
		model:     cfg.Model,
		maxTokens: int64(cfg.MaxTokens),
		hasKey:    key != "",
	}
}

func (a *Agent) Info() agent.Info {
	return agent.Info{Kind: "claude", Model: a.model, BotName: "Claude"}
}

func (a *Agent) Reply(ctx context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
	if !a.hasKey {
		return agent.Result{}, ErrNoAPIKey
	}

	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(a.model),
		MaxTokens: a.maxTokens,
		Messages:  toParams(req.Messages),
		Tools: []anthropic.ToolUnionParam{{
			OfWebSearchTool20260318: &anthropic.WebSearchTool20260318Param{
				MaxUses:        anthropic.Int(5),
				AllowedCallers: []string{"direct"},
			},
		}},
	}
	if system := systemPrompt(req.System); system != "" {
		params.System = []anthropic.TextBlockParam{{Text: system}}
	}

	var (
		res    agent.Result
		blocks []json.RawMessage
		text   strings.Builder
		cites  = newCitationSet()
	)
	for range maxContinuations {
		msg, err := a.client.Messages.New(ctx, params)
		if err != nil {
			return agent.Result{}, err
		}
		addUsage(&res.Usage, msg.Usage)
		for _, block := range msg.Content {
			blocks = append(blocks, json.RawMessage(block.RawJSON()))
			if tb, ok := block.AsAny().(anthropic.TextBlock); ok {
				text.WriteString(tb.Text)
				cites.add(tb.Citations)
			}
		}
		if msg.StopReason != anthropic.StopReasonPauseTurn {
			res.Text = strings.TrimSpace(text.String())
			res.Citations = cites.list
			res.Raw, err = json.Marshal(blocks)
			return res, err
		}
		params.Messages = append(params.Messages, msg.ToParam())
	}
	return agent.Result{}, errors.New("claude: turn still paused after maximum continuations")
}

func systemPrompt(base string) string {
	date := "Current date: " + time.Now().UTC().Format("Monday, 2 January 2006") + "."
	if base == "" {
		return date
	}
	return base + "\n\n" + date
}

func toParams(msgs []agent.Message) []anthropic.MessageParam {
	out := make([]anthropic.MessageParam, 0, len(msgs))
	for _, m := range msgs {
		block := anthropic.NewTextBlock(m.Text)
		if m.Role == agent.RoleAssistant {
			out = append(out, anthropic.NewAssistantMessage(block))
		} else {
			out = append(out, anthropic.NewUserMessage(block))
		}
	}
	return out
}

func addUsage(u *agent.Usage, in anthropic.Usage) {
	u.InputTokens += int(in.InputTokens)
	u.OutputTokens += int(in.OutputTokens)
	u.CacheReadTokens += int(in.CacheReadInputTokens)
	u.CacheWriteTokens += int(in.CacheCreationInputTokens)
	u.WebSearches += int(in.ServerToolUse.WebSearchRequests)
}

type citationSet struct {
	seen map[string]bool
	list []agent.Citation
}

func newCitationSet() *citationSet {
	return &citationSet{seen: map[string]bool{}}
}

func (s *citationSet) add(cs []anthropic.TextCitationUnion) {
	for _, c := range cs {
		loc, ok := c.AsAny().(anthropic.CitationsWebSearchResultLocation)
		if !ok || s.seen[loc.URL] {
			continue
		}
		s.seen[loc.URL] = true
		s.list = append(s.list, agent.Citation{URL: loc.URL, Title: loc.Title, CitedText: loc.CitedText})
	}
}
