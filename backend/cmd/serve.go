package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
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
	"github.com/cottand/ave/internal/browser"
	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/guard"
	"github.com/cottand/ave/internal/push"
	"github.com/cottand/ave/internal/sandbox"
	"github.com/cottand/ave/internal/sandbox/sprites"
	"github.com/cottand/ave/internal/server"
	"github.com/cottand/ave/internal/store"
	"github.com/cottand/ave/internal/turns"
	"github.com/cottand/ave/internal/wakeups"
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
		if err := st.AdoptOrphanChats(ctx); err != nil {
			return fmt.Errorf("adopting chats: %w", err)
		}
		slog.Info("database ready", "path", cfg.Database.Path)

		hub := turns.NewHub()
		provider, err := newSandbox(cfg)
		if err != nil {
			return err
		}
		var lease *browser.Lease
		if provider != nil {
			lease = browser.NewLease()
			lease.OnChange = hub.Publish
		}
		agents, err := newAgents(ctx, cfg, st, provider, lease, hub.Publish)
		if err != nil {
			return err
		}
		bots := map[string]domain.Bot{}
		for _, a := range agents.All() {
			info := a.Info()
			bot, err := st.EnsureBot(ctx, info.BotName)
			if err != nil {
				return fmt.Errorf("creating bot: %w", err)
			}
			bots[info.Kind] = bot
		}

		pushKeys, err := push.EnsureKeys(ctx, st)
		if err != nil {
			return fmt.Errorf("loading push keys: %w", err)
		}
		notifier := &push.Notifier{Store: st, Keys: pushKeys, Subject: cfg.Push.Subject, Watching: hub.Watched}
		defer notifier.Wait()

		runner := turns.New(turns.Options{
			Store:              st,
			Agents:             agents,
			Bots:               bots,
			Hub:                hub,
			Timeout:            cfg.Agent.Timeout,
			Checkpoints:        st.Checkpoints(),
			SummarizeThreshold: cfg.Agent.Summarize.ThresholdTokens,
			Notify:             notifier.Notify,
		})
		if err := runner.Start(ctx); err != nil {
			return fmt.Errorf("starting turn runner: %w", err)
		}
		defer runner.Wait()

		scheduler := &wakeups.Scheduler{Store: st, Agents: agents, Kick: runner.Kick, Publish: hub.Publish}
		go scheduler.Run(ctx)

		srv := &http.Server{
			Addr: cfg.Listen.Addr(),
			Handler: server.New(server.Options{
				Dev: dev, Store: st, Turns: runner, Hub: hub, Agents: agents, Sandbox: provider, Lease: lease,
				PushPublicKey: pushKeys.Public,
			}),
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

// newAgents builds an agent for every kind whose credentials are available.
func newAgents(ctx context.Context, cfg config.Config, st *store.Store, provider sandbox.Provider, lease *browser.Lease, publish func(chatID string)) (*agent.Registry, error) {
	ts, err := newTools(ctx, cfg, st, provider, lease, publish)
	if err != nil {
		return nil, err
	}

	type kind struct {
		info    agent.Info
		catalog agent.Catalog
		// open returns the model, or "" and a reason when the kind is unavailable.
		open func() (model.AgenticModel, string, error)
	}
	kinds := []kind{
		{
			info:    agent.Info{Kind: "claude-cli", Model: cfg.Agent.ClaudeCLI.Model, BotName: "Claude"},
			catalog: claudeCatalog("claude-cli", "Claude subscription", "Subscription", cfg.Agent.ClaudeCLI.Model),
			open: func() (model.AgenticModel, string, error) {
				m, err := claudecli.New(ctx, cfg.Agent.ClaudeCLI)
				if err != nil {
					return nil, err.Error(), nil
				}
				ok, err := claudecli.LoggedIn(ctx, cfg.Agent.ClaudeCLI)
				if err != nil {
					return nil, err.Error(), nil
				}
				if !ok {
					return nil, "the claude CLI is not logged in to a subscription (claude auth login) and no setup-token is configured", nil
				}
				return m, "", nil
			},
		},
		{
			info:    agent.Info{Kind: "claude", Model: cfg.Agent.Claude.Model, BotName: "Claude"},
			catalog: claudeCatalog("claude", "Claude API", "API", cfg.Agent.Claude.Model),
			open: func() (model.AgenticModel, string, error) {
				if cfg.Agent.Claude.APIKey == "" && os.Getenv("ANTHROPIC_API_KEY") == "" {
					return nil, "no API key (ANTHROPIC_API_KEY or agent.claude.api_key)", nil
				}
				m, err := claude.New(ctx, cfg.Agent.Claude)
				return m, "", err
			},
		},
		{
			info: agent.Info{Kind: "fake", Model: "echo", BotName: "Echo"},
			catalog: agent.Catalog{
				Kind: "fake", Label: "Echo (dev)", ShortLabel: "Dev",
				Models:       []agent.ModelChoice{{ID: "echo", Label: "Echo", Model: "echo"}},
				DefaultModel: "echo",
			},
			open: func() (model.AgenticModel, string, error) {
				if !cfg.Agent.Fake.Enabled {
					return nil, "agent.fake.enabled is off", nil
				}
				return fake.NewEcho(), "", nil
			},
		},
	}

	var agents []*agent.Agent
	for _, k := range kinds {
		m, unavailable, err := k.open()
		if err != nil {
			return nil, fmt.Errorf("creating %s model: %w", k.info.Kind, err)
		}
		if unavailable != "" {
			slog.Info("agent unavailable", "kind", k.info.Kind, "reason", unavailable)
			continue
		}
		var classifier *guard.Classifier
		if k.info.Kind != "fake" {
			classifier = &guard.Classifier{Model: m, ModelName: k.catalog.ModelName(cfg.Tools.Approval.ClassifierModel)}
		}
		// Delegated research runs on the same model, with read-only tools and
		// no approver, so it never pauses.
		helper, err := agent.New(ctx, agent.Options{
			Info:          k.info,
			Catalog:       k.catalog,
			Model:         m,
			Tools:         ts.research,
			SystemPrompt:  agent.ResearchPrompt,
			MaxIterations: cfg.Agent.MaxIterations,
		})
		if err != nil {
			return nil, fmt.Errorf("creating %s research agent: %w", k.info.Kind, err)
		}
		delegate, err := agent.NewDelegate(helper)
		if err != nil {
			return nil, err
		}
		a, err := agent.New(ctx, agent.Options{
			Info:          k.info,
			Catalog:       k.catalog,
			Approver:      &guard.Service{Store: st, Classifier: classifier},
			Checkpoints:   st.Checkpoints(),
			Model:         m,
			Tools:         append(slices.Clone(ts.all), delegate),
			SystemPrompt:  ts.prompt,
			MaxIterations: cfg.Agent.MaxIterations,
		})
		if err != nil {
			return nil, fmt.Errorf("creating %s agent: %w", k.info.Kind, err)
		}
		slog.Info("agent ready", "kind", k.info.Kind, "defaultModel", k.catalog.DefaultModel)
		if k.info.Kind == cfg.Agent.DefaultKind {
			agents = append([]*agent.Agent{a}, agents...)
		} else {
			agents = append(agents, a)
		}
	}
	if len(agents) == 0 {
		return nil, errors.New("no agent kind is available: set ANTHROPIC_API_KEY, log in with `claude auth login`, " +
			"or set agent.fake.enabled for development")
	}
	if cfg.Agent.DefaultKind != "" && agents[0].Info().Kind != cfg.Agent.DefaultKind {
		slog.Warn("default agent kind unavailable", "kind", cfg.Agent.DefaultKind, "using", agents[0].Info().Kind)
	}
	return agent.NewRegistry(agents...)
}

// newSandbox is the configured sandbox provider, or nil when there is none.
func newSandbox(cfg config.Config) (sandbox.Provider, error) {
	switch cfg.Sandbox.Kind {
	case "none", "":
		return nil, nil
	case "sprites":
		provider, err := sprites.New(cfg.Sandbox.Sprites)
		if err != nil {
			return nil, err
		}
		slog.Info("sandbox ready", "kind", "sprites", "namePrefix", cfg.Sandbox.Sprites.NamePrefix)
		return provider, nil
	default:
		return nil, fmt.Errorf("unknown sandbox.kind %q (want none or sprites)", cfg.Sandbox.Kind)
	}
}

// newTools builds the tools every agent shares, and the system prompt that
// describes them.
// toolset is what agents share: their tools, the read-only subset that
// delegated research may use, and the system prompt describing them.
type toolset struct {
	all      []tool.BaseTool
	research []tool.BaseTool
	prompt   string
}

func newTools(ctx context.Context, cfg config.Config, st *store.Store, provider sandbox.Provider, lease *browser.Lease, publish func(chatID string)) (toolset, error) {
	webSearch, err := tools.NewWebSearch(ctx, cfg.Tools.WebSearch.MaxResults)
	if err != nil {
		return toolset{}, fmt.Errorf("creating web search tool: %w", err)
	}
	webFetch, err := tools.NewWebFetch()
	if err != nil {
		return toolset{}, fmt.Errorf("creating web fetch tool: %w", err)
	}
	wakeupTools, err := tools.NewWakeupTools(st)
	if err != nil {
		return toolset{}, fmt.Errorf("creating wakeup tools: %w", err)
	}
	memory, err := tools.NewMemory(st)
	if err != nil {
		return toolset{}, fmt.Errorf("creating memory tool: %w", err)
	}
	todo, err := tools.NewTodo(st, publish)
	if err != nil {
		return toolset{}, fmt.Errorf("creating todo tool: %w", err)
	}
	chatSearch, err := tools.NewChatSearch(st)
	if err != nil {
		return toolset{}, fmt.Errorf("creating chat search tool: %w", err)
	}
	ts := toolset{
		all:      append([]tool.BaseTool{webSearch, webFetch, memory, todo, tools.NewAskUser(st), chatSearch}, wakeupTools...),
		research: []tool.BaseTool{webSearch, webFetch},
		prompt:   cfg.Agent.SystemPrompt + "\n\n" + tools.WakeupPrompt + "\n\n" + tools.ChatSearchPrompt,
	}
	if provider == nil {
		return ts, nil
	}

	sandboxTools, err := tools.NewSandboxTools(provider)
	if err != nil {
		return toolset{}, fmt.Errorf("creating sandbox tools: %w", err)
	}
	shareFile, err := tools.NewShareFile(provider, st)
	if err != nil {
		return toolset{}, fmt.Errorf("creating share file tool: %w", err)
	}
	ts.all = append(ts.all, sandboxTools...)
	ts.all = append(ts.all, shareFile, tools.NewBrowser(provider, lease, browser.Options{
		Locale:   cfg.Sandbox.Browser.Locale,
		Timezone: cfg.Sandbox.Browser.Timezone,
	}))
	for _, t := range sandboxTools {
		if info, err := t.Info(ctx); err == nil && info.Name == tools.ReadFileName {
			ts.research = append(ts.research, t)
		}
	}
	ts.prompt += "\n\n" + tools.SandboxPrompt + "\n\n" + tools.BrowserPrompt
	return ts, nil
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
func claudeCatalog(kind, label, shortLabel, configured string) agent.Catalog {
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
		Label:         label,
		ShortLabel:    shortLabel,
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
