package krill

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"penguins-eggs/src/sys"
)

// CleanLiveArtifacts removes all temporary live-session files from the installed filesystem.
func CleanLiveArtifacts(targetRoot string, out io.Writer) error {
	tpath := func(rel string) string { return filepath.Join(targetRoot, rel) }

	removeFiles := []string{
		"etc/penguins-eggs.d/live.conf",
		"etc/penguins-eggs.d/sibling.yaml",
		"etc/sudoers.d/99-live",
		"etc/sudoers.d/00-live",
		"etc/sudoers.d/live",
		"etc/sudoers.d/casper",
		"etc/doas.d/99-live.conf",
		"usr/local/sbin/eggs-autologin",
		"etc/mkinitfs/eggs-live.conf",
		"etc/mkinitfs/features.d/oalive.modules",
		"etc/live/config.conf.d/zz-eggs-live.conf",
		"etc/systemd/system/getty@tty1.service.d/autologin.conf",
		"etc/systemd/system/multi-user.target.wants/casper-md5check.service",
		"etc/lightdm/lightdm.conf.d/99-eggs-autologin.conf",
		"etc/sddm.conf.d/99-eggs-autologin.conf",
		"usr/local/bin/trust-desktop",
		"etc/xdg/autostart/trust-installer.desktop",
		"usr/share/applications/install-system.desktop",
		"etc/grub.d/42_openkylin_multiboot",
		"etc/initramfs-tools/scripts/live-premount/boot-encrypted-root.sh",
		"etc/initramfs-tools/hooks/eggs-bell-luks",
		"etc/initramfs-tools/hooks/zz-eggs-casper",
		"etc/initramfs-tools/hooks/zz-eggs-liveboot",
		"etc/initramfs-tools/conf.d/zz-eggs-live",
		"var/lib/polkit-1/localauthority/10-vendor.d/10-live-cd.pkla",
		"usr/local/bin/krill-selinux-cleanup.sh",
		"etc/systemd/system/krill-selinux-cleanup.service",
		"etc/systemd/system/multi-user.target.wants/krill-selinux-cleanup.service",
		"etc/selinux/.relabelled",
	}
	for _, rel := range removeFiles {
		_ = os.Remove(tpath(rel))
	}

	for _, relDir := range []string{
		"etc/penguins-eggs.d/installer.d",
		"etc/openkylin-installer",
	} {
		_ = os.RemoveAll(tpath(relDir))
	}
	_ = os.Remove(tpath("etc/systemd/system/getty@tty1.service.d")) // Remove only if empty
	_ = os.Remove(tpath("etc/live/config.conf.d"))                  // Remove only if empty

	// Strip any --autologin flag from /etc/inittab (SysVinit / Devuan)
	inittabPath := tpath("etc/inittab")
	if raw, err := os.ReadFile(inittabPath); err == nil {
		cleaned := stripInittabAutologin(string(raw))
		if cleaned != string(raw) {
			_ = os.WriteFile(inittabPath, []byte(cleaned), 0644)
		}
	}

	// Remove any copies of install-system.desktop from user desktops and skel
	for _, base := range []string{"home", "root", "etc/skel"} {
		rootBase := tpath(base)
		if !pathExists(rootBase) {
			continue
		}
		_ = filepath.WalkDir(rootBase, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel, rErr := filepath.Rel(rootBase, p)
			if rErr == nil && strings.Count(rel, string(os.PathSeparator)) > 3 && d.IsDir() {
				return filepath.SkipDir
			}
			if !d.IsDir() && d.Name() == "install-system.desktop" {
				_ = os.Remove(p)
			}
			return nil
		})
	}

	// Restore any OEM diversion (e.g. openKylin's Python wrapper hardcoding ESP UUID 2C9D-17A5) on grub-install.
	// Note: do NOT pass --local to dpkg-divert --remove, otherwise it fails with "mismatch on package"
	// when the diversion was registered by an OEM .deb package.
	for _, divertedRel := range []string{
		"usr/sbin/grub-install.openkylin-original",
		"usr/sbin/grub-install.distrib",
		"usr/sbin/grub-install.orig",
		"usr/sbin/grub-install.real",
	} {
		origGrub := tpath(divertedRel)
		if !pathExists(origGrub) {
			continue
		}
		_ = os.Remove(tpath("usr/sbin/grub-install"))
		_ = chrootRun(targetRoot, out, "dpkg-divert", "--rename", "--remove", "/usr/sbin/grub-install")
		if pathExists(origGrub) {
			_ = os.Rename(origGrub, tpath("usr/sbin/grub-install"))
		}
		break
	}

	// Restore any casper live-session diversion on /usr/sbin/update-initramfs
	// (casper-bottom/43disable_updateinitramfs diverts it to /usr/sbin/update-initramfs.distrib).
	origUpdateInitramfs := tpath("usr/sbin/update-initramfs.distrib")
	if pathExists(origUpdateInitramfs) {
		_ = os.Remove(tpath("usr/sbin/update-initramfs"))
		_ = chrootRun(targetRoot, out, "dpkg-divert", "--rename", "--remove", "/usr/sbin/update-initramfs")
		if pathExists(origUpdateInitramfs) {
			_ = os.Rename(origUpdateInitramfs, tpath("usr/sbin/update-initramfs"))
		}
	}

	// Remove any stale Calamares/Garuda LUKS drop-in inherited from the source host
	// when the new target does not use /crypto_keyfile.bin or has no active LUKS volumes.
	calLuksDropin := tpath("etc/dracut.conf.d/calamares-luks.conf")
	if raw, err := os.ReadFile(calLuksDropin); err == nil {
		if !hasActiveTargetCrypttab(targetRoot) ||
			(strings.Contains(string(raw), "/crypto_keyfile.bin") && !pathExists(tpath("crypto_keyfile.bin"))) {
			_ = os.Remove(calLuksDropin)
		}
	}

	// Ensure the target admin group (e.g. %wheel on Alpine/Arch where the sudo package
	// leaves the rule commented out by default) stays enabled after removing 99-live.
	ensureTargetAdminPrivileges(targetRoot)

	// Clean any stale UKI / shadowed-ESP artifacts inherited under /boot from a source host
	// that mounted its EFI System Partition directly at /boot instead of /boot/efi.
	cleanTargetBootUKIArtifacts(targetRoot)

	return nil
}

func ensureTargetAdminPrivileges(targetRoot string) {
	groupPath := filepath.Join(targetRoot, "etc/group")
	rawGroup, err := os.ReadFile(groupPath)
	if err != nil {
		return
	}

	var hasSudoGrp, sudoHasNonRoot, hasWheelGrp, wheelHasNonRoot bool
	for _, ln := range strings.Split(string(rawGroup), "\n") {
		fields := strings.Split(strings.TrimSpace(ln), ":")
		if len(fields) < 4 {
			continue
		}
		nonRoot := false
		for _, m := range strings.Split(fields[3], ",") {
			m = strings.TrimSpace(m)
			if m != "" && m != "root" {
				nonRoot = true
				break
			}
		}
		switch fields[0] {
		case "sudo":
			hasSudoGrp = true
			sudoHasNonRoot = nonRoot
		case "wheel":
			hasWheelGrp = true
			wheelHasNonRoot = nonRoot
		}
	}

	adminGroup := ""
	switch {
	case hasSudoGrp && (!hasWheelGrp || sudoHasNonRoot || !wheelHasNonRoot):
		adminGroup = "sudo"
	case hasWheelGrp:
		adminGroup = "wheel"
	default:
		return
	}

	hasSudo := hasTargetBin(targetRoot, "sudo") || pathExists(filepath.Join(targetRoot, "etc/sudoers"))
	if hasSudo && !hasActiveSudoersGroupRule(targetRoot, adminGroup) {
		sudoersDir := filepath.Join(targetRoot, "etc/sudoers.d")
		if mkErr := os.MkdirAll(sudoersDir, 0755); mkErr == nil {
			rule := fmt.Sprintf("%%%s ALL=(ALL:ALL) ALL\n", adminGroup)
			_ = os.WriteFile(filepath.Join(sudoersDir, "10-installer"), []byte(rule), 0440)
		}
	}

	if adminGroup == "wheel" {
		hasDoas := hasTargetBin(targetRoot, "doas") ||
			pathExists(filepath.Join(targetRoot, "etc/doas.conf")) ||
			pathExists(filepath.Join(targetRoot, "etc/doas.d"))
		if hasDoas && !hasActiveDoasWheelRule(targetRoot) {
			doasDir := filepath.Join(targetRoot, "etc/doas.d")
			if mkErr := os.MkdirAll(doasDir, 0755); mkErr == nil {
				_ = os.WriteFile(filepath.Join(doasDir, "wheel.conf"), []byte("permit persist :wheel\n"), 0600)
			}
		}
	}
}

func hasActiveSudoersGroupRule(targetRoot, groupName string) bool {
	prefixSpace := "%" + groupName + " "
	prefixTab := "%" + groupName + "\t"
	checkFile := func(p string) bool {
		raw, err := os.ReadFile(p)
		if err != nil {
			return false
		}
		for _, ln := range strings.Split(string(raw), "\n") {
			t := strings.TrimSpace(ln)
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			if strings.HasPrefix(t, prefixSpace) || strings.HasPrefix(t, prefixTab) {
				return true
			}
		}
		return false
	}

	if checkFile(filepath.Join(targetRoot, "etc/sudoers")) {
		return true
	}
	entries, err := os.ReadDir(filepath.Join(targetRoot, "etc/sudoers.d"))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") || e.Name() == "README" {
			continue
		}
		if checkFile(filepath.Join(targetRoot, "etc/sudoers.d", e.Name())) {
			return true
		}
	}
	return false
}

func hasActiveDoasWheelRule(targetRoot string) bool {
	checkFile := func(p string) bool {
		raw, err := os.ReadFile(p)
		if err != nil {
			return false
		}
		for _, ln := range strings.Split(string(raw), "\n") {
			t := strings.TrimSpace(ln)
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			if strings.HasPrefix(t, "permit ") && strings.Contains(t, ":wheel") {
				return true
			}
		}
		return false
	}

	if checkFile(filepath.Join(targetRoot, "etc/doas.conf")) {
		return true
	}
	entries, err := os.ReadDir(filepath.Join(targetRoot, "etc/doas.d"))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".conf") {
			if checkFile(filepath.Join(targetRoot, "etc/doas.d", e.Name())) {
				return true
			}
		}
	}
	return false
}

func stripInittabAutologin(content string) string {
	var lines []string
	for _, ln := range strings.Split(content, "\n") {
		if strings.Contains(ln, "/usr/local/sbin/eggs-autologin") {
			ln = strings.ReplaceAll(ln, " -n -l /usr/local/sbin/eggs-autologin", "")
			ln = strings.ReplaceAll(ln, "-n -l /usr/local/sbin/eggs-autologin ", "")
		}
		for {
			idx := strings.Index(ln, "--autologin ")
			if idx < 0 {
				break
			}
			rest := ln[idx+len("--autologin "):]
			sp := strings.IndexByte(rest, ' ')
			if sp < 0 {
				ln = strings.TrimRight(ln[:idx], " ")
				break
			}
			ln = ln[:idx] + rest[sp+1:]
		}
		lines = append(lines, ln)
	}
	return strings.Join(lines, "\n")
}

func configureTargetSSHAndNetwork(targetRoot string, preserveStatic bool, out io.Writer) {
	if hasTargetBin(targetRoot, "ssh-keygen") {
		_ = chrootExec(targetRoot, out, "ssh-keygen", "-A")
	}

	if !preserveStatic {
		if err := sys.ConfigureWiredNetwork(targetRoot); err != nil && out != nil {
			fmt.Fprintf(out, "warning: configuring target wired network: %v\n", err)
		}
	}

	if !hasTargetBin(targetRoot, "systemctl") {
		return
	}

	switch sys.DetectNetworkManager(targetRoot) {
	case sys.NetMgrNetworkManager:
		if hasAnyTargetFile(targetRoot,
			"usr/lib/systemd/system/NetworkManager.service",
			"lib/systemd/system/NetworkManager.service",
			"etc/systemd/system/NetworkManager.service",
		) {
			_ = chrootExec(targetRoot, out, "systemctl", "enable", "NetworkManager.service")
			_ = chrootExec(targetRoot, out, "systemctl", "disable", "NetworkManager-wait-online.service")
		}
	case sys.NetMgrSystemdNetworkd:
		_ = chrootExec(targetRoot, out, "systemctl", "enable", "systemd-networkd.service")
		_ = chrootExec(targetRoot, out, "systemctl", "disable", "systemd-networkd-wait-online.service")
		if hasAnyTargetFile(targetRoot,
			"usr/lib/systemd/system/systemd-resolved.service",
			"lib/systemd/system/systemd-resolved.service",
		) {
			_ = chrootExec(targetRoot, out, "systemctl", "enable", "systemd-resolved.service")
		}
	case sys.NetMgrDhcpcd:
		if hasAnyTargetFile(targetRoot,
			"usr/lib/systemd/system/dhcpcd.service",
			"lib/systemd/system/dhcpcd.service",
			"etc/systemd/system/dhcpcd.service",
		) {
			_ = chrootExec(targetRoot, out, "systemctl", "enable", "dhcpcd.service")
		}
	}
}
