package sysinstall

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// BuildChrootRunnerScript genera lo script bash autosufficiente eseguito a fine
// installazione (sia da Calamares tramite shellprocess sia dal motore Go di Krill)
// per ripulire gli artefatti live, rigenerare l'initramfs su disco e installare il bootloader.
func BuildChrootRunnerScript(distroID string, pkgManagerName string, initramfsDriverName string) string {
	id := sanitizeBootloaderID(distroID)
	if id == "" || id == "boot" {
		id = "linux"
	}

	var sb strings.Builder
	sb.WriteString(`#!/bin/bash
set -e
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

TARGET_ROOT="${ROOT:-}"
if [ -z "$TARGET_ROOT" ]; then
    TARGET_ROOT="$(awk '$3 == "proc" && $2 ~ /^\/tmp\/calamares-root-/ {sub(/\/proc$/, "", $2); print $2; exit}' /proc/mounts)"
fi
if [ -z "$TARGET_ROOT" ]; then
    TARGET_ROOT="$(ls -d /tmp/calamares-root-* 2>/dev/null | head -n 1)"
fi
if [ -z "$TARGET_ROOT" ] || [ ! -d "$TARGET_ROOT" ]; then
    echo "[ERROR] Target root non trovata: '${TARGET_ROOT}'" >&2
    exit 1
fi

echo "==> [penguins-eggs] Finalizzazione target installato in $TARGET_ROOT..."

chroot "$TARGET_ROOT" /usr/bin/env \
    PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    KRILL_TARGET_DEVICE="${KRILL_TARGET_DEVICE:-}" \
    DISTRO_ID="` + id + `" \
    /bin/bash -e <<'EOF_EGGS_CHROOT'

detect_target_disk() {
    if [ -n "${KRILL_TARGET_DEVICE:-}" ] && [ -b "$KRILL_TARGET_DEVICE" ]; then
        echo "$KRILL_TARGET_DEVICE"
        return
    fi
    ROOT_SRC="$(findmnt -n -o SOURCE / 2>/dev/null | sed 's/\[.*\]//' || true)"
    if [ -z "$ROOT_SRC" ]; then
        ROOT_SRC="$(awk '$2 == "/" {print $1; exit}' /proc/mounts)"
    fi
    if [ -n "$ROOT_SRC" ] && command -v lsblk >/dev/null 2>&1; then
        PK="$(lsblk -ndo PKNAME "$ROOT_SRC" 2>/dev/null | head -n 1 || true)"
        if [ -n "$PK" ] && [ -b "/dev/$PK" ]; then
            echo "/dev/$PK"
            return
        fi
    fi
    case "$ROOT_SRC" in
        *nvme*|*mmcblk*|*loop*)
            DISK="$(echo "$ROOT_SRC" | sed -E 's/p[0-9]+$//')"
            ;;
        *)
            DISK="$(echo "$ROOT_SRC" | sed -E 's/[0-9]+$//')"
            ;;
    esac
    if [ -n "$DISK" ] && [ -b "$DISK" ]; then
        echo "$DISK"
        return
    fi
    if command -v grub-probe >/dev/null 2>&1; then
        grub-probe -t disk / 2>/dev/null && return || true
    fi
    if command -v grub2-probe >/dev/null 2>&1; then
        grub2-probe -t disk / 2>/dev/null && return || true
    fi
    echo "/dev/sda"
}

detect_efi_arch() {
    case "$(uname -m)" in
        x86_64)         GRUB_TARGET="x86_64-efi";  GRUB_BIN="grubx64.efi";     BOOT_BIN="BOOTX64.EFI";     SHIM_BIN="shimx64.efi" ;;
        aarch64|arm64)  GRUB_TARGET="arm64-efi";   GRUB_BIN="grubaa64.efi";    BOOT_BIN="BOOTAA64.EFI";    SHIM_BIN="shimaa64.efi" ;;
        riscv64)        GRUB_TARGET="riscv64-efi"; GRUB_BIN="grubriscv64.efi"; BOOT_BIN="BOOTRISCV64.EFI"; SHIM_BIN="shimriscv64.efi" ;;
        i386|i686)      GRUB_TARGET="i386-efi";    GRUB_BIN="grubia32.efi";    BOOT_BIN="BOOTIA32.EFI";    SHIM_BIN="shimia32.efi" ;;
        *)              GRUB_TARGET="x86_64-efi";  GRUB_BIN="grubx64.efi";     BOOT_BIN="BOOTX64.EFI";     SHIM_BIN="shimx64.efi" ;;
    esac
}

ensure_btrfs_root_boot_symlink() {
    ROOT_FSTYPE="$(awk '$2 == "/" && $1 !~ /^#/ {print $3; exit}' /etc/fstab 2>/dev/null || true)"
    if [ "$ROOT_FSTYPE" = "btrfs" ]; then
        ROOT_SPEC="$(awk '$2 == "/" && $1 !~ /^#/ {print $1; exit}' /etc/fstab 2>/dev/null || true)"
        ROOT_DEV="$ROOT_SPEC"
        case "$ROOT_SPEC" in
            UUID=*|LABEL=*) ROOT_DEV="$(findfs "$ROOT_SPEC" 2>/dev/null || true)" ;;
        esac
        if [ -n "$ROOT_DEV" ] && [ -b "$ROOT_DEV" ]; then
            mkdir -p /tmp/eggs-btrfs-raw
            if mount "$ROOT_DEV" /tmp/eggs-btrfs-raw 2>/dev/null; then
                ln -sf @/boot /tmp/eggs-btrfs-raw/boot 2>/dev/null || true
                umount /tmp/eggs-btrfs-raw 2>/dev/null || true
            fi
            rmdir /tmp/eggs-btrfs-raw 2>/dev/null || true
        fi
    fi
}

enable_grub_os_prober() {
    if [ -f /etc/default/grub ]; then
        if grep -q "^GRUB_DISABLE_OS_PROBER=" /etc/default/grub; then
            sed -i 's/^GRUB_DISABLE_OS_PROBER=.*/GRUB_DISABLE_OS_PROBER=false/' /etc/default/grub
        else
            echo "GRUB_DISABLE_OS_PROBER=false" >> /etc/default/grub
        fi
        if grep -q "^GRUB_RECORDFAIL_TIMEOUT=" /etc/default/grub; then
            sed -i 's/^GRUB_RECORDFAIL_TIMEOUT=.*/GRUB_RECORDFAIL_TIMEOUT=0/' /etc/default/grub
        else
            echo "GRUB_RECORDFAIL_TIMEOUT=0" >> /etc/default/grub
        fi
    fi
}

# 1. Pulizia artefatti sessione live
echo "-> [1/4] Pulizia artefatti live..."
rm -f /etc/penguins-eggs.d/live.conf /etc/penguins-eggs.d/sibling.yaml
rm -rf /etc/penguins-eggs.d/installer.d
rm -f /etc/sudoers.d/99-live /etc/sudoers.d/00-live
rm -f /etc/systemd/system/getty@tty1.service.d/autologin.conf
rmdir /etc/systemd/system/getty@tty1.service.d 2>/dev/null || true
if [ -f /etc/inittab ]; then
    sed -i 's/--autologin [^ ]* //g' /etc/inittab || true
fi
rm -f /etc/lightdm/lightdm.conf.d/99-eggs-autologin.conf
rm -f /etc/sddm.conf.d/99-eggs-autologin.conf
rm -f /usr/local/bin/trust-desktop /etc/xdg/autostart/trust-installer.desktop
rm -f /usr/share/applications/install-system.desktop
find /home /root /etc/skel -maxdepth 3 -name "install-system.desktop" -delete 2>/dev/null || true
rm -f /etc/grub.d/42_openkylin_multiboot 2>/dev/null || true
rm -rf /etc/openkylin-installer 2>/dev/null || true
if [ -f /usr/sbin/grub-install.openkylin-original ]; then
    rm -f /usr/sbin/grub-install
    dpkg-divert --local --rename --remove /usr/sbin/grub-install >/dev/null 2>&1 || mv -f /usr/sbin/grub-install.openkylin-original /usr/sbin/grub-install
fi

# 2. Chiavi SSH host e servizi di rete
echo "-> [2/4] Generazione chiavi SSH host e attivazione rete..."
if [ -x /usr/bin/ssh-keygen ]; then
    /usr/bin/ssh-keygen -A || true
fi
if command -v systemctl >/dev/null 2>&1; then
    if [ -f /usr/lib/systemd/system/NetworkManager.service ] || [ -f /lib/systemd/system/NetworkManager.service ] || [ -f /etc/systemd/system/NetworkManager.service ]; then
        systemctl enable NetworkManager.service 2>/dev/null || true
        systemctl disable NetworkManager-wait-online.service 2>/dev/null || true
    fi
    if [ -f /usr/lib/systemd/system/systemd-resolved.service ] || [ -f /lib/systemd/system/systemd-resolved.service ]; then
        systemctl enable systemd-resolved.service 2>/dev/null || true
    fi
    systemctl disable systemd-networkd-wait-online.service 2>/dev/null || true
fi

`)

	// 3. Rigenerazione Initramfs in base alla famiglia distro
	sb.WriteString("# 3. Rigenerazione initramfs del sistema installato\n")
	sb.WriteString("echo \"-> [3/4] Rigenerazione initramfs...\"\n")

	switch pkgManagerName {
	case "apt":
		sb.WriteString(`mkdir -p /etc/initramfs-tools/conf.d
SWAP_UUID="$(awk '$3 == "swap" && $1 ~ /^UUID=/ {sub(/^UUID=/, "", $1); print $1; exit}' /etc/fstab 2>/dev/null || true)"
if [ -n "$SWAP_UUID" ]; then
    echo "RESUME=UUID=$SWAP_UUID" > /etc/initramfs-tools/conf.d/resume
else
    echo "RESUME=none" > /etc/initramfs-tools/conf.d/resume
fi
if [ -f /etc/initramfs-tools/initramfs.conf ]; then
    sed -i 's/^RESUME=.*/RESUME=none/' /etc/initramfs-tools/initramfs.conf || true
fi
if [ -x /usr/sbin/update-initramfs.orig.initramfs-tools ]; then
    /usr/sbin/update-initramfs.orig.initramfs-tools -u -k all
elif command -v mkinitramfs >/dev/null 2>&1; then
    for kdir in /lib/modules/*; do
        [ -d "$kdir" ] || continue
        kver="$(basename "$kdir")"
        mkinitramfs -o "/boot/initrd.img-$kver" "$kver"
    done
elif command -v update-initramfs >/dev/null 2>&1; then
    touch /.live-build
    update-initramfs -u -k all
    rm -f /.live-build
fi
`)

	case "dnf":
		sb.WriteString(`if [ ! -s /etc/machine-id ] && command -v systemd-machine-id-setup >/dev/null 2>&1; then
    systemd-machine-id-setup
fi
dracut -f --regenerate-all
`)

	case "zypper":
		sb.WriteString(`dracut -f --regenerate-all
`)

	case "pacman":
		if initramfsDriverName == "dracut" {
			sb.WriteString(pacmanDracutInitramfsSnippet)
		} else {
			sb.WriteString(pacmanMkinitcpioSnippet)
		}

	default:
		sb.WriteString(`if command -v update-initramfs >/dev/null 2>&1; then
    update-initramfs -u -k all
elif command -v dracut >/dev/null 2>&1; then
    dracut -f --regenerate-all
elif command -v mkinitcpio >/dev/null 2>&1; then
    mkinitcpio -P
fi
`)
	}

	// 4. Installazione Bootloader (UEFI / BIOS)
	sb.WriteString("\n# 4. Installazione e configurazione Bootloader\n")
	sb.WriteString("echo \"-> [4/4] Installazione bootloader...\"\n")

	switch pkgManagerName {
	case "apt":
		sb.WriteString(aptBootloaderSnippet)
	case "dnf":
		sb.WriteString(dnfBootloaderSnippet)
	case "zypper":
		sb.WriteString(zypperBootloaderSnippet)
	case "pacman":
		sb.WriteString(pacmanBootloaderSnippet)
	default:
		sb.WriteString(aptBootloaderSnippet)
	}

	sb.WriteString("\nEOF_EGGS_CHROOT\n")
	sb.WriteString("echo \"==> [penguins-eggs] Finalizzazione completata con successo.\"\n")
	return sb.String()
}

// WriteChrootRunnerScript genera e salva krill-chroot-runner.sh con permessi 0755.
func WriteChrootRunnerScript(dir string, distroID string, pkgManagerName string, initramfsDriverName string) (string, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	scriptPath := filepath.Join(dir, "krill-chroot-runner.sh")
	content := BuildChrootRunnerScript(distroID, pkgManagerName, initramfsDriverName)
	if err := os.WriteFile(scriptPath, []byte(content), 0755); err != nil {
		return "", fmt.Errorf("scrittura %s: %w", scriptPath, err)
	}
	return scriptPath, nil
}

const pacmanDracutInitramfsSnippet = `KVER_DIR="$(uname -r)"
if [ ! -d "/lib/modules/$KVER_DIR" ]; then
    KVER_DIR="$(ls -1 /lib/modules/ 2>/dev/null | grep -v extramodules | head -n 1)"
fi
INITRD_TARGET="/boot/initramfs-$KVER_DIR.img"
find /boot -maxdepth 1 -name "initramfs-*.img" ! -name "*fallback*" ! -name "$(basename "$INITRD_TARGET")" -delete 2>/dev/null || true
dracut -N -f --add "btrfs" --kver "$KVER_DIR" "$INITRD_TARGET"
PKGBASE_FILE="/lib/modules/$KVER_DIR/pkgbase"
[ -f "$PKGBASE_FILE" ] || PKGBASE_FILE="/usr/lib/modules/$KVER_DIR/pkgbase"
PKG_NAME="$(cat "$PKGBASE_FILE" 2>/dev/null || true)"
if [ -n "$PKG_NAME" ]; then
    ln -sf "$(basename "$INITRD_TARGET")" "/boot/initramfs-$PKG_NAME.img"
fi
for KV in /boot/vmlinuz-*; do
    [ -f "$KV" ] || continue
    SUFFIX="$(basename "$KV")"
    SUFFIX="${SUFFIX#vmlinuz-}"
    if [ -n "$SUFFIX" ] && [ ! -f "/boot/initramfs-$SUFFIX.img" ]; then
        ln -sf "$(basename "$INITRD_TARGET")" "/boot/initramfs-$SUFFIX.img"
    fi
done
`

const pacmanMkinitcpioSnippet = `ROOT_FSTYPE="$(awk '$2 == "/" && $1 !~ /^#/ {print $3; exit}' /etc/fstab 2>/dev/null || true)"
if [ "$ROOT_FSTYPE" = "btrfs" ] && [ -f /etc/mkinitcpio.conf ]; then
    if ! grep -q "^HOOKS=.*btrfs" /etc/mkinitcpio.conf; then
        sed -i '/^HOOKS=/ s/\bfilesystems\b/btrfs filesystems/' /etc/mkinitcpio.conf || true
    fi
fi
mkinitcpio -P
`

const aptBootloaderSnippet = `enable_grub_os_prober
if [ -d /sys/firmware/efi ] && grep -q "/boot/efi" /proc/mounts; then
    detect_efi_arch
    if ! grub-install --target="$GRUB_TARGET" --efi-directory=/boot/efi --bootloader-id="$DISTRO_ID" --recheck; then
        [ -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" ] || { echo "[FATAL] grub-install UEFI fallito senza scrivere $GRUB_BIN" >&2; exit 1; }
    fi
    ESP_ID_DIR="/boot/efi/EFI/$DISTRO_ID"
    ESP_BOOT_DIR="/boot/efi/EFI/BOOT"
    MM_BIN="mm${GRUB_BIN#grub}"
    FB_BIN="fb${GRUB_BIN#grub}"
    mkdir -p "$ESP_BOOT_DIR"
    if [ -f "$ESP_ID_DIR/$SHIM_BIN" ]; then
        cp -f "$ESP_ID_DIR/$SHIM_BIN" "$ESP_BOOT_DIR/$BOOT_BIN"
        [ -f "$ESP_ID_DIR/$GRUB_BIN" ] && cp -f "$ESP_ID_DIR/$GRUB_BIN" "$ESP_BOOT_DIR/$GRUB_BIN"
        [ -f "$ESP_ID_DIR/$MM_BIN" ] && cp -f "$ESP_ID_DIR/$MM_BIN" "$ESP_BOOT_DIR/$MM_BIN"
        [ -f "$ESP_ID_DIR/$FB_BIN" ] && cp -f "$ESP_ID_DIR/$FB_BIN" "$ESP_BOOT_DIR/$FB_BIN"
    elif [ -f "$ESP_ID_DIR/$GRUB_BIN" ]; then
        cp -f "$ESP_ID_DIR/$GRUB_BIN" "$ESP_BOOT_DIR/$BOOT_BIN"
    fi
    [ -f "$ESP_ID_DIR/grub.cfg" ] && cp -f "$ESP_ID_DIR/grub.cfg" "$ESP_BOOT_DIR/grub.cfg"
    if command -v update-grub >/dev/null 2>&1; then
        update-grub
    else
        grub-mkconfig -o /boot/grub/grub.cfg
    fi
elif [ "$(uname -m)" = "riscv64" ]; then
    SPACEMIT_ASSETS="/usr/share/penguins-eggs/spacemit"
    [ -d "$SPACEMIT_ASSETS" ] || SPACEMIT_ASSETS="/etc/penguins-eggs.d/spacemit"
    TARGET_DISK="$(detect_target_disk)"
    if [ -b "$TARGET_DISK" ] && [ -d "$SPACEMIT_ASSETS" ]; then
        [ -f "$SPACEMIT_ASSETS/factory/FSBL.bin" ] && dd if="$SPACEMIT_ASSETS/factory/FSBL.bin" of="${TARGET_DISK}p1" conv=fsync status=none 2>/dev/null || true
        [ -f "$SPACEMIT_ASSETS/fw_dynamic.itb" ] && dd if="$SPACEMIT_ASSETS/fw_dynamic.itb" of="${TARGET_DISK}p3" conv=fsync status=none 2>/dev/null || true
        [ -f "$SPACEMIT_ASSETS/u-boot.itb" ] && dd if="$SPACEMIT_ASSETS/u-boot.itb" of="${TARGET_DISK}p4" conv=fsync status=none 2>/dev/null || true
    fi
else
    TARGET_DISK="$(detect_target_disk)"
    grub-install --target=i386-pc --recheck "$TARGET_DISK"
    if command -v update-grub >/dev/null 2>&1; then
        update-grub
    else
        grub-mkconfig -o /boot/grub/grub.cfg
    fi
fi
`

const dnfBootloaderSnippet = `echo "-F" > /.autorelabel
enable_grub_os_prober
if [ -f /etc/default/grub ]; then
    sed -i 's/GRUB_ENABLE_BLSCFG=true/GRUB_ENABLE_BLSCFG=false/g' /etc/default/grub
    if ! grep -q "GRUB_ENABLE_BLSCFG=false" /etc/default/grub; then
        echo "GRUB_ENABLE_BLSCFG=false" >> /etc/default/grub
    fi
fi
if [ -d /sys/firmware/efi ] && grep -q "/boot/efi" /proc/mounts; then
    detect_efi_arch
    if [ ! -f "/boot/efi/EFI/$DISTRO_ID/$SHIM_BIN" ] && [ ! -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" ]; then
        umount /boot/efi 2>/dev/null || true
        cp -r /boot/efi/EFI /tmp/efi-backup 2>/dev/null || true
        mount /boot/efi 2>/dev/null || true
        if [ -d /tmp/efi-backup ]; then
            mkdir -p /boot/efi/EFI
            cp -r /tmp/efi-backup/* /boot/efi/EFI/ 2>/dev/null || true
            rm -rf /tmp/efi-backup
        fi
    fi
    if ! grub2-install --target="$GRUB_TARGET" --efi-directory=/boot/efi --bootloader-id="$DISTRO_ID" --recheck --force; then
        [ -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" ] || [ -f "/boot/efi/EFI/$DISTRO_ID/$SHIM_BIN" ] || { echo "[FATAL] grub2-install fallito" >&2; exit 1; }
    fi
    mkdir -p /boot/efi/EFI/BOOT "/boot/efi/EFI/$DISTRO_ID"
    if [ -f "/boot/efi/EFI/$DISTRO_ID/$SHIM_BIN" ]; then
        cp -f "/boot/efi/EFI/$DISTRO_ID/$SHIM_BIN" "/boot/efi/EFI/BOOT/$BOOT_BIN"
        [ -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" ] && cp -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" "/boot/efi/EFI/BOOT/$GRUB_BIN"
    elif [ -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" ]; then
        cp -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" "/boot/efi/EFI/BOOT/$BOOT_BIN"
    fi
    grub2-mkconfig -o /boot/grub2/grub.cfg
    grub2-mkconfig -o "/boot/efi/EFI/$DISTRO_ID/grub.cfg"
else
    TARGET_DISK="$(detect_target_disk)"
    grub2-install --target=i386-pc --recheck "$TARGET_DISK"
    grub2-mkconfig -o /boot/grub2/grub.cfg
fi
`

const zypperBootloaderSnippet = `if [ -f /etc/selinux/config ]; then
    sed -i 's/^SELINUX=.*/SELINUX=disabled/g' /etc/selinux/config || true
fi
enable_grub_os_prober
ensure_btrfs_root_boot_symlink
if [ -d /sys/firmware/efi ] && grep -q "/boot/efi" /proc/mounts; then
    detect_efi_arch
    if ! grub2-install --target="$GRUB_TARGET" --efi-directory=/boot/efi --bootloader-id="$DISTRO_ID" --recheck --force; then
        [ -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" ] || [ -f "/boot/efi/EFI/$DISTRO_ID/grub.efi" ] || { echo "[FATAL] grub2-install fallito" >&2; exit 1; }
    fi
    mkdir -p /boot/efi/EFI/BOOT "/boot/efi/EFI/$DISTRO_ID"
    if [ -f "/boot/efi/EFI/$DISTRO_ID/shim.efi" ]; then
        cp -f "/boot/efi/EFI/$DISTRO_ID/shim.efi" "/boot/efi/EFI/BOOT/$BOOT_BIN"
        [ -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" ] && cp -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" "/boot/efi/EFI/BOOT/$GRUB_BIN"
        [ -f "/boot/efi/EFI/$DISTRO_ID/grub.efi" ] && cp -f "/boot/efi/EFI/$DISTRO_ID/grub.efi" "/boot/efi/EFI/BOOT/$GRUB_BIN"
    elif [ -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" ]; then
        cp -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" "/boot/efi/EFI/BOOT/$BOOT_BIN"
    elif [ -f "/boot/efi/EFI/$DISTRO_ID/grub.efi" ]; then
        cp -f "/boot/efi/EFI/$DISTRO_ID/grub.efi" "/boot/efi/EFI/BOOT/$BOOT_BIN"
    fi
    grub2-mkconfig -o /boot/grub2/grub.cfg
    grub2-mkconfig -o "/boot/efi/EFI/$DISTRO_ID/grub.cfg"
else
    TARGET_DISK="$(detect_target_disk)"
    grub2-install --target=i386-pc --recheck "$TARGET_DISK"
    grub2-mkconfig -o /boot/grub2/grub.cfg
fi
`

const pacmanBootloaderSnippet = `enable_grub_os_prober
ensure_btrfs_root_boot_symlink
if ! ls /boot/vmlinuz-* >/dev/null 2>&1; then
    KERNEL_MOD_PATH="/usr/lib/modules/$(uname -r)/vmlinuz"
    [ -f "$KERNEL_MOD_PATH" ] || KERNEL_MOD_PATH="$(find /usr/lib/modules -maxdepth 2 -name vmlinuz -type f | head -n 1)"
    if [ -n "$KERNEL_MOD_PATH" ] && [ -f "$KERNEL_MOD_PATH" ]; then
        KVER="$(basename "$(dirname "$KERNEL_MOD_PATH")")"
        cp -f "$KERNEL_MOD_PATH" "/boot/vmlinuz-$KVER"
    fi
fi
if [ -d /sys/firmware/efi ] && grep -q "/boot/efi" /proc/mounts; then
    if [ -f /boot/loader/loader.conf ] || [ -f /boot/efi/loader/loader.conf ] || ( ! command -v grub-install >/dev/null 2>&1 && command -v bootctl >/dev/null 2>&1 ); then
        bootctl install --esp-path=/boot/efi
        mkdir -p /boot/efi/loader/entries
        ROOT_PART="$(awk '$2 == "/" && $1 !~ /^#/ {print $1; exit}' /etc/fstab)"
        ROOT_FSTYPE="$(awk '$2 == "/" && $1 !~ /^#/ {print $3; exit}' /etc/fstab)"
        ROOTFLAGS=""
        [ "$ROOT_FSTYPE" = "btrfs" ] && ROOTFLAGS="rootflags=subvol=@"
        PRETTY_NAME="$(grep ^PRETTY_NAME= /etc/os-release 2>/dev/null | cut -d= -f2- | tr -d '"' || echo "Arch Linux")"
        UCODE_LINE=""
        if [ -f /boot/amd-ucode.img ]; then cp -Lf /boot/amd-ucode.img /boot/efi/; UCODE_LINE="initrd  /amd-ucode.img"; fi
        if [ -f /boot/intel-ucode.img ]; then cp -Lf /boot/intel-ucode.img /boot/efi/; UCODE_LINE="initrd  /intel-ucode.img"; fi
        DEFAULT_ENTRY=""
        for KP in /boot/vmlinuz-*; do
            [ -f "$KP" ] || continue
            KF="$(basename "$KP")"
            IF="initramfs-${KF#vmlinuz-}.img"
            cp -Lf "$KP" "/boot/efi/$KF"
            [ -f "/boot/$IF" ] && cp -Lf "/boot/$IF" "/boot/efi/$IF"
            EID="${DISTRO_ID}-${KF#vmlinuz-}.conf"
            [ -z "$DEFAULT_ENTRY" ] && DEFAULT_ENTRY="$EID"
            cat <<EOF_ENTRY > "/boot/efi/loader/entries/$EID"
title   $PRETTY_NAME (${KF#vmlinuz-})
linux   /$KF
$UCODE_LINE
initrd  /$IF
options root=$ROOT_PART rw $ROOTFLAGS
EOF_ENTRY
        done
        if [ -n "$DEFAULT_ENTRY" ] && [ ! -f /boot/efi/loader/loader.conf ]; then
            printf "default %s\ntimeout 5\nconsole-mode max\neditor yes\n" "$DEFAULT_ENTRY" > /boot/efi/loader/loader.conf
        fi
    else
        detect_efi_arch
        if ! grub-install --target="$GRUB_TARGET" --efi-directory=/boot/efi --bootloader-id="$DISTRO_ID" --recheck; then
            [ -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" ] || { echo "[FATAL] grub-install UEFI fallito" >&2; exit 1; }
        fi
        mkdir -p /boot/efi/EFI/BOOT
        [ -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" ] && cp -f "/boot/efi/EFI/$DISTRO_ID/$GRUB_BIN" "/boot/efi/EFI/BOOT/$BOOT_BIN"
        grub-mkconfig -o /boot/grub/grub.cfg
    fi
else
    TARGET_DISK="$(detect_target_disk)"
    grub-install --target=i386-pc --recheck "$TARGET_DISK"
    grub-mkconfig -o /boot/grub/grub.cfg
fi
`
