package main

import (
	"flag"
	"fmt"
	"os"

	"penguins-eggs/src/tools"
)

func runTools(args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printToolsUsage()
		return 0
	}

	sub := args[0]
	rest := args[1:]

	switch sub {
	case "clean":
		fs := flag.NewFlagSet("tools clean", flag.ContinueOnError)
		verbose := fs.Bool("verbose", false, "Show detailed output of cleanup commands")
		verboseShort := fs.Bool("v", false, "Alias for --verbose")
		fs.Usage = func() {
			fmt.Println("Usage:\n  sudo eggs tools clean [-v|--verbose]\n\nLog rotation, package manager cache cleanup, and host system remnants.")
			fs.PrintDefaults()
		}
		if err := fs.Parse(rest); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		if err := tools.CleanHost(*verbose || *verboseShort, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "Errore tools clean: %v\n", err)
			return 1
		}
		return 0

	case "grub40":
		fs := flag.NewFlagSet("tools grub40", flag.ContinueOnError)
		write := fs.Bool("write", false, "Inject the menu entry directly into /etc/grub.d/40_custom")
		writeShort := fs.Bool("w", false, "Alias for --write")
		fs.Usage = func() {
			fmt.Println("Usage:\n  eggs tools grub40 [--write] <path/to/iso>\n\nGenerate GRUB configuration to boot ANY ISO via loopback.")
			fs.PrintDefaults()
		}
		var isoArg string
		var flagArgs []string
		for _, a := range rest {
			if len(a) > 0 && a[0] != '-' && isoArg == "" {
				isoArg = a
			} else {
				flagArgs = append(flagArgs, a)
			}
		}
		if err := fs.Parse(flagArgs); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		if isoArg == "" && fs.NArg() > 0 {
			isoArg = fs.Arg(0)
		}
		if isoArg == "" {
			fs.Usage()
			return 2
		}
		if err := tools.GenerateGrub40(isoArg, AppVersion, *write || *writeShort, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "Errore tools grub40: %v\n", err)
			return 1
		}
		return 0

	case "repo":
		fs := flag.NewFlagSet("tools repo", flag.ContinueOnError)
		fs.Usage = func() {
			fmt.Println("Usage:\n  sudo eggs tools repo <add|rm>\n\nAdds or removes the official penguins-eggs repository.")
		}
		if err := fs.Parse(rest); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		if fs.NArg() < 1 {
			fs.Usage()
			return 2
		}
		if err := tools.ConfigureRepo(fs.Arg(0), os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "Errore tools repo: %v\n", err)
			return 1
		}
		return 0

	case "skel":
		fs := flag.NewFlagSet("tools skel", flag.ContinueOnError)
		userFlag := fs.String("user", "", "Source desktop user (default: SUDO_USER)")
		userShort := fs.String("u", "", "Alias for --user")
		fs.Usage = func() {
			fmt.Println("Usage:\n  sudo eggs tools skel [-u|--user <username>]\n\nCreate /etc/skel based on the current user's configurations.")
			fs.PrintDefaults()
		}
		if err := fs.Parse(rest); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		targetUser := *userFlag
		if targetUser == "" {
			targetUser = *userShort
		}
		if err := tools.SyncSkel(targetUser, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "Errore tools skel: %v\n", err)
			return 1
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "Unknown tools command %q\n\n", sub)
		printToolsUsage()
		return 2
	}
}

func printToolsUsage() {
	fmt.Println(`Useful tools for maintenance and system management

Usage:
  eggs tools [command]

Available Commands:
  clean       Log rotation, package manager cache cleanup, and host system remnants
  grub40      Generate GRUB configuration to boot ANY ISO via loopback
  repo        Adds or removes the official penguins-eggs repository
  skel        Create /etc/skel based on the current user's configurations`)
}
