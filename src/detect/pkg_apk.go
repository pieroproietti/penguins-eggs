package detect

import (
	"os"
	"path/filepath"

	"penguins-eggs/src/sys"
)

type ApkManager struct{}

func (a *ApkManager) Name() string {
	return "apk"
}

func (a *ApkManager) Detect(rootDir string) bool {
	return sys.FileExists(rootDir, "sbin/apk") || sys.FileExists(rootDir, "usr/sbin/apk")
}

func (a *ApkManager) CleanCache(rootDir string) error {
	apkCache := filepath.Join(rootDir, "var/cache/apk")
	entries, err := os.ReadDir(apkCache)
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		_ = os.RemoveAll(filepath.Join(apkCache, entry.Name()))
	}
	return nil
}

func (a *ApkManager) IsInstalled(rootDir string, pkgName string) bool {
	return sys.RunCmd(rootDir, "apk", "info", "-e", pkgName) == nil
}

func (a *ApkManager) Install(rootDir string, pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	args := append([]string{"add", "--no-cache"}, pkgs...)
	return sys.RunCmd(rootDir, "apk", args...)
}

func (a *ApkManager) Remove(rootDir string, pkgs ...string) error {
	if len(pkgs) == 0 {
		return nil
	}
	args := append([]string{"del"}, pkgs...)
	return sys.RunCmd(rootDir, "apk", args...)
}
