package agent

import (
	"strings"

	"github.com/cloudwego/eino/schema"
)

func UserMessage(text string) *schema.AgenticMessage {
	return schema.UserAgenticMessage(text)
}

func AssistantMessage(text string) *schema.AgenticMessage {
	return &schema.AgenticMessage{
		Role:          schema.AgenticRoleTypeAssistant,
		ContentBlocks: []*schema.ContentBlock{schema.NewContentBlock(&schema.AssistantGenText{Text: text})},
	}
}

func ToolCallMessage(callID, name, arguments string) *schema.AgenticMessage {
	return &schema.AgenticMessage{
		Role: schema.AgenticRoleTypeAssistant,
		ContentBlocks: []*schema.ContentBlock{schema.NewContentBlock(&schema.FunctionToolCall{
			CallID:    callID,
			Name:      name,
			Arguments: arguments,
		})},
	}
}

// Text joins the plain text of a message: user input, generated text and tool
// result text.
func Text(m *schema.AgenticMessage) string {
	var parts []string
	for _, b := range m.ContentBlocks {
		switch {
		case b.UserInputText != nil:
			parts = append(parts, b.UserInputText.Text)
		case b.AssistantGenText != nil:
			parts = append(parts, b.AssistantGenText.Text)
		case b.FunctionToolResult != nil:
			parts = append(parts, toolResultText(b.FunctionToolResult))
		}
	}
	return strings.Join(parts, "")
}

func toolResultText(r *schema.FunctionToolResult) string {
	var b strings.Builder
	for _, c := range r.Content {
		if c.Text != nil {
			b.WriteString(c.Text.Text)
		}
	}
	return b.String()
}
