package cmd

import (
	"encoding/json"
	"os"

	"github.com/cottand/ave/internal/agent/models/claudecli"
	"github.com/spf13/cobra"
)

var inertMCPCmd = &cobra.Command{
	Use:    claudecli.InertMCPCommand + " <tools.json>",
	Short:  "Serve ave's tools to the claude CLI without running them",
	Hidden: true,
	Args:   cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		manifest, err := os.ReadFile(args[0])
		if err != nil {
			return err
		}
		return claudecli.ServeInertMCP(cmd.Context(), manifest, json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout))
	},
}

func init() {
	rootCmd.AddCommand(inertMCPCmd)
}
