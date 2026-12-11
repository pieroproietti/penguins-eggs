package detect

import (
	"fmt"
	"os"
	"path/filepath"

	"penguins-eggs/src/sys"
)

type AlpineDriver struct{}

func (a *AlpineDriver) Name() string {
	return "alpine"
}

func (a *AlpineDriver) Detect(rootDir string) bool {
	if IsDracutSystem(rootDir) {
		return false
	}
	return sys.FileExists(rootDir, "sbin/mkinitfs") || sys.FileExists(rootDir, "usr/sbin/mkinitfs")
}

func (a *AlpineDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	if rootDir == "" {
		rootDir = "/"
	}
	relTmp := filepath.Join("boot", "eggs-initrd.img")
	hostTmp := filepath.Join(rootDir, relTmp)
	if err := os.MkdirAll(filepath.Dir(hostTmp), 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outputPath), 0755); err != nil {
		return err
	}
	_ = os.Remove(hostTmp)
	defer os.Remove(hostTmp)

	if err := execInitramfsCmd(rootDir, "mkinitfs", "-o", "/"+filepath.ToSlash(relTmp), kernelVersion); err != nil {
		return fmt.Errorf("errore mkinitfs su alpine (%s): %w", kernelVersion, err)
	}
	return sys.CopyFileStreaming(hostTmp, outputPath)
}

func (a *AlpineDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "live",
		KernelArgs:    fmt.Sprintf("alpinelivelabel=%s alpinelivesquashfs=/mnt/live/filesystem.squashfs quiet", volumeLabel),
		SquashFSName:  "filesystem.squashfs",
		InitramfsName: "initrd.img",
	}
}
