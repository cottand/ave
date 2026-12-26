package turns

import (
	"strings"
	"sync"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/cottand/ave/internal/agent"
)

// summarizing replies to every message with a large context, and writes a
// summary when asked to.
type summarizing struct {
	mu        sync.Mutex
	summaries []string
}

func (s *summarizing) reply(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
	if strings.Contains(agent.Text(input[0]), "You compress the history") {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.summaries = append(s.summaries, agent.Text(input[1]))
		return agent.AssistantMessage("SUMMARY " + strings.Repeat("I", len(s.summaries))), nil
	}
	m := agent.AssistantMessage("reply to " + lastText(input))
	m.ResponseMeta = &schema.AgenticResponseMeta{TokenUsage: &schema.TokenUsage{PromptTokens: 90, CompletionTokens: 10}}
	return m, nil
}

func TestSummarisesPastTheThreshold(t *testing.T) {
	s := &summarizing{}
	f := setup(t, s.reply)
	f.runner.opts.SummarizeThreshold = 100
	f.start(t)
	for _, text := range []string{"one", "two", "three", "four", "five"} {
		f.send(t, text)
		f.runner.Wait()
	}

	sum, err := f.st.LatestSummary(t.Context(), f.chat.ID)
	if err != nil || sum == nil || sum.Text != "SUMMARY III" || sum.TokensBefore != 100 {
		t.Fatalf("latest summary = %+v, %v", sum, err)
	}
	// Turn three summarised turn one; turn four folded that into a summary
	// of turns one and two; turn five summarised up to three.
	s.mu.Lock()
	if len(s.summaries) != 3 || !strings.Contains(s.summaries[1], "SUMMARY I") || !strings.Contains(s.summaries[1], "two") {
		t.Fatalf("summaries should fold in the previous one: %q", s.summaries)
	}
	s.mu.Unlock()

	calls := f.model.Calls()
	last := calls[len(calls)-1]
	var seen []string
	for _, m := range last[1:] {
		seen = append(seen, agent.Text(m))
	}
	history := strings.Join(seen, "\n")
	if !strings.Contains(history, `source="summary"`) || !strings.Contains(history, "SUMMARY III") {
		t.Fatalf("the transcript should start from the summary: %s", history)
	}
	for _, gone := range []string{"\none\n", "\ntwo\n", "\nthree\n"} {
		if strings.Contains(history, gone) {
			t.Fatalf("summarised turns should not be replayed (%q): %s", gone, history)
		}
	}
	if !strings.Contains(history, "\nfour\n") || !strings.Contains(history, "\nfive\n") {
		t.Fatalf("recent turns stay word for word: %s", history)
	}
	if msgs := f.messages(t); len(msgs) != 10 {
		t.Fatalf("summaries never delete messages, got %d", len(msgs))
	}
}

func TestNoSummaryBelowTheThreshold(t *testing.T) {
	s := &summarizing{}
	f := setup(t, s.reply)
	f.runner.opts.SummarizeThreshold = 1000
	f.start(t)
	for _, text := range []string{"one", "two", "three", "four"} {
		f.send(t, text)
		f.runner.Wait()
	}
	if sum, _ := f.st.LatestSummary(t.Context(), f.chat.ID); sum != nil {
		t.Fatalf("no summary below the threshold, got %+v", sum)
	}
}
