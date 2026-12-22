package krill

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"penguins-eggs/src/sys"
)

func installTargetBootloader(prof *TargetProfile, out io.Writer) error {
	root := prof.TargetRoot

	// Ensure /etc/kernel/cmdline (when present) and /etc/grub.d/{10_linux,15_uki} permissions
	// match traditional /boot kernel+initramfs booting before running grub-mkconfig / bootctl.
	alignTargetKernelCmdline(prof)
	normalizeTargetGrubScripts(root)

	// Disable BLS on DNF systems or targets requiring SELinux relabeling so grub2-mkconfig
	// always applies /etc/default/grub parameters (including Kamikaze enforcing=0).
	disableBLS := prof.PkgManagerName == "dnf" || prof.SELinux.NeedsTargetRelabel()
	grubDefaultPath := filepath.Join(root, "etc/default/grub")
	enableGrubOSProber(grubDefaultPath, disableBLS)
	sanitizeTargetGrubCmdline(grubDefaultPath, prof.SwapUUID, hasActiveTargetCrypttab(root))
	if prof.PkgManagerName == "apk" {
		alignAlpineGrubRootFs(grubDefaultPath, prof.RootFsType)
	}

	switch prof.PkgManagerName {
	case "zypper":
		ensureBtrfsRootBootSymlink(prof, out)
	case "pacman":
		ensureBtrfsRootBootSymlink(prof, out)
		ensurePacmanBootVmlinuz(root)
	case "apk":
		ensureBtrfsRootBootSymlink(prof, out)
	}

	// On Alpine with a Btrfs root filesystem (subvolume /@), bind-mounting / onto itself inside chroot
	// lets grub-probe / grub-mkconfig accurately detect the Btrfs layout without failing.
	if prof.PkgManagerName == "apk" && prof.RootFsType == "btrfs" {
		if err := chrootExec(root, out, "mount", "--bind", "/", "/"); err == nil {
			defer func() {
				_ = chrootExec(root, out, "umount", "-l", "/")
			}()
		}
	}

	// Distro-agnostic post-install SELinux handling:
	//  - if the target supports boot-time autorelabel + GRUB, prepare /.autorelabel (plus
	//    /etc/selinux/.autorelabel + autorelabel=1 on openSUSE) and arm the Kamikaze service
	//    (Phase 1: first boot with enforcing=0; Phase 2: krill-selinux-cleanup.service restores
	//    enforcing GRUB and reboots), followed by an offline `setfiles` relabel pass in chroot
	//    when available so `/sbin/init`, `/bin/bash`, `/bin/sh`, and units are labeled before Boot 1;
	//  - if Kamikaze/autorelabel is unavailable but offline `setfiles` + `file_contexts` exist,
	//    perform offline relabeling directly (falling back to disabling SELinux only on error);
	//  - otherwise safely disable SELinux as a fallback to prevent boot hangs on unlabeled_t files.
	armKamikaze := false
	offlineOnlyRelabeled := false
	origGrubTimeout := "5"
	if prof.SELinux.NeedsTargetRelabel() {
		switch {
		case canArmSELinuxKamikaze(prof):
			openSUSERelabel := usesOpenSUSESELinuxAutorelabel(prof)
			fmt.Fprintln(out, "   [SELinux] Preparing autorelabel markers and injecting Kamikaze (Phase 1: enforcing=0)...")
			if err := prepareTargetSELinuxAutorelabelMarkers(prof); err != nil {
				return err
			}
			origGrubTimeout = injectKamikazeGrubDefaultsForTarget(filepath.Join(root, "etc/default/grub"), openSUSERelabel)
			armKamikaze = true
		case canOfflineRelabelSELinux(prof):
			fmt.Fprintln(out, "   [SELinux] Applying offline SELinux contexts in target chroot (setfiles)...")
			if err := relabelTargetSELinuxOffline(prof, out); err != nil {
				fmt.Fprintf(out, "   [SELinux] warning: offline setfiles failed (%v); disabling SELinux as safe fallback...\n", err)
				disableTargetSELinuxFallback(root)
			} else {
				offlineOnlyRelabeled = true
			}
		default:
			fmt.Fprintln(out, "   [SELinux] selinux-autorelabel/setfiles support unavailable: disabling SELinux on target...")
			disableTargetSELinuxFallback(root)
		}
	}

	var bootErr error
	if prof.IsUEFI {
		bootErr = installUEFIBootloader(prof, out)
	} else if RequiresUEFIArch(runtime.GOARCH) {
		bootErr = fmt.Errorf("UEFI boot with an ESP mounted at /boot/efi is required on %s", runtime.GOARCH)
	} else {
		bootErr = installBIOSBootloader(prof, out)
	}
	if bootErr != nil {
		return bootErr
	}

	if armKamikaze {
		fmt.Fprintln(out, "   [SELinux] Enabling post-relabel Kamikaze service (Phase 2: krill-selinux-cleanup.service)...")
		if err := installKamikazeSELinuxService(prof, origGrubTimeout, out); err != nil {
			return fmt.Errorf("installing SELinux Kamikaze service: %w", err)
		}
		if canOfflineRelabelSELinux(prof) {
			fmt.Fprintln(out, "   [SELinux] Pre-labeling target filesystem offline via setfiles...")
			if err := relabelTargetSELinuxOffline(prof, out); err != nil {
				fmt.Fprintf(out, "   [SELinux] warning: offline setfiles pass reported: %v (boot-time autorelabel remains armed)\n", err)
			}
		}
	} else if offlineOnlyRelabeled {
		_ = relabelTargetSELinuxOffline(prof, out, "/boot", "/etc")
	}
	return nil
}

func installUEFIBootloader(prof *TargetProfile, out io.Writer) error {
	root := prof.TargetRoot
	arch := currentEFIArchSpec()

	// Arch / Pacman with systemd-boot (when loader.conf is present or grub-install is not installed)
	useSystemdBoot := prof.PkgManagerName == "pacman" && (pathExists(filepath.Join(root, "boot/loader/loader.conf")) ||
		pathExists(filepath.Join(root, "boot/efi/loader/loader.conf")) ||
		(!hasTargetBin(root, "grub-install") && hasTargetBin(root, "bootctl")))
	if useSystemdBoot {
		return installSystemdBootUEFI(prof, out)
	}

	grubInstall := "grub-install"
	grubMkconfig := "grub-mkconfig"
	grubCfgDest := "/boot/grub/grub.cfg"
	if !hasTargetBin(root, "grub-install") && hasTargetBin(root, "grub2-install") {
		grubInstall = "grub2-install"
	}
	if (!hasTargetBin(root, "grub-mkconfig") && hasTargetBin(root, "grub2-mkconfig")) || grubInstall == "grub2-install" {
		grubMkconfig = "grub2-mkconfig"
		grubCfgDest = "/boot/grub2/grub.cfg"
	}

	espIDDir := filepath.Join(root, "boot/efi/EFI", prof.DistroID)
	espBootDir := filepath.Join(root, "boot/efi/EFI/BOOT")

	// On Fedora/RHEL, grub2-efi packages place pre-signed shim/grub binaries under /boot/efi/EFI
	// on the root filesystem before the FAT ESP is mounted on top: recover them if the ESP is empty.
	if prof.PkgManagerName == "dnf" &&
		!pathExists(filepath.Join(espIDDir, arch.ShimBin)) &&
		!pathExists(filepath.Join(espIDDir, arch.GrubBin)) {
		restoreShadowedDnfEFI(root, out)
	}

	installArgs := []string{
		"--target=" + arch.GrubTarget,
		"--efi-directory=/boot/efi",
		"--bootloader-id=" + prof.DistroID,
		"--recheck",
	}
	if prof.PkgManagerName == "dnf" || prof.PkgManagerName == "zypper" {
		installArgs = append(installArgs, "--force")
	}
	if prof.PkgManagerName == "apk" {
		installArgs = append(installArgs, "--no-nvram")
		if prof.RootFsType == "btrfs" {
			installArgs = append(installArgs, "--modules=btrfs zstd")
		}
	} else {
		// GRUB 2.16+ skips efibootmgr registration if an NVRAM entry with the same label and
		// EFI path already exists, even when disk repartitioning gave /boot/efi a new GPT PARTUUID.
		// Safely remove only orphaned entries for prof.DistroID whose PARTUUID does not match the
		// new ESP and does not belong to any other live partition on the machine.
		pruneStaleUEFIBootEntries(prof, out)
	}

	hasVendorEFI := func() bool {
		return pathExists(filepath.Join(espIDDir, arch.GrubBin)) ||
			pathExists(filepath.Join(espIDDir, arch.ShimBin)) ||
			pathExists(filepath.Join(espIDDir, "grub.efi"))
	}
	hasFallbackEFI := func() bool {
		return pathExists(filepath.Join(espBootDir, arch.BootBin))
	}

	if err := chrootExec(root, out, grubInstall, installArgs...); err != nil {
		// In QEMU (e.g. RISCV_VIRT_CODE.fd / AAVMF / OVMF without writable VARS pflash)
		// or U-Boot UEFI without runtime SetVariable, NVRAM registration can fail before
		// or after writing the EFI binary. Retry with --no-nvram and then --removable --no-nvram.
		if !hasVendorEFI() && prof.PkgManagerName != "apk" {
			noNvramArgs := append(append([]string(nil), installArgs...), "--no-nvram")
			_ = chrootExec(root, out, grubInstall, noNvramArgs...)
		}
		if !hasVendorEFI() && !hasFallbackEFI() {
			remArgs := []string{
				"--target=" + arch.GrubTarget,
				"--efi-directory=/boot/efi",
				"--removable",
				"--no-nvram",
				"--recheck",
			}
			if prof.PkgManagerName == "dnf" || prof.PkgManagerName == "zypper" {
				remArgs = append(remArgs, "--force")
			}
			if prof.PkgManagerName == "apk" && prof.RootFsType == "btrfs" {
				remArgs = append(remArgs, "--modules=btrfs zstd")
			}
			if remErr := chrootExec(root, out, grubInstall, remArgs...); remErr != nil && !hasVendorEFI() && !hasFallbackEFI() {
				return fmt.Errorf("%s UEFI (%s) failed (standard: %v; removable fallback: %w)", grubInstall, arch.GrubTarget, err, remErr)
			}
		}
		if !hasVendorEFI() && !hasFallbackEFI() {
			return fmt.Errorf("%s UEFI (%s) failed without generating %s or %s: %w", grubInstall, arch.GrubTarget, arch.GrubBin, arch.BootBin, err)
		}
	}

	// Always populate the standard removable fallback path /EFI/BOOT/BOOT<ARCH>.EFI
	if err := os.MkdirAll(espBootDir, 0755); err == nil {
		populateFallbackESPBoot(espIDDir, espBootDir, arch)
	}

	// If the signed GRUB EFI binary embeds a vendor prefix different from prof.DistroID
	// (e.g. /EFI/kylin or /EFI/ubuntu on openKylin), mirror the stub grub.cfg there as well
	// so rebooting does not drop into a bare "grub>" prompt.
	mirrorVendorESPGrubCfg(root, espIDDir, prof.DistroID, arch)

	if prof.PkgManagerName == "apt" && hasTargetBin(root, "update-grub") {
		return chrootExec(root, out, "update-grub")
	}
	if err := chrootExec(root, out, grubMkconfig, "-o", grubCfgDest); err != nil {
		return err
	}
	if prof.PkgManagerName == "dnf" {
		// Fedora 34+ / RHEL 9+ keeps the real GRUB config in /boot/grub2/grub.cfg while
		// /boot/efi/EFI/<id>/grub.cfg is a 4-line forwarding stub. Never overwrite the stub
		// with a static grub2-mkconfig output; ensure the stub points to the target UUID.
		ensureDnfESPStubGrubCfg(prof, espIDDir)
		if pathExists(filepath.Join(espIDDir, "grub.cfg")) && pathExists(espBootDir) {
			_ = sys.CopyFileStreaming(filepath.Join(espIDDir, "grub.cfg"), filepath.Join(espBootDir, "grub.cfg"))
		}
		mirrorVendorESPGrubCfg(root, espIDDir, prof.DistroID, arch)
	} else if prof.PkgManagerName == "zypper" {
		_ = os.MkdirAll(espIDDir, 0755)
		_ = chrootExec(root, out, grubMkconfig, "-o", fmt.Sprintf("/boot/efi/EFI/%s/grub.cfg", prof.DistroID))
		if pathExists(filepath.Join(espIDDir, "grub.cfg")) && pathExists(espBootDir) {
			_ = sys.CopyFileStreaming(filepath.Join(espIDDir, "grub.cfg"), filepath.Join(espBootDir, "grub.cfg"))
		}
		mirrorVendorESPGrubCfg(root, espIDDir, prof.DistroID, arch)
	}
	return nil
}

func resolveDnfGrub2UUIDAndPrefix(prof *TargetProfile) (uuid string, prefix string) {
	fstabPath := filepath.Join(prof.TargetRoot, "etc/fstab")
	if raw, err := os.ReadFile(fstabPath); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			trimmed := strings.TrimSpace(ln)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			fields := strings.Fields(trimmed)
			if len(fields) >= 2 && fields[1] == "/boot" && strings.HasPrefix(fields[0], "UUID=") {
				return strings.TrimPrefix(fields[0], "UUID="), "($dev)/grub2"
			}
		}
	}
	if strings.HasPrefix(prof.RootDeviceSpec, "UUID=") {
		rootUUID := strings.TrimPrefix(prof.RootDeviceSpec, "UUID=")
		if prof.RootFsType == "btrfs" {
			return rootUUID, "($dev)/@/boot/grub2"
		}
		return rootUUID, "($dev)/boot/grub2"
	}
	return "", ""
}

func isGrubForwardingStub(content string) bool {
	return strings.Contains(content, "configfile ") && !strings.Contains(content, "menuentry ")
}

func ensureDnfESPStubGrubCfg(prof *TargetProfile, espIDDir string) {
	if prof == nil || espIDDir == "" {
		return
	}
	stubPath := filepath.Join(espIDDir, "grub.cfg")
	uuid, prefix := resolveDnfGrub2UUIDAndPrefix(prof)

	if raw, err := os.ReadFile(stubPath); err == nil {
		content := string(raw)
		if !isGrubForwardingStub(content) {
			return
		}
		if uuid == "" {
			return
		}
		lines := strings.Split(content, "\n")
		changed := false
		for i, ln := range lines {
			trimmed := strings.TrimSpace(ln)
			if strings.HasPrefix(trimmed, "search ") && strings.Contains(trimmed, "--fs-uuid") && strings.Contains(trimmed, "--set=dev") {
				newLine := "search --no-floppy --fs-uuid --set=dev " + uuid
				if lines[i] != newLine {
					lines[i] = newLine
					changed = true
				}
			} else if prefix != "" && strings.HasPrefix(trimmed, "set prefix=") {
				newLine := "set prefix=" + prefix
				if lines[i] != newLine {
					lines[i] = newLine
					changed = true
				}
			}
		}
		if changed {
			_ = os.WriteFile(stubPath, []byte(strings.Join(lines, "\n")), 0644)
		}
		return
	}

	if uuid == "" || prefix == "" {
		return
	}
	_ = os.MkdirAll(espIDDir, 0755)
	stub := fmt.Sprintf("search --no-floppy --fs-uuid --set=dev %s\nset prefix=%s\nexport $prefix\nconfigfile $prefix/grub.cfg\n", uuid, prefix)
	_ = os.WriteFile(stubPath, []byte(stub), 0644)
}

func populateFallbackESPBoot(espIDDir, espBootDir string, arch efiArchSpec) {
	grubSuffix := strings.TrimPrefix(arch.GrubBin, "grub")
	mmBin := "mm" + grubSuffix
	fbBin := "fb" + grubSuffix

	switch {
	case pathExists(filepath.Join(espIDDir, arch.ShimBin)):
		_ = sys.CopyFileStreaming(filepath.Join(espIDDir, arch.ShimBin), filepath.Join(espBootDir, arch.BootBin))
		for _, extra := range []string{arch.GrubBin, mmBin, fbBin} {
			if pathExists(filepath.Join(espIDDir, extra)) {
				_ = sys.CopyFileStreaming(filepath.Join(espIDDir, extra), filepath.Join(espBootDir, extra))
			}
		}
	case pathExists(filepath.Join(espIDDir, "shim.efi")):
		_ = sys.CopyFileStreaming(filepath.Join(espIDDir, "shim.efi"), filepath.Join(espBootDir, arch.BootBin))
		for _, extra := range []string{arch.GrubBin, "grub.efi"} {
			if pathExists(filepath.Join(espIDDir, extra)) {
				_ = sys.CopyFileStreaming(filepath.Join(espIDDir, extra), filepath.Join(espBootDir, arch.GrubBin))
				break
			}
		}
	case pathExists(filepath.Join(espIDDir, arch.GrubBin)):
		_ = sys.CopyFileStreaming(filepath.Join(espIDDir, arch.GrubBin), filepath.Join(espBootDir, arch.BootBin))
	case pathExists(filepath.Join(espIDDir, "grub.efi")):
		_ = sys.CopyFileStreaming(filepath.Join(espIDDir, "grub.efi"), filepath.Join(espBootDir, arch.BootBin))
	}

	if pathExists(filepath.Join(espIDDir, "grub.cfg")) {
		_ = sys.CopyFileStreaming(filepath.Join(espIDDir, "grub.cfg"), filepath.Join(espBootDir, "grub.cfg"))
	}
}

func mirrorVendorESPGrubCfg(targetRoot, espIDDir, distroID string, arch efiArchSpec) {
	stubCfg := filepath.Join(espIDDir, "grub.cfg")
	if !pathExists(stubCfg) {
		stubCfg = filepath.Join(targetRoot, "boot/efi/EFI/BOOT/grub.cfg")
	}
	if !pathExists(stubCfg) {
		return
	}
	for _, cand := range []string{
		filepath.Join(espIDDir, arch.GrubBin),
		filepath.Join(espIDDir, "grub.efi"),
		filepath.Join(targetRoot, "boot/efi/EFI/BOOT", arch.GrubBin),
		filepath.Join(targetRoot, "boot/efi/EFI/BOOT", arch.BootBin),
	} {
		vendor := sys.DetectEmbeddedEFIVendorFile(cand)
		if vendor == "" || strings.EqualFold(vendor, distroID) || strings.EqualFold(vendor, "BOOT") {
			continue
		}
		vendorDir := filepath.Join(targetRoot, "boot/efi/EFI", vendor)
		vendorCfg := filepath.Join(vendorDir, "grub.cfg")
		if err := os.MkdirAll(vendorDir, 0755); err == nil {
			_ = sys.CopyFileStreaming(stubCfg, vendorCfg)
		}
	}
}

// normalizeTargetGrubScripts ensures /etc/grub.d/10_linux is executable (0755) and
// /etc/grub.d/15_uki is non-executable (0644), reversing UKI-only setups (such as archinstall
// with ESP on /boot) that disable 10_linux and leave grub-mkconfig without Linux menuentries.
func normalizeTargetGrubScripts(targetRoot string) {
	if targetRoot == "" {
		return
	}
	linux10 := filepath.Join(targetRoot, "etc/grub.d/10_linux")
	if st, err := os.Stat(linux10); err == nil && !st.IsDir() && st.Mode().Perm() != 0755 {
		_ = os.Chmod(linux10, 0755)
	}
	uki15 := filepath.Join(targetRoot, "etc/grub.d/15_uki")
	if st, err := os.Stat(uki15); err == nil && !st.IsDir() && st.Mode().Perm() != 0644 {
		_ = os.Chmod(uki15, 0644)
	}
}

func installSystemdBootUEFI(prof *TargetProfile, out io.Writer) error {
	root := prof.TargetRoot
	if err := chrootExec(root, out, "bootctl", "install", "--esp-path=/boot/efi"); err != nil {
		// Retry without NVRAM variable writes on firmware lacking runtime SetVariable (QEMU/U-Boot)
		if noVarErr := chrootExec(root, out, "bootctl", "install", "--esp-path=/boot/efi", "--no-variables"); noVarErr != nil {
			return fmt.Errorf("bootctl install failed (standard: %v; --no-variables fallback: %w)", err, noVarErr)
		}
	}

	entriesDir := filepath.Join(root, "boot/efi/loader/entries")
	if err := os.MkdirAll(entriesDir, 0755); err != nil {
		return err
	}

	optionsLine := resolveSystemdBootOptions(prof)

	var ucodeLines strings.Builder
	for _, uc := range []string{"amd-ucode.img", "intel-ucode.img"} {
		src := filepath.Join(root, "boot", uc)
		if pathExists(src) {
			if err := sys.CopyFileStreaming(src, filepath.Join(root, "boot/efi", uc)); err != nil {
				return fmt.Errorf("copy %s to ESP: %w", uc, err)
			}
			ucodeLines.WriteString("initrd  /" + uc + "\n")
		}
	}

	bootEntries, err := os.ReadDir(filepath.Join(root, "boot"))
	if err != nil {
		return fmt.Errorf("read /boot for systemd-boot entries: %w", err)
	}

	var kernelFiles []string
	for _, e := range bootEntries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "vmlinuz-") {
			kernelFiles = append(kernelFiles, e.Name())
		}
	}
	if len(kernelFiles) == 0 {
		return fmt.Errorf("no vmlinuz-* kernel image found in %s/boot", root)
	}
	// Order newest kernel first so defaultEntry selects the latest version
	sort.Slice(kernelFiles, func(i, j int) bool {
		return sys.CompareKernelVersions(kernelFiles[i], kernelFiles[j]) > 0
	})

	defaultEntry := ""
	for _, kf := range kernelFiles {
		suffix := strings.TrimPrefix(kf, "vmlinuz-")
		if err := sys.CopyFileStreaming(filepath.Join(root, "boot", kf), filepath.Join(root, "boot/efi", kf)); err != nil {
			return fmt.Errorf("copy kernel %s to ESP: %w", kf, err)
		}

		initName := ""
		for _, cand := range []string{"initramfs-" + suffix + ".img", "initrd.img-" + suffix, "initrd-" + suffix} {
			if pathExists(filepath.Join(root, "boot", cand)) {
				initName = cand
				break
			}
		}
		initrdLine := ""
		if initName != "" {
			if err := sys.CopyFileStreaming(filepath.Join(root, "boot", initName), filepath.Join(root, "boot/efi", initName)); err != nil {
				return fmt.Errorf("copy initramfs %s to ESP: %w", initName, err)
			}
			initrdLine = "initrd  /" + initName + "\n"
		}

		entryFile := fmt.Sprintf("%s-%s.conf", prof.DistroID, suffix)
		if defaultEntry == "" {
			defaultEntry = entryFile
		}
		entryBody := fmt.Sprintf("title   %s (%s)\nlinux   /%s\n%s%soptions %s\n",
			prof.PrettyName, suffix, kf, ucodeLines.String(), initrdLine, optionsLine)
		if err := os.WriteFile(filepath.Join(entriesDir, entryFile), []byte(entryBody), 0644); err != nil {
			return err
		}
	}

	loaderConf := filepath.Join(root, "boot/efi/loader/loader.conf")
	if defaultEntry != "" {
		if err := upsertSystemdBootLoaderConf(loaderConf, defaultEntry); err != nil {
			return fmt.Errorf("write %s: %w", loaderConf, err)
		}
	}
	return nil
}

func resolveSystemdBootOptions(prof *TargetProfile) string {
	cmdlinePath := filepath.Join(prof.TargetRoot, "etc/kernel/cmdline")
	if raw, err := os.ReadFile(cmdlinePath); err == nil {
		aligned := rewriteTargetKernelCmdline(
			string(raw),
			prof.RootDeviceSpec,
			prof.RootFsType,
			prof.SwapUUID,
			hasActiveTargetCrypttab(prof.TargetRoot),
		)
		var tokens []string
		for _, ln := range strings.Split(aligned, "\n") {
			trimmed := strings.TrimSpace(ln)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			tokens = append(tokens, strings.Fields(trimmed)...)
		}
		if len(tokens) > 0 {
			return strings.Join(tokens, " ")
		}
	}

	rootFlags := ""
	if prof.RootFsType == "btrfs" {
		rootFlags = " rootflags=subvol=@"
	}
	if prof.SwapUUID != "" {
		rootFlags += " resume=UUID=" + prof.SwapUUID
	}
	return fmt.Sprintf("root=%s rw%s", prof.RootDeviceSpec, rootFlags)
}

func upsertSystemdBootLoaderConf(loaderConfPath, defaultEntry string) error {
	if err := os.MkdirAll(filepath.Dir(loaderConfPath), 0755); err != nil {
		return err
	}
	raw, err := os.ReadFile(loaderConfPath)
	if err != nil {
		body := fmt.Sprintf("default %s\ntimeout 5\nconsole-mode max\neditor yes\n", defaultEntry)
		return os.WriteFile(loaderConfPath, []byte(body), 0644)
	}

	lines := strings.Split(string(raw), "\n")
	replacedDefault := false
	hasTimeout := false
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "#") || trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "default":
			lines[i] = "default " + defaultEntry
			replacedDefault = true
		case "timeout":
			hasTimeout = true
		}
	}

	// Trim trailing empty line before appending missing directives
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if !replacedDefault {
		lines = append([]string{"default " + defaultEntry}, lines...)
	}
	if !hasTimeout {
		lines = append(lines, "timeout 5")
	}
	return os.WriteFile(loaderConfPath, []byte(strings.Join(lines, "\n")+"\n"), 0644)
}

func installBIOSBootloader(prof *TargetProfile, out io.Writer) error {
	root := prof.TargetRoot
	disk := prof.TargetDisk
	if disk == "" {
		return fmt.Errorf("unable to determine target physical disk for BIOS grub-install")
	}

	grubInstall := "grub-install"
	grubMkconfig := "grub-mkconfig"
	grubCfgDest := "/boot/grub/grub.cfg"
	if !hasTargetBin(root, "grub-install") && hasTargetBin(root, "grub2-install") {
		grubInstall = "grub2-install"
	}
	if (!hasTargetBin(root, "grub-mkconfig") && hasTargetBin(root, "grub2-mkconfig")) || grubInstall == "grub2-install" {
		grubMkconfig = "grub2-mkconfig"
		grubCfgDest = "/boot/grub2/grub.cfg"
	}

	if err := chrootExec(root, out, grubInstall, "--target=i386-pc", "--recheck", disk); err != nil {
		return err
	}
	if prof.PkgManagerName == "apt" && hasTargetBin(root, "update-grub") {
		return chrootExec(root, out, "update-grub")
	}
	return chrootExec(root, out, grubMkconfig, "-o", grubCfgDest)
}

func restoreShadowedDnfEFI(targetRoot string, out io.Writer) {
	espMount := filepath.Join(targetRoot, "boot/efi")
	espDev := sys.MountedDeviceAt(espMount)
	if espDev == "" {
		return
	}

	backupDir, err := os.MkdirTemp("", "eggs-efi-shadow-")
	if err != nil {
		return
	}
	defer os.RemoveAll(backupDir)

	if err := hostRun(out, "umount", espMount); err != nil {
		return
	}
	shadowEFI := filepath.Join(espMount, "EFI")
	hasShadow := pathExists(shadowEFI)
	if hasShadow {
		_ = copyDirFlatOrRecursive(shadowEFI, backupDir)
	}
	if err := hostRun(out, "mount", "-t", "vfat", espDev, espMount); err == nil && hasShadow {
		_ = os.MkdirAll(shadowEFI, 0755)
		_ = copyDirFlatOrRecursive(backupDir, shadowEFI)
	}
}

func ensureBtrfsRootBootSymlink(prof *TargetProfile, out io.Writer) {
	if prof.RootFsType != "btrfs" || prof.RootDeviceSpec == "" {
		return
	}
	rootDev := resolveBlockSpec(prof.RootDeviceSpec)
	if rootDev == "" {
		return
	}
	tmpMnt, err := os.MkdirTemp("", "eggs-btrfs-raw-")
	if err != nil {
		return
	}
	defer os.RemoveAll(tmpMnt)

	if err := hostRun(out, "mount", "-o", "subvolid=5", rootDev, tmpMnt); err == nil {
		_ = os.Symlink("@/boot", filepath.Join(tmpMnt, "boot"))
		_ = hostRun(out, "umount", tmpMnt)
	} else if err := hostRun(out, "mount", rootDev, tmpMnt); err == nil {
		_ = os.Symlink("@/boot", filepath.Join(tmpMnt, "boot"))
		_ = hostRun(out, "umount", tmpMnt)
	}
}

func ensurePacmanBootVmlinuz(targetRoot string) {
	bootDir := filepath.Join(targetRoot, "boot")
	kernels, err := resolvePacmanKernels(targetRoot)
	if err != nil {
		return
	}
	for _, kt := range kernels {
		dest := filepath.Join(bootDir, "vmlinuz-"+kt.Suffix)
		if pathExists(dest) {
			continue
		}
		for _, candRel := range []string{
			filepath.Join("usr/lib/modules", kt.Kver, "vmlinuz"),
			filepath.Join("lib/modules", kt.Kver, "vmlinuz"),
		} {
			cand := filepath.Join(targetRoot, candRel)
			if pathExists(cand) {
				_ = os.MkdirAll(bootDir, 0755)
				_ = sys.CopyFileStreaming(cand, dest)
				break
			}
		}
	}
}

// sanitizeTargetGrubCmdline removes or updates stale UUIDs inherited from the source host
// in /etc/default/grub (e.g. resume=UUID=..., rd.luks.uuid=..., cryptdevice=...), which on
// dracut/systemd systems would block the newly installed system waiting for nonexistent partitions.
func sanitizeTargetGrubCmdline(grubDefaultPath string, swapUUID string, hasActiveCrypt bool) {
	raw, err := os.ReadFile(grubDefaultPath)
	if err != nil {
		return
	}
	lines := strings.Split(string(raw), "\n")
	changed := false
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		var key string
		switch {
		case strings.HasPrefix(trimmed, "GRUB_CMDLINE_LINUX_DEFAULT="):
			key = "GRUB_CMDLINE_LINUX_DEFAULT"
		case strings.HasPrefix(trimmed, "GRUB_CMDLINE_LINUX="):
			key = "GRUB_CMDLINE_LINUX"
		default:
			continue
		}
		updated := rewriteStaleGrubLine(ln, key, swapUUID, hasActiveCrypt)
		if updated != ln {
			lines[i] = updated
			changed = true
		}
	}
	if changed {
		_ = os.WriteFile(grubDefaultPath, []byte(strings.Join(lines, "\n")), 0644)
	}
}

func rewriteStaleGrubLine(line, key, swapUUID string, hasActiveCrypt bool) string {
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

	tokens := strings.Fields(trimmedVal)
	var out []string
	for _, tok := range tokens {
		switch {
		case strings.HasPrefix(tok, "resume="):
			if swapUUID != "" {
				out = append(out, "resume=UUID="+swapUUID)
			}
		case strings.HasPrefix(tok, "resumeflags="):
			if swapUUID != "" {
				out = append(out, tok)
			}
		case !hasActiveCrypt && (strings.HasPrefix(tok, "rd.luks.") ||
			strings.HasPrefix(tok, "cryptdevice=") ||
			strings.HasPrefix(tok, "cryptkey=")):
			continue
		default:
			out = append(out, tok)
		}
	}
	return fmt.Sprintf("%s=%s%s%s", key, quote, strings.Join(out, " "), quote)
}

// alignAlpineGrubRootFs aligns the rootfstype= and modules= parameters in /etc/default/grub
// on Alpine Linux (which upstream hardcodes to ext4) with the actual root filesystem chosen in Krill.
func alignAlpineGrubRootFs(grubDefaultPath, rootFsType string) {
	fsType := strings.ToLower(strings.TrimSpace(rootFsType))
	if fsType == "" {
		fsType = "ext4"
	}
	raw, err := os.ReadFile(grubDefaultPath)
	if err != nil {
		return
	}

	knownFs := map[string]bool{
		"ext4": true, "ext3": true, "ext2": true,
		"btrfs": true, "xfs": true, "f2fs": true, "zfs": true,
	}

	lines := strings.Split(string(raw), "\n")
	changed := false
	foundDefault := false

	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if !strings.HasPrefix(trimmed, "GRUB_CMDLINE_LINUX_DEFAULT=") {
			continue
		}
		foundDefault = true
		_, rawVal, ok := strings.Cut(ln, "=")
		if !ok {
			continue
		}
		trimmedVal := strings.TrimSpace(rawVal)
		quote := `"`
		if strings.HasPrefix(trimmedVal, `'`) && strings.HasSuffix(trimmedVal, `'`) && len(trimmedVal) >= 2 {
			quote = `'`
			trimmedVal = trimmedVal[1 : len(trimmedVal)-1]
		} else if strings.HasPrefix(trimmedVal, `"`) && strings.HasSuffix(trimmedVal, `"`) && len(trimmedVal) >= 2 {
			trimmedVal = trimmedVal[1 : len(trimmedVal)-1]
		}

		tokens := strings.Fields(trimmedVal)
		hasRootFsType := false
		hasModules := false
		for j, tok := range tokens {
			switch {
			case strings.HasPrefix(tok, "rootfstype="):
				tokens[j] = "rootfstype=" + fsType
				hasRootFsType = true
			case strings.HasPrefix(tok, "modules="):
				hasModules = true
				modsRaw := strings.TrimPrefix(tok, "modules=")
				var mods []string
				hasTargetMod := false
				replacedFsMod := false
				for _, m := range strings.Split(modsRaw, ",") {
					m = strings.TrimSpace(m)
					if m == "" {
						continue
					}
					if m == fsType {
						hasTargetMod = true
						mods = append(mods, m)
					} else if knownFs[m] && !replacedFsMod {
						mods = append(mods, fsType)
						hasTargetMod = true
						replacedFsMod = true
					} else {
						mods = append(mods, m)
					}
				}
				if !hasTargetMod {
					mods = append(mods, fsType)
				}
				tokens[j] = "modules=" + strings.Join(mods, ",")
			}
		}
		if !hasRootFsType {
			tokens = append(tokens, "rootfstype="+fsType)
		}
		if !hasModules {
			tokens = append(tokens, "modules=sd-mod,usb-storage,"+fsType)
		}

		updated := fmt.Sprintf("GRUB_CMDLINE_LINUX_DEFAULT=%s%s%s", quote, strings.Join(tokens, " "), quote)
		if updated != ln {
			lines[i] = updated
			changed = true
		}
	}

	if !foundDefault {
		lines = append(lines, fmt.Sprintf(`GRUB_CMDLINE_LINUX_DEFAULT="modules=sd-mod,usb-storage,%s rootfstype=%s quiet"`, fsType, fsType))
		changed = true
	}

	if changed {
		_ = os.WriteFile(grubDefaultPath, []byte(strings.Join(lines, "\n")), 0644)
	}
}

func enableGrubOSProber(grubDefaultPath string, disableBLS bool) {
	raw, err := os.ReadFile(grubDefaultPath)
	if err != nil {
		return
	}
	lines := strings.Split(string(raw), "\n")
	hasProber, hasRecordfail, hasBLS := false, false, false

	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(trimmed, "GRUB_DISABLE_OS_PROBER="):
			lines[i] = "GRUB_DISABLE_OS_PROBER=false"
			hasProber = true
		case strings.HasPrefix(trimmed, "GRUB_RECORDFAIL_TIMEOUT="):
			lines[i] = "GRUB_RECORDFAIL_TIMEOUT=0"
			hasRecordfail = true
		case disableBLS && strings.HasPrefix(trimmed, "GRUB_ENABLE_BLSCFG="):
			lines[i] = "GRUB_ENABLE_BLSCFG=false"
			hasBLS = true
		}
	}
	if !hasProber {
		lines = append(lines, "GRUB_DISABLE_OS_PROBER=false")
	}
	if !hasRecordfail {
		lines = append(lines, "GRUB_RECORDFAIL_TIMEOUT=0")
	}
	if disableBLS && !hasBLS {
		lines = append(lines, "GRUB_ENABLE_BLSCFG=false")
	}
	_ = os.WriteFile(grubDefaultPath, []byte(strings.Join(lines, "\n")), 0644)
}
