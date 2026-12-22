package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/agent/claude"
	"github.com/cottand/ave/internal/agent/claudecli"
	"github.com/cottand/ave/internal/agent/fake"
	"github.com/cottand/ave/internal/config"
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

		ag, err := newAgent(cfg.Agent)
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
			Store:   st,
			Agent:   ag,
			Bot:     bot,
			Hub:     hub,
			System:  cfg.Agent.SystemPrompt,
			Timeout: cfg.Agent.Timeout,
		})
		if err := runner.Start(ctx); err != nil {
			return fmt.Errorf("starting turn runner: %w", err)
		}
		defer runner.Wait()

		srv := &http.Server{
			Addr:    cfg.Listen.Addr(),
			Handler: server.New(server.Options{Dev: dev, Store: st, User: user, Turns: runner, Hub: hub}),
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

func newAgent(cfg config.Agent) (agent.Agent, error) {
	switch cfg.Kind {
	case "claude":
		return claude.New(cfg.Claude), nil
	case "claude-cli":
		return claudecli.New(cfg.ClaudeCLI), nil
	case "fake":
		return fake.New(), nil
	default:
		return nil, fmt.Errorf("unknown agent.kind %q (want claude, claude-cli or fake)", cfg.Kind)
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
