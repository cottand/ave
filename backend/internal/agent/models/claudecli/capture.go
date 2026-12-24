package claudecli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/cloudwego/eino/schema"
	"github.com/cloudwego/eino/schema/claude"
)

// capture rebuilds the assistant message from the Messages API's SSE stream as
// the relay passes it to the CLI.
type capture struct {
	mu      sync.Mutex
	pending []byte
	msg     anthropic.Message
	started bool
	done    bool
	err     error
}

func (c *capture) feed(p []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending = append(c.pending, p...)
	for {
		i := bytes.IndexByte(c.pending, '\n')
		if i < 0 {
			return
		}
		line := bytes.TrimSpace(c.pending[:i])
		c.pending = c.pending[i+1:]
		data, ok := bytes.CutPrefix(line, []byte("data:"))
		if !ok || c.err != nil {
			continue
		}
		c.event(bytes.TrimSpace(data))
	}
}

func (c *capture) event(data []byte) {
	var ev anthropic.MessageStreamEventUnion
	if err := ev.UnmarshalJSON(data); err != nil {
		c.err = fmt.Errorf("parsing stream event: %w", err)
		return
	}
	switch ev.Type {
	case "error":
		c.err = fmt.Errorf("claude stream error: %s", streamErrorMessage(data))
		return
	case "message_start":
		c.started = true
	case "message_stop":
		c.done = true
	}
	if !c.started {
		return
	}
	if err := c.msg.Accumulate(ev); err != nil {
		c.err = fmt.Errorf("accumulating stream: %w", err)
	}
}

func streamErrorMessage(data []byte) string {
	var e struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &e) != nil || e.Error.Message == "" {
		return string(data)
	}
	return e.Error.Type + ": " + e.Error.Message
}

// message converts the captured reply to an Eino assistant message.
func (c *capture) message() (*schema.AgenticMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return nil, c.err
	}
	if !c.done {
		return nil, errors.New("claude response ended before message_stop")
	}
	if c.msg.StopReason == anthropic.StopReasonRefusal {
		return nil, errors.New("claude refused to answer")
	}

	out := &schema.AgenticMessage{Role: schema.AgenticRoleTypeAssistant}
	for _, b := range c.msg.Content {
		switch v := b.AsAny().(type) {
		case anthropic.TextBlock:
			out.ContentBlocks = append(out.ContentBlocks, schema.NewContentBlock(&schema.AssistantGenText{Text: v.Text}))
		case anthropic.ThinkingBlock:
			out.ContentBlocks = append(out.ContentBlocks, schema.NewContentBlock(&schema.Reasoning{Text: v.Thinking, Signature: v.Signature}))
		case anthropic.ToolUseBlock:
			out.ContentBlocks = append(out.ContentBlocks, schema.NewContentBlock(&schema.FunctionToolCall{
				CallID:    v.ID,
				Name:      strings.TrimPrefix(v.Name, toolPrefix),
				Arguments: string(v.Input),
			}))
		}
	}

	u := c.msg.Usage
	cached, written := int(u.CacheReadInputTokens), int(u.CacheCreationInputTokens)
	prompt := int(u.InputTokens) + cached + written
	out.ResponseMeta = &schema.AgenticResponseMeta{
		TokenUsage: &schema.TokenUsage{
			PromptTokens:       prompt,
			PromptTokenDetails: schema.PromptTokenDetails{CachedTokens: cached, CacheWriteTokens: written},
			CompletionTokens:   int(u.OutputTokens),
			TotalTokens:        prompt + int(u.OutputTokens),
		},
		ClaudeExtension: &claude.ResponseMetaExtension{
			ID:         c.msg.ID,
			StopReason: string(c.msg.StopReason),
		},
	}
	return out, nil
}

func (c *capture) hasToolUse() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, b := range c.msg.Content {
		if b.Type == "tool_use" {
			return true
		}
	}
	return false
}
