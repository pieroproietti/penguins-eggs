package detect

import (
	"fmt"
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
		return fmt.Errorf("preparazione initramfs-tools (casper): %w", err)
	}
	defer cleanup()
	if sys.FileExists(rootDir, "usr/sbin/mkinitramfs") || sys.FileExists(rootDir, "sbin/mkinitramfs") {
		relTmp := filepath.Join("boot", "eggs-initrd.img")
		hostTmp := filepath.Join(rootDir, relTmp)
		return buildViaMkinitramfs(rootDir, kernelVersion, relTmp, hostTmp, outputPath, "casper")
	}
	if err := sys.RunCmd(rootDir, "update-initramfs", "-u", "-k", kernelVersion); err != nil {
		return fmt.Errorf("errore update-initramfs su casper: %w", err)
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
