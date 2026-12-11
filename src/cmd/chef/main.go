package main

import (
	"fmt"
	"io"
	"os"
)

// AppVersion identifica la versione del binario chef (sovrascrivibile via -ldflags "-X main.AppVersion=...").
var AppVersion = "devel"

func main() {
	os.Exit(dispatch(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func dispatch(args []string, in io.Reader, out io.Writer, errOut io.Writer) int {
	if len(args) == 0 {
		printUsage(out)
		return 0
	}

	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "list", "ls":
		return runList(rest, out, errOut)

	case "show", "info", "inspect":
		return runShow(rest, out, errOut)

	case "cook", "apply":
		return runCook(rest, in, out, errOut)

	case "get", "pull", "sync":
		return runGet(rest, out, errOut)

	case "completion":
		return runCompletion(rest, out, errOut)

	case "version", "-v", "--version":
		printVersion(out)
		return 0

	case "help", "-h", "--help":
		if len(rest) > 0 {
			return dispatch([]string{rest[0], "--help"}, in, out, errOut)
		}
		printUsage(out)
		return 0

	default:
		fmt.Fprintf(errOut, "Comando sconosciuto: %q\n\n", cmd)
		printUsage(errOut)
		return 2
	}
}

func printVersion(out io.Writer) {
	fmt.Fprintf(out, "penguins-chef (chef) %s\n", AppVersion)
}

func printUsage(out io.Writer) {
	printVersion(out)
	fmt.Fprintln(out, "Declarative YAML recipe provisioning engine (pure Go, zero dependencies).")
	fmt.Fprintln(out, "\nUsage:")
	fmt.Fprintln(out, "  chef <command> [options]")
	fmt.Fprintln(out, "\nAvailable Commands:")
	fmt.Fprintln(out, "  completion  Generate or install shell completion scripts (bash, zsh, fish)")
	fmt.Fprintln(out, "  cook        Execute a recipe sequentially and idempotently on / or inside --root")
	fmt.Fprintln(out, "  get         Fetch or update recipes from a remote Git repository")
	fmt.Fprintln(out, "  help        Help about any command")
	fmt.Fprintln(out, "  list        List available recipes (supports --json and --names)")
	fmt.Fprintln(out, "  show        Show description, variables, and steps of a recipe (supports --json)")
	fmt.Fprintln(out, "  version     Print the version number of chef")
	fmt.Fprintln(out, "\nUse \"chef <command> --help\" for more information about a command.")
}
