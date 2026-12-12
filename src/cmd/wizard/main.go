package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"penguins-eggs/src/wizard"
)

// AppVersion identifica la versione del binario wizard (sovrascrivibile via -ldflags "-X main.AppVersion=...").
var AppVersion = "devel"

func main() {
	os.Exit(dispatch(os.Args[1:], os.Stdout, os.Stderr))
}

func dispatch(args []string, out io.Writer, errOut io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "version", "-v", "--version":
			printVersion(out)
			return 0
		case "help", "-h", "--help":
			printUsage(out)
			return 0
		}
	}

	fs := flag.NewFlagSet("wizard", flag.ContinueOnError)
	fs.SetOutput(errOut)
	eggsBin := fs.String("eggs-bin", "", "Explicit path to eggs binary (default: lookup in PATH)")
	dryRun := fs.Bool("dry-run", false, "Probe eggs binary and system status without launching the interactive TUI")
	showVer := fs.Bool("version", false, "Print version information and exit")

	fs.Usage = func() {
		printUsage(out)
	}

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	if *showVer {
		printVersion(out)
		return 0
	}

	if fs.NArg() > 0 {
		fmt.Fprintf(errOut, "Argomento non supportato: %q\n\n", fs.Arg(0))
		printUsage(errOut)
		return 2
	}

	opts := wizard.Options{
		AppVersion: AppVersion,
		EggsBin:    *eggsBin,
		DryRun:     *dryRun,
	}

	if *dryRun {
		m := wizard.NewModel(opts)
		wizard.PrintDryRunSummary(out, m)
		return 0
	}

	if err := wizard.Run(opts); err != nil {
		fmt.Fprintf(errOut, "Errore wizard: %v\n", err)
		return 1
	}
	return 0
}

func printVersion(out io.Writer) {
	fmt.Fprintf(out, "penguins-wizard (wizard) %s\n", AppVersion)
}

func printUsage(out io.Writer) {
	printVersion(out)
	fmt.Fprintln(out, "Compact Krill-style TUI for 'eggs produce' (pure Go, zero GUI/CGO dependencies).")
	fmt.Fprintln(out, "\nUsage:")
	fmt.Fprintln(out, "  wizard [options]")
	fmt.Fprintln(out, "\nOptions:")
	fmt.Fprintln(out, "  --eggs-bin <path>  Override path to 'eggs' executable (default: lookup in PATH)")
	fmt.Fprintln(out, "  --dry-run          Probe 'eggs' binary, system info, and produce command without a TTY")
	fmt.Fprintln(out, "  -v, --version      Print version number and exit")
	fmt.Fprintln(out, "  -h, --help         Show this help message")
}
