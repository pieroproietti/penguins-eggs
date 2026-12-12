package detect

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"penguins-eggs/src/sys"
)

type DracutDriver struct{}

func (d *DracutDriver) Name() string {
	return "dracut"
}

func (d *DracutDriver) Detect(rootDir string) bool {
	return IsDracutSystem(rootDir)
}

// IsDebianFamily verifica se rootDir appartiene alla famiglia Debian/Ubuntu/Devuan
// (tramite /etc/os-release, /etc/debian_version o gli strumenti apt/dpkg).
func IsDebianFamily(rootDir string) bool {
	if rootDir == "" {
		rootDir = "/"
	}
	if sys.FileExists(rootDir, "etc/debian_version") {
		return true
	}
	if hasOSReleaseID(rootDir) {
		return hasOSReleaseToken(rootDir, "debian", "ubuntu", "devuan", "openkylin", "linuxmint", "kali", "pop", "raspbian")
	}
	return (&AptManager{}).Detect(rootDir) || sys.FileExists(rootDir, "var/lib/dpkg/status")
}

// HasInitramfsTools verifica se initramfs-tools (update-initramfs / mkinitramfs o i relativi script live)
// è presente nel filesystem target.
func HasInitramfsTools(rootDir string) bool {
	if rootDir == "" {
		rootDir = "/"
	}
	return hasAnyInitBin(rootDir, "update-initramfs", "mkinitramfs") ||
		sys.FileExists(rootDir, "usr/sbin/update-initramfs.orig.initramfs-tools") ||
		sys.FileExists(rootDir, "usr/share/initramfs-tools/scripts/live") ||
		sys.FileExists(rootDir, "usr/lib/initramfs-tools/scripts/live") ||
		sys.FileExists(rootDir, "usr/share/initramfs-tools/scripts/casper") ||
		sys.FileExists(rootDir, "usr/lib/initramfs-tools/scripts/casper")
}

// PrefersInitramfsTools restituisce true sulle distribuzioni di famiglia Debian/Ubuntu/Devuan
// quando update-initramfs (initramfs-tools) è installato: in tal caso initramfs-tools ha sempre
// la precedenza su un eventuale binario dracut coesistente.
func PrefersInitramfsTools(rootDir string) bool {
	return IsDebianFamily(rootDir) && HasInitramfsTools(rootDir)
}

// IsDracutSystem verifica se rootDir utilizza dracut come gestore initramfs primario
// (es. Fedora, openSUSE, Garuda, EndeavourOS o sistemi Arch/Debian privi di initramfs-tools),
// distinguendolo dai sistemi mkinitcpio/initramfs-tools in cui il binario dracut è
// installato solo come dipendenza collaterale.
func IsDracutSystem(rootDir string) bool {
	if rootDir == "" {
		rootDir = "/"
	}
	if !hasDracutBinary(rootDir) {
		return false
	}

	// Su Debian/Ubuntu/Devuan, se initramfs-tools (update-initramfs) è presente,
	// ha sempre la priorità su dracut (usato solo come fallback quando update-initramfs manca).
	if PrefersInitramfsTools(rootDir) {
		return false
	}

	// 1. Marcatore esplicito della sessione live prodotta con dracut
	if liveConfUsesDracut(rootDir) {
		return true
	}

	// 2. Indizi espliciti di gestione attiva dell'initramfs tramite dracut
	if hasActiveDracutHooks(rootDir) {
		return true
	}

	hasMkinitcpio := hasAnyInitBin(rootDir, "mkinitcpio")
	hasInitramfsTools := HasInitramfsTools(rootDir)
	hasMkinitfs := hasAnyInitBin(rootDir, "mkinitfs")

	// 3. Se né mkinitcpio né initramfs-tools né mkinitfs sono presenti, dracut è il generatore nativo
	return !hasMkinitcpio && !hasInitramfsTools && !hasMkinitfs
}

func hasDracutBinary(rootDir string) bool {
	return hasAnyInitBin(rootDir, "dracut")
}

func hasAnyInitBin(rootDir string, names ...string) bool {
	for _, name := range names {
		for _, dir := range []string{"usr/local/sbin", "usr/local/bin", "usr/sbin", "usr/bin", "sbin", "bin"} {
			if sys.FileExists(rootDir, filepath.Join(dir, name)) {
				return true
			}
		}
	}
	return false
}

func liveConfUsesDracut(rootDir string) bool {
	raw, err := os.ReadFile(filepath.Join(rootDir, "etc/penguins-eggs.d/live.conf"))
	if err != nil {
		return false
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if (k == "initramfs" || k == "initramfs_driver") && v == "dracut" {
			return true
		}
	}
	return false
}

func hasActiveDracutHooks(rootDir string) bool {
	// Garuda ed EndeavourOS usano nativamente pacman + dracut (anche quando garuda-tools
	// o archiso installano mkinitcpio/archiso come dipendenza collaterale).
	if hasOSReleaseToken(rootDir, "garuda", "endeavouros") {
		return true
	}

	// Script di rebuild tipico di garuda-dracut-support / eos-dracut / dracut-hook
	if hasAnyInitBin(rootDir, "dracut-rebuild") {
		return true
	}

	// Hook ALPM / pacman dedicati a dracut (es. 90-dracut-install.hook)
	if hasGlobMatch(rootDir, "usr/share/libalpm/hooks/*dracut*.hook") ||
		hasGlobMatch(rootDir, "etc/pacman.d/hooks/*dracut*.hook") {
		return true
	}

	// Hook ALPM kernel-install abbinato a plugin dracut (es. kernel-install-for-dracut)
	if (hasGlobMatch(rootDir, "usr/share/libalpm/hooks/*kernel-install*.hook") ||
		hasGlobMatch(rootDir, "etc/pacman.d/hooks/*kernel-install*.hook")) &&
		(hasGlobMatch(rootDir, "usr/lib/kernel/install.d/*dracut*") ||
			hasGlobMatch(rootDir, "etc/kernel/install.d/*dracut*")) {
		return true
	}

	// Sistema Debian/Ubuntu migrato a dracut (hook kernel postinst dracut senza initramfs-tools)
	if sys.FileExists(rootDir, "etc/kernel/postinst.d/dracut") &&
		!sys.FileExists(rootDir, "etc/kernel/postinst.d/initramfs-tools") &&
		!hasAnyInitBin(rootDir, "update-initramfs") {
		return true
	}

	return false
}

func hasGlobMatch(rootDir, relPattern string) bool {
	matches, err := filepath.Glob(filepath.Join(rootDir, relPattern))
	return err == nil && len(matches) > 0
}

func readOSReleaseIDAndLike(rootDir string) (id string, idLike string) {
	raw, err := os.ReadFile(filepath.Join(rootDir, "etc/os-release"))
	if err != nil {
		return "", ""
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		ln = strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(ln, "ID="):
			id = strings.ToLower(strings.Trim(strings.TrimPrefix(ln, "ID="), `"'`))
		case strings.HasPrefix(ln, "ID_LIKE="):
			idLike = strings.ToLower(strings.Trim(strings.TrimPrefix(ln, "ID_LIKE="), `"'`))
		}
	}
	return id, idLike
}

func hasOSReleaseID(rootDir string) bool {
	id, idLike := readOSReleaseIDAndLike(rootDir)
	return id != "" || idLike != ""
}

func hasOSReleaseToken(rootDir string, tokens ...string) bool {
	id, idLike := readOSReleaseIDAndLike(rootDir)
	if id == "" && idLike == "" {
		return false
	}
	paddedLike := " " + idLike + " "
	for _, tok := range tokens {
		if id == tok || strings.Contains(paddedLike, " "+tok+" ") {
			return true
		}
	}
	return false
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
		"--no-hostonly-cmdline",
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
		LiveDir:       "live",
		KernelArgs:    fmt.Sprintf("root=live:CDLABEL=%s rd.live.image rd.live.dir=/live rd.live.squashimg=filesystem.squashfs cow_spacesize=2G quiet splash", volumeLabel),
		SquashFSName:  "filesystem.squashfs",
		InitramfsName: "initrd.img",
	}
}
