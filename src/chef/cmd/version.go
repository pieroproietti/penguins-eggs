package cmd

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

var Version = "devel"

func printVersion(out io.Writer) {
	fmt.Fprintf(out, "chef %s - A \"chef\" to cook and configure your system recipes\n", Version)
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "version",
		Hidden: true,
		Short:  "Print chef version",
		Run: func(cmd *cobra.Command, args []string) {
			printVersion(cmd.OutOrStdout())
		},
	}
}
