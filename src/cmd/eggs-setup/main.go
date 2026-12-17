package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"penguins-eggs/src/tools"
)

// AppVersion identifies the eggs-setup version (overridable via -ldflags "-X main.AppVersion=...").
var AppVersion = "devel"

//go:embed all:payload
var embeddedPayload embed.FS

const (
	defaultPrefix  = tools.DefaultInstallPrefix
	fallbackPrefix = tools.FallbackInstallPrefix
)

var (
	payloadBinaries       = tools.SuiteBinaries
	completionBinaries    = []string{"eggs", "chef"}
	systemCompletionPaths = tools.SystemCompletionPaths
)

type setupEnv struct {
	payloadFS      fs.FS
	geteuid        func() int
	getenv         func(string) string
	runCommand     func(bin string, args ...string) (string, error)
	runInteractive func(in io.Reader, out, errOut io.Writer, bin string, args ...string) error
	stdin          io.Reader
	rootDir        string
	defaultPrefix  string
	fallbackPrefix string
	goos           string
	goarch         string
}

type installOptions struct {
	targetPrefix    string
	prefixExplicit  bool
	assumeYes       bool
	noPrerequisites bool
}

func defaultSetupEnv() setupEnv {
	return setupEnv{
		payloadFS: embeddedPayload,
		geteuid:   os.Geteuid,
		getenv:    os.Getenv,
		runCommand: func(bin string, args ...string) (string, error) {
			cmd := exec.Command(bin, args...)
			out, err := cmd.CombinedOutput()
			return string(out), err
		},
		runInteractive: func(in io.Reader, out, errOut io.Writer, bin string, args ...string) error {
			cmd := exec.Command(bin, args...)
			cmd.Stdin = in
			cmd.Stdout = out
			cmd.Stderr = errOut
			return cmd.Run()
		},
		stdin:          os.Stdin,
		rootDir:        "/",
		defaultPrefix:  defaultPrefix,
		fallbackPrefix: fallbackPrefix,
		goos:           runtime.GOOS,
		goarch:         runtime.GOARCH,
	}
}

func main() {
	os.Exit(dispatch(os.Args[1:], defaultSetupEnv(), os.Stdout, os.Stderr))
}

func dispatch(args []string, env setupEnv, out io.Writer, errOut io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "version", "-v", "--version":
			printVersion(out, env)
			return 0
		case "help", "-h", "--help":
			printUsage(out)
			return 0
		}
	}

	fsFlags := flag.NewFlagSet("eggs-setup", flag.ContinueOnError)
	fsFlags.SetOutput(errOut)

	prefix := fsFlags.String("prefix", env.defaultPrefix, "Target directory for binaries (default: /usr/local/bin, or /usr/bin if /usr/local/bin is not in PATH)")
	usrBin := fsFlags.Bool("usr-bin", false, "Force installation directly into /usr/bin")
	var assumeYes bool
	fsFlags.BoolVar(&assumeYes, "y", false, "Automatically install missing host prerequisites without [Y/n] prompt")
	fsFlags.BoolVar(&assumeYes, "yes", false, "Alias for -y")
	noPrereq := fsFlags.Bool("no-prerequisites", false, "Skip checking and installing host prerequisites")
	uninstall := fsFlags.Bool("uninstall", false, "Remove eggs, chef, wizard, shell completions, and ~/.chef cache (keeps /etc/penguins-eggs.d)")
	purge := fsFlags.Bool("purge", false, "Uninstall binaries, completions, ~/.chef cache, and remove /etc/penguins-eggs.d")
	showVer := fsFlags.Bool("version", false, "Print version and embedded architecture")

	fsFlags.Usage = func() {
		printUsage(out)
	}

	if err := fsFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if *showVer {
		printVersion(out, env)
		return 0
	}

	if fsFlags.NArg() > 0 {
		fmt.Fprintf(errOut, "Unsupported argument: %q\n\n", fsFlags.Arg(0))
		printUsage(errOut)
		return 2
	}

	prefixExplicit := false
	fsFlags.Visit(func(f *flag.Flag) {
		if f.Name == "prefix" {
			prefixExplicit = true
		}
	})

	targetPrefix, prefixExplicit, err := tools.ResolvePrefixFlag(*prefix, prefixExplicit, *usrBin, env.fallbackPrefix)
	if err != nil {
		fmt.Fprintf(errOut, "Error: %v.\n", err)
		return 2
	}

	if env.geteuid() != 0 {
		suggested := "sudo ./eggs-setup"
		if len(args) > 0 {
			suggested += " " + strings.Join(args, " ")
		}
		fmt.Fprintf(errOut, "Error: insufficient permissions (root required, euid=%d).\nRun the command with:\n  %s\n", env.geteuid(), suggested)
		return 1
	}

	if *uninstall || *purge {
		if err := runUninstall(targetPrefix, prefixExplicit, *purge, env, out); err != nil {
			fmt.Fprintf(errOut, "Error during uninstallation: %v\n", err)
			return 1
		}
		return 0
	}

	opts := installOptions{
		targetPrefix:    targetPrefix,
		prefixExplicit:  prefixExplicit,
		assumeYes:       assumeYes,
		noPrerequisites: *noPrereq,
	}
	if err := runInstall(opts, env, out, errOut); err != nil {
		fmt.Fprintf(errOut, "Error during installation: %v\n", err)
		return 1
	}
	return 0
}

func runInstall(opts installOptions, env setupEnv, out io.Writer, errOut io.Writer) error {
	targetPrefix := opts.targetPrefix
	prefixExplicit := opts.prefixExplicit

	sizes, err := validatePayload(env.payloadFS)
	if err != nil {
		return err
	}

	if !prefixExplicit && env.fallbackPrefix != "" && filepath.Clean(targetPrefix) != filepath.Clean(env.fallbackPrefix) {
		if !isDirInPath(targetPrefix, env.getenv("PATH")) && isDirInPath(env.fallbackPrefix, env.getenv("PATH")) {
			cleanFallback := filepath.Clean(env.fallbackPrefix)
			fmt.Fprintf(out, "==> Directory %s is not in PATH (e.g. sudo secure_path): automatically selecting %s\n", targetPrefix, cleanFallback)
			targetPrefix = cleanFallback
		}
	}

	resolvedPrefix, usedFallback, err := prepareTargetDir(targetPrefix, prefixExplicit, env.fallbackPrefix)
	if err != nil {
		return err
	}
	if usedFallback {
		fmt.Fprintf(out, "==> Directory %s is not writable: automatically falling back to %s\n", targetPrefix, resolvedPrefix)
	}

	fmt.Fprintf(out, "==> Installing penguins-eggs %s (%s/%s) into %s...\n", AppVersion, env.goos, env.goarch, resolvedPrefix)

	for _, name := range payloadBinaries {
		destPath := filepath.Join(resolvedPrefix, name)
		if err := installBinaryAtomic(env.payloadFS, "payload/"+name, destPath); err != nil {
			return fmt.Errorf("failed to install %s: %w", destPath, err)
		}
		fmt.Fprintf(out, "  [OK] %s (%.2f MiB)\n", destPath, float64(sizes[name])/(1024*1024))
	}

	if err := cleanupDuplicateStandardPrefix(resolvedPrefix, env, out); err != nil {
		return err
	}

	for _, name := range completionBinaries {
		binPath := filepath.Join(resolvedPrefix, name)
		compArgs := []string{"completion", "--install"}
		if env.rootDir != "" && env.rootDir != "/" {
			compArgs = append(compArgs, "--root", env.rootDir)
		}
		fmt.Fprintf(out, "==> Configuring shell completion (%s completion --install)...\n", binPath)
		cmdOut, err := env.runCommand(binPath, compArgs...)
		trimmed := strings.TrimSpace(cmdOut)
		if trimmed != "" {
			for _, line := range strings.Split(trimmed, "\n") {
				fmt.Fprintf(out, "  %s\n", line)
			}
		}
		if err != nil {
			fmt.Fprintf(errOut, "  [ERROR] %s completion --install failed: %v\n", name, err)
			return fmt.Errorf("%s completion --install: %w", name, err)
		}
		fmt.Fprintf(out, "  [OK] Shell completion for %s installed successfully.\n", name)
	}

	prereqWarn := false
	if opts.noPrerequisites {
		fmt.Fprintln(out, "==> Skipping host prerequisites check (--no-prerequisites).")
	} else {
		eggsPath := filepath.Join(resolvedPrefix, "eggs")
		prereqArgs := []string{"prerequisites"}
		if opts.assumeYes {
			prereqArgs = append(prereqArgs, "-y")
		}
		if env.rootDir != "" && env.rootDir != "/" {
			prereqArgs = append(prereqArgs, "--root", env.rootDir)
		}
		fmt.Fprintf(out, "==> Checking host prerequisites (%s %s)...\n", eggsPath, strings.Join(prereqArgs, " "))
		var prereqErr error
		if env.runInteractive != nil {
			prereqErr = env.runInteractive(env.stdin, out, errOut, eggsPath, prereqArgs...)
		} else if env.runCommand != nil {
			cmdOut, err := env.runCommand(eggsPath, prereqArgs...)
			if trimmed := strings.TrimSpace(cmdOut); trimmed != "" {
				for _, line := range strings.Split(trimmed, "\n") {
					fmt.Fprintf(out, "  %s\n", line)
				}
			}
			prereqErr = err
		}
		if prereqErr != nil {
			prereqWarn = true
			fmt.Fprintf(errOut, "  [WARN] Host prerequisites check/install did not complete: %v\n", prereqErr)
			fmt.Fprintf(errOut, "         Run 'sudo %s prerequisites' later to install any missing host packages.\n", eggsPath)
		} else {
			fmt.Fprintln(out, "  [OK] Host prerequisites check completed.")
		}
	}

	if !isDirInPath(resolvedPrefix, env.getenv("PATH")) && env.fallbackPrefix != "" && filepath.Clean(resolvedPrefix) != filepath.Clean(env.fallbackPrefix) {
		fmt.Fprintf(out, "Note: %s is not in the current PATH (e.g. sudo secure_path). To install into %s use: sudo ./eggs-setup --prefix %s\n",
			resolvedPrefix, env.fallbackPrefix, env.fallbackPrefix)
	}

	if prereqWarn {
		fmt.Fprintln(out, "==> Binaries and completions installed (with prerequisites warning).")
	} else {
		fmt.Fprintln(out, "==> Installation completed successfully!")
	}
	return nil
}

func cleanupDuplicateStandardPrefix(resolvedPrefix string, env setupEnv, out io.Writer) error {
	cleanResolved := filepath.Clean(resolvedPrefix)
	var cleanDefault, cleanFallback string
	if env.defaultPrefix != "" {
		cleanDefault = filepath.Clean(env.defaultPrefix)
	}
	if env.fallbackPrefix != "" {
		cleanFallback = filepath.Clean(env.fallbackPrefix)
	}
	if cleanResolved != cleanDefault && cleanResolved != cleanFallback {
		return nil
	}

	seen := map[string]bool{cleanResolved: true}
	for _, alt := range []string{cleanDefault, cleanFallback} {
		if alt == "" || seen[alt] {
			continue
		}
		seen[alt] = true
		for _, name := range payloadBinaries {
			dupPath := filepath.Join(alt, name)
			removed, err := tools.RemoveFileIfExists(dupPath)
			if err != nil {
				return fmt.Errorf("failed to remove duplicate %s: %w", dupPath, err)
			}
			if removed {
				fmt.Fprintf(out, "  [CLEANUP] Removed duplicate %s\n", dupPath)
			}
		}
	}
	return nil
}

func runUninstall(targetPrefix string, prefixExplicit bool, purge bool, env setupEnv, out io.Writer) error {
	return tools.UninstallSuite(tools.UninstallOptions{
		TargetPrefix:   targetPrefix,
		PrefixExplicit: prefixExplicit,
		FallbackPrefix: env.fallbackPrefix,
		RootDir:        env.rootDir,
		Purge:          purge,
		Getenv:         env.getenv,
	}, out)
}

func validatePayload(payloadFS fs.FS) (map[string]int64, error) {
	if payloadFS == nil {
		return nil, errors.New("embedded payload is not initialized")
	}
	sizes := make(map[string]int64, len(payloadBinaries))
	for _, name := range payloadBinaries {
		entry := "payload/" + name
		info, err := fs.Stat(payloadFS, entry)
		if err != nil {
			return nil, fmt.Errorf("incomplete payload: embedded binary %q is missing (build via 'make setup' or 'make release')", name)
		}
		if info.IsDir() || info.Size() == 0 {
			return nil, fmt.Errorf("invalid payload: embedded binary %q is empty", name)
		}
		sizes[name] = info.Size()
	}
	return sizes, nil
}

func prepareTargetDir(targetPrefix string, prefixExplicit bool, fallback string) (string, bool, error) {
	if err := probeWritableDir(targetPrefix); err != nil {
		if !prefixExplicit && fallback != "" && filepath.Clean(targetPrefix) != filepath.Clean(fallback) {
			if fbErr := probeWritableDir(fallback); fbErr == nil {
				return filepath.Clean(fallback), true, nil
			}
		}
		return "", false, fmt.Errorf("target directory %s is not usable: %w", targetPrefix, err)
	}
	return targetPrefix, false, nil
}

func probeWritableDir(dir string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".eggs-setup-probe-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}

func installBinaryAtomic(payloadFS fs.FS, embeddedPath string, destPath string) (retErr error) {
	src, err := payloadFS.Open(embeddedPath)
	if err != nil {
		return err
	}
	defer src.Close()

	dir := filepath.Dir(destPath)
	base := filepath.Base(destPath)

	tmpFile, err := os.CreateTemp(dir, fmt.Sprintf(".%s.tmp-*", base))
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	closed := false
	defer func() {
		if !closed {
			_ = tmpFile.Close()
		}
		if retErr != nil {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmpFile, src); err != nil {
		return err
	}
	if err := tmpFile.Chmod(0755); err != nil {
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		return err
	}
	closed = true
	if err := tmpFile.Close(); err != nil {
		return err
	}

	return os.Rename(tmpPath, destPath)
}

func isDirInPath(dir string, pathEnv string) bool {
	cleanDir := filepath.Clean(dir)
	for _, entry := range filepath.SplitList(pathEnv) {
		if entry != "" && filepath.Clean(entry) == cleanDir {
			return true
		}
	}
	return false
}

func printVersion(out io.Writer, env setupEnv) {
	payloadStatus := "complete"
	if _, err := validatePayload(env.payloadFS); err != nil {
		payloadStatus = "development stub (no embedded binaries)"
	}
	fmt.Fprintf(out, "penguins-eggs setup (eggs-setup) %s (%s/%s) [payload: %s]\n",
		AppVersion, env.goos, env.goarch, payloadStatus)
}

func printUsage(out io.Writer) {
	fmt.Fprintf(out, "penguins-eggs setup (eggs-setup) %s (%s/%s)\n", AppVersion, runtime.GOOS, runtime.GOARCH)
	fmt.Fprintln(out, "Self-contained static installer for eggs, chef, wizard, shell completions, and host prerequisites.")
	fmt.Fprintln(out, "\nUsage:")
	fmt.Fprintln(out, "  sudo ./eggs-setup [options]")
	fmt.Fprintln(out, "\nOptions:")
	fmt.Fprintln(out, "  --prefix <dir>       Target installation directory (default: /usr/local/bin, or /usr/bin if not in PATH)")
	fmt.Fprintln(out, "  --usr-bin            Force installation into /usr/bin")
	fmt.Fprintln(out, "  -y, --yes            Automatically install missing host prerequisites without [Y/n] prompt")
	fmt.Fprintln(out, "  --no-prerequisites   Skip checking/installing host prerequisites (eggs prerequisites)")
	fmt.Fprintln(out, "  --uninstall          Remove eggs, chef, wizard, completions, and ~/.chef cache (keeps /etc/penguins-eggs.d)")
	fmt.Fprintln(out, "  --purge              Uninstall binaries, completions, ~/.chef cache, and remove /etc/penguins-eggs.d")
	fmt.Fprintln(out, "  -v, --version        Print version and embedded architecture")
	fmt.Fprintln(out, "  -h, --help           Show this help message")
	fmt.Fprintln(out, "\nExamples:")
	fmt.Fprintln(out, "  sudo ./eggs-setup")
	fmt.Fprintln(out, "  sudo ./eggs-setup -y")
	fmt.Fprintln(out, "  sudo ./eggs-setup --usr-bin -y")
	fmt.Fprintln(out, "  sudo ./eggs-setup --no-prerequisites")
	fmt.Fprintln(out, "  sudo ./eggs-setup --uninstall")
	fmt.Fprintln(out, "  sudo ./eggs-setup --purge")
}
