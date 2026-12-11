package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"penguins-eggs/src/sys"
)

// AppVersion identifica la versione del binario (sovrascrivibile via -ldflags "-X main.AppVersion=...").
var AppVersion = "devel"

const defaultWorkDir = "/home/eggs"

func main() {
	os.Exit(dispatch(os.Args[1:]))
}

func dispatch(args []string) int {
	if len(args) == 0 {
		printUsage()
		return 0
	}

	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "adapt":
		return runAdapt(rest)

	case "completion":
		return runCompletion(rest)

	case "config":
		return runConfig(rest)

	case "destroy":
		return runDestroy("destroy", rest)

	case "kill":
		return runDestroy("kill", rest)

	case "detect", "status":
		return runDetect(rest)

	case "export":
		return runExport(rest)

	case "mcp":
		return runMCP(rest)

	case "produce":
		return runProduce(rest)

	case "sysinstall", "install", "krill":
		if cmd == "krill" {
			rest = append([]string{"krill"}, rest...)
		}
		return runSysinstall(rest)

	case "tools":
		return runTools(rest)

	case "prerequisites", "deps":
		return runPrerequisites(rest)

	case "cleanup":
		return runCleanup(rest)

	case "version", "-v", "--version":
		printVersion()
		return 0

	case "help", "-h", "--help":
		if len(rest) > 0 {
			return dispatch([]string{rest[0], "--help"})
		}
		printUsage()
		return 0
	}

	// Compatibilità posizionale diretta `eggs <rootDir>` (es. `eggs testdata/roots/garuda`)
	if isCandidateRootDir(cmd) {
		return runDetect(args)
	}

	fmt.Fprintf(os.Stderr, "Comando sconosciuto: %q\n\n", cmd)
	printUsage()
	return 2
}

func runCleanup(args []string) int {
	fs := flag.NewFlagSet("cleanup", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Println("Usage:")
		fmt.Println("  sudo eggs cleanup [--work-dir /home/eggs] [workDir]")
		fmt.Println("\nSafely unmount (bottom-up via Eternit) all active mounts under workDir without removing files.")
		fmt.Println("\nOptions:")
		fs.PrintDefaults()
	}
	workDir := fs.String("work-dir", defaultWorkDir, "Working directory to decontaminate")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	target := *workDir
	if fs.NArg() > 0 {
		target = fs.Arg(0)
	}

	if err := sys.EternitDecontaminate(target); err != nil {
		fmt.Fprintf(os.Stderr, "Errore cleanup su %s: %v\n", target, err)
		return 1
	}
	fmt.Printf("Cleanup completato su %s\n", target)
	return 0
}

func printVersion() {
	fmt.Printf("penguins-eggs (eggs) %s\n", AppVersion)
}

func isCandidateRootDir(arg string) bool {
	st, err := os.Stat(arg)
	if err != nil || !st.IsDir() {
		return false
	}
	if strings.ContainsRune(arg, filepath.Separator) || arg == "." || arg == ".." {
		return true
	}
	if etcSt, err := os.Stat(filepath.Join(arg, "etc")); err == nil && etcSt.IsDir() {
		return true
	}
	return false
}

func printUsage() {
	printVersion()
	fmt.Println("Universal Linux live ISO remastering and system installer (pure Go, zero dependencies).")
	fmt.Println("\nUsage:")
	fmt.Println("  eggs [command] [options]")
	fmt.Println("\nAvailable Commands:")
	fmt.Println("  adapt          Adapt the video resolution to the Virtual Machine window")
	fmt.Println("  completion     Generate or install shell completion scripts (bash, zsh, fish)")
	fmt.Println("  config         View and edit penguins-eggs configuration")
	fmt.Println("  destroy        Free the nest and unmount filesystems")
	fmt.Println("  detect         Inspect distro drivers, boot parameters, live status, network and storage")
	fmt.Println("  export         Export artifacts (iso, pkg, log) to a remote Proxmox storage")
	fmt.Println("  kill           Alias for destroy, (penguins-eggs compatibility)")
	fmt.Println("  mcp            Model Context Protocol (MCP) server management for AI agents")
	fmt.Println("  prerequisites  Check and install required host packages for remastering")
	fmt.Println("  produce        Start a system remastering (ISO production)")
	fmt.Println("  sysinstall     Launch the system installer (GUI or TUI)")
	fmt.Println("  tools          Useful tools for maintenance and system management")
	fmt.Println("  version        Print the version number of eggs")
	fmt.Println("\nUse \"eggs [command] --help\" for more information about a command.")
}
