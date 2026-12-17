package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"penguins-eggs/src/tools"
)

func runUninstall(args []string) int {
	return runUninstallWithEnv(args, os.Geteuid, os.Getenv, os.Stdout, os.Stderr)
}

func runUninstallWithEnv(args []string, geteuid func() int, getenv func(string) string, out io.Writer, errOut io.Writer) int {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(errOut)

	prefix := fs.String("prefix", tools.DefaultInstallPrefix, "Target installation directory (also checks /usr/bin when not explicit)")
	usrBin := fs.Bool("usr-bin", false, "Target /usr/bin explicitly")
	purge := fs.Bool("purge", false, "Also remove /etc/penguins-eggs.d configuration directory")
	rootDir := fs.String("root", "/", "Target root directory")

	fs.Usage = func() {
		fmt.Fprintln(out, "Usage:")
		fmt.Fprintln(out, "  sudo eggs uninstall [options]")
		fmt.Fprintln(out, "\nRemove penguins-eggs binaries (eggs, chef, wizard), shell completions (bash, zsh, fish),")
		fmt.Fprintln(out, "and local ~/.chef recipe caches. Keeps /etc/penguins-eggs.d unless --purge is passed.")
		fmt.Fprintln(out, "\nOptions:")
		fmt.Fprintln(out, "  --purge            Also remove /etc/penguins-eggs.d configuration directory")
		fmt.Fprintln(out, "  --prefix <dir>     Target installation directory (default: /usr/local/bin, plus /usr/bin)")
		fmt.Fprintln(out, "  --usr-bin          Target /usr/bin explicitly")
		fmt.Fprintln(out, "  --root <dir>       Target root filesystem (default: /)")
		fmt.Fprintln(out, "  -h, --help         Show this help message")
		fmt.Fprintln(out, "\nExamples:")
		fmt.Fprintln(out, "  sudo eggs uninstall")
		fmt.Fprintln(out, "  sudo eggs uninstall --purge")
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if fs.NArg() > 0 {
		fmt.Fprintf(errOut, "Unsupported argument: %q\n\n", fs.Arg(0))
		fs.Usage()
		return 2
	}

	prefixExplicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "prefix" {
			prefixExplicit = true
		}
	})

	cleanRoot := filepath.Clean(strings.TrimSpace(*rootDir))
	if cleanRoot == "" || cleanRoot == "." {
		if strings.TrimSpace(*rootDir) == "" {
			cleanRoot = "/"
		}
	}

	defPrefix := tools.DefaultInstallPrefix
	fbPrefix := tools.FallbackInstallPrefix
	if cleanRoot != "/" {
		defPrefix = filepath.Join(cleanRoot, strings.TrimPrefix(defPrefix, "/"))
		fbPrefix = filepath.Join(cleanRoot, strings.TrimPrefix(fbPrefix, "/"))
	}

	rawPrefix := *prefix
	if !prefixExplicit {
		rawPrefix = defPrefix
	}

	targetPrefix, resolvedExplicit, err := tools.ResolvePrefixFlag(rawPrefix, prefixExplicit, *usrBin, fbPrefix)
	if err != nil {
		fmt.Fprintf(errOut, "Error: %v.\n", err)
		return 2
	}

	if cleanRoot == "/" && geteuid() != 0 {
		suggested := "sudo eggs uninstall"
		if len(args) > 0 {
			suggested += " " + strings.Join(args, " ")
		}
		fmt.Fprintf(errOut, "Error: insufficient permissions (root required, euid=%d).\nRun the command with:\n  %s\n", geteuid(), suggested)
		return 1
	}

	if err := tools.UninstallSuite(tools.UninstallOptions{
		TargetPrefix:   targetPrefix,
		PrefixExplicit: resolvedExplicit,
		FallbackPrefix: fbPrefix,
		RootDir:        cleanRoot,
		Purge:          *purge,
		Getenv:         getenv,
	}, out); err != nil {
		fmt.Fprintf(errOut, "Error during uninstallation: %v\n", err)
		return 1
	}
	return 0
}
