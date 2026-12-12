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
)

// AppVersion identifica la versione di eggs-setup (sovrascrivibile via -ldflags "-X main.AppVersion=...").
var AppVersion = "devel"

//go:embed all:payload
var embeddedPayload embed.FS

const (
	defaultPrefix  = "/usr/local/bin"
	fallbackPrefix = "/usr/bin"
)

var (
	payloadBinaries    = []string{"eggs", "chef", "wizard"}
	completionBinaries = []string{"eggs", "chef"}

	systemCompletionPaths = []string{
		"/usr/share/bash-completion/completions/eggs",
		"/usr/share/zsh/vendor-completions/_eggs",
		"/usr/share/fish/vendor_completions.d/eggs.fish",
		"/usr/share/bash-completion/completions/chef",
		"/usr/share/zsh/vendor-completions/_chef",
		"/usr/share/fish/vendor_completions.d/chef.fish",
	}
)

type setupEnv struct {
	payloadFS      fs.FS
	geteuid        func() int
	getenv         func(string) string
	runCommand     func(bin string, args ...string) (string, error)
	rootDir        string
	defaultPrefix  string
	fallbackPrefix string
	goos           string
	goarch         string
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

	prefix := fsFlags.String("prefix", env.defaultPrefix, "Target directory for binaries (default: /usr/local/bin)")
	usrBin := fsFlags.Bool("usr-bin", false, "Install directly into /usr/bin (always in sudo secure_path)")
	uninstall := fsFlags.Bool("uninstall", false, "Remove eggs, chef, wizard and their shell completions")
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
		fmt.Fprintf(errOut, "Argomento non supportato: %q\n\n", fsFlags.Arg(0))
		printUsage(errOut)
		return 2
	}

	prefixExplicit := false
	fsFlags.Visit(func(f *flag.Flag) {
		if f.Name == "prefix" {
			prefixExplicit = true
		}
	})

	targetPrefix := strings.TrimSpace(*prefix)
	if *usrBin {
		if prefixExplicit && filepath.Clean(targetPrefix) != filepath.Clean(env.fallbackPrefix) {
			fmt.Fprintln(errOut, "Errore: non usare --prefix e --usr-bin contemporaneamente con valori diversi.")
			return 2
		}
		targetPrefix = env.fallbackPrefix
		prefixExplicit = true
	}

	if targetPrefix == "" {
		fmt.Fprintln(errOut, "Errore: --prefix non può essere vuoto.")
		return 2
	}
	targetPrefix = filepath.Clean(targetPrefix)

	if env.geteuid() != 0 {
		suggested := "sudo ./eggs-setup"
		if len(args) > 0 {
			suggested += " " + strings.Join(args, " ")
		}
		fmt.Fprintf(errOut, "Errore: permessi insufficienti (richiesto root, euid=%d).\nEsegui il comando con:\n  %s\n", env.geteuid(), suggested)
		return 1
	}

	if *uninstall {
		if err := runUninstall(targetPrefix, prefixExplicit, env, out); err != nil {
			fmt.Fprintf(errOut, "Errore durante la disinstallazione: %v\n", err)
			return 1
		}
		return 0
	}

	if err := runInstall(targetPrefix, prefixExplicit, env, out, errOut); err != nil {
		fmt.Fprintf(errOut, "Errore durante l'installazione: %v\n", err)
		return 1
	}
	return 0
}

func runInstall(targetPrefix string, prefixExplicit bool, env setupEnv, out io.Writer, errOut io.Writer) error {
	sizes, err := validatePayload(env.payloadFS)
	if err != nil {
		return err
	}

	resolvedPrefix, usedFallback, err := prepareTargetDir(targetPrefix, prefixExplicit, env.fallbackPrefix)
	if err != nil {
		return err
	}
	if usedFallback {
		fmt.Fprintf(out, "==> Directory %s non scrivibile: fallback automatico su %s\n", targetPrefix, resolvedPrefix)
	}

	fmt.Fprintf(out, "==> Installazione penguins-eggs %s (%s/%s) in %s...\n", AppVersion, env.goos, env.goarch, resolvedPrefix)

	for _, name := range payloadBinaries {
		destPath := filepath.Join(resolvedPrefix, name)
		if err := installBinaryAtomic(env.payloadFS, "payload/"+name, destPath); err != nil {
			return fmt.Errorf("installazione %s fallita: %w", destPath, err)
		}
		fmt.Fprintf(out, "  [OK] %s (%.2f MiB)\n", destPath, float64(sizes[name])/(1024*1024))
	}

	for _, name := range completionBinaries {
		binPath := filepath.Join(resolvedPrefix, name)
		compArgs := []string{"completion", "--install"}
		if env.rootDir != "" && env.rootDir != "/" {
			compArgs = append(compArgs, "--root", env.rootDir)
		}
		fmt.Fprintf(out, "==> Configurazione shell completion (%s completion --install)...\n", binPath)
		cmdOut, err := env.runCommand(binPath, compArgs...)
		trimmed := strings.TrimSpace(cmdOut)
		if trimmed != "" {
			for _, line := range strings.Split(trimmed, "\n") {
				fmt.Fprintf(out, "  %s\n", line)
			}
		}
		if err != nil {
			fmt.Fprintf(errOut, "  [ERRORE] %s completion --install fallito: %v\n", name, err)
			return fmt.Errorf("%s completion --install: %w", name, err)
		}
		fmt.Fprintf(out, "  [OK] Shell completion per %s installata correttamente.\n", name)
	}

	if !isDirInPath(resolvedPrefix, env.getenv("PATH")) && env.fallbackPrefix != "" && filepath.Clean(resolvedPrefix) != filepath.Clean(env.fallbackPrefix) {
		fmt.Fprintf(out, "Nota: %s non è presente nel PATH corrente (es. secure_path di sudo). Per installare in %s usa: sudo ./eggs-setup --prefix %s\n",
			resolvedPrefix, env.fallbackPrefix, env.fallbackPrefix)
	}

	fmt.Fprintln(out, "==> Installazione completata con successo!")
	return nil
}

func runUninstall(targetPrefix string, prefixExplicit bool, env setupEnv, out io.Writer) error {
	fmt.Fprintf(out, "==> Disinstallazione penguins-eggs da %s...\n", targetPrefix)

	removedBins := 0
	for _, name := range payloadBinaries {
		p := filepath.Join(targetPrefix, name)
		removed, err := removeIfExists(p)
		if err != nil {
			return fmt.Errorf("rimozione %s fallita: %w", p, err)
		}
		if removed {
			removedBins++
			fmt.Fprintf(out, "  [RIMOSSO] %s\n", p)
		} else {
			fmt.Fprintf(out, "  [ASSENTE] %s\n", p)
		}
	}

	rootDir := env.rootDir
	if rootDir == "" {
		rootDir = "/"
	}
	for _, sysPath := range systemCompletionPaths {
		full := filepath.Join(rootDir, strings.TrimPrefix(sysPath, "/"))
		removed, err := removeIfExists(full)
		if err != nil {
			return fmt.Errorf("rimozione completion %s fallita: %w", full, err)
		}
		if removed {
			fmt.Fprintf(out, "  [RIMOSSO] %s\n", full)
		}
	}

	if !prefixExplicit && removedBins == 0 && env.fallbackPrefix != "" && filepath.Clean(targetPrefix) != filepath.Clean(env.fallbackPrefix) {
		for _, name := range payloadBinaries {
			alt := filepath.Join(env.fallbackPrefix, name)
			if _, err := os.Stat(alt); err == nil {
				fmt.Fprintf(out, "Nota: rilevati binari in %s. Per rimuoverli esegui: sudo ./eggs-setup --uninstall --prefix %s\n",
					env.fallbackPrefix, env.fallbackPrefix)
				break
			}
		}
	}

	fmt.Fprintln(out, "==> Disinstallazione completata.")
	return nil
}

func validatePayload(payloadFS fs.FS) (map[string]int64, error) {
	if payloadFS == nil {
		return nil, errors.New("payload incorporato non inizializzato")
	}
	sizes := make(map[string]int64, len(payloadBinaries))
	for _, name := range payloadBinaries {
		entry := "payload/" + name
		info, err := fs.Stat(payloadFS, entry)
		if err != nil {
			return nil, fmt.Errorf("payload incompleto: binario incorporato %q mancante (compila tramite 'make setup' o 'make release')", name)
		}
		if info.IsDir() || info.Size() == 0 {
			return nil, fmt.Errorf("payload non valido: binario incorporato %q vuoto", name)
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
		return "", false, fmt.Errorf("directory target %s non utilizzabile: %w", targetPrefix, err)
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

func removeIfExists(path string) (bool, error) {
	err := os.Remove(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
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
	payloadStatus := "completo"
	if _, err := validatePayload(env.payloadFS); err != nil {
		payloadStatus = "stub sviluppo (senza binari incorporati)"
	}
	fmt.Fprintf(out, "penguins-eggs setup (eggs-setup) %s (%s/%s) [payload: %s]\n",
		AppVersion, env.goos, env.goarch, payloadStatus)
}

func printUsage(out io.Writer) {
	fmt.Fprintf(out, "penguins-eggs setup (eggs-setup) %s (%s/%s)\n", AppVersion, runtime.GOOS, runtime.GOARCH)
	fmt.Fprintln(out, "Installer statico autosufficiente per eggs, chef, wizard e shell completion.")
	fmt.Fprintln(out, "\nUsage:")
	fmt.Fprintln(out, "  sudo ./eggs-setup [options]")
	fmt.Fprintln(out, "\nOptions:")
	fmt.Fprintln(out, "  --prefix <dir>   Directory target di installazione (default: /usr/local/bin)")
	fmt.Fprintln(out, "  --usr-bin        Installa in /usr/bin (sempre nel PATH anche sotto sudo)")
	fmt.Fprintln(out, "  --uninstall      Rimuove eggs, chef, wizard e le relative shell completion")
	fmt.Fprintln(out, "  -v, --version    Mostra versione e architettura incorporata")
	fmt.Fprintln(out, "  -h, --help       Mostra questo messaggio di aiuto")
	fmt.Fprintln(out, "\nExamples:")
	fmt.Fprintln(out, "  sudo ./eggs-setup")
	fmt.Fprintln(out, "  sudo ./eggs-setup --prefix /usr/bin")
	fmt.Fprintln(out, "  sudo ./eggs-setup --uninstall")
}
