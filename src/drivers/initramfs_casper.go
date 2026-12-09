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
	if err := runCmd(rootDir, "update-initramfs", "-c", "-k", kernelVersion); err != nil {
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