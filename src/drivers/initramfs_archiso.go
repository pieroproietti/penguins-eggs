package drivers

import "fmt"

type ArchisoDriver struct{}

func (a *ArchisoDriver) Name() string {
	return "archiso"
}

func (a *ArchisoDriver) Detect(rootDir string) bool {
	return fileExists(rootDir, "usr/lib/initcpio/hooks/archiso") ||
		fileExists(rootDir, "etc/initcpio/hooks/archiso")
}

func (a *ArchisoDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	if err := runCmd(rootDir, "mkinitcpio", "-k", kernelVersion, "-c", "/etc/mkinitcpio.conf", "-g", outputPath); err != nil {
		return fmt.Errorf("errore mkinitcpio su archiso: %w", err)
	}
	return nil
}

func (a *ArchisoDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "arch",
		KernelArgs:    fmt.Sprintf("archisobasedir=arch archisolabel=%s quiet splash", volumeLabel),
		SquashFSName:  "airootfs.sfs",
		InitramfsName: "initramfs-linux.img",
	}
}
