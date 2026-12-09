package drivers

import (
	"fmt"
	"path/filepath"
	"runtime"
)

type ArchisoDriver struct{}

func (a *ArchisoDriver) Name() string {
	return "archiso"
}

func (a *ArchisoDriver) Detect(rootDir string) bool {
	return fileExists(rootDir, "usr/lib/initcpio/hooks/archiso") ||
		fileExists(rootDir, "etc/initcpio/hooks/archiso")
}

func (a *ArchisoDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	return buildMkinitcpioLive(rootDir, kernelVersion, outputPath, mkinitcpioLiveSpec{
		driverName:   "archiso",
		requiredHook: "archiso",
		packageHint:  "mkinitcpio-archiso",
		candidateHooks: []string{
			"base", "udev", "microcode", "modconf", "kms",
			"archiso", "archiso_loop_mnt",
			"block", "filesystems", "keyboard", "keymap", "consolefont",
		},
	})
}

func (a *ArchisoDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "arch",
		KernelArgs:    fmt.Sprintf("archisobasedir=arch archisolabel=%s cow_spacesize=2G quiet splash", volumeLabel),
		SquashFSName:  filepath.ToSlash(filepath.Join(linuxUnameArch(runtime.GOARCH), "airootfs.sfs")),
		InitramfsName: "initramfs-linux.img",
	}
}
