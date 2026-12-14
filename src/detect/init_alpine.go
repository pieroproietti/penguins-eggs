package detect

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"penguins-eggs/src/sys"
)

const alpineOASidecarSnippet = `    echo ">>> [OA-SIDECAR] Starting penguins-eggs live sidecar for Alpine... <<<" > /dev/console

    for _modalias in $(find /sys/devices -name modalias 2>/dev/null); do
        cat "$_modalias" 2>/dev/null
    done | sort -u | xargs -n 64 modprobe -a 2>/dev/null || true

    for _mod in virtio_pci virtio_mmio virtio_blk virtio_scsi ahci libahci ata_piix ata_generic \
        sd_mod sr_mod cdrom nvme mmc_block xhci_pci ehci_pci ohci_pci uhci_hcd usb_storage uas \
        isofs squashfs loop overlay; do
        modprobe "$_mod" 2>/dev/null || true
    done
    mdev -s 2>/dev/null || true

    CMDLINE=$(cat /proc/cmdline)
    LABEL=""
    SQUASH_ARG=""
    TORAM=0
    for _tok in $CMDLINE; do
        case "$_tok" in
            alpinelivelabel=*)
                LABEL="${_tok#alpinelivelabel=}"
                ;;
            alpinelivesquashfs=*)
                SQUASH_ARG="${_tok#alpinelivesquashfs=}"
                ;;
            toram)
                TORAM=1
                ;;
        esac
    done
    [ -z "$LABEL" ] && LABEL="OA_LIVE"

    SQUASH_REL="live/filesystem.squashfs"
    if [ -n "$SQUASH_ARG" ]; then
        SQUASH_REL="${SQUASH_ARG#/mnt/}"
        SQUASH_REL="${SQUASH_REL#/}"
    fi

    echo ">>> [OA-SIDECAR] Searching for live medium with LABEL=$LABEL <<<" > /dev/console

    ISO_DEV=""
    for _wait in 1 2 3 4 5 6 7 8 9 10; do
        mdev -s 2>/dev/null || true
        ISO_DEV=$(findfs "LABEL=$LABEL" 2>/dev/null || blkid -L "$LABEL" 2>/dev/null || true)
        [ -n "$ISO_DEV" ] && break
        sleep 1
    done

    if [ -n "$ISO_DEV" ]; then
        mkdir -p /live_data
        mount -t tmpfs -o size=75%,mode=0755 tmpfs /live_data
        mkdir -p /live_data/medium /live_data/rootfs/filesystem.squashfs /live_data/overlay /sysroot

        if mount -o ro "$ISO_DEV" /live_data/medium; then
            SQUASH_SRC="/live_data/medium/$SQUASH_REL"
            if [ ! -f "$SQUASH_SRC" ] && [ -f "/live_data/medium/live/$SQUASH_REL" ]; then
                SQUASH_SRC="/live_data/medium/live/$SQUASH_REL"
            fi

            if [ "$TORAM" = "1" ] && [ -f "$SQUASH_SRC" ]; then
                echo ">>> [OA-SIDECAR] Copying SquashFS to RAM (toram)... <<<" > /dev/console
                if cp -f "$SQUASH_SRC" /live_data/toram.squashfs; then
                    umount /live_data/medium 2>/dev/null || true
                    SQUASH_SRC="/live_data/toram.squashfs"
                fi
            fi

            if [ -f "$SQUASH_SRC" ] && mount -t squashfs -o ro "$SQUASH_SRC" /live_data/rootfs/filesystem.squashfs; then
                mkdir -p /live_data/overlay/rw /live_data/overlay/work
                if mount -t overlay overlay -o lowerdir=/live_data/rootfs/filesystem.squashfs,upperdir=/live_data/overlay/rw,workdir=/live_data/overlay/work /sysroot; then
                    mkdir -p /sysroot/sys /sysroot/proc /sysroot/dev /sysroot/run /sysroot/lib/live/mount
                    mount --move /sys /sysroot/sys
                    mount --move /proc /sysroot/proc
                    mount --move /dev /sysroot/dev
                    mount --move /live_data /sysroot/lib/live/mount 2>/dev/null || true

                    echo ">>> [OA-SIDECAR] Live system ready! Executing switch_root... <<<" > /dev/console
                    exec switch_root -c /dev/console /sysroot /sbin/init
                fi
            fi
        fi
    fi
    echo ">>> [OA-SIDECAR] Live sidecar failed. Falling back to Alpine emergency shell. <<<" > /dev/console`

const alpineOALiveModules = `kernel/fs/isofs
kernel/fs/squashfs
kernel/fs/overlayfs
kernel/fs/loop
kernel/drivers/block/loop*
kernel/lib/libcrc32c*
`

var alpineCandidateFeatures = []string{
	"ata", "base", "ide", "scsi", "cdrom", "usb", "virtio", "nvme", "mmc",
	"ext4", "btrfs", "xfs", "squashfs", "keymap",
}

type AlpineDriver struct{}

func (a *AlpineDriver) Name() string {
	return "alpine"
}

func (a *AlpineDriver) Detect(rootDir string) bool {
	if IsDracutSystem(rootDir) {
		return false
	}
	return sys.FileExists(rootDir, "sbin/mkinitfs") || sys.FileExists(rootDir, "usr/sbin/mkinitfs")
}

// Build generates the live initramfs for Alpine Linux by injecting the OA-SIDECAR fallback in pure Go:
//  1. Reads /usr/share/mkinitfs/initramfs-init without modifying it on disk and writes a temporary
//     init script (/tmp/initramfs-penguins-eggs-init) with the OA-SIDECAR hook inside recovery_shell();
//  2. Temporarily registers the oalive feature (/etc/mkinitfs/features.d/oalive.modules)
//     and an isolated configuration (/etc/mkinitfs/eggs-live.conf), leaving mkinitfs.conf untouched;
//  3. Builds the image via mkinitfs -i ... -c ... -o /boot/eggs-initrd.img <kver>
//     and removes all temporary artifacts from liveroot via defer.
func (a *AlpineDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	if rootDir == "" {
		rootDir = "/"
	}

	origInitPath := filepath.Join(rootDir, "usr/share/mkinitfs/initramfs-init")
	rawInit, err := os.ReadFile(origInitPath)
	if err != nil {
		return fmt.Errorf("base mkinitfs script %s not found: install the \"mkinitfs\" package (%w)", origInitPath, err)
	}

	patchedInit, err := injectAlpineOASidecar(string(rawInit))
	if err != nil {
		return fmt.Errorf("inject OA-SIDECAR into %s: %w", origInitPath, err)
	}

	relCustomInit := filepath.Join("tmp", "initramfs-penguins-eggs-init")
	hostCustomInit := filepath.Join(rootDir, relCustomInit)
	if err := os.MkdirAll(filepath.Dir(hostCustomInit), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(hostCustomInit, []byte(patchedInit), 0755); err != nil {
		return fmt.Errorf("write %s: %w", hostCustomInit, err)
	}
	defer os.Remove(hostCustomInit)

	featuresDir := filepath.Join(rootDir, "etc/mkinitfs/features.d")
	if err := os.MkdirAll(featuresDir, 0755); err != nil {
		return err
	}
	oaModPath := filepath.Join(featuresDir, "oalive.modules")
	if err := os.WriteFile(oaModPath, []byte(alpineOALiveModules), 0644); err != nil {
		return fmt.Errorf("write %s: %w", oaModPath, err)
	}
	defer os.Remove(oaModPath)

	features := resolveAlpineLiveFeatures(rootDir)
	relLiveConf := filepath.Join("etc", "mkinitfs", "eggs-live.conf")
	hostLiveConf := filepath.Join(rootDir, relLiveConf)
	liveConfBody := fmt.Sprintf("features=%q\n", strings.Join(features, " "))
	if err := os.WriteFile(hostLiveConf, []byte(liveConfBody), 0644); err != nil {
		return fmt.Errorf("write %s: %w", hostLiveConf, err)
	}
	defer os.Remove(hostLiveConf)

	relTmp := filepath.Join("boot", "eggs-initrd.img")
	hostTmp := filepath.Join(rootDir, relTmp)
	if err := os.MkdirAll(filepath.Dir(hostTmp), 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outputPath), 0755); err != nil {
		return err
	}
	_ = os.Remove(hostTmp)
	defer os.Remove(hostTmp)

	if err := execInitramfsCmd(
		rootDir,
		"mkinitfs",
		"-i", "/"+filepath.ToSlash(relCustomInit),
		"-c", "/"+filepath.ToSlash(relLiveConf),
		"-o", "/"+filepath.ToSlash(relTmp),
		kernelVersion,
	); err != nil {
		return fmt.Errorf("mkinitfs failed on alpine (%s): %w", kernelVersion, err)
	}
	return sys.CopyFileStreaming(hostTmp, outputPath)
}

func (a *AlpineDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "live",
		KernelArgs:    fmt.Sprintf("modules=loop,squashfs,sd-mod,usb-storage alpinelivelabel=%s alpinelivesquashfs=/mnt/live/filesystem.squashfs quiet", volumeLabel),
		SquashFSName:  "filesystem.squashfs",
		InitramfsName: "initrd.img",
	}
}

func injectAlpineOASidecar(initContent string) (string, error) {
	lines := strings.Split(initContent, "\n")
	var out []string
	injected := false
	for _, ln := range lines {
		out = append(out, ln)
		if !injected && strings.Contains(ln, "recovery_shell()") && strings.Contains(ln, "{") {
			out = append(out, alpineOASidecarSnippet)
			injected = true
		}
	}
	if !injected {
		return "", fmt.Errorf("function 'recovery_shell() {' not found in initramfs-init")
	}
	return strings.Join(out, "\n"), nil
}

func resolveAlpineLiveFeatures(rootDir string) []string {
	hasAnyDir := false
	for _, relDir := range []string{"etc/mkinitfs/features.d", "usr/share/mkinitfs/features.d"} {
		entries, err := os.ReadDir(filepath.Join(rootDir, relDir))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.Name() != "oalive.modules" && (strings.HasSuffix(e.Name(), ".modules") || strings.HasSuffix(e.Name(), ".files")) {
				hasAnyDir = true
				break
			}
		}
	}
	if !hasAnyDir {
		return []string{"ata", "base", "ide", "scsi", "cdrom", "usb", "virtio", "nvme", "ext4", "squashfs", "oalive"}
	}

	var active []string
	for _, feat := range alpineCandidateFeatures {
		if hasAlpineMkinitfsFeature(rootDir, feat) {
			active = append(active, feat)
		}
	}
	active = append(active, "oalive")
	return active
}

func hasAlpineMkinitfsFeature(rootDir, feat string) bool {
	for _, base := range []string{"etc/mkinitfs/features.d", "usr/share/mkinitfs/features.d"} {
		for _, ext := range []string{".modules", ".files"} {
			if sys.FileExists(rootDir, filepath.Join(base, feat+ext)) {
				return true
			}
		}
	}
	return false
}
