package detect

import (
	"fmt"
	"os"
	"path/filepath"

	"penguins-eggs/src/sys"
)

type DracutDriver struct{}

func (d *DracutDriver) Name() string {
	return "dracut"
}

func (d *DracutDriver) Detect(rootDir string) bool {
	return sys.FileExists(rootDir, "usr/bin/dracut") || sys.FileExists(rootDir, "sbin/dracut")
}

func (d *DracutDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	if rootDir == "" {
		rootDir = "/"
	}

	relTmp := filepath.Join("boot", "eggs-initrd.img")
	hostTmp := filepath.Join(rootDir, relTmp)
	if err := os.MkdirAll(filepath.Dir(hostTmp), 0755); err != nil {
		return err
	}
	_ = os.Remove(hostTmp)
	defer os.Remove(hostTmp)

	args := []string{
		"--no-hostonly",
		"--force",
		"--add", "dmsquash-live",
		"--add-drivers", "sr_mod iso9660 squashfs loop overlay",
		"--omit", "systemd-networkd",
		"/" + filepath.ToSlash(relTmp),
		kernelVersion,
	}
	if err := execInitramfsCmd(rootDir, "dracut", args...); err != nil {
		return fmt.Errorf("errore dracut (%s): %w", kernelVersion, err)
	}
	return sys.CopyFileStreaming(hostTmp, outputPath)
}

func (d *DracutDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "LiveOS",
		KernelArgs:    fmt.Sprintf("root=live:CDLABEL=%s rd.live.image rd.live.dir=LiveOS cow_spacesize=2G quiet splash", volumeLabel),
		SquashFSName:  "squashfs.img",
		InitramfsName: "initrd.img",
	}
}
