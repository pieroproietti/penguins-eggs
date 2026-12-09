package drivers

type ZypperManager struct{}

func (z *ZypperManager) Name() string {
	return "zypper"
}

func (z *ZypperManager) Detect(rootDir string) bool {
	return fileExists(rootDir, "usr/bin/zypper")
}

func (z *ZypperManager) CleanCache(rootDir string) error {
	return runCmd(rootDir, "zypper", "clean", "--all")
}

func (z *ZypperManager) IsInstalled(rootDir string, pkgName string) bool {
	return runCmd(rootDir, "rpm", "-q", pkgName) == nil
}

func (z *ZypperManager) Install(rootDir string, pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	args := append([]string{"--non-interactive", "install"}, pkgs...)
	return runCmd(rootDir, "zypper", args...)
}

func (z *ZypperManager) Remove(rootDir string, pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	args := append([]string{"--non-interactive", "remove"}, pkgs...)
	return runCmd(rootDir, "zypper", args...)
}
