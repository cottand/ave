// Package agent is the boundary between ave and whatever produces bot replies.
//
// Every type crossing the boundary is plain JSON-serializable data so adapters
// can later live outside the process (e.g. as Wasm plugins).
package agent

import (
	"context"
	"encoding/json"
)

type Agent interface {
	Info() Info
	// Reply answers the conversation in req. Adapters are stateless: req carries
	// the full history every time. emit receives progress events while the reply
	// is produced.
	Reply(ctx context.Context, req Request, emit func(Event)) (Result, error)
}

type Info struct {
	Kind    string `json:"kind"`
	Model   string `json:"model"`
	BotName string `json:"botName"`
}

type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

type Request struct {
	System   string    `json:"system"`
	Messages []Message `json:"messages"`
}

type Message struct {
	Role Role   `json:"role"`
	Text string `json:"text"`
}

type Result struct {
	Text      string     `json:"text"`
	Citations []Citation `json:"citations,omitempty"`
	// Raw is adapter-specific output stored verbatim for future replay.
	Raw   json.RawMessage `json:"raw,omitempty"`
	Usage Usage           `json:"usage"`
}

type Citation struct {
	URL       string `json:"url"`
	Title     string `json:"title"`
	CitedText string `json:"citedText"`
}

type Usage struct {
	InputTokens      int `json:"inputTokens"`
	OutputTokens     int `json:"outputTokens"`
	CacheReadTokens  int `json:"cacheReadTokens"`
	CacheWriteTokens int `json:"cacheWriteTokens"`
	WebSearches      int `json:"webSearches"`
}

// Event reports progress during Reply. No kinds are emitted yet; tool use and
// text deltas will be added here.
type Event struct {
	Kind string `json:"kind"`
}
