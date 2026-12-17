package tools

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DefaultInstallPrefix  = "/usr/local/bin"
	FallbackInstallPrefix = "/usr/bin"
	SystemConfigDir       = "/etc/penguins-eggs.d"
)

var (
	// SuiteBinaries lists all standalone binaries installed by eggs-setup.
	SuiteBinaries = []string{"eggs", "chef", "wizard"}

	// SystemCompletionPaths lists all system-wide shell completion files installed for eggs and chef.
	SystemCompletionPaths = []string{
		BashCompletionSystemPath,
		ZshCompletionSystemPath,
		FishCompletionSystemPath,
		"/usr/share/bash-completion/completions/chef",
		"/usr/share/zsh/vendor-completions/_chef",
		"/usr/share/fish/vendor_completions.d/chef.fish",
	}
)

// UninstallOptions configures how UninstallSuite removes penguins-eggs from a system or rootDir.
type UninstallOptions struct {
	TargetPrefix   string
	PrefixExplicit bool
	FallbackPrefix string
	RootDir        string
	Purge          bool
	Getenv         func(string) string
}

// ResolvePrefixFlag validates --prefix and --usr-bin together and returns the cleaned target prefix
// and whether the prefix was explicitly chosen by the caller.
func ResolvePrefixFlag(rawPrefix string, prefixExplicit bool, usrBin bool, fallbackPrefix string) (string, bool, error) {
	targetPrefix := strings.TrimSpace(rawPrefix)
	if usrBin {
		if prefixExplicit && filepath.Clean(targetPrefix) != filepath.Clean(fallbackPrefix) {
			return "", false, errors.New("cannot use --prefix and --usr-bin together with conflicting values")
		}
		targetPrefix = fallbackPrefix
		prefixExplicit = true
	}
	if targetPrefix == "" {
		return "", false, errors.New("--prefix cannot be empty")
	}
	return filepath.Clean(targetPrefix), prefixExplicit, nil
}

// UninstallSuite removes eggs, chef, wizard, their 6 system shell completions,
// and local ~/.chef recipe caches. When Purge is true, it also removes /etc/penguins-eggs.d.
func UninstallSuite(opts UninstallOptions, out io.Writer) error {
	targetPrefix := filepath.Clean(opts.TargetPrefix)
	if opts.Purge {
		fmt.Fprintf(out, "==> Purging penguins-eggs from %s...\n", targetPrefix)
	} else {
		fmt.Fprintf(out, "==> Uninstalling penguins-eggs from %s...\n", targetPrefix)
	}

	for _, name := range SuiteBinaries {
		p := filepath.Join(targetPrefix, name)
		removed, err := RemoveFileIfExists(p)
		if err != nil {
			return fmt.Errorf("failed to remove %s: %w", p, err)
		}
		if removed {
			fmt.Fprintf(out, "  [REMOVED] %s\n", p)
		} else {
			fmt.Fprintf(out, "  [ABSENT] %s\n", p)
		}
	}

	if !opts.PrefixExplicit && opts.FallbackPrefix != "" && targetPrefix != filepath.Clean(opts.FallbackPrefix) {
		altDir := filepath.Clean(opts.FallbackPrefix)
		for _, name := range SuiteBinaries {
			alt := filepath.Join(altDir, name)
			removed, err := RemoveFileIfExists(alt)
			if err != nil {
				return fmt.Errorf("failed to remove %s: %w", alt, err)
			}
			if removed {
				fmt.Fprintf(out, "  [REMOVED] %s\n", alt)
			}
		}
	}

	rootDir := opts.RootDir
	if rootDir == "" {
		rootDir = "/"
	}

	for _, sysPath := range SystemCompletionPaths {
		full := filepath.Join(rootDir, strings.TrimPrefix(sysPath, "/"))
		removed, err := RemoveFileIfExists(full)
		if err != nil {
			return fmt.Errorf("failed to remove completion %s: %w", full, err)
		}
		if removed {
			fmt.Fprintf(out, "  [REMOVED] %s\n", full)
		}
	}

	for _, chefDir := range candidateChefCacheDirs(rootDir, opts.Getenv) {
		removed, err := removeChefCachePath(chefDir)
		if err != nil {
			return fmt.Errorf("failed to remove chef cache %s: %w", chefDir, err)
		}
		if removed {
			fmt.Fprintf(out, "  [REMOVED] %s\n", chefDir)
		}
	}

	configDir := filepath.Join(rootDir, strings.TrimPrefix(SystemConfigDir, "/"))
	if opts.Purge {
		if filepath.Base(configDir) != "penguins-eggs.d" {
			return fmt.Errorf("refusing to purge unexpected configuration path %s", configDir)
		}
		if _, err := os.Lstat(configDir); err == nil {
			if err := os.RemoveAll(configDir); err != nil {
				return fmt.Errorf("failed to purge %s: %w", configDir, err)
			}
			fmt.Fprintf(out, "  [PURGED] %s\n", configDir)
		} else if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(out, "  [ABSENT] %s\n", configDir)
		} else {
			return fmt.Errorf("failed to inspect %s: %w", configDir, err)
		}
		fmt.Fprintln(out, "==> Purge complete.")
		return nil
	}

	if _, err := os.Lstat(configDir); err == nil {
		fmt.Fprintf(out, "  [KEPT] %s (pass --purge to also remove configuration directory)\n", configDir)
	}

	fmt.Fprintln(out, "==> Uninstallation complete.")
	return nil
}

// RemoveFileIfExists unlinks path if it exists and reports whether a file was removed.
func RemoveFileIfExists(path string) (bool, error) {
	err := os.Remove(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func candidateChefCacheDirs(rootDir string, getenv func(string) string) []string {
	if rootDir == "" {
		rootDir = "/"
	}
	seen := make(map[string]bool)
	var dirs []string
	addHome := func(homeRelOrAbs string) {
		trimmed := strings.TrimSpace(homeRelOrAbs)
		if trimmed == "" || trimmed == "/" {
			return
		}
		chefPath := filepath.Clean(filepath.Join(rootDir, strings.TrimPrefix(trimmed, "/"), ".chef"))
		if filepath.Base(chefPath) != ".chef" || seen[chefPath] {
			return
		}
		seen[chefPath] = true
		dirs = append(dirs, chefPath)
	}

	addHome("/root")

	if entries, err := os.ReadDir(filepath.Join(rootDir, "home")); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if name == "" || name == "." || name == ".." {
				continue
			}
			addHome(filepath.Join("/home", name))
		}
	}

	if f, err := os.Open(filepath.Join(rootDir, "etc", "passwd")); err == nil {
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			fields := strings.Split(scanner.Text(), ":")
			if len(fields) < 7 {
				continue
			}
			uid, err := strconv.Atoi(fields[2])
			if err != nil || (uid != 0 && (uid < 1000 || uid >= 60000)) {
				continue
			}
			shell := fields[6]
			if strings.HasSuffix(shell, "nologin") || strings.HasSuffix(shell, "/false") {
				continue
			}
			addHome(fields[5])
		}
		_ = f.Close()
	}

	if filepath.Clean(rootDir) == "/" && getenv != nil {
		if sudoUser := strings.TrimSpace(getenv("SUDO_USER")); sudoUser != "" {
			if u, err := user.Lookup(sudoUser); err == nil && u.HomeDir != "" {
				addHome(u.HomeDir)
			}
		}
	}

	return dirs
}

func removeChefCachePath(chefDir string) (bool, error) {
	if filepath.Base(chefDir) != ".chef" {
		return false, fmt.Errorf("refusing to remove non-.chef path %s", chefDir)
	}
	info, err := os.Lstat(chefDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(chefDir); err != nil {
			return false, err
		}
		return true, nil
	}
	if err := os.RemoveAll(chefDir); err != nil {
		return false, err
	}
	return true, nil
}
