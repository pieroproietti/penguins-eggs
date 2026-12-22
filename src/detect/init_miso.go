package detect

import (
	"fmt"
	"path/filepath"
	"runtime"

	"penguins-eggs/src/sys"
)

type MisoDriver struct{}

func (m *MisoDriver) Name() string {
	return "miso"
}

func (m *MisoDriver) Detect(rootDir string) bool {
	if IsDracutSystem(rootDir) {
		return false
	}
	return sys.FileExists(rootDir, "usr/lib/initcpio/hooks/miso") ||
		sys.FileExists(rootDir, "etc/initcpio/hooks/miso")
}

func (m *MisoDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	return buildMkinitcpioLive(rootDir, kernelVersion, outputPath, mkinitcpioLiveSpec{
		driverName:   "miso",
		requiredHook: "miso",
		packageHint:  "manjaro-tools-iso",
		candidateHooks: []string{
			"base", "udev", "microcode", "modconf", "kms",
			"miso", "miso_loop_mnt",
			"block", "keyboard", "keymap", "consolefont", "filesystems",
		},
	})
}

func (m *MisoDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "live",
		KernelArgs:    fmt.Sprintf("misolabel=%s misobasedir=live cow_spacesize=2G quiet splash", volumeLabel),
		RamKernelArg:  "copytoram",
		SquashFSName:  filepath.ToSlash(filepath.Join(sys.LinuxUnameArch(runtime.GOARCH), "livefs.sfs")),
		InitramfsName: "initramfs.img",
	}
}
