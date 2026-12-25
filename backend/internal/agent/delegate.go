package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/schema"
)

const DelegateName = "delegate"

// ResearchPrompt is the system prompt of delegated research.
const ResearchPrompt = "You are a research assistant working for another AI agent, not talking to a user. Do the task " +
	"you are given with your tools, then reply with a complete, self-contained report: the findings, with the URLs or " +
	"files they came from, and anything you couldn't find out. Be thorough but concise; your reply is all the other " +
	"agent sees."

// NewDelegate returns a tool that hands a research task to sub, a separate
// agent with its own context, and returns only its report. sub must not need
// approvals: give it read-only tools and no approver.
func NewDelegate(sub *Agent) (tool.InvokableTool, error) {
	return utils.InferTool(DelegateName,
		"Hand a self-contained research task to a helper agent with its own context, which can search the web, "+
			"read pages and read files on the machine, and get back only its report. Use it for research that needs "+
			"many searches or long pages, to keep your own context small. The helper sees nothing of this chat, so "+
			"say everything it needs in the task.",
		func(ctx context.Context, in DelegateInput) (string, error) {
			task := strings.TrimSpace(in.Task)
			if task == "" {
				return "", errors.New("the task can't be empty")
			}
			// The helper's tool calls aren't this turn's steps.
			ctx = WithProgress(ctx, nil)
			res, err := sub.Reply(ctx, []*schema.AgenticMessage{UserMessage(task)}, ChoiceFrom(ctx), "")
			if err != nil {
				return "", fmt.Errorf("the helper failed: %w", err)
			}
			if res.Interrupted != nil {
				return "", errors.New("the helper needed an approval, which delegated tasks can't ask for")
			}
			var b strings.Builder
			b.WriteString(res.Text)
			if len(res.Citations) > 0 {
				b.WriteString("\n\nSources:")
				for _, c := range res.Citations {
					fmt.Fprintf(&b, "\n- %s %s", c.Title, c.URL)
				}
			}
			calls := "tool calls"
			if len(res.Steps) == 1 {
				calls = "tool call"
			}
			fmt.Fprintf(&b, "\n\n(The helper made %d %s.)", len(res.Steps), calls)
			return b.String(), nil
		})
}

type DelegateInput struct {
	Task string `json:"task" jsonschema:"description=The research task, with all the context the helper needs"`
}
