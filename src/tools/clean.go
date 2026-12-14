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

	"penguins-eggs/src/detect"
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

// CleanHost performs a deep cleanup of the host system before remastering ("Bleach"):
// log rotation and vacuuming, package manager cache cleanup, Flatpak/Snap cache cleanup,
// root shell history removal, and kernel cache flushing.
func CleanHost(verbose bool, out io.Writer) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("tools clean requires root privileges (run with sudo)")
	}

	logStep := func(msg string) {
		if verbose {
			fmt.Fprintf(out, "[clean] %s\n", msg)
		}
	}

	fmt.Fprintln(out, "==> Starting deep system cleanup (Bleach)...")

	// 1. Package manager cache
	if pm, err := detect.DetectPackageManager("/", detect.DefaultPackageManagers()); err == nil {
		logStep("Cleaning package manager cache: " + pm.Name())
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
		logStep("Cleaning apk cache")
		_ = runToolCmd(verbose, out, "apk", "cache", "clean")
		_ = runToolCmd(verbose, out, "apk", "cache", "purge")
	}

	// 2. Flatpak and Snap caches
	logStep("Cleaning Flatpak and Snap caches")
	if matches, err := filepath.Glob("/var/tmp/flatpak-cache-*"); err == nil {
		for _, m := range matches {
			_ = os.RemoveAll(m)
		}
	}
	_ = os.RemoveAll("/var/lib/snapd/cache")

	// 3. Root shell history
	logStep("Removing root shell history")
	for _, h := range []string{"/root/.bash_history", "/root/.zsh_history"} {
		_ = os.Remove(h)
	}

	// 4. System log rotation and cleanup
	logStep("Cleaning system logs")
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

	// 5. Flush kernel caches
	logStep("Flushing kernel caches (sync + drop_caches)")
	syscall.Sync()
	_ = os.WriteFile("/proc/sys/vm/drop_caches", []byte("3\n"), 0644)

	fmt.Fprintln(out, "==> System cleaned: your next ISO will be more compact.")
	return nil
}
