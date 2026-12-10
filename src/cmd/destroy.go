package main

import (
	"flag"
	"fmt"
	"os"

	"penguins-eggs/src/config"
	"penguins-eggs/src/remaster"
	"penguins-eggs/src/sysinstall"
)

func runDestroy(cmdName string, args []string) int {
	fs := flag.NewFlagSet(cmdName, flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Println("Usage:")
		fmt.Printf("  sudo eggs %s [--work-dir /home/eggs] [workDir]\n", cmdName)
		fmt.Println("\nFree the nest and safely unmount filesystems via Eternit.")
		fmt.Println("\nOptions:")
		fs.PrintDefaults()
	}

	cfg := config.Load(sysinstall.HasCalamaresBinary())
	defWork := cfg.WorkDir
	if defWork == "" {
		defWork = defaultWorkDir
	}

	workDir := fs.String("work-dir", defWork, "Working directory to unmount and remove")
	pathAlias := fs.String("path", "", "Alias for --work-dir")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	targetWork := *workDir
	if *pathAlias != "" {
		targetWork = *pathAlias
	}
	if fs.NArg() > 0 {
		targetWork = fs.Arg(0)
	}

	if err := remaster.Destroy(targetWork, cfg.TargetDir, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "Errore %s: %v\n", cmdName, err)
		return 1
	}
	return 0
}
