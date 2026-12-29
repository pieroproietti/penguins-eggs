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

func hasLiveBootCoreBin(rootDir string) bool {
	return sys.FileExists(rootDir, "usr/bin/live-boot") ||
		sys.FileExists(rootDir, "bin/live-boot") ||
		sys.FileExists(rootDir, "sbin/live-boot") ||
		sys.FileExists(rootDir, "usr/sbin/live-boot")
}

func hasLiveBootInitramfsScript(rootDir string) bool {
	return sys.FileExists(rootDir, "usr/share/initramfs-tools/scripts/live") ||
		sys.FileExists(rootDir, "usr/lib/initramfs-tools/scripts/live")
}

func hasLiveBootScripts(rootDir string) bool {
	return hasLiveBootInitramfsScript(rootDir) || hasLiveBootCoreBin(rootDir)
}

func (l *LiveBootDriver) Detect(rootDir string) bool {
	if IsDracutSystem(rootDir) {
		return false
	}
	return hasLiveBootScripts(rootDir)
}

func (l *LiveBootDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	cleanup, err := prepareInitramfsToolsConfig(rootDir)
	if err != nil {
		return fmt.Errorf("prepare initramfs-tools: %w", err)
	}
	defer cleanup()

	lbCleanup, err := prepareLiveBootInitramfsOverrides(rootDir)
	if err != nil {
		return fmt.Errorf("prepare live-boot overrides: %w", err)
	}
	defer lbCleanup()

	if err := os.MkdirAll(filepath.Dir(outputPath), 0755); err != nil {
		return err
	}

	// On Debian with live-tools installed, /usr/sbin/update-initramfs is often
	// a wrapper (live-update-initramfs) that skips regeneration inside a chroot.
	// Invoking mkinitramfs directly into a dedicated file is deterministic
	// and avoids altering the host initrd copied into /boot.
	if sys.FileExists(rootDir, "usr/sbin/mkinitramfs") || sys.FileExists(rootDir, "sbin/mkinitramfs") {
		relTmp := filepath.Join("boot", "eggs-initrd.img")
		hostTmp := filepath.Join(rootDir, relTmp)
		return buildViaMkinitramfs(rootDir, kernelVersion, relTmp, hostTmp, outputPath, "live-boot")
	}

	// Fall back to update-initramfs (preferring the diverted initramfs-tools binary when live-tools
	// is installed, and creating /.live-build as an extra safeguard)
	marker := filepath.Join(rootDir, ".live-build")
	_ = os.WriteFile(marker, nil, 0644)
	defer os.Remove(marker)

	updateBin := "update-initramfs"
	if sys.FileExists(rootDir, "usr/sbin/update-initramfs.orig.initramfs-tools") {
		updateBin = "/usr/sbin/update-initramfs.orig.initramfs-tools"
	}
	if err := sys.RunCmd(rootDir, updateBin, "-c", "-k", kernelVersion); err != nil {
		if uErr := sys.RunCmd(rootDir, updateBin, "-u", "-k", kernelVersion); uErr != nil {
			return fmt.Errorf("update-initramfs failed on live-boot (%s): %w", kernelVersion, uErr)
		}
	}
	srcInitrd := filepath.Join(rootDir, "boot", "initrd.img-"+kernelVersion)
	return sys.CopyFileStreaming(srcInitrd, outputPath)
}

func (l *LiveBootDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "live",
		KernelArgs:    "boot=live components noeject nonetworking fsck.mode=skip quiet splash",
		RamKernelArg:  "toram",
		SquashFSName:  "filesystem.squashfs",
		InitramfsName: "initrd.img",
	}
}

// prepareLiveBootInitramfsOverrides installs a temporary initramfs-tools hook
// (/etc/initramfs-tools/hooks/zz-eggs-liveboot) for the duration of mkinitramfs
// and removes it in the returned cleanup function (even on build errors),
// leaving all dpkg-owned and host configuration files in liveroot untouched.
//
// Inside the generated live initrd (${DESTDIR}), zz-eggs-liveboot:
//   - writes ${DESTDIR}/etc/live/boot/zz-eggs-liveboot.conf with NONETWORKING="true"
//     (preventing 9990-netbase.sh from overwriting /etc/network/interfaces right before
//     switch_root) and LIVE_SWAP="false" (neutralizing any host /etc/live/boot.conf swap auto-mount);
//   - clears any stray ${DESTDIR}/conf/uuid.conf from a host LIVE_GENERATE_UUID env var;
//   - clears any stray ${DESTDIR}/cryptroot/crypttab so host LUKS mappings never stall live boot.
func prepareLiveBootInitramfsOverrides(rootDir string) (func(), error) {
	if rootDir == "" {
		rootDir = "/"
	}
	hooksDir := filepath.Join(rootDir, "etc", "initramfs-tools", "hooks")
	if err := os.MkdirAll(hooksDir, 0755); err != nil {
		return nil, err
	}
	hookPath := filepath.Join(hooksDir, "zz-eggs-liveboot")
	hookScript := buildLiveBootCleanupHook()
	if err := os.WriteFile(hookPath, []byte(hookScript), 0755); err != nil {
		return nil, err
	}
	cleanup := func() {
		_ = os.Remove(hookPath)
	}
	return cleanup, nil
}

func buildLiveBootCleanupHook() string {
	return `#!/bin/sh
# Temporary penguins-eggs initramfs-tools hook for live-boot (removed right after mkinitramfs).
# Runs in /etc/initramfs-tools/hooks after /usr/share/initramfs-tools/hooks/{live,cryptroot}.
PREREQ=""
prereqs()
{
    echo "$PREREQ"
}
case "$1" in
    prereqs)
        prereqs
        exit 0
        ;;
esac

mkdir -p "${DESTDIR}/etc/live/boot"
cat <<'EOF_EGGS_LIVEBOOT_CONF' > "${DESTDIR}/etc/live/boot/zz-eggs-liveboot.conf"
# Generated by penguins-eggs for live-boot early userspace
NONETWORKING="true"
LIVE_SWAP="false"
export NONETWORKING LIVE_SWAP
EOF_EGGS_LIVEBOOT_CONF

# Ensure a host LIVE_GENERATE_UUID env var cannot embed an unmatched random UUID,
# and prevent 9990-main.sh from waiting on any host crypttab devices during live boot.
rm -f "${DESTDIR}/conf/uuid.conf" "${DESTDIR}/cryptroot/crypttab"

exit 0
`
}

func buildViaMkinitramfs(rootDir, kernelVersion, relTmp, hostTmp, outputPath, driverLabel string) error {
	if err := os.MkdirAll(filepath.Dir(hostTmp), 0755); err != nil {
		return err
	}
	_ = os.Remove(hostTmp)
	defer os.Remove(hostTmp)

	if err := execInitramfsCmd(rootDir, "mkinitramfs", "-o", "/"+filepath.ToSlash(relTmp), kernelVersion); err != nil {
		return fmt.Errorf("mkinitramfs failed on %s (%s): %w", driverLabel, kernelVersion, err)
	}
	return sys.CopyFileStreaming(hostTmp, outputPath)
}

// prepareInitramfsToolsConfig ensures essential modules for ISO/VM booting,
// forces MODULES=most + BUSYBOX=y via a temporary drop-in (so mkinitramfs neither
// inherits the host's MODULES=dep nor silently falls back to klibc-utils lacking grep/tail),
// and disables resume from host swap (which would stall boot for 90s).
func prepareInitramfsToolsConfig(rootDir string) (func(), error) {
	initDir := filepath.Join(rootDir, "etc", "initramfs-tools")
	confD := filepath.Join(initDir, "conf.d")
	if err := os.MkdirAll(confD, 0755); err != nil {
		return nil, err
	}

	// Disable waiting for host swap UUID
	if err := os.WriteFile(filepath.Join(confD, "resume"), []byte("RESUME=none\n"), 0644); err != nil {
		return nil, err
	}

	// Temporary drop-in removed after building the live initrd (does not pollute SquashFS)
	liveDropin := filepath.Join(confD, "zz-eggs-live")
	liveConf := "# Temporary penguins-eggs live initramfs overrides\nMODULES=most\nBUSYBOX=y\nRESUME=none\n"
	if err := os.WriteFile(liveDropin, []byte(liveConf), 0644); err != nil {
		return nil, err
	}
	cleanup := func() {
		_ = os.Remove(liveDropin)
	}

	// Ensure virtual storage, optical/loop device, and live filesystem modules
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
