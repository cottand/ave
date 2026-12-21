package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/server"
	"github.com/cottand/ave/internal/store"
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

		srv := &http.Server{
			Addr:    cfg.Listen.Addr(),
			Handler: server.New(server.Options{Dev: dev, Store: st, User: user}),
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

func init() {
	serveCmd.Flags().String("host", "", "address to listen on (listen.host)")
	serveCmd.Flags().Int("port", 0, "port to listen on (listen.port)")
	serveCmd.Flags().Bool("dev", false, "run gin in debug mode")
	_ = v.BindPFlag("listen.host", serveCmd.Flags().Lookup("host"))
	_ = v.BindPFlag("listen.port", serveCmd.Flags().Lookup("port"))
	rootCmd.AddCommand(serveCmd)
}
