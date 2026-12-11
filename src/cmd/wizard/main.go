package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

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

	// Permette argomento posizionale opzionale per aprire direttamente una scheda (`wizard produce|install|chef|config`)
	var positionalView string
	filtered := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") && positionalView == "" {
			if _, ok := parseViewName(a); ok {
				positionalView = a
				continue
			}
			fmt.Fprintf(errOut, "Argomento o vista sconosciuta: %q\n\n", a)
			printUsage(errOut)
			return 2
		}
		filtered = append(filtered, a)
		if (a == "--view" || a == "-view" || a == "--eggs-bin" || a == "-eggs-bin" || a == "--chef-bin" || a == "-chef-bin") && i+1 < len(args) {
			i++
			filtered = append(filtered, args[i])
		}
	}

	fs := flag.NewFlagSet("wizard", flag.ContinueOnError)
	fs.SetOutput(errOut)
	viewFlag := fs.String("view", "", "Initial TUI screen: produce, install, chef, config, output")
	eggsBin := fs.String("eggs-bin", "", "Explicit path to eggs binary (default: lookup in PATH)")
	chefBin := fs.String("chef-bin", "", "Explicit path to chef binary (default: lookup in PATH)")
	dryRun := fs.Bool("dry-run", false, "Probe external binaries and system status without launching the interactive TUI")
	showVer := fs.Bool("version", false, "Print version information and exit")

	fs.Usage = func() {
		printUsage(out)
	}

	if err := fs.Parse(filtered); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	if *showVer {
		printVersion(out)
		return 0
	}

	initialView := wizard.ViewProduce
	chosenView := strings.TrimSpace(*viewFlag)
	if chosenView == "" {
		chosenView = positionalView
	}
	explicitView := chosenView != ""
	if explicitView {
		v, ok := parseViewName(chosenView)
		if !ok {
			fmt.Fprintf(errOut, "Vista non valida %q (valori supportati: produce, install, chef, config, output)\n", chosenView)
			return 2
		}
		initialView = v
	}

	opts := wizard.Options{
		AppVersion:     AppVersion,
		EggsBin:        *eggsBin,
		ChefBin:        *chefBin,
		DryRun:         *dryRun,
		InitialView:    initialView,
		AutoSelectLive: !explicitView,
	}

	if *dryRun {
		_ = wizard.NewModel(opts)
		sys := wizard.ProbeSystemStatus(*eggsBin, *chefBin)
		fmt.Fprintf(out, "penguins-wizard (wizard) %s\n", AppVersion)
		fmt.Fprintf(out, "Distro / Arch:   %s (%s)\n", sys.Distro, sys.Arch)
		fmt.Fprintf(out, "Sessione Live:   %v\n", sys.IsLive)
		if sys.EggsFound {
			fmt.Fprintf(out, "Binario eggs:    %s\n", sys.EggsPath)
		} else {
			fmt.Fprintln(out, "Binario eggs:    non trovato nel PATH")
		}
		if sys.ChefFound {
			fmt.Fprintf(out, "Binario chef:    %s\n", sys.ChefPath)
		} else {
			fmt.Fprintln(out, "Binario chef:    non installato (sezione Chef in modalità informativa)")
		}
		return 0
	}

	if err := wizard.Run(opts); err != nil {
		fmt.Fprintf(errOut, "Errore wizard: %v\n", err)
		return 1
	}
	return 0
}

func parseViewName(raw string) (wizard.ViewID, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "produce", "iso", "remaster":
		return wizard.ViewProduce, true
	case "install", "sysinstall", "krill":
		return wizard.ViewInstall, true
	case "chef", "recipes", "costumes":
		return wizard.ViewChef, true
	case "config", "settings", "detect":
		return wizard.ViewConfig, true
	case "output", "logs", "log":
		return wizard.ViewLogs, true
	default:
		return wizard.ViewProduce, false
	}
}

func printVersion(out io.Writer) {
	fmt.Fprintf(out, "penguins-wizard (wizard) %s\n", AppVersion)
}

func printUsage(out io.Writer) {
	printVersion(out)
	fmt.Fprintln(out, "Interactive Krill-style TUI frontend for penguins-eggs and penguins-chef (pure Go, zero GUI/CGO dependencies).")
	fmt.Fprintln(out, "\nUsage:")
	fmt.Fprintln(out, "  wizard [produce|install|chef|config|output] [options]")
	fmt.Fprintln(out, "\nScreens:")
	fmt.Fprintln(out, "  produce     Configure and launch live ISO creation via 'eggs produce'")
	fmt.Fprintln(out, "  install     Launch system disk installation in Live mode via 'eggs sysinstall'")
	fmt.Fprintln(out, "  chef        Browse and apply declarative YAML recipes via 'chef' (if installed)")
	fmt.Fprintln(out, "  config      Edit /etc/penguins-eggs.d settings and run host diagnostics")
	fmt.Fprintln(out, "  output      Inspect real-time command output and exit status")
	fmt.Fprintln(out, "\nOptions:")
	fmt.Fprintln(out, "  --view <name>      Open directly on produce, install, chef, config, or output")
	fmt.Fprintln(out, "  --eggs-bin <path>  Override path to 'eggs' executable (default: lookup in PATH)")
	fmt.Fprintln(out, "  --chef-bin <path>  Override path to 'chef' executable (default: lookup in PATH)")
	fmt.Fprintln(out, "  --dry-run          Probe external tools and system status without requiring a TTY")
	fmt.Fprintln(out, "  -v, --version      Print version number and exit")
	fmt.Fprintln(out, "  -h, --help         Show this help message")
}
