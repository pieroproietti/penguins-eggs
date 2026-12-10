package detect

import (
	"os"
	"path/filepath"

	"penguins-eggs/src/sys"
)

type PacmanManager struct{}

func (p *PacmanManager) Name() string {
	return "pacman"
}

func (p *PacmanManager) Detect(rootDir string) bool {
	return sys.FileExists(rootDir, "usr/bin/pacman")
}

func (p *PacmanManager) CleanCache(rootDir string) error {
	pkgCache := filepath.Join(rootDir, "var/cache/pacman/pkg")
	entries, err := os.ReadDir(pkgCache)
	if err != nil {
		return nil // La directory potrebbe non esistere su sistemi minimali
	}

	for _, entry := range entries {
		_ = os.RemoveAll(filepath.Join(pkgCache, entry.Name()))
	}

	return nil
}

func (p *PacmanManager) IsInstalled(rootDir string, pkgName string) bool {
	return sys.RunCmd(rootDir, "pacman", "-Qi", pkgName) == nil
}

func (p *PacmanManager) Install(rootDir string, pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	flag := "-S"
	if !hasPacmanSyncDB(rootDir) {
		flag = "-Sy"
	}
	args := append([]string{flag, "--noconfirm", "--needed"}, pkgs...)
	return sys.RunCmd(rootDir, "pacman", args...)
}

func hasPacmanSyncDB(rootDir string) bool {
	matches, _ := filepath.Glob(filepath.Join(rootDir, "var/lib/pacman/sync/*.db"))
	return len(matches) > 0
}

func (p *PacmanManager) Remove(rootDir string, pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	args := append([]string{"-Rns", "--noconfirm"}, pkgs...)
	return sys.RunCmd(rootDir, "pacman", args...)
}
