// Package fake is an agent that echoes the last user message, for development
// and tests without an API key.
package fake

import (
	"context"
	"time"

	"github.com/cottand/ave/internal/agent"
)

type Agent struct {
	Delay time.Duration
}

func New() *Agent {
	return &Agent{Delay: time.Second}
}

func (a *Agent) Info() agent.Info {
	return agent.Info{Kind: "fake", Model: "echo", BotName: "Echo"}
}

func (a *Agent) Reply(ctx context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
	select {
	case <-time.After(a.Delay):
	case <-ctx.Done():
		return agent.Result{}, ctx.Err()
	}

	var last string
	for _, m := range req.Messages {
		if m.Role == agent.RoleUser {
			last = m.Text
		}
	}
	return agent.Result{Text: "echo: " + last}, nil
}
