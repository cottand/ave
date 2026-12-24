// Package fake provides Eino models for development and tests without an API key.
package fake

import (
	"context"
	"sync"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/cottand/ave/internal/agent"
)

// Echo replies "echo: <last user message>" after Delay.
type Echo struct {
	Delay time.Duration
}

func NewEcho() *Echo {
	return &Echo{Delay: time.Second}
}

func (e *Echo) Generate(ctx context.Context, input []*schema.AgenticMessage, _ ...model.Option) (*schema.AgenticMessage, error) {
	select {
	case <-time.After(e.Delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var last string
	for _, m := range input {
		if m.Role == schema.AgenticRoleTypeUser {
			last = agent.Text(m)
		}
	}
	return agent.AssistantMessage("echo: " + last), nil
}

func (e *Echo) Stream(ctx context.Context, input []*schema.AgenticMessage, opts ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	return stream(e.Generate(ctx, input, opts...))
}

// Scripted answers each call with Reply, recording the inputs it was given.
type Scripted struct {
	Reply func(n int, input []*schema.AgenticMessage) (*schema.AgenticMessage, error)

	mu      sync.Mutex
	calls   [][]*schema.AgenticMessage
	choices []agent.Choice
}

func (s *Scripted) Generate(_ context.Context, input []*schema.AgenticMessage, opts ...model.Option) (*schema.AgenticMessage, error) {
	var choice agent.Choice
	if m := model.GetCommonOptions(&model.Options{}, opts...).Model; m != nil {
		choice.Model = *m
	}
	choice.Effort = agent.GetModelOptions(opts...).Effort
	s.mu.Lock()
	s.calls = append(s.calls, input)
	s.choices = append(s.choices, choice)
	n := len(s.calls)
	s.mu.Unlock()
	return s.Reply(n, input)
}

func (s *Scripted) Stream(ctx context.Context, input []*schema.AgenticMessage, opts ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	return stream(s.Generate(ctx, input, opts...))
}

// Choices returns the model and effort each call asked for.
func (s *Scripted) Choices() []agent.Choice {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]agent.Choice(nil), s.choices...)
}

// Calls returns the inputs of every call so far.
func (s *Scripted) Calls() [][]*schema.AgenticMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]*schema.AgenticMessage(nil), s.calls...)
}

func stream(m *schema.AgenticMessage, err error) (*schema.StreamReader[*schema.AgenticMessage], error) {
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.AgenticMessage{m}), nil
}
