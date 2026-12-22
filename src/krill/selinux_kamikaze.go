package krill

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"penguins-eggs/src/sys"
)

const (
	kamikazeScriptRel  = "usr/local/bin/krill-selinux-cleanup.sh"
	kamikazeServiceRel = "etc/systemd/system/krill-selinux-cleanup.service"
	kamikazeWantRel    = "etc/systemd/system/multi-user.target.wants/krill-selinux-cleanup.service"
)

// hasSELinuxAutorelabelTargetOrService reports whether the target uses the classic
// Fedora/RHEL/Debian userspace autorelabel unit (`selinux-autorelabel.service` / `.target`),
// which redirects `default.target`, deletes `/.autorelabel`, and reboots before reaching `multi-user.target`.
func hasSELinuxAutorelabelTargetOrService(targetRoot string) bool {
	return hasAnyTargetFile(targetRoot,
		"usr/lib/systemd/system/selinux-autorelabel.service",
		"lib/systemd/system/selinux-autorelabel.service",
		"etc/systemd/system/selinux-autorelabel.service",
		"usr/lib/systemd/system/selinux-autorelabel.target",
		"lib/systemd/system/selinux-autorelabel.target",
		"etc/systemd/system/selinux-autorelabel.target",
	)
}

// usesOpenSUSESELinuxAutorelabel reports whether the target uses openSUSE's
// `98selinux-microos` dracut hook + `selinux-autorelabel-generator` workflow
// (which runs during early boot on Boot 1 without a rebooting `selinux-autorelabel.target`,
// expects `/etc/selinux/.autorelabel` and/or `autorelabel=1`, and stamps `/etc/selinux/.relabelled`).
func usesOpenSUSESELinuxAutorelabel(prof *TargetProfile) bool {
	if prof == nil {
		return false
	}
	root := prof.TargetRoot
	if hasSELinuxAutorelabelTargetOrService(root) {
		return false
	}
	return prof.PkgManagerName == "zypper" ||
		hasDracutModule(root, "selinux-microos") ||
		sys.ReadOSRelease(root).DistroFamily() == "opensuse"
}

// prepareTargetSELinuxAutorelabelMarkers clears any stale `.relabelled` marker inherited from
// the source host and writes the autorelabel trigger file(s) expected by the target distro.
func prepareTargetSELinuxAutorelabelMarkers(prof *TargetProfile) error {
	if prof == nil {
		return fmt.Errorf("nil target profile")
	}
	root := prof.TargetRoot
	_ = os.Remove(filepath.Join(root, "etc/selinux/.relabelled"))

	if err := os.WriteFile(filepath.Join(root, ".autorelabel"), []byte("-F\n"), 0644); err != nil {
		return fmt.Errorf("writing /.autorelabel: %w", err)
	}
	if usesOpenSUSESELinuxAutorelabel(prof) {
		selinuxEtc := filepath.Join(root, "etc/selinux")
		if err := os.MkdirAll(selinuxEtc, 0755); err != nil {
			return fmt.Errorf("creating /etc/selinux: %w", err)
		}
		if err := os.WriteFile(filepath.Join(selinuxEtc, ".autorelabel"), []byte{}, 0644); err != nil {
			return fmt.Errorf("writing /etc/selinux/.autorelabel: %w", err)
		}
	}
	return nil
}

// resolveTargetSELinuxFileContexts locates the installed SELinux policy's `file_contexts`
// inside the target root and returns its chroot-absolute path (e.g. "/etc/selinux/targeted/contexts/files/file_contexts"),
// or "" if absent.
func resolveTargetSELinuxFileContexts(prof *TargetProfile) string {
	if prof == nil {
		return ""
	}
	root := prof.TargetRoot

	var relCandidates []string
	if prof.SELinux.FileContextsRel != "" {
		relCandidates = append(relCandidates, strings.TrimPrefix(filepath.ToSlash(prof.SELinux.FileContextsRel), "/"))
	}

	var policies []string
	if prof.SELinux.PolicyType != "" {
		policies = append(policies, prof.SELinux.PolicyType)
	}
	policies = append(policies, "targeted", "default", "mls", "minimum")

	seen := make(map[string]bool)
	for _, pol := range policies {
		pol = strings.TrimSpace(pol)
		if pol == "" || seen[pol] {
			continue
		}
		seen[pol] = true
		for _, base := range []string{"etc/selinux", "usr/etc/selinux"} {
			relCandidates = append(relCandidates, filepath.ToSlash(filepath.Join(base, pol, "contexts/files/file_contexts")))
		}
	}

	for _, rel := range relCandidates {
		if st, err := os.Stat(filepath.Join(root, rel)); err == nil && !st.IsDir() {
			return "/" + strings.TrimPrefix(filepath.ToSlash(rel), "/")
		}
	}
	if prof.SELinux.HasPolicy && prof.SELinux.FileContextsRel != "" {
		return "/" + strings.TrimPrefix(filepath.ToSlash(prof.SELinux.FileContextsRel), "/")
	}
	return ""
}

// canOfflineRelabelSELinux reports whether the installed target has both `setfiles`
// and an installed policy `file_contexts` specification, allowing Krill to write
// `security.selinux` extended attributes offline inside the chroot before first boot
// (even when the live ISO kernel booted with `selinux=0`).
func canOfflineRelabelSELinux(prof *TargetProfile) bool {
	if prof == nil || !prof.SELinux.NeedsTargetRelabel() {
		return false
	}
	return hasTargetBin(prof.TargetRoot, "setfiles") && resolveTargetSELinuxFileContexts(prof) != ""
}

// relabelTargetSELinuxOffline runs `setfiles -m -F` inside the target chroot so critical
// binaries (`/sbin/init`, `/bin/bash`, `/bin/sh`, `sulogin`, systemd units) and mounted
// filesystems/subvolumes already carry valid SELinux labels on disk before first boot.
// `-m` is essential when the live host booted with `selinux=0` (otherwise `setfiles` would
// inspect `/proc/mounts`, see no `seclabel` option, and skip `/`).
func relabelTargetSELinuxOffline(prof *TargetProfile, out io.Writer, targetPaths ...string) error {
	if !canOfflineRelabelSELinux(prof) {
		return fmt.Errorf("setfiles or SELinux file_contexts not available in %s", prof.TargetRoot)
	}
	root := prof.TargetRoot
	specPath := resolveTargetSELinuxFileContexts(prof)

	args := []string{"-m", "-F"}
	for _, exRel := range []string{"proc", "sys", "dev", "run", "boot/efi", ".snapshots", "mnt", "media"} {
		if pathOrLinkExists(filepath.Join(root, exRel)) {
			args = append(args, "-e", "/"+exRel)
		}
	}
	args = append(args, specPath)

	if len(targetPaths) == 0 {
		args = append(args, "/")
	} else {
		added := 0
		for _, tp := range targetPaths {
			cleanTP := "/" + strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(tp)), "/")
			if cleanTP == "/" || pathOrLinkExists(filepath.Join(root, strings.TrimPrefix(cleanTP, "/"))) {
				args = append(args, cleanTP)
				added++
			}
		}
		if added == 0 {
			return nil
		}
	}

	return chrootExec(root, out, "setfiles", args...)
}

// canArmSELinuxKamikaze checks whether the installed target system meets all requirements
// to run the two-phase automatic cycle (first-boot autorelabel in permissive mode
// + Kamikaze systemd service that cleans up GRUB and reboots into enforcing mode).
func canArmSELinuxKamikaze(prof *TargetProfile) bool {
	if prof == nil || !prof.SELinux.NeedsTargetRelabel() || !prof.SELinux.HasAutorelabel {
		return false
	}
	root := prof.TargetRoot
	// Exclude Arch/Pacman targets configured with systemd-boot instead of GRUB
	if prof.IsUEFI && prof.PkgManagerName == "pacman" && (pathExists(filepath.Join(root, "boot/loader/loader.conf")) ||
		pathExists(filepath.Join(root, "boot/efi/loader/loader.conf")) ||
		(!hasTargetBin(root, "grub-install") && hasTargetBin(root, "bootctl"))) {
		return false
	}
	if !pathExists(filepath.Join(root, "etc/default/grub")) {
		return false
	}
	hasSystemd := hasTargetBin(root, "systemctl") ||
		pathExists(filepath.Join(root, "usr/lib/systemd/system")) ||
		pathExists(filepath.Join(root, "lib/systemd/system")) ||
		pathExists(filepath.Join(root, "etc/systemd/system"))
	return hasSystemd
}

// injectKamikazeGrubDefaults prepares /etc/default/grub for Phase 1 of the Kamikaze cycle
// using standard `enforcing=0` injection (for Fedora/RHEL/Debian targets with `selinux-autorelabel.service`).
func injectKamikazeGrubDefaults(grubDefaultPath string) string {
	return injectKamikazeGrubDefaultsForTarget(grubDefaultPath, false)
}

// injectKamikazeGrubDefaultsForTarget prepares /etc/default/grub for Phase 1 of the Kamikaze cycle:
//   - strips conflicting tokens (`selinux=0`, `enforcing=1`, `security=apparmor`) from both
//     GRUB_CMDLINE_LINUX and GRUB_CMDLINE_LINUX_DEFAULT so a trailing `enforcing=1` in
//     GRUB_CMDLINE_LINUX_DEFAULT can never override `enforcing=0`;
//   - injects `enforcing=0` (and `autorelabel=1` on openSUSE / non-target-redirecting distros,
//     preferring GRUB_CMDLINE_LINUX_DEFAULT when present);
//   - temporarily lowers `GRUB_TIMEOUT=1` to speed up intermediate reboots, returning
//     the original timeout to restore in Phase 2 (default "5").
func injectKamikazeGrubDefaultsForTarget(grubDefaultPath string, addAutorelabelCmdline bool) string {
	origTimeout := "5"
	raw, err := os.ReadFile(grubDefaultPath)
	if err != nil {
		return origTimeout
	}

	stripTokens := []string{"selinux=0", "enforcing=1", "enforcing=0", "autorelabel=1", "security=apparmor"}
	lines := strings.Split(string(raw), "\n")
	hasTimeout := false
	cmdlineIdx := -1
	cmdlineDefaultIdx := -1

	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(trimmed, "GRUB_TIMEOUT="):
			val := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "GRUB_TIMEOUT=")), `"'`)
			if n, nErr := strconv.Atoi(val); nErr == nil && n > 1 {
				origTimeout = strconv.Itoa(n)
			}
			lines[i] = "GRUB_TIMEOUT=1"
			hasTimeout = true
		case strings.HasPrefix(trimmed, "GRUB_CMDLINE_LINUX="):
			cmdlineIdx = i
			lines[i] = updateGrubCmdlineTokens(ln, "GRUB_CMDLINE_LINUX", nil, stripTokens)
		case strings.HasPrefix(trimmed, "GRUB_CMDLINE_LINUX_DEFAULT="):
			cmdlineDefaultIdx = i
			lines[i] = updateGrubCmdlineTokens(ln, "GRUB_CMDLINE_LINUX_DEFAULT", nil, stripTokens)
		}
	}

	injectTokens := []string{"enforcing=0"}
	if addAutorelabelCmdline {
		injectTokens = []string{"enforcing=0", "autorelabel=1"}
	}

	switch {
	case addAutorelabelCmdline && cmdlineDefaultIdx >= 0:
		lines[cmdlineDefaultIdx] = updateGrubCmdlineTokens(lines[cmdlineDefaultIdx], "GRUB_CMDLINE_LINUX_DEFAULT", injectTokens, stripTokens)
	case cmdlineIdx >= 0 && (cmdlineDefaultIdx < 0 || grubCmdlineHasValue(lines[cmdlineIdx])):
		lines[cmdlineIdx] = updateGrubCmdlineTokens(lines[cmdlineIdx], "GRUB_CMDLINE_LINUX", injectTokens, stripTokens)
	case cmdlineDefaultIdx >= 0:
		lines[cmdlineDefaultIdx] = updateGrubCmdlineTokens(lines[cmdlineDefaultIdx], "GRUB_CMDLINE_LINUX_DEFAULT", injectTokens, stripTokens)
	case cmdlineIdx >= 0:
		lines[cmdlineIdx] = updateGrubCmdlineTokens(lines[cmdlineIdx], "GRUB_CMDLINE_LINUX", injectTokens, stripTokens)
	case addAutorelabelCmdline:
		lines = append(lines, fmt.Sprintf(`GRUB_CMDLINE_LINUX_DEFAULT="%s"`, strings.Join(injectTokens, " ")))
	default:
		lines = append(lines, fmt.Sprintf(`GRUB_CMDLINE_LINUX="%s"`, strings.Join(injectTokens, " ")))
	}

	if !hasTimeout {
		lines = append(lines, "GRUB_TIMEOUT=1")
	}

	_ = os.WriteFile(grubDefaultPath, []byte(strings.Join(lines, "\n")), 0644)
	return origTimeout
}

func grubCmdlineHasValue(line string) bool {
	_, rawVal, ok := strings.Cut(line, "=")
	if !ok {
		return false
	}
	v := strings.Trim(strings.TrimSpace(rawVal), `"'`)
	return len(strings.Fields(v)) > 0
}

// installKamikazeSELinuxService installs and enables the Phase 2 script and systemd unit
// (`krill-selinux-cleanup.service`) in the target, which strips `enforcing=0` and `autorelabel=1`
// from GRUB, restores the original timeout, disables itself, and reboots into enforcing mode.
func installKamikazeSELinuxService(prof *TargetProfile, origTimeout string, out io.Writer) error {
	if _, err := strconv.Atoi(origTimeout); err != nil || origTimeout == "" {
		origTimeout = "5"
	}
	root := prof.TargetRoot
	efiID := sanitizeBootloaderID(prof.DistroID)
	skipVendorEFIMkconfig := "0"
	if prof.PkgManagerName == "dnf" {
		// Fedora 34+ / RHEL 9+ keeps a 4-line forwarding stub in /boot/efi/EFI/<id>/grub.cfg
		// pointing to /boot/grub2/grub.cfg; regenerating /boot/grub2/grub.cfg alone is sufficient.
		skipVendorEFIMkconfig = "1"
	}

	scriptPath := filepath.Join(root, kamikazeScriptRel)
	if err := os.MkdirAll(filepath.Dir(scriptPath), 0755); err != nil {
		return err
	}

	scriptBody := fmt.Sprintf(`#!/bin/sh
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
exec > /var/log/krill-selinux-cleanup.log 2>&1

echo "[$(date)] Starting SELinux post-relabel verification and GRUB cleanup..."

if [ -d /sys/fs/selinux ] && command -v restorecon >/dev/null 2>&1; then
    if ls -LZ /bin/sh /sbin/init 2>/dev/null | grep -q "unlabeled_t"; then
        echo "[$(date)] Critical binaries still unlabeled_t; running fallback restorecon -RF / in permissive mode..."
        RESTORE_EXCLUDES=""
        for ex in /proc /sys /dev /run /boot/efi /.snapshots /mnt /media; do
            [ -e "$ex" ] && RESTORE_EXCLUDES="$RESTORE_EXCLUDES -e $ex"
        done
        # shellcheck disable=SC2086
        restorecon -RF $RESTORE_EXCLUDES / || restorecon -RF / || true
    fi
fi

rm -f /.autorelabel /etc/selinux/.autorelabel

if [ -f /etc/default/grub ]; then
    sed -i -E 's/(^|[[:space:]"'\''])enforcing=0([[:space:]"'\'']|$)/\1\2/g; s/(^|[[:space:]"'\''])autorelabel=1([[:space:]"'\'']|$)/\1\2/g; s/  +/ /g; s/=" /="/g; s/ "$/"/g; s/='\'' /='\''/g; s/ '\''$/'\''/g' /etc/default/grub
    sed -i 's/^GRUB_TIMEOUT=1$/GRUB_TIMEOUT=%s/' /etc/default/grub
fi

echo "[$(date)] /etc/default/grub updated. Regenerating GRUB configuration..."

if command -v grub2-mkconfig >/dev/null 2>&1; then
    [ -d /boot/grub2 ] && grub2-mkconfig -o /boot/grub2/grub.cfg
    EFI_ID="%s"
    SKIP_VENDOR_EFI="%s"
    if [ "$SKIP_VENDOR_EFI" != "1" ] && [ -n "$EFI_ID" ] && [ -d "/boot/efi/EFI/$EFI_ID" ]; then
        if ! grep -q "configfile " "/boot/efi/EFI/$EFI_ID/grub.cfg" 2>/dev/null; then
            grub2-mkconfig -o "/boot/efi/EFI/$EFI_ID/grub.cfg"
        fi
    fi
    for efi_cfg in /boot/efi/EFI/*/grub.cfg; do
        [ -f "$efi_cfg" ] || continue
        if [ "$SKIP_VENDOR_EFI" != "1" ] && [ -n "$EFI_ID" ] && [ "$efi_cfg" = "/boot/efi/EFI/$EFI_ID/grub.cfg" ]; then
            continue
        fi
        if grep -q "configfile " "$efi_cfg" 2>/dev/null; then
            continue
        fi
        if grep -qE "enforcing=0|autorelabel=1" "$efi_cfg" 2>/dev/null; then
            grub2-mkconfig -o "$efi_cfg"
        fi
    done
elif command -v update-grub >/dev/null 2>&1; then
    update-grub
elif command -v grub-mkconfig >/dev/null 2>&1; then
    [ -d /boot/grub ] && grub-mkconfig -o /boot/grub/grub.cfg
fi

echo "[$(date)] GRUB successfully regenerated. Disabling service..."

systemctl disable krill-selinux-cleanup.service || true
rm -f /etc/systemd/system/multi-user.target.wants/krill-selinux-cleanup.service

echo "[$(date)] Kamikaze operation completed. Executing final reboot..."

wall "Krill: Post-installation and SELinux configuration completed. Final reboot in progress..." 2>/dev/null || true
sleep 2
systemctl reboot
`, origTimeout, efiID, skipVendorEFIMkconfig)

	if err := os.WriteFile(scriptPath, []byte(scriptBody), 0755); err != nil {
		return err
	}

	servicePath := filepath.Join(root, kamikazeServiceRel)
	if err := os.MkdirAll(filepath.Dir(servicePath), 0755); err != nil {
		return err
	}

	// On distros with selinux-autorelabel.service/.target (Fedora/RHEL/Debian), Boot 1 redirects
	// default.target, deletes /.autorelabel, and reboots, so ConditionPathExists=!/.autorelabel
	// guards cleanup until Boot 2. On openSUSE (98selinux-microos + generator, no rebooting target),
	// relabeling runs in dracut pre-pivot + Before=local-fs.target mount units on Boot 1 and
	// proceeds directly to multi-user.target on the same boot (where cleanup verifies contexts,
	// removes any remaining .autorelabel markers, strips enforcing=0/autorelabel=1, and reboots).
	conditionLine := "# Runs only after selinux-autorelabel completes relabeling and removes /.autorelabel\nConditionPathExists=!/.autorelabel\n"
	if usesOpenSUSESELinuxAutorelabel(prof) {
		conditionLine = "# Runs on Boot 1 after openSUSE early-boot dracut/generator relabeling reaches multi-user.target\n"
	}

	serviceBody := fmt.Sprintf(`[Unit]
Description=Krill SELinux Post-Install Cleanup
%sAfter=local-fs.target systemd-user-sessions.service

[Service]
Type=oneshot
ExecStart=/usr/local/bin/krill-selinux-cleanup.sh
RemainAfterExit=no

[Install]
WantedBy=multi-user.target
`, conditionLine)
	if err := os.WriteFile(servicePath, []byte(serviceBody), 0644); err != nil {
		return err
	}

	wantPath := filepath.Join(root, kamikazeWantRel)
	if err := os.MkdirAll(filepath.Dir(wantPath), 0755); err != nil {
		return err
	}
	_ = os.Remove(wantPath)
	if err := os.Symlink("/"+kamikazeServiceRel, wantPath); err != nil {
		return err
	}

	if hasTargetBin(root, "systemctl") {
		_ = chrootExec(root, out, "systemctl", "enable", "krill-selinux-cleanup.service")
	}
	return nil
}

// disableTargetSELinuxFallback disables SELinux on the installed system when SELinux is
// enabled in configuration but neither offline `setfiles` relabeling nor the boot-time
// `selinux-autorelabel` + GRUB mechanism is available to safely relabel the filesystem.
func disableTargetSELinuxFallback(targetRoot string) {
	_ = os.Remove(filepath.Join(targetRoot, ".autorelabel"))
	_ = os.Remove(filepath.Join(targetRoot, "etc/selinux/.autorelabel"))
	_ = os.Remove(filepath.Join(targetRoot, "etc/selinux/.relabelled"))

	etcCfg := filepath.Join(targetRoot, "etc/selinux/config")
	usrEtcCfg := filepath.Join(targetRoot, "usr/etc/selinux/config")

	srcCfg := etcCfg
	if !pathExists(etcCfg) && pathExists(usrEtcCfg) {
		srcCfg = usrEtcCfg
	}
	if raw, err := os.ReadFile(srcCfg); err == nil {
		var lines []string
		found := false
		for _, ln := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(strings.TrimSpace(ln), "SELINUX=") {
				lines = append(lines, "SELINUX=disabled")
				found = true
			} else {
				lines = append(lines, ln)
			}
		}
		if !found {
			lines = append(lines, "SELINUX=disabled")
		}
		if err := os.MkdirAll(filepath.Dir(etcCfg), 0755); err == nil {
			_ = os.Remove(etcCfg)
			_ = os.WriteFile(etcCfg, []byte(strings.Join(lines, "\n")), 0644)
		}
	}

	removeActive := []string{"enforcing=0", "enforcing=1", "autorelabel=1", "selinux=1", "security=selinux"}
	grubDefaultPath := filepath.Join(targetRoot, "etc/default/grub")
	if raw, err := os.ReadFile(grubDefaultPath); err == nil {
		lines := strings.Split(string(raw), "\n")
		patched := false
		for i, ln := range lines {
			trimmed := strings.TrimSpace(ln)
			if strings.HasPrefix(trimmed, "GRUB_CMDLINE_LINUX_DEFAULT=") {
				lines[i] = updateGrubCmdlineTokens(ln, "GRUB_CMDLINE_LINUX_DEFAULT", []string{"selinux=0"}, removeActive)
				patched = true
			} else if strings.HasPrefix(trimmed, "GRUB_CMDLINE_LINUX=") {
				lines[i] = updateGrubCmdlineTokens(ln, "GRUB_CMDLINE_LINUX", nil, removeActive)
			}
		}
		if !patched {
			for i, ln := range lines {
				if strings.HasPrefix(strings.TrimSpace(ln), "GRUB_CMDLINE_LINUX=") {
					lines[i] = updateGrubCmdlineTokens(ln, "GRUB_CMDLINE_LINUX", []string{"selinux=0"}, removeActive)
					patched = true
					break
				}
			}
		}
		_ = os.WriteFile(grubDefaultPath, []byte(strings.Join(lines, "\n")), 0644)
	}
}

func updateGrubCmdlineTokens(line string, key string, prependTokens []string, removeTokens []string) string {
	_, rawVal, ok := strings.Cut(line, "=")
	if !ok {
		return line
	}
	trimmedVal := strings.TrimSpace(rawVal)
	quote := `"`
	if strings.HasPrefix(trimmedVal, `'`) && strings.HasSuffix(trimmedVal, `'`) && len(trimmedVal) >= 2 {
		quote = `'`
		trimmedVal = trimmedVal[1 : len(trimmedVal)-1]
	} else if strings.HasPrefix(trimmedVal, `"`) && strings.HasSuffix(trimmedVal, `"`) && len(trimmedVal) >= 2 {
		trimmedVal = trimmedVal[1 : len(trimmedVal)-1]
	}

	removeSet := make(map[string]bool, len(removeTokens))
	for _, r := range removeTokens {
		removeSet[r] = true
	}

	existing := strings.Fields(trimmedVal)
	var kept []string
	seen := make(map[string]bool)

	for _, add := range prependTokens {
		if add != "" && !seen[add] {
			kept = append(kept, add)
			seen[add] = true
		}
	}
	for _, tok := range existing {
		if removeSet[tok] || seen[tok] {
			continue
		}
		kept = append(kept, tok)
		seen[tok] = true
	}

	return fmt.Sprintf("%s=%s%s%s", key, quote, strings.Join(kept, " "), quote)
}
