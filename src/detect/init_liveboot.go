package detect

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"penguins-eggs/src/sys"
)

type LiveBootDriver struct{}

func (l *LiveBootDriver) Name() string {
	return "live-boot"
}

func (l *LiveBootDriver) Detect(rootDir string) bool {
	if IsDracutSystem(rootDir) {
		return false
	}
	return sys.FileExists(rootDir, "usr/share/initramfs-tools/scripts/live") ||
		sys.FileExists(rootDir, "usr/lib/initramfs-tools/scripts/live") ||
		sys.FileExists(rootDir, "sbin/live-boot") ||
		sys.FileExists(rootDir, "usr/sbin/live-boot")
}

func (l *LiveBootDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	cleanup, err := prepareInitramfsToolsConfig(rootDir)
	if err != nil {
		return fmt.Errorf("preparazione initramfs-tools: %w", err)
	}
	defer cleanup()

	if err := os.MkdirAll(filepath.Dir(outputPath), 0755); err != nil {
		return err
	}

	// Su Debian con live-tools installato, /usr/sbin/update-initramfs è spesso
	// un wrapper (live-update-initramfs) che ignora la rigenerazione in chroot.
	// Invocare direttamente mkinitramfs verso un file dedicato è deterministico
	// e non altera l'initrd dell'host copiato in /boot.
	if sys.FileExists(rootDir, "usr/sbin/mkinitramfs") || sys.FileExists(rootDir, "sbin/mkinitramfs") {
		relTmp := filepath.Join("boot", "eggs-initrd.img")
		hostTmp := filepath.Join(rootDir, relTmp)
		return buildViaMkinitramfs(rootDir, kernelVersion, relTmp, hostTmp, outputPath, "live-boot")
	}

	// Fallback su update-initramfs (creando /.live-build per sbloccare eventuale live-tools)
	marker := filepath.Join(rootDir, ".live-build")
	_ = os.WriteFile(marker, nil, 0644)
	defer os.Remove(marker)

	if err := sys.RunCmd(rootDir, "update-initramfs", "-c", "-k", kernelVersion); err != nil {
		return fmt.Errorf("errore update-initramfs su live-boot (%s): %w", kernelVersion, err)
	}
	srcInitrd := filepath.Join(rootDir, "boot", "initrd.img-"+kernelVersion)
	return sys.CopyFileStreaming(srcInitrd, outputPath)
}

func (l *LiveBootDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "live",
		KernelArgs:    "boot=live components cow_spacesize=2G quiet splash",
		SquashFSName:  "filesystem.squashfs",
		InitramfsName: "initrd.img",
	}
}

func buildViaMkinitramfs(rootDir, kernelVersion, relTmp, hostTmp, outputPath, driverLabel string) error {
	if err := os.MkdirAll(filepath.Dir(hostTmp), 0755); err != nil {
		return err
	}
	_ = os.Remove(hostTmp)
	defer os.Remove(hostTmp)

	if err := execInitramfsCmd(rootDir, "mkinitramfs", "-o", "/"+filepath.ToSlash(relTmp), kernelVersion); err != nil {
		return fmt.Errorf("errore mkinitramfs su %s (%s): %w", driverLabel, kernelVersion, err)
	}
	return sys.CopyFileStreaming(hostTmp, outputPath)
}

// prepareInitramfsToolsConfig assicura i moduli essenziali per boot da ISO/VM,
// forza MODULES=most + BUSYBOX=y tramite un drop-in temporaneo (così mkinitramfs non
// eredita MODULES=dep dell'host né ripiega silenziosamente su klibc-utils senza grep/tail)
// e disabilita il resume da swap dell'host (che bloccherebbe il boot per 90s).
func prepareInitramfsToolsConfig(rootDir string) (func(), error) {
	initDir := filepath.Join(rootDir, "etc", "initramfs-tools")
	confD := filepath.Join(initDir, "conf.d")
	if err := os.MkdirAll(confD, 0755); err != nil {
		return nil, err
	}

	// Disabilita attesa UUID swap host
	if err := os.WriteFile(filepath.Join(confD, "resume"), []byte("RESUME=none\n"), 0644); err != nil {
		return nil, err
	}

	// Drop-in temporaneo rimosso a fine build dell'initrd live (non inquina lo SquashFS)
	liveDropin := filepath.Join(confD, "zz-eggs-live")
	liveConf := "# Temporary penguins-eggs live initramfs overrides\nMODULES=most\nBUSYBOX=y\nRESUME=none\n"
	if err := os.WriteFile(liveDropin, []byte(liveConf), 0644); err != nil {
		return nil, err
	}
	cleanup := func() {
		_ = os.Remove(liveDropin)
	}

	// Assicura moduli storage virtuale, lettori ottici/loop e filesystem live
	modulesPath := filepath.Join(initDir, "modules")
	existing, _ := os.ReadFile(modulesPath)
	lines := strings.Split(string(existing), "\n")
	present := make(map[string]bool, len(lines))
	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			present[strings.Fields(trimmed)[0]] = true
		}
	}

	required := []string{"virtio_pci", "virtio_blk", "virtio_scsi", "sr_mod", "cdrom", "loop", "squashfs", "isofs", "overlay"}
	var toAppend []string
	for _, mod := range required {
		if !present[mod] {
			toAppend = append(toAppend, mod)
		}
	}
	if len(toAppend) > 0 {
		f, err := os.OpenFile(modulesPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			cleanup()
			return nil, err
		}
		defer f.Close()
		if len(existing) > 0 && existing[len(existing)-1] != '\n' {
			_, _ = f.WriteString("\n")
		}
		if _, err := f.WriteString(strings.Join(toAppend, "\n") + "\n"); err != nil {
			cleanup()
			return nil, err
		}
	}
	return cleanup, nil
}
