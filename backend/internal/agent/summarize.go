package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/cloudwego/eino/schema"
)

// maxSummarizedToolText caps each tool call's arguments and result in what
// the summariser reads, so summarising stays far below the context limit.
const maxSummarizedToolText = 2000

const summarizePrompt = `You compress the history of a chat between a user and an AI assistant (the agent), so that the
agent can carry on without the full history. You get the previous summary, if any, then the conversation since.

Write a new summary that replaces both. Keep, concretely:
- who the user is, what they want overall, and their preferences and instructions;
- decisions made and why, and things tried that didn't work;
- facts learned that may matter later (names, numbers, URLs, file paths, IDs of wakeups, processes and files);
- the state of the work: what exists on the agent's machine, what's running, what was shared with the user;
- open tasks and questions, and what the user is waiting for.
Drop small talk and anything already superseded. Use short markdown sections and bullets, under 1500 words. Write it
for the agent, in the third person ("The user…", "The agent…"). End with one line saying the full history can be
searched with the chat_search tool.`

// Summarize writes a summary of msgs, folding in prior (an earlier summary,
// or empty), on the model choice of the turn that needs it.
func (a *Agent) Summarize(ctx context.Context, prior string, msgs []*schema.AgenticMessage, choice Choice) (string, error) {
	var b strings.Builder
	if prior != "" {
		b.WriteString("# Previous summary\n\n" + prior + "\n\n")
	}
	b.WriteString("# Conversation since\n\n" + render(msgs))

	input := []*schema.AgenticMessage{schema.SystemAgenticMessage(summarizePrompt), UserMessage(b.String())}
	out, err := a.model.Generate(ctx, input, a.modelOptions(choice)...)
	if err != nil {
		return "", fmt.Errorf("summarising: %w", cleanError(err))
	}
	text := strings.TrimSpace(Text(out))
	if text == "" {
		return "", errors.New("summarising: the model returned no summary")
	}
	return text, nil
}

// render writes messages as plain text for the summariser.
func render(msgs []*schema.AgenticMessage) string {
	var b strings.Builder
	for _, m := range msgs {
		for _, block := range m.ContentBlocks {
			switch {
			case block.UserInputText != nil:
				fmt.Fprintf(&b, "User: %s\n\n", block.UserInputText.Text)
			case block.AssistantGenText != nil:
				fmt.Fprintf(&b, "Agent: %s\n\n", block.AssistantGenText.Text)
			case block.FunctionToolCall != nil:
				fmt.Fprintf(&b, "Agent called %s(%s)\n", block.FunctionToolCall.Name, clip(block.FunctionToolCall.Arguments))
			case block.FunctionToolResult != nil:
				var text strings.Builder
				for _, c := range block.FunctionToolResult.Content {
					if c.Text != nil {
						text.WriteString(c.Text.Text)
					} else if c.Image != nil {
						text.WriteString("[image]")
					}
				}
				fmt.Fprintf(&b, "→ %s\n\n", clip(text.String()))
			}
		}
	}
	return b.String()
}

func clip(s string) string {
	if utf8.RuneCountInString(s) <= maxSummarizedToolText {
		return s
	}
	return string([]rune(s)[:maxSummarizedToolText]) + "… [cut]"
}
