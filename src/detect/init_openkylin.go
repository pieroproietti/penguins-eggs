package detect

import (
	"fmt"
	"os"
	"path/filepath"

	"penguins-eggs/src/sys"
)

type OpenKylinDriver struct{}

func (k *OpenKylinDriver) Name() string {
	return "openkylin"
}

func isOpenKylinRoot(rootDir string) bool {
	if sys.ReadOSRelease(rootDir).ID == "openkylin" {
		return true
	}
	return sys.FileExists(rootDir, "usr/bin/kylin-os-installer")
}

func (k *OpenKylinDriver) Detect(rootDir string) bool {
	if IsDracutSystem(rootDir) || !isOpenKylinRoot(rootDir) {
		return false
	}
	// Only select OpenKylinDriver (boot=live, /live) when live-boot is actually installed;
	// if casper is installed instead (e.g. openKylin huanghe arm64 where live-boot is absent
	// from the repository), fall through to CasperDriver (boot=casper, /casper).
	return hasLiveBootScripts(rootDir)
}

func (k *OpenKylinDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	cleanup, err := prepareInitramfsToolsConfig(rootDir)
	if err != nil {
		return fmt.Errorf("prepare initramfs-tools (openKylin): %w", err)
	}
	defer cleanup()
	if err := os.MkdirAll(filepath.Dir(outputPath), 0755); err != nil {
		return err
	}
	if sys.FileExists(rootDir, "usr/sbin/mkinitramfs") || sys.FileExists(rootDir, "sbin/mkinitramfs") {
		relTmp := filepath.Join("boot", "eggs-initrd.img")
		hostTmp := filepath.Join(rootDir, relTmp)
		return buildViaMkinitramfs(rootDir, kernelVersion, relTmp, hostTmp, outputPath, "openKylin")
	}

	marker := filepath.Join(rootDir, ".live-build")
	_ = os.WriteFile(marker, nil, 0644)
	defer os.Remove(marker)

	if err := sys.RunCmd(rootDir, "update-initramfs", "-c", "-k", kernelVersion); err != nil {
		if uErr := sys.RunCmd(rootDir, "update-initramfs", "-u", "-k", kernelVersion); uErr != nil {
			return fmt.Errorf("update-initramfs failed on openKylin (%s): %w", kernelVersion, uErr)
		}
	}
	srcInitrd := filepath.Join(rootDir, "boot", "initrd.img-"+kernelVersion)
	return sys.CopyFileStreaming(srcInitrd, outputPath)
}

func (k *OpenKylinDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "live",
		KernelArgs:    "boot=live components cow_spacesize=2G quiet splash",
		SquashFSName:  "filesystem.squashfs",
		InitramfsName: "initrd.img",
	}
}
