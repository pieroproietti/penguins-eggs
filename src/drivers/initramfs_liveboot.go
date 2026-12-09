package drivers

import (
	"fmt"
	"path/filepath"
)

type LiveBootDriver struct{}

func (l *LiveBootDriver) Name() string {
	return "live-boot"
}

func (l *LiveBootDriver) Detect(rootDir string) bool {
	return fileExists(rootDir, "usr/share/initramfs-tools/scripts/live") ||
		fileExists(rootDir, "usr/lib/initramfs-tools/scripts/live") ||
		fileExists(rootDir, "sbin/live-boot")
}

func (l *LiveBootDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	if err := runCmd(rootDir, "update-initramfs", "-c", "-k", kernelVersion); err != nil {
		return fmt.Errorf("errore update-initramfs su live-boot: %w", err)
	}
	srcInitrd := filepath.Join(rootDir, "boot", "initrd.img-"+kernelVersion)
	return copyFile(srcInitrd, outputPath)
}

func (l *LiveBootDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "live",
		KernelArgs:    "boot=live components quiet splash",
		SquashFSName:  "filesystem.squashfs",
		InitramfsName: "initrd.img",
	}
}