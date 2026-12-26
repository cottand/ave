package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"

	"github.com/cottand/ave/internal/sandbox"
	"github.com/cottand/ave/internal/store"
)

const (
	ChatSearchName = "chat_search"

	maxAroundText = 4000
	aroundEach    = 3
)

// ChatSearchPrompt tells the model about older history.
const ChatSearchPrompt = "Long chats are summarised: a summary stands in for older history. The full history, " +
	"including your earlier tool calls and their results, stays searchable with chat_search; use it to find exact " +
	"details (numbers, names, links, file paths, what was decided) rather than guessing from the summary."

// NewChatSearch returns the tool that searches the chat's full history.
func NewChatSearch(st *store.Store) (tool.InvokableTool, error) {
	return utils.InferTool(ChatSearchName,
		"Search this chat's full history: messages, your tool calls with their results, and summaries, including "+
			"what older summaries left out. Give a query to find matches, best first; then give a result's source_id "+
			"to read it in full with what came just before and after.",
		func(ctx context.Context, in ChatSearchInput) (string, error) {
			chatID, err := sandbox.ChatFrom(ctx)
			if err != nil {
				return "", err
			}
			if in.SourceID != "" {
				return around(ctx, st, chatID, in.SourceID)
			}
			if strings.TrimSpace(in.Query) == "" {
				return "", errors.New("give a query, or a source_id to read")
			}
			f := store.SearchFilter{Kind: in.Kind, Limit: in.Limit}
			for _, d := range []struct {
				value string
				into  *time.Time
			}{{in.After, &f.After}, {in.Before, &f.Before}} {
				if d.value == "" {
					continue
				}
				t, err := time.Parse(time.RFC3339, d.value)
				if err != nil {
					if t, err = time.Parse(time.DateOnly, d.value); err != nil {
						return "", fmt.Errorf("invalid time %q: use RFC 3339 or YYYY-MM-DD", d.value)
					}
				}
				*d.into = t
			}
			hits, err := st.Search(ctx, chatID, in.Query, f)
			if err != nil {
				return "", err
			}
			if len(hits) == 0 {
				return "No matches. Try fewer or different words.", nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "%d matches, best first:\n", len(hits))
			for _, h := range hits {
				fmt.Fprintf(&b, "\n- %s, %s, source_id %s:\n  %s", h.At.UTC().Format("2006-01-02 15:04 UTC"), h.Kind, h.SourceID,
					strings.ReplaceAll(h.Snippet, "\n", " "))
			}
			return b.String(), nil
		})
}

type ChatSearchInput struct {
	Query    string `json:"query,omitempty" jsonschema:"description=Words to find; all must appear. Put a phrase in double quotes"`
	Kind     string `json:"kind,omitempty" jsonschema:"enum=user,enum=bot,enum=tool,enum=summary,description=Only user messages, your replies, tool calls or summaries"`
	After    string `json:"after,omitempty" jsonschema:"description=Only from this time on: RFC 3339 or YYYY-MM-DD"`
	Before   string `json:"before,omitempty" jsonschema:"description=Only up to this time: RFC 3339 or YYYY-MM-DD"`
	Limit    int    `json:"limit,omitempty" jsonschema:"description=Results to return. Default 10, at most 50"`
	SourceID string `json:"source_id,omitempty" jsonschema:"description=Read this result in full, with the entries around it"`
}

func around(ctx context.Context, st *store.Store, chatID, sourceID string) (string, error) {
	entries, at, err := st.Around(ctx, chatID, sourceID, aroundEach)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for i, e := range entries {
		text := e.Text
		if i != at && utf8.RuneCountInString(text) > maxAroundText/4 {
			text = string([]rune(text)[:maxAroundText/4]) + "…"
		} else if utf8.RuneCountInString(text) > maxAroundText {
			text = string([]rune(text)[:maxAroundText]) + "…"
		}
		marker := ""
		if i == at {
			marker = " (the result)"
		}
		fmt.Fprintf(&b, "--- %s, %s, source_id %s%s\n%s\n\n", e.At.UTC().Format("2006-01-02 15:04 UTC"), e.Kind, e.SourceID, marker, text)
	}
	return strings.TrimSpace(b.String()), nil
}
