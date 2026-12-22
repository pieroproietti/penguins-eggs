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

// IsDebianFamily checks whether rootDir belongs to the Debian/Ubuntu/Devuan family
// (via /etc/os-release, /etc/debian_version, or apt/dpkg tools).
func IsDebianFamily(rootDir string) bool {
	if rootDir == "" {
		rootDir = "/"
	}
	if sys.FileExists(rootDir, "etc/debian_version") {
		return true
	}
	if rel := sys.ReadOSRelease(rootDir); rel.HasID() {
		return rel.DistroFamily() == "debian"
	}
	return (&AptManager{}).Detect(rootDir) || sys.FileExists(rootDir, "var/lib/dpkg/status")
}

// HasInitramfsTools checks whether initramfs-tools (update-initramfs / mkinitramfs or their live scripts)
// is present in the target filesystem.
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

// PrefersInitramfsTools returns true on Debian/Ubuntu/Devuan-family distributions
// when update-initramfs (initramfs-tools) is installed: in that case, initramfs-tools always
// takes precedence over any coexisting dracut binary.
func PrefersInitramfsTools(rootDir string) bool {
	return IsDebianFamily(rootDir) && HasInitramfsTools(rootDir)
}

// IsDracutSystem checks whether rootDir uses dracut as its primary initramfs manager
// (e.g., Fedora, openSUSE, Garuda, EndeavourOS, or Arch/Debian systems without initramfs-tools),
// distinguishing it from mkinitcpio/initramfs-tools systems where the dracut binary is
// installed solely as an incidental dependency.
func IsDracutSystem(rootDir string) bool {
	if rootDir == "" {
		rootDir = "/"
	}
	if !hasDracutBinary(rootDir) {
		return false
	}

	// On Debian/Ubuntu/Devuan, if initramfs-tools (update-initramfs) is present,
	// it always takes priority over dracut (used only as a fallback when update-initramfs is missing).
	if PrefersInitramfsTools(rootDir) {
		return false
	}

	// 1. Explicit marker of a live session produced with dracut
	if liveConfUsesDracut(rootDir) {
		return true
	}

	// 2. Explicit indicators of active initramfs management via dracut
	if hasActiveDracutHooks(rootDir) {
		return true
	}

	hasMkinitcpio := hasAnyInitBin(rootDir, "mkinitcpio")
	hasInitramfsTools := HasInitramfsTools(rootDir)
	hasMkinitfs := hasAnyInitBin(rootDir, "mkinitfs")

	// 3. If neither mkinitcpio, initramfs-tools, nor mkinitfs is present, dracut is the native generator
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
	// Garuda and EndeavourOS natively use pacman + dracut (even when garuda-tools
	// or archiso install mkinitcpio/archiso as an incidental dependency).
	if sys.ReadOSRelease(rootDir).HasToken("garuda", "endeavouros") {
		return true
	}

	// Rebuild script typical of garuda-dracut-support / eos-dracut / dracut-hook
	if hasAnyInitBin(rootDir, "dracut-rebuild") {
		return true
	}

	// Dedicated dracut ALPM / pacman hooks (e.g., 90-dracut-install.hook)
	if hasGlobMatch(rootDir, "usr/share/libalpm/hooks/*dracut*.hook") ||
		hasGlobMatch(rootDir, "etc/pacman.d/hooks/*dracut*.hook") {
		return true
	}

	// kernel-install ALPM hook paired with a dracut plugin (e.g., kernel-install-for-dracut)
	if (hasGlobMatch(rootDir, "usr/share/libalpm/hooks/*kernel-install*.hook") ||
		hasGlobMatch(rootDir, "etc/pacman.d/hooks/*kernel-install*.hook")) &&
		(hasGlobMatch(rootDir, "usr/lib/kernel/install.d/*dracut*") ||
			hasGlobMatch(rootDir, "etc/kernel/install.d/*dracut*")) {
		return true
	}

	// Debian/Ubuntu system migrated to dracut (dracut kernel postinst hook without initramfs-tools)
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
		return fmt.Errorf("dracut failed (%s): %w", kernelVersion, err)
	}
	return sys.CopyFileStreaming(hostTmp, outputPath)
}

func (d *DracutDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "live",
		KernelArgs:    fmt.Sprintf("root=live:CDLABEL=%s rd.live.image rd.live.dir=live rd.live.squashimg=filesystem.squashfs rd.live.overlay.overlayfs=1 cow_spacesize=2G quiet splash", volumeLabel),
		RamKernelArg:  "rd.live.ram=1",
		SquashFSName:  "filesystem.squashfs",
		InitramfsName: "initrd.img",
	}
}
