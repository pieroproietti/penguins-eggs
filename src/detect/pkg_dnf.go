package detect

import "penguins-eggs/src/sys"

type DnfManager struct{}

func (d *DnfManager) Name() string {
	return "dnf"
}

func (d *DnfManager) Detect(rootDir string) bool {
	return sys.FileExists(rootDir, "usr/bin/dnf")
}

func (d *DnfManager) CleanCache(rootDir string) error {
	return sys.RunCmd(rootDir, "dnf", "clean", "all")
}

func (d *DnfManager) IsInstalled(rootDir string, pkgName string) bool {
	return sys.RunCmd(rootDir, "rpm", "-q", pkgName) == nil
}

func (d *DnfManager) Install(rootDir string, pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	args := append([]string{"install", "-y"}, pkgs...)
	return sys.RunCmd(rootDir, "dnf", args...)
}

func (d *DnfManager) Remove(rootDir string, pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	args := append([]string{"remove", "-y"}, pkgs...)
	return sys.RunCmd(rootDir, "dnf", args...)
}
