package drivers

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type OpenKylinDriver struct{}

func (k *OpenKylinDriver) Name() string {
	return "openkylin"
}

func (k *OpenKylinDriver) Detect(rootDir string) bool {
	osRelease, err := os.ReadFile(filepath.Join(rootDir, "etc/os-release"))
	if err == nil && strings.Contains(strings.ToLower(string(osRelease)), "id=openkylin") {
		return true
	}
	return fileExists(rootDir, "usr/bin/kylin-os-installer")
}

func (k *OpenKylinDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	// openKylin usa update-initramfs con i propri hook Python/UKUI già integrati
	if err := runCmd(rootDir, "update-initramfs", "-c", "-k", kernelVersion); err != nil {
		return fmt.Errorf("errore update-initramfs su openKylin: %w", err)
	}
	srcInitrd := filepath.Join(rootDir, "boot", "initrd.img-"+kernelVersion)
	return copyFile(srcInitrd, outputPath)
}

func (k *OpenKylinDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "live",
		KernelArgs:    "boot=live components quiet splash",
		SquashFSName:  "filesystem.squashfs",
		InitramfsName: "initrd.img",
	}
}
