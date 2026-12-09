package drivers

type DnfManager struct{}

func (d *DnfManager) Name() string {
	return "dnf"
}

func (d *DnfManager) Detect(rootDir string) bool {
	return fileExists(rootDir, "usr/bin/dnf")
}

func (d *DnfManager) CleanCache(rootDir string) error {
	return runCmd(rootDir, "dnf", "clean", "all")
}

func (d *DnfManager) IsInstalled(rootDir string, pkgName string) bool {
	return runCmd(rootDir, "rpm", "-q", pkgName) == nil
}

func (d *DnfManager) Install(rootDir string, pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	args := append([]string{"install", "-y"}, pkgs...)
	return runCmd(rootDir, "dnf", args...)
}

func (d *DnfManager) Remove(rootDir string, pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	args := append([]string{"remove", "-y"}, pkgs...)
	return runCmd(rootDir, "dnf", args...)
}
