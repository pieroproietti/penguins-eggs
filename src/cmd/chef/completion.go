package main

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"penguins-eggs/src/chef"
)

func runCompletion(args []string, out io.Writer, errOut io.Writer) int {
	// Accetta la shell sia prima dei flag (`chef completion bash --install`)
	// sia dopo i flag (`chef completion --install --root /tmp bash`).
	shellArg := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if args[0] == "help" {
			printCompletionUsage(out)
			return 0
		}
		shellArg = strings.ToLower(strings.TrimSpace(args[0]))
		args = args[1:]
	}

	fs := flag.NewFlagSet("completion", flag.ContinueOnError)
	fs.SetOutput(errOut)
	installSys := fs.Bool("install", false, "Install completion scripts directly into /usr/share/...")
	rootDir := fs.String("root", "/", "Target root directory when using --install")
	fs.Usage = func() {
		printCompletionUsage(out)
	}

	flagArgs, posArgs := splitFlagsAndPositional(args, map[string]bool{"--root": true, "-root": true})
	if err := fs.Parse(flagArgs); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	posArgs = append(posArgs, fs.Args()...)

	if shellArg == "" && len(posArgs) > 0 {
		shellArg = strings.ToLower(strings.TrimSpace(posArgs[0]))
	}

	if *installSys {
		if err := chef.InstallSystemCompletions(shellArg, *rootDir, out); err != nil {
			fmt.Fprintf(errOut, "Errore completion --install: %v\n", err)
			return 1
		}
		return 0
	}

	if shellArg == "" {
		shellArg = "bash"
	}

	switch shellArg {
	case "bash":
		fmt.Fprint(out, chef.BashCompletionScript())
		return 0
	case "zsh":
		fmt.Fprint(out, chef.ZshCompletionScript())
		return 0
	case "fish":
		fmt.Fprint(out, chef.FishCompletionScript())
		return 0
	default:
		fmt.Fprintf(errOut, "Shell sconosciuta %q (supportate: bash, zsh, fish)\n\n", shellArg)
		printCompletionUsage(errOut)
		return 2
	}
}

func printCompletionUsage(out io.Writer) {
	fmt.Fprintln(out, `Generate or install shell autocompletion scripts for chef

Usage:
  chef completion [bash|zsh|fish]
  sudo chef completion --install [bash|zsh|fish]

Examples:
  # Enable immediately in current Bash session:
  source <(chef completion bash)

  # Install system-wide (Bash, Zsh, Fish):
  sudo chef completion --install

Options:
  --install        Install completion files system-wide under /usr/share/
  --root <dir>     Target root directory for --install (default "/")`)
}
