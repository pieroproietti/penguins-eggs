package detect

import (
	"os"
	"path/filepath"
	"strings"

	"penguins-eggs/src/sys"
)

type AptManager struct{}

func (a *AptManager) Name() string {
	return "apt"
}

func (a *AptManager) Detect(rootDir string) bool {
	return sys.FileExists(rootDir, "usr/bin/apt-get") || sys.FileExists(rootDir, "usr/bin/dpkg")
}

func (a *AptManager) CleanCache(rootDir string) error {
	// Ignore apt-get errors if the chroot lacks network access or has active locks
	_ = sys.RunCmd(rootDir, "apt-get", "clean")

	cacheDirs := []string{
		"var/cache/apt/archives",
		"var/lib/apt/lists",
	}

	for _, rel := range cacheDirs {
		dir := filepath.Join(rootDir, rel)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Name() == "partial" || entry.Name() == "lock" {
				continue
			}
			_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
		}
	}

	return nil
}

func (a *AptManager) IsInstalled(rootDir string, pkgName string) bool {
	out, err := sys.RunCmdOutput(rootDir, "dpkg-query", "-W", "-f=${Status}", pkgName)
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "install ok installed"
}

func (a *AptManager) Install(rootDir string, pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	// On virgin VMs or containers /var/lib/apt/lists may be empty: refresh package indexes if needed
	if !hasAptLists(rootDir) {
		_ = sys.RunCmd(rootDir, "env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "update")
	}
	args := append([]string{"DEBIAN_FRONTEND=noninteractive", "apt-get", "install", "-y"}, pkgs...)
	return sys.RunCmd(rootDir, "env", args...)
}

func hasAptLists(rootDir string) bool {
	entries, err := os.ReadDir(filepath.Join(rootDir, "var/lib/apt/lists"))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && e.Name() != "lock" {
			return true
		}
	}
	return false
}

func (a *AptManager) Remove(rootDir string, pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	args := append([]string{"DEBIAN_FRONTEND=noninteractive", "apt-get", "purge", "-y"}, pkgs...)
	return sys.RunCmd(rootDir, "env", args...)
}
