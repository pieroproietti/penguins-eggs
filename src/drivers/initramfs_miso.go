package drivers

import (
	"fmt"
	"path/filepath"
	"runtime"
)

type MisoDriver struct{}

func (m *MisoDriver) Name() string {
	return "miso"
}

func (m *MisoDriver) Detect(rootDir string) bool {
	return fileExists(rootDir, "usr/lib/initcpio/hooks/miso") ||
		fileExists(rootDir, "etc/initcpio/hooks/miso")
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
		LiveDir:       "manjaro",
		KernelArgs:    fmt.Sprintf("misobasedir=manjaro misolabel=%s cow_spacesize=2G quiet splash", volumeLabel),
		SquashFSName:  filepath.ToSlash(filepath.Join(linuxUnameArch(runtime.GOARCH), "livefs.sfs")),
		InitramfsName: "initramfs.img",
	}
}
