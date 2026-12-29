package detect

import (
	"fmt"
	"os"
	"path/filepath"

	"penguins-eggs/src/sys"
)

type CasperDriver struct{}

func (c *CasperDriver) Name() string {
	return "casper"
}

func (c *CasperDriver) Detect(rootDir string) bool {
	if IsDracutSystem(rootDir) {
		return false
	}
	return sys.FileExists(rootDir, "usr/share/initramfs-tools/scripts/casper") ||
		sys.FileExists(rootDir, "usr/lib/initramfs-tools/scripts/casper")
}

func (c *CasperDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	cleanup, err := prepareInitramfsToolsConfig(rootDir)
	if err != nil {
		return fmt.Errorf("prepare initramfs-tools (casper): %w", err)
	}
	defer cleanup()
	if err := os.MkdirAll(filepath.Dir(outputPath), 0755); err != nil {
		return err
	}
	if sys.FileExists(rootDir, "usr/sbin/mkinitramfs") || sys.FileExists(rootDir, "sbin/mkinitramfs") {
		relTmp := filepath.Join("boot", "eggs-initrd.img")
		hostTmp := filepath.Join(rootDir, relTmp)
		return buildViaMkinitramfs(rootDir, kernelVersion, relTmp, hostTmp, outputPath, "casper")
	}
	if err := sys.RunCmd(rootDir, "update-initramfs", "-c", "-k", kernelVersion); err != nil {
		if uErr := sys.RunCmd(rootDir, "update-initramfs", "-u", "-k", kernelVersion); uErr != nil {
			return fmt.Errorf("update-initramfs failed on casper (%s): %w", kernelVersion, uErr)
		}
	}
	srcInitrd := filepath.Join(rootDir, "boot", "initrd.img-"+kernelVersion)
	return sys.CopyFileStreaming(srcInitrd, outputPath)
}

func (c *CasperDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "casper",
		KernelArgs:    "boot=casper quiet splash",
		SquashFSName:  "filesystem.squashfs",
		InitramfsName: "initrd.img",
	}
}
