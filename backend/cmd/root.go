package cmd

import (
	"github.com/cottand/ave/internal/config"
	"github.com/spf13/cobra"
)

var version = "dev"

var v = config.New()

var rootCmd = &cobra.Command{
	Use:     "ave",
	Short:   "ave webserver",
	Version: version,
	PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
		file, _ := cmd.Flags().GetString("config")
		if file == "" {
			return nil
		}
		v.SetConfigFile(file)
		return v.ReadInConfig()
	},
}

func init() {
	rootCmd.PersistentFlags().String("config", "", "path to a config file (yaml, toml or json)")
}

func Execute() error {
	return rootCmd.Execute()
}
