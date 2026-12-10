package tools

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"penguins-eggs/src/drivers"
)

const safeToolPath = "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

func runToolCmd(verbose bool, out io.Writer, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), safeToolPath)
	if verbose {
		cmd.Stdout = out
		cmd.Stderr = out
	}
	return cmd.Run()
}

// CleanHost esegue la pulizia profonda del sistema host prima della rimasterizzazione ("Bleach"):
// rotazione e vacuum dei log, pulizia cache del package manager, cache Flatpak/Snap,
// history della shell di root e flush delle cache del kernel.
func CleanHost(verbose bool, out io.Writer) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("tools clean richiede privilegi di root (esegui con sudo)")
	}

	logStep := func(msg string) {
		if verbose {
			fmt.Fprintf(out, "[clean] %s\n", msg)
		}
	}

	fmt.Fprintln(out, "==> Avvio pulizia profonda del sistema (Bleach)...")

	// 1. Cache del Package Manager
	if pm, err := drivers.DetectPackageManager("/", drivers.DefaultPackageManagers()); err == nil {
		logStep("Pulizia cache package manager: " + pm.Name())
		switch pm.Name() {
		case "apt":
			_ = runToolCmd(verbose, out, "apt-get", "clean")
			_ = runToolCmd(verbose, out, "apt-get", "autoclean", "-y")
			_ = os.Remove("/var/lib/apt/lists/lock")
		case "pacman":
			_ = pm.CleanCache("/")
			_ = runToolCmd(verbose, out, "pacman", "-Scc", "--noconfirm")
		case "dnf":
			if oldOut, qErr := exec.Command("dnf", "repoquery", "--installonly", "--latest-limit=-1", "-q").Output(); qErr == nil {
				oldPkgs := strings.Fields(string(oldOut))
				if len(oldPkgs) > 0 {
					rmArgs := append([]string{"remove", "-y"}, oldPkgs...)
					_ = runToolCmd(verbose, out, "dnf", rmArgs...)
				}
			}
			_ = runToolCmd(verbose, out, "dnf", "clean", "all")
		case "zypper":
			_ = runToolCmd(verbose, out, "zypper", "--non-interactive", "clean", "--all")
		}
	} else if _, apkErr := os.Stat("/sbin/apk"); apkErr == nil {
		logStep("Pulizia cache apk")
		_ = runToolCmd(verbose, out, "apk", "cache", "clean")
		_ = runToolCmd(verbose, out, "apk", "cache", "purge")
	}

	// 2. Cache Flatpak e Snap
	logStep("Pulizia cache Flatpak e Snap")
	if matches, err := filepath.Glob("/var/tmp/flatpak-cache-*"); err == nil {
		for _, m := range matches {
			_ = os.RemoveAll(m)
		}
	}
	_ = os.RemoveAll("/var/lib/snapd/cache")

	// 3. History shell di root
	logStep("Rimozione history shell di root")
	for _, h := range []string{"/root/.bash_history", "/root/.zsh_history"} {
		_ = os.Remove(h)
	}

	// 4. Rotazione e pulizia log di sistema
	logStep("Pulizia log di sistema")
	if st, err := os.Stat("/run/systemd/system"); err == nil && st.IsDir() {
		_ = runToolCmd(verbose, out, "journalctl", "--rotate")
		_ = runToolCmd(verbose, out, "journalctl", "--vacuum-time=1s")
	} else {
		_ = filepath.WalkDir("/var/log", func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			if strings.HasSuffix(path, ".gz") || strings.HasSuffix(path, ".old") {
				_ = os.Remove(path)
				return nil
			}
			if d.Type().IsRegular() {
				_ = os.Truncate(path, 0)
			}
			return nil
		})
	}

	// 5. Flush cache kernel
	logStep("Flush cache kernel (sync + drop_caches)")
	syscall.Sync()
	_ = os.WriteFile("/proc/sys/vm/drop_caches", []byte("3\n"), 0644)

	fmt.Fprintln(out, "==> Sistema ripulito: la prossima ISO sarà più compatta.")
	return nil
}
