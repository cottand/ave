package claudecli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/cloudwego/eino/schema"
)

// frame is one stream-json input line: a user or assistant message the CLI
// adds to its conversation. Only the last user frame queries the model.
type frame struct {
	Type         string       `json:"type"`
	Message      frameMessage `json:"message"`
	TextNotTyped bool         `json:"text_not_typed,omitempty"`
	ShouldQuery  *bool        `json:"shouldQuery,omitempty"`
}

type frameMessage struct {
	Role    string  `json:"role"`
	Content []block `json:"content"`
}

// block is an Anthropic Messages API content block.
type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	Thinking  string          `json:"thinking,omitempty"`
	Signature string          `json:"signature,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	// Content is a tool result's text, or its blocks when it has images.
	Content any          `json:"content,omitempty"`
	Source  *imageSource `json:"source,omitempty"`
}

type imageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

var anthropicToolID = regexp.MustCompile(`^toolu_[A-Za-z0-9_-]+$`)

// toolUseID keeps Anthropic tool IDs and maps any other provider's ID to a
// stable one the API accepts.
func toolUseID(id string) string {
	if anthropicToolID.MatchString(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return "toolu_ave_" + hex.EncodeToString(sum[:12])
}

// buildFrames splits an Eino conversation into the system prompt and the CLI's
// input frames, merging consecutive messages from the same side.
func buildFrames(input []*schema.AgenticMessage) (string, []frame, error) {
	var system []string
	var frames []frame
	for _, m := range input {
		if m.Role == schema.AgenticRoleTypeSystem {
			for _, b := range m.ContentBlocks {
				if b.UserInputText != nil {
					system = append(system, b.UserInputText.Text)
				}
			}
			continue
		}

		blocks, err := toBlocks(m)
		if err != nil {
			return "", nil, err
		}
		if len(blocks) == 0 {
			continue
		}
		role := string(m.Role)
		if n := len(frames); n > 0 && frames[n-1].Type == role {
			frames[n-1].Message.Content = append(frames[n-1].Message.Content, blocks...)
			continue
		}
		frames = append(frames, frame{Type: role, Message: frameMessage{Role: role, Content: blocks}})
	}

	if len(frames) == 0 || frames[len(frames)-1].Type != "user" {
		return "", nil, errors.New("conversation must end with a user message")
	}
	for i := range frames {
		if frames[i].Type == "user" {
			frames[i].TextNotTyped = true
			if i < len(frames)-1 {
				noQuery := false
				frames[i].ShouldQuery = &noQuery
			}
		}
	}
	return strings.Join(system, "\n\n"), frames, nil
}

func toBlocks(m *schema.AgenticMessage) ([]block, error) {
	var out []block
	for _, b := range m.ContentBlocks {
		switch {
		case b.UserInputText != nil:
			if b.UserInputText.Text != "" {
				out = append(out, block{Type: "text", Text: b.UserInputText.Text})
			}
		case b.AssistantGenText != nil:
			if b.AssistantGenText.Text != "" {
				out = append(out, block{Type: "text", Text: b.AssistantGenText.Text})
			}
		case b.Reasoning != nil:
			// Thinking can only be replayed with the signature that proves it.
			if b.Reasoning.Signature != "" {
				out = append(out, block{Type: "thinking", Thinking: b.Reasoning.Text, Signature: b.Reasoning.Signature})
			}
		case b.FunctionToolCall != nil:
			input := json.RawMessage(b.FunctionToolCall.Arguments)
			if len(strings.TrimSpace(b.FunctionToolCall.Arguments)) == 0 {
				input = json.RawMessage("{}")
			}
			if !json.Valid(input) {
				return nil, fmt.Errorf("tool call %s has invalid JSON arguments", b.FunctionToolCall.Name)
			}
			out = append(out, block{
				Type:  "tool_use",
				ID:    toolUseID(b.FunctionToolCall.CallID),
				Name:  toolPrefix + b.FunctionToolCall.Name,
				Input: input,
			})
		case b.FunctionToolResult != nil:
			out = append(out, block{
				Type:      "tool_result",
				ToolUseID: toolUseID(b.FunctionToolResult.CallID),
				Content:   toolResultContent(b.FunctionToolResult),
			})
		default:
			return nil, fmt.Errorf("claude CLI model does not support %s content", b.Type)
		}
	}
	return out, nil
}

// toolResultContent is a tool result's text, or text and image blocks when the
// result has images (e.g. browser screenshots).
func toolResultContent(r *schema.FunctionToolResult) any {
	var text strings.Builder
	var blocks []block
	hasImage := false
	for _, c := range r.Content {
		switch {
		case c.Text != nil:
			text.WriteString(c.Text.Text)
			if c.Text.Text != "" {
				blocks = append(blocks, block{Type: "text", Text: c.Text.Text})
			}
		case c.Image != nil && c.Image.Base64Data != "":
			hasImage = true
			mime := c.Image.MIMEType
			if mime == "" {
				mime = "image/png"
			}
			blocks = append(blocks, block{Type: "image", Source: &imageSource{Type: "base64", MediaType: mime, Data: c.Image.Base64Data}})
		}
	}
	if !hasImage {
		return text.String()
	}
	return blocks
}
