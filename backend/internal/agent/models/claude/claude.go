// Package claude is the Claude Messages API model, with an API key.
package claude

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/cloudwego/eino-ext/components/model/agenticclaude"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/config"
)

var ErrNoAPIKey = errors.New("no Claude API key configured: set ANTHROPIC_API_KEY or agent.claude.api_key")

// New returns the API model. Without a key it returns a model whose calls fail
// with ErrNoAPIKey, so the server still starts and turns show the problem.
func New(ctx context.Context, cfg config.Claude) (model.AgenticModel, error) {
	key := cfg.APIKey
	if key == "" {
		key = os.Getenv("ANTHROPIC_API_KEY")
	}
	if key == "" {
		return noKey{}, nil
	}
	m, err := agenticclaude.New(ctx, &agenticclaude.Config{APIKey: key, Model: cfg.Model, MaxTokens: cfg.MaxTokens})
	if err != nil {
		return nil, err
	}
	return withEffort{m}, nil
}

// withEffort sends ave's effort option as the API's output_config.effort.
type withEffort struct {
	model.AgenticModel
}

func (w withEffort) Generate(ctx context.Context, input []*schema.AgenticMessage, opts ...model.Option) (*schema.AgenticMessage, error) {
	return w.AgenticModel.Generate(ctx, input, effortOpts(opts)...)
}

func (w withEffort) Stream(ctx context.Context, input []*schema.AgenticMessage, opts ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	return w.AgenticModel.Stream(ctx, input, effortOpts(opts)...)
}

func effortOpts(opts []model.Option) []model.Option {
	if effort := agent.GetModelOptions(opts...).Effort; effort != "" {
		return append(slices.Clip(opts), agenticclaude.WithExtraFields(map[string]any{"output_config": map[string]any{"effort": effort}}))
	}
	return opts
}

type noKey struct{}

func (noKey) Generate(context.Context, []*schema.AgenticMessage, ...model.Option) (*schema.AgenticMessage, error) {
	return nil, ErrNoAPIKey
}

func (noKey) Stream(context.Context, []*schema.AgenticMessage, ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	return nil, ErrNoAPIKey
}
