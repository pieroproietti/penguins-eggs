package drivers

import "fmt"

type MisoDriver struct{}

func (m *MisoDriver) Name() string {
	return "miso"
}

func (m *MisoDriver) Detect(rootDir string) bool {
	return fileExists(rootDir, "usr/lib/initcpio/hooks/miso") ||
		fileExists(rootDir, "etc/initcpio/hooks/miso")
}

func (m *MisoDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	// Richiede un preset mkinitcpio dedicato alla live (es. /etc/mkinitcpio.d/eggs.conf)
	if err := runCmd(rootDir, "mkinitcpio", "-k", kernelVersion, "-c", "/etc/mkinitcpio.conf", "-g", outputPath); err != nil {
		return fmt.Errorf("errore mkinitcpio su miso: %w", err)
	}
	return nil
}

func (m *MisoDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "manjaro",
		KernelArgs:    fmt.Sprintf("misobasedir=manjaro misolabel=%s quiet splash", volumeLabel),
		SquashFSName:  "rootfs.sfs",
		InitramfsName: "initramfs.img",
	}
}
