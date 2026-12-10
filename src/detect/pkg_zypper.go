package detect

import "penguins-eggs/src/sys"

type ZypperManager struct{}

func (z *ZypperManager) Name() string {
	return "zypper"
}

func (z *ZypperManager) Detect(rootDir string) bool {
	return sys.FileExists(rootDir, "usr/bin/zypper")
}

func (z *ZypperManager) CleanCache(rootDir string) error {
	return sys.RunCmd(rootDir, "zypper", "clean", "--all")
}

func (z *ZypperManager) IsInstalled(rootDir string, pkgName string) bool {
	return sys.RunCmd(rootDir, "rpm", "-q", pkgName) == nil
}

func (z *ZypperManager) Install(rootDir string, pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	args := append([]string{"--non-interactive", "install"}, pkgs...)
	return sys.RunCmd(rootDir, "zypper", args...)
}

func (z *ZypperManager) Remove(rootDir string, pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	args := append([]string{"--non-interactive", "remove"}, pkgs...)
	return sys.RunCmd(rootDir, "zypper", args...)
}
