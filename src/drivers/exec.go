package drivers

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// fileExists controlla se un file o eseguibile esiste relativo a rootDir.
func fileExists(rootDir, relPath string) bool {
	fullPath := filepath.Join(rootDir, relPath)
	info, err := os.Stat(fullPath)
	return err == nil && !info.IsDir()
}

const safeSystemPath = "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// buildCmd prepara un exec.Cmd diretto (se rootDir è "/") oppure tramite chroot,
// garantendo che /usr/sbin e /sbin siano sempre nel PATH (fondamentale su Debian).
func buildCmd(rootDir string, name string, args ...string) *exec.Cmd {
	var cmd *exec.Cmd
	if rootDir == "" || rootDir == "/" {
		cmd = exec.Command(name, args...)
	} else {
		chrootBin := "chroot"
		if _, err := os.Stat("/usr/sbin/chroot"); err == nil {
			chrootBin = "/usr/sbin/chroot"
		}
		chrootArgs := append([]string{rootDir, name}, args...)
		cmd = exec.Command(chrootBin, chrootArgs...)
	}
	cmd.Env = append(os.Environ(), safeSystemPath)
	return cmd
}

// runCmd esegue un comando direttamente (se rootDir è "/") oppure tramite chroot,
// allegando l'output diagnostico (stdout/stderr) in caso di errore.
func runCmd(rootDir string, name string, args ...string) error {
	out, err := buildCmd(rootDir, name, args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// runCmdOutput esegue un comando e restituisce lo stdout.
func runCmdOutput(rootDir string, name string, args ...string) ([]byte, error) {
	return buildCmd(rootDir, name, args...).Output()
}

// linuxUnameArch converte l'architettura Go (GOARCH) nel nome restituito da `uname -m`
// usato dagli hook runtime archiso e miso (es. /arch/x86_64/airootfs.sfs).
func linuxUnameArch(goarch string) string {
	switch goarch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "386":
		return "i686"
	default:
		return goarch
	}
}

// copyFile copia un file in streaming tramite io.Copy per evitare picchi di RAM.
func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}

	return out.Close()
}
