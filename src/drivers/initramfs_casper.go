package drivers

import (
	"fmt"
	"path/filepath"
)

type CasperDriver struct{}

func (c *CasperDriver) Name() string {
	return "casper"
}

func (c *CasperDriver) Detect(rootDir string) bool {
	return fileExists(rootDir, "usr/share/initramfs-tools/scripts/casper") ||
		fileExists(rootDir, "usr/lib/initramfs-tools/scripts/casper")
}

func (c *CasperDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	if err := prepareInitramfsToolsConfig(rootDir); err != nil {
		return fmt.Errorf("preparazione initramfs-tools (casper): %w", err)
	}
	if fileExists(rootDir, "usr/sbin/mkinitramfs") || fileExists(rootDir, "sbin/mkinitramfs") {
		relTmp := filepath.Join("boot", "eggs-initrd.img")
		hostTmp := filepath.Join(rootDir, relTmp)
		return buildViaMkinitramfs(rootDir, kernelVersion, relTmp, hostTmp, outputPath, "casper")
	}
	if err := runCmd(rootDir, "update-initramfs", "-u", "-k", kernelVersion); err != nil {
		return fmt.Errorf("errore update-initramfs su casper: %w", err)
	}
	srcInitrd := filepath.Join(rootDir, "boot", "initrd.img-"+kernelVersion)
	return copyFile(srcInitrd, outputPath)
}

func (c *CasperDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "casper",
		KernelArgs:    "boot=casper quiet splash",
		SquashFSName:  "filesystem.squashfs",
		InitramfsName: "initrd.img",
	}
}