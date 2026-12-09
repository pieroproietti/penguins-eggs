package drivers

import "fmt"

type DracutDriver struct{}

func (d *DracutDriver) Name() string {
	return "dracut"
}

func (d *DracutDriver) Detect(rootDir string) bool {
	return fileExists(rootDir, "usr/bin/dracut") || fileExists(rootDir, "sbin/dracut")
}

func (d *DracutDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	args := []string{
		"--force",
		"--add", "dmsquash-live pollcdrom",
		"--omit", "systemd-networkd",
		outputPath,
		kernelVersion,
	}
	if err := runCmd(rootDir, "dracut", args...); err != nil {
		return fmt.Errorf("errore dracut: %w", err)
	}
	return nil
}

func (d *DracutDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "LiveOS",
		KernelArgs:    fmt.Sprintf("root=live:CDLABEL=%s rd.live.image rd.live.dir=LiveOS quiet splash", volumeLabel),
		SquashFSName:  "squashfs.img",
		InitramfsName: "initrd.img",
	}
}
