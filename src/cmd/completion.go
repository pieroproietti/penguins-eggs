package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"penguins-eggs/src/tools"
)

func runCompletion(args []string) int {
	// Accetta la shell sia prima dei flag (`eggs completion bash --install`)
	// sia dopo i flag (`eggs completion --install --root /tmp bash`).
	shellArg := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if args[0] == "help" {
			printCompletionUsage()
			return 0
		}
		shellArg = strings.ToLower(strings.TrimSpace(args[0]))
		args = args[1:]
	}

	fs := flag.NewFlagSet("completion", flag.ContinueOnError)
	installSys := fs.Bool("install", false, "Install completion scripts directly into /usr/share/...")
	rootDir := fs.String("root", "/", "Target root directory when using --install")
	fs.Usage = printCompletionUsage

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	if shellArg == "" && fs.NArg() > 0 {
		shellArg = strings.ToLower(strings.TrimSpace(fs.Arg(0)))
	}

	if *installSys {
		if err := tools.InstallSystemCompletions(shellArg, *rootDir, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "Errore completion --install: %v\n", err)
			return 1
		}
		return 0
	}

	if shellArg == "" {
		shellArg = "bash"
	}

	switch shellArg {
	case "bash":
		fmt.Print(tools.BashCompletionScript())
		return 0
	case "zsh":
		fmt.Print(tools.ZshCompletionScript())
		return 0
	case "fish":
		fmt.Print(tools.FishCompletionScript())
		return 0
	default:
		fmt.Fprintf(os.Stderr, "Shell sconosciuta %q (supportate: bash, zsh, fish)\n\n", shellArg)
		printCompletionUsage()
		return 2
	}
}

func printCompletionUsage() {
	fmt.Println(`Generate or install shell autocompletion scripts for eggs

Usage:
  eggs completion [bash|zsh|fish]
  sudo eggs completion --install [bash|zsh|fish]

Examples:
  # Enable immediately in current Bash session:
  source <(eggs completion bash)

  # Install system-wide (Bash, Zsh, Fish):
  sudo eggs completion --install

Options:
  --install        Install completion files system-wide under /usr/share/
  --root <dir>     Target root directory for --install (default "/")`)
}
