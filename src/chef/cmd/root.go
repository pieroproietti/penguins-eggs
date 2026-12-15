package cmd

import (
	"github.com/spf13/cobra"
)

var rootCmd = newRootCmd()

func newRootCmd() *cobra.Command {
	cmd := newChefCmd()
	cmd.CompletionOptions.DisableDefaultCmd = true
	// Disable Cobra's built-in help subcommand (which Cobra injects into __complete
	// even when marked Hidden) and register our own hidden 'help' subcommand instead.
	cmd.SetHelpCommand(&cobra.Command{Hidden: true})
	cmd.AddCommand(&cobra.Command{
		Use:    "help [command]",
		Short:  "Help about any command",
		Hidden: true,
		RunE: func(c *cobra.Command, args []string) error {
			target, _, err := cmd.Find(args)
			if target == nil || err != nil {
				return cmd.Help()
			}
			target.InitDefaultHelpFlag()
			return target.Help()
		},
	})
	cmd.AddCommand(completionCmd())
	cmd.AddCommand(versionCmd())
	return cmd
}

func Execute() error {
	return rootCmd.Execute()
}
