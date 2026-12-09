package drivers

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// fileExists controlla se un file o eseguibile esiste relativo a rootDir.
func fileExists(rootDir, relPath string) bool {
	fullPath := filepath.Join(rootDir, relPath)
	info, err := os.Stat(fullPath)
	return err == nil && !info.IsDir()
}

// buildCmd prepara un exec.Cmd diretto (se rootDir è "/") oppure tramite chroot.
func buildCmd(rootDir string, name string, args ...string) *exec.Cmd {
	if rootDir == "" || rootDir == "/" {
		return exec.Command(name, args...)
	}
	chrootArgs := append([]string{rootDir, name}, args...)
	return exec.Command("chroot", chrootArgs...)
}

// runCmd esegue un comando direttamente (se rootDir è "/") oppure tramite chroot.
func runCmd(rootDir string, name string, args ...string) error {
	return buildCmd(rootDir, name, args...).Run()
}

// runCmdOutput esegue un comando e restituisce lo stdout.
func runCmdOutput(rootDir string, name string, args ...string) ([]byte, error) {
	return buildCmd(rootDir, name, args...).Output()
}

// copyFile copia un file in streaming tramite io.Copy per evitare picchi di RAM.
func copyFile(src, dst string) error {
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
