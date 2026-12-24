package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/agent/models/claude"
	"github.com/cottand/ave/internal/agent/models/claudecli"
	"github.com/cottand/ave/internal/agent/models/fake"
	"github.com/cottand/ave/internal/agent/tools"
	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/guard"
	"github.com/cottand/ave/internal/sandbox/sprites"
	"github.com/cottand/ave/internal/server"
	"github.com/cottand/ave/internal/store"
	"github.com/cottand/ave/internal/turns"
	"github.com/spf13/cobra"
)

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start the HTTP server",
	RunE: func(cmd *cobra.Command, _ []string) error {
		dev, _ := cmd.Flags().GetBool("dev")

		cfg, err := config.Load(v)
		if err != nil {
			return fmt.Errorf("loading config: %w", err)
		}

		ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()

		st, err := store.Open(cfg.Database)
		if err != nil {
			return fmt.Errorf("opening database: %w", err)
		}
		defer st.Close()

		if err := st.Migrate(ctx); err != nil {
			return fmt.Errorf("migrating database: %w", err)
		}
		chat, err := st.EnsureDefaultChat(ctx)
		if err != nil {
			return fmt.Errorf("creating default chat: %w", err)
		}
		user, err := st.EnsureDefaultUser(ctx)
		if err != nil {
			return fmt.Errorf("creating default user: %w", err)
		}
		slog.Info("database ready", "path", cfg.Database.Path, "chat", chat.ID, "user", user.ID)

		ag, err := newAgent(ctx, cfg, st)
		if err != nil {
			return err
		}
		info := ag.Info()
		bot, err := st.EnsureBot(ctx, info.BotName)
		if err != nil {
			return fmt.Errorf("creating bot: %w", err)
		}
		slog.Info("agent ready", "kind", info.Kind, "model", info.Model, "bot", bot.ID)

		hub := turns.NewHub()
		runner := turns.New(turns.Options{
			Store:       st,
			Agent:       ag,
			Bot:         bot,
			Hub:         hub,
			Timeout:     cfg.Agent.Timeout,
			Checkpoints: st.Checkpoints(),
		})
		if err := runner.Start(ctx); err != nil {
			return fmt.Errorf("starting turn runner: %w", err)
		}
		defer runner.Wait()

		srv := &http.Server{
			Addr:    cfg.Listen.Addr(),
			Handler: server.New(server.Options{Dev: dev, Store: st, User: user, Turns: runner, Hub: hub, Catalog: ag.Catalog()}),
			// Request contexts end on shutdown so long-lived event streams close.
			BaseContext: func(net.Listener) context.Context { return ctx },
		}

		errCh := make(chan error, 1)
		go func() {
			slog.Info("listening", "addr", srv.Addr)
			errCh <- srv.ListenAndServe()
		}()

		select {
		case err := <-errCh:
			if !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		case <-ctx.Done():
		}

		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	},
}

func newAgent(ctx context.Context, cfg config.Config, st *store.Store) (*agent.Agent, error) {
	var (
		m    model.AgenticModel
		info agent.Info
		err  error
	)
	var catalog agent.Catalog
	switch cfg.Agent.Kind {
	case "claude":
		info = agent.Info{Kind: "claude", Model: cfg.Agent.Claude.Model, BotName: "Claude"}
		catalog = claudeCatalog("claude", cfg.Agent.Claude.Model)
		m, err = claude.New(ctx, cfg.Agent.Claude)
	case "claude-cli":
		info = agent.Info{Kind: "claude-cli", Model: cfg.Agent.ClaudeCLI.Model, BotName: "Claude"}
		catalog = claudeCatalog("claude-cli", cfg.Agent.ClaudeCLI.Model)
		m, err = claudecli.New(ctx, cfg.Agent.ClaudeCLI)
	case "fake":
		info = agent.Info{Kind: "fake", Model: "echo", BotName: "Echo"}
		catalog = agent.Catalog{Kind: "fake", Models: []agent.ModelChoice{{ID: "echo", Label: "Echo", Model: "echo"}}, DefaultModel: "echo"}
		m = fake.NewEcho()
	default:
		return nil, fmt.Errorf("unknown agent.kind %q (want claude, claude-cli or fake)", cfg.Agent.Kind)
	}
	if err != nil {
		return nil, fmt.Errorf("creating %s model: %w", cfg.Agent.Kind, err)
	}

	webSearch, err := tools.NewWebSearch(ctx, cfg.Tools.WebSearch.MaxResults)
	if err != nil {
		return nil, fmt.Errorf("creating web search tool: %w", err)
	}
	agentTools := []tool.BaseTool{webSearch}
	prompt := cfg.Agent.SystemPrompt

	switch cfg.Sandbox.Kind {
	case "none", "":
	case "sprites":
		provider, err := sprites.New(cfg.Sandbox.Sprites)
		if err != nil {
			return nil, err
		}
		sandboxTools, err := tools.NewSandboxTools(provider)
		if err != nil {
			return nil, fmt.Errorf("creating sandbox tools: %w", err)
		}
		agentTools = append(agentTools, sandboxTools...)
		prompt += "\n\n" + tools.SandboxPrompt
		slog.Info("sandbox ready", "kind", "sprites", "namePrefix", cfg.Sandbox.Sprites.NamePrefix)
	default:
		return nil, fmt.Errorf("unknown sandbox.kind %q (want none or sprites)", cfg.Sandbox.Kind)
	}

	var classifier *guard.Classifier
	if cfg.Agent.Kind != "fake" {
		classifier = &guard.Classifier{Model: m, ModelName: catalog.ModelName(cfg.Tools.Approval.ClassifierModel)}
	}
	return agent.New(ctx, agent.Options{
		Info:          info,
		Catalog:       catalog,
		Approver:      &guard.Service{Store: st, Classifier: classifier},
		Checkpoints:   st.Checkpoints(),
		Model:         m,
		Tools:         agentTools,
		SystemPrompt:  prompt,
		MaxIterations: cfg.Agent.MaxIterations,
	})
}

// claudeModels are the Claude models users can pick, newest first. Both the
// API and the CLI take these full names.
var claudeModels = []agent.ModelChoice{
	{ID: "fable-5-1", Label: "Fable 5.1", Model: "claude-fable-5-1"},
	{ID: "opus-5-6", Label: "Opus 5.6", Model: "claude-opus-5-6"},
	{ID: "opus-5-5", Label: "Opus 5.5", Model: "claude-opus-5-5"},
	{ID: "sonnet-5-6", Label: "Sonnet 5.6", Model: "claude-sonnet-5-6"},
	{ID: "sonnet-5-5", Label: "Sonnet 5.5", Model: "claude-sonnet-5-5"},
	{ID: "haiku-5-5", Label: "Haiku 5.5", Model: "claude-haiku-5-5"},
}

// claudeCatalog offers claudeModels with the configured model as the default,
// adding it if it isn't one of them.
func claudeCatalog(kind, configured string) agent.Catalog {
	models := slices.Clone(claudeModels)
	def := ""
	for _, m := range models {
		if m.Model == configured || m.ID == configured {
			def = m.ID
		}
	}
	if def == "" {
		def = configured
		models = append([]agent.ModelChoice{{ID: configured, Label: configured, Model: configured}}, models...)
	}
	return agent.Catalog{
		Kind:          kind,
		Models:        models,
		DefaultModel:  def,
		Efforts:       []string{"low", "medium", "high", "xhigh", "max"},
		DefaultEffort: "medium",
	}
}

func init() {
	serveCmd.Flags().String("host", "", "address to listen on (listen.host)")
	serveCmd.Flags().Int("port", 0, "port to listen on (listen.port)")
	serveCmd.Flags().Bool("dev", false, "run gin in debug mode")
	_ = v.BindPFlag("listen.host", serveCmd.Flags().Lookup("host"))
	_ = v.BindPFlag("listen.port", serveCmd.Flags().Lookup("port"))
	rootCmd.AddCommand(serveCmd)
}
