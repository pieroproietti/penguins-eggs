package detect

import (
	"fmt"
	"path/filepath"
	"runtime"

	"penguins-eggs/src/sys"
)

type ArchisoDriver struct{}

func (a *ArchisoDriver) Name() string {
	return "archiso"
}

func (a *ArchisoDriver) Detect(rootDir string) bool {
	if IsDracutSystem(rootDir) {
		return false
	}
	return sys.FileExists(rootDir, "usr/lib/initcpio/hooks/archiso") ||
		sys.FileExists(rootDir, "etc/initcpio/hooks/archiso")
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
		LiveDir:       "live",
		KernelArgs:    fmt.Sprintf("archisolabel=%s archisobasedir=live cow_spacesize=2G quiet splash", volumeLabel),
		RamKernelArg:  "copytoram",
		SquashFSName:  filepath.ToSlash(filepath.Join(sys.LinuxUnameArch(runtime.GOARCH), "airootfs.sfs")),
		InitramfsName: "initramfs-linux.img",
	}
}
