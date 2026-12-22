package krill

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"

	"penguins-eggs/src/detect"
	"penguins-eggs/src/sys"
)

// FinalizeOptions configures Go-native (Detect-first) finalization of a freshly
// extracted system on disk, invoked either directly by Krill or by Calamares (`eggs sysinstall --finalize`).
type FinalizeOptions struct {
	TargetRoot      string    // Mount point of the installed system (auto-detected when empty or "@@ROOT@@")
	TargetDevice    string    // Optional physical disk (e.g. /dev/vda or $KRILL_TARGET_DEVICE)
	DistroID        string    // Optional bootloader ID (read from <TargetRoot>/etc/os-release when empty)
	InitramfsDriver string    // Optional explicit initramfs driver (e.g. "dracut")
	DryRun          bool      // Only run target resolution and Detect-first inspection without modifying chroot
	Output          io.Writer // Log destination (default: os.Stdout)
}

var chrootExec = chrootRun

// TargetProfile describes the profile detected (Detect-first) on the installed filesystem.
type TargetProfile struct {
	TargetRoot          string
	TargetDisk          string
	DistroID            string
	PrettyName          string
	PkgManagerName      string
	InitramfsDriverName string
	SELinux             detect.SELinuxStatus
	IsUEFI              bool
	RootDeviceSpec      string
	RootFsType          string
	SwapUUID            string
}

type efiArchSpec struct {
	GrubTarget string
	GrubBin    string
	BootBin    string
	ShimBin    string
}

func isUnsafeResolvedTargetRoot(clean string) bool {
	switch clean {
	case "/", "/bin", "/boot", "/dev", "/etc", "/home", "/lib", "/lib64", "/proc", "/root", "/run", "/sbin", "/sys", "/tmp", "/usr", "/var":
		return true
	}
	return false
}

// ResolveTargetRoot locates the mount point of the installed system:
//  1. explicit path (ignoring empty or the Calamares placeholder "@@ROOT@@");
//  2. $ROOT environment variable set by Calamares;
//  3. scanning /proc/mounts for /tmp/calamares-root-*/proc virtual mounts;
//  4. existing /tmp/calamares-root-* directory on disk.
func ResolveTargetRoot(explicit string) (string, error) {
	cand := strings.TrimSpace(explicit)
	if cand == "@@ROOT@@" {
		cand = ""
	}
	if cand == "" {
		cand = strings.TrimSpace(os.Getenv("ROOT"))
		if cand == "@@ROOT@@" {
			cand = ""
		}
	}
	if cand == "" {
		if raw, err := os.ReadFile("/proc/mounts"); err == nil {
			for _, ln := range strings.Split(string(raw), "\n") {
				fields := strings.Fields(ln)
				if len(fields) >= 3 && fields[2] == "proc" {
					mp := unescapeOctalProcPath(fields[1])
					if strings.HasPrefix(mp, "/tmp/calamares-root-") && strings.HasSuffix(mp, "/proc") {
						cand = strings.TrimSuffix(mp, "/proc")
						break
					}
				}
			}
		}
	}
	if cand == "" {
		matches, _ := filepath.Glob("/tmp/calamares-root-*")
		sort.Strings(matches)
		for _, m := range matches {
			resolved, err := filepath.EvalSymlinks(m)
			if err != nil {
				continue
			}
			realClean := filepath.Clean(resolved)
			if isUnsafeResolvedTargetRoot(realClean) {
				continue
			}
			if st, err := os.Stat(realClean); err == nil && st.IsDir() {
				cand = realClean
				break
			}
		}
	}

	if cand == "" {
		return "", fmt.Errorf("target root not found (specify --target-root or set ROOT)")
	}
	clean := filepath.Clean(cand)
	if clean == "/" {
		return "", fmt.Errorf("refusing --finalize on '/' to protect the host system")
	}
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", fmt.Errorf("invalid or nonexistent target root: %s", clean)
	}
	realClean := filepath.Clean(resolved)
	if isUnsafeResolvedTargetRoot(realClean) {
		return "", fmt.Errorf("refusing --finalize on %q (resolved from %q) to protect the host system", realClean, clean)
	}
	st, err := os.Stat(realClean)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("invalid or nonexistent target root: %s", realClean)
	}
	return realClean, nil
}

// DetectInstalledTarget inspects the freshly extracted target filesystem applying
// the Detect-first approach across the PackageManager and InitramfsDriver axes.
func DetectInstalledTarget(targetRoot string, explicitDevice string, explicitDistroID string) (*TargetProfile, error) {
	return detectInstalledTarget(targetRoot, explicitDevice, explicitDistroID, "")
}

func detectInstalledTarget(targetRoot string, explicitDevice string, explicitDistroID string, explicitInitramfs string) (*TargetProfile, error) {
	cleanRoot, err := ResolveTargetRoot(targetRoot)
	if err != nil {
		return nil, err
	}

	var pkgName, initName string
	if pm, pmErr := detect.DetectPackageManager(cleanRoot, detect.DefaultPackageManagers()); pmErr == nil {
		pkgName = pm.Name()
	}

	prefersInitramfsTools := (pkgName == "apt" || detect.IsDebianFamily(cleanRoot)) &&
		(hasTargetInitramfsToolsBin(cleanRoot) || detect.HasInitramfsTools(cleanRoot))

	initName = strings.ToLower(strings.TrimSpace(explicitInitramfs))
	if prefersInitramfsTools && initName == "dracut" {
		initName = ""
	}
	if initName == "" {
		// Before CleanLiveArtifacts removes live.conf, read any initramfs driver saved by `eggs produce`
		if liveMeta := ReadLiveMetadata(cleanRoot, ""); liveMeta.InitramfsDriver != "" {
			cand := strings.ToLower(strings.TrimSpace(liveMeta.InitramfsDriver))
			if !(prefersInitramfsTools && cand == "dracut") {
				initName = cand
			}
		}
	}
	if initName == "" && !prefersInitramfsTools && detect.IsDracutSystem(cleanRoot) {
		initName = "dracut"
	}
	if initName == "" {
		if idrv, iErr := detect.DetectInitramfsDriver(cleanRoot, detect.DefaultInitramfsDrivers()); iErr == nil {
			if !(prefersInitramfsTools && idrv.Name() == "dracut") {
				initName = idrv.Name()
			}
		}
	}

	// Fallback based on binaries actually present in the target if live hooks were already removed
	if initName == "" {
		switch {
		case prefersInitramfsTools || hasTargetInitramfsToolsBin(cleanRoot):
			initName = "initramfs-tools"
		case hasTargetBin(cleanRoot, "mkinitfs") && !detect.IsDracutSystem(cleanRoot):
			initName = "alpine"
		case detect.IsDracutSystem(cleanRoot) || (hasTargetBin(cleanRoot, "dracut") && !hasTargetBin(cleanRoot, "mkinitcpio")):
			initName = "dracut"
		case hasTargetBin(cleanRoot, "mkinitcpio"):
			initName = "archiso"
		case hasTargetBin(cleanRoot, "dracut"):
			initName = "dracut"
		}
	}

	osRel := sys.ReadOSRelease(cleanRoot)
	distroID := sanitizeBootloaderID(explicitDistroID)
	if explicitDistroID == "" {
		distroID = sanitizeBootloaderID(osRel.ID)
	}
	if distroID == "" || distroID == "boot" {
		distroID = "linux"
	}

	pretty := osRel.DisplayName("Linux")

	rootSpec, rootFs, swapUUID := parseTargetFstab(filepath.Join(cleanRoot, "etc/fstab"))
	uefi := IsUEFI() && isMountedPoint(filepath.Join(cleanRoot, "boot/efi"))
	targetDisk := detectInstalledTargetDisk(cleanRoot, explicitDevice, rootSpec)
	selinux := detect.DetectSELinux(cleanRoot)

	return &TargetProfile{
		TargetRoot:          cleanRoot,
		TargetDisk:          targetDisk,
		DistroID:            distroID,
		PrettyName:          pretty,
		PkgManagerName:      pkgName,
		InitramfsDriverName: initName,
		SELinux:             selinux,
		IsUEFI:              uefi,
		RootDeviceSpec:      rootSpec,
		RootFsType:          rootFs,
		SwapUUID:            swapUUID,
	}, nil
}

// FinalizeInstalledSystem executes in pure Go (Detect-first, with no external bash scripts)
// the 4 final steps shared by Krill and Calamares:
//  1. clean live artifacts and restore any OEM diversions;
//  2. generate SSH host keys and enable networking services;
//  3. regenerate the native initramfs for the distro detected on the target;
//  4. install and configure the bootloader (GRUB UEFI/BIOS or systemd-boot).
func FinalizeInstalledSystem(opts FinalizeOptions) error {
	out := opts.Output
	if out == nil {
		out = os.Stdout
	}

	prof, err := detectInstalledTarget(opts.TargetRoot, opts.TargetDevice, opts.DistroID, opts.InitramfsDriver)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "==> [penguins-eggs] Detect-first finalization in %s (arch=%s, distro=%s, pkg=%s, initramfs=%s, selinux=%s, uefi=%v, disk=%s)\n",
		prof.TargetRoot, SystemArchLabel(), prof.DistroID, orUnknown(prof.PkgManagerName), orUnknown(prof.InitramfsDriverName), prof.SELinux.Summary(), prof.IsUEFI, orUnknown(prof.TargetDisk))

	if opts.DryRun {
		fmt.Fprintln(out, "[dry-run] Target profile detected successfully. No changes made inside chroot.")
		return nil
	}

	if err := ensureTargetVirtualMounts(prof.TargetRoot, out); err != nil {
		return fmt.Errorf("preparing chroot virtual mounts: %w", err)
	}

	fmt.Fprintln(out, "-> [1/4] Cleaning live session artifacts...")
	if err := CleanLiveArtifacts(prof.TargetRoot, out); err != nil {
		return fmt.Errorf("cleaning live artifacts: %w", err)
	}

	fmt.Fprintln(out, "-> [2/4] Generating SSH host keys and enabling networking...")
	configureTargetSSHAndNetwork(prof.TargetRoot, out)

	fmt.Fprintln(out, "-> [3/4] Regenerating installed system initramfs...")
	if err := regenerateTargetInitramfs(prof, out); err != nil {
		return fmt.Errorf("regenerating initramfs: %w", err)
	}

	fmt.Fprintln(out, "-> [4/4] Installing and configuring bootloader...")
	if err := installTargetBootloader(prof, out); err != nil {
		return fmt.Errorf("installing bootloader: %w", err)
	}

	fmt.Fprintln(out, "==> [penguins-eggs] Finalization completed successfully.")
	return nil
}

// CleanLiveArtifacts removes all temporary live-session files from the installed filesystem.
func CleanLiveArtifacts(targetRoot string, out io.Writer) error {
	tpath := func(rel string) string { return filepath.Join(targetRoot, rel) }

	removeFiles := []string{
		"etc/penguins-eggs.d/live.conf",
		"etc/penguins-eggs.d/sibling.yaml",
		"etc/sudoers.d/99-live",
		"etc/sudoers.d/00-live",
		"etc/doas.d/99-live.conf",
		"usr/local/sbin/eggs-autologin",
		"etc/mkinitfs/eggs-live.conf",
		"etc/mkinitfs/features.d/oalive.modules",
		"etc/systemd/system/getty@tty1.service.d/autologin.conf",
		"etc/lightdm/lightdm.conf.d/99-eggs-autologin.conf",
		"etc/sddm.conf.d/99-eggs-autologin.conf",
		"usr/local/bin/trust-desktop",
		"etc/xdg/autostart/trust-installer.desktop",
		"usr/share/applications/install-system.desktop",
		"etc/grub.d/42_openkylin_multiboot",
		"etc/initramfs-tools/scripts/live-premount/boot-encrypted-root.sh",
		"etc/initramfs-tools/hooks/eggs-bell-luks",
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

func configureTargetSSHAndNetwork(targetRoot string, out io.Writer) {
	if hasTargetBin(targetRoot, "ssh-keygen") {
		_ = chrootRun(targetRoot, out, "ssh-keygen", "-A")
	}
	if !hasTargetBin(targetRoot, "systemctl") {
		return
	}
	if hasAnyTargetFile(targetRoot,
		"usr/lib/systemd/system/NetworkManager.service",
		"lib/systemd/system/NetworkManager.service",
		"etc/systemd/system/NetworkManager.service",
	) {
		_ = chrootRun(targetRoot, out, "systemctl", "enable", "NetworkManager.service")
		_ = chrootRun(targetRoot, out, "systemctl", "disable", "NetworkManager-wait-online.service")
	}
	if hasAnyTargetFile(targetRoot,
		"usr/lib/systemd/system/systemd-resolved.service",
		"lib/systemd/system/systemd-resolved.service",
	) {
		_ = chrootRun(targetRoot, out, "systemctl", "enable", "systemd-resolved.service")
	}
	_ = chrootRun(targetRoot, out, "systemctl", "disable", "systemd-networkd-wait-online.service")
}

func regenerateTargetInitramfs(prof *TargetProfile, out io.Writer) error {
	root := prof.TargetRoot

	// Align /etc/kernel/cmdline (when present) with the newly formatted root UUID/filesystem
	// before any initramfs or UKI generator runs, preventing stale source-host PARTUUIDs.
	alignTargetKernelCmdline(prof)

	// Refresh modules.dep for every installed kernel before invoking the initramfs generator,
	// avoiding false libkmod errors on missing or updated modules compared to the source host.
	modKvers := listTargetKernelModules(root)
	runTargetDepmod(root, modKvers, out)

	// On Debian/Ubuntu/Devuan families, if update-initramfs (initramfs-tools) is installed in the target,
	// it always takes precedence over dracut (which remains a fallback only when initramfs-tools is absent).
	debianHasInitramfsTools := (prof.PkgManagerName == "apt" || detect.IsDebianFamily(root)) && hasTargetInitramfsToolsBin(root)
	if debianHasInitramfsTools {
		return regenerateDebianInitramfsTools(prof, modKvers, out)
	}

	usesDracut := prof.InitramfsDriverName == "dracut" ||
		detect.IsDracutSystem(root) ||
		(hasTargetBin(root, "dracut") && !hasTargetBin(root, "mkinitcpio") && !hasTargetInitramfsToolsBin(root))

	if usesDracut {
		if !hasTargetBin(root, "dracut") {
			return fmt.Errorf("system configured for dracut, but 'dracut' executable not found in %s", root)
		}
		if prof.PkgManagerName == "pacman" {
			ensureTargetMachineID(root, out)
			return regeneratePacmanDracut(prof, out)
		}
		return regenerateStandardDracut(prof, out)
	}

	switch prof.PkgManagerName {
	case "apt":
		if hasTargetInitramfsToolsBin(root) {
			return regenerateDebianInitramfsTools(prof, modKvers, out)
		}

	case "dnf":
		return regenerateStandardDracut(prof, out)

	case "zypper":
		return regenerateStandardDracut(prof, out)

	case "pacman":
		prepareTargetMkinitcpio(prof)
		return chrootExec(root, out, "mkinitcpio", "-P")

	case "apk":
		return regenerateAlpineMkinitfs(prof, modKvers, out)
	}

	// Fallback driven purely by binaries detected in the target
	switch {
	case hasTargetInitramfsToolsBin(root):
		return regenerateDebianInitramfsTools(prof, modKvers, out)
	case hasTargetBin(root, "mkinitfs") && !detect.IsDracutSystem(root):
		return regenerateAlpineMkinitfs(prof, modKvers, out)
	case hasTargetBin(root, "dracut"):
		return regenerateStandardDracut(prof, out)
	case hasTargetBin(root, "mkinitcpio"):
		prepareTargetMkinitcpio(prof)
		return chrootExec(root, out, "mkinitcpio", "-P")
	default:
		return fmt.Errorf("no supported initramfs generator detected in %s", root)
	}
}

func hasTargetInitramfsToolsBin(targetRoot string) bool {
	return hasTargetBin(targetRoot, "update-initramfs") ||
		hasTargetBin(targetRoot, "mkinitramfs") ||
		pathExists(filepath.Join(targetRoot, "usr/sbin/update-initramfs.orig.initramfs-tools"))
}

func runTargetDepmod(targetRoot string, kvers []string, out io.Writer) {
	if !hasTargetBin(targetRoot, "depmod") {
		return
	}
	for _, kver := range kvers {
		if err := chrootExec(targetRoot, out, "depmod", "-a", kver); err != nil {
			fmt.Fprintf(out, "   [initramfs] warning: depmod -a %s: %v\n", kver, err)
		}
	}
}

func regenerateDebianInitramfsTools(prof *TargetProfile, kvers []string, out io.Writer) error {
	root := prof.TargetRoot
	confDir := filepath.Join(root, "etc/initramfs-tools/conf.d")
	if err := os.MkdirAll(confDir, 0755); err == nil {
		resumeVal := "RESUME=none\n"
		if prof.SwapUUID != "" {
			resumeVal = "RESUME=UUID=" + prof.SwapUUID + "\n"
		}
		_ = os.WriteFile(filepath.Join(confDir, "resume"), []byte(resumeVal), 0644)
	}
	initConf := filepath.Join(root, "etc/initramfs-tools/initramfs.conf")
	if raw, err := os.ReadFile(initConf); err == nil {
		var updated []string
		for _, ln := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(strings.TrimSpace(ln), "RESUME=") {
				updated = append(updated, "RESUME=none")
			} else {
				updated = append(updated, ln)
			}
		}
		_ = os.WriteFile(initConf, []byte(strings.Join(updated, "\n")), 0644)
	}

	_ = os.MkdirAll(filepath.Join(root, "boot"), 0755)

	var updateBin string
	switch {
	case pathExists(filepath.Join(root, "usr/sbin/update-initramfs.orig.initramfs-tools")):
		updateBin = "/usr/sbin/update-initramfs.orig.initramfs-tools"
	case hasTargetBin(root, "update-initramfs"):
		updateBin = "update-initramfs"
	}

	if updateBin != "" {
		if updateBin == "update-initramfs" {
			marker := filepath.Join(root, ".live-build")
			_ = os.WriteFile(marker, []byte{}, 0644)
			defer os.Remove(marker)
		}
		if len(kvers) == 0 || allBootInitrdsExist(root, kvers) {
			return chrootExec(root, out, updateBin, "-u", "-k", "all")
		}
		for _, kver := range kvers {
			modeFlag := "-c"
			if pathOrLinkExists(filepath.Join(root, "boot", "initrd.img-"+kver)) {
				modeFlag = "-u"
			}
			if err := chrootExec(root, out, updateBin, modeFlag, "-k", kver); err != nil {
				return err
			}
		}
		return nil
	}

	if hasTargetBin(root, "mkinitramfs") {
		for _, kver := range kvers {
			if err := chrootExec(root, out, "mkinitramfs", "-o", "/boot/initrd.img-"+kver, kver); err != nil {
				return err
			}
		}
		return nil
	}

	return fmt.Errorf("no initramfs-tools binary found in %s", root)
}

func allBootInitrdsExist(targetRoot string, kvers []string) bool {
	for _, kver := range kvers {
		if !pathOrLinkExists(filepath.Join(targetRoot, "boot", "initrd.img-"+kver)) {
			return false
		}
	}
	return true
}

func pathOrLinkExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func isTargetEFIBLSLayout(targetRoot string) bool {
	st, err := os.Stat(filepath.Join(targetRoot, "boot/efi/loader/entries"))
	return err == nil && st.IsDir()
}

func listTargetKernelVersions(targetRoot string) []string {
	if kvers := listTargetKernelModules(targetRoot); len(kvers) > 0 {
		return kvers
	}
	entries, err := os.ReadDir(filepath.Join(targetRoot, "boot"))
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var vers []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "vmlinuz-") || strings.HasPrefix(name, "vmlinuz-0-rescue-") || strings.HasSuffix(name, ".old") {
			continue
		}
		kver := strings.TrimPrefix(name, "vmlinuz-")
		if kver != "" && !seen[kver] {
			seen[kver] = true
			vers = append(vers, kver)
		}
	}
	sort.Strings(vers)
	return vers
}

func resolveDracutBootImagePath(prof *TargetProfile, kver string) string {
	root := prof.TargetRoot
	bootDir := filepath.Join(root, "boot")

	// 1. Check initrd/initramfs files already present in /boot for this kernel
	//    (in /etc/grub.d/10_linux lookup order).
	for _, cand := range []string{
		"initrd.img-" + kver,
		"initramfs-" + kver + ".img",
		"initrd-" + kver + ".img",
		"initrd-" + kver,
	} {
		if pathOrLinkExists(filepath.Join(bootDir, cand)) {
			return "/boot/" + cand
		}
	}

	// 2. Check the naming convention used by any other kernels present in /boot.
	if entries, err := os.ReadDir(bootDir); err == nil {
		hasInitrdImg, hasInitramfsImg, hasInitrdPlain := false, false, false
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if strings.HasSuffix(name, ".old") || strings.HasSuffix(name, ".bak") || name == "eggs-initrd.img" {
				continue
			}
			switch {
			case strings.HasPrefix(name, "initrd.img-"):
				hasInitrdImg = true
			case strings.HasPrefix(name, "initramfs-") && strings.HasSuffix(name, ".img") && !strings.HasPrefix(name, "initramfs-0-rescue-"):
				hasInitramfsImg = true
			case strings.HasPrefix(name, "initrd-") && !strings.HasSuffix(name, ".img") && !strings.HasSuffix(name, ".gz"):
				hasInitrdPlain = true
			}
		}
		switch {
		case hasInitrdImg:
			return "/boot/initrd.img-" + kver
		case hasInitramfsImg:
			return "/boot/initramfs-" + kver + ".img"
		case hasInitrdPlain:
			return "/boot/initrd-" + kver
		}
	}

	// 3. Check any pre-existing GRUB configuration (/boot/grub/grub.cfg or /boot/grub2/grub.cfg).
	for _, grubCfgRel := range []string{"boot/grub/grub.cfg", "boot/grub2/grub.cfg"} {
		raw, err := os.ReadFile(filepath.Join(root, grubCfgRel))
		if err != nil {
			continue
		}
		cfg := string(raw)
		switch {
		case strings.Contains(cfg, "initrd.img-"):
			return "/boot/initrd.img-" + kver
		case strings.Contains(cfg, "initramfs-"):
			return "/boot/initramfs-" + kver + ".img"
		case strings.Contains(cfg, "/initrd-") || strings.Contains(cfg, " initrd-") || strings.Contains(cfg, "\tinitrd-"):
			return "/boot/initrd-" + kver
		}
	}

	// 4. Canonical default by distro family:
	//    - Debian/Ubuntu/Devuan (apt): /boot/initrd.img-<kver>
	//    - Fedora/RHEL/openSUSE and others: /boot/initramfs-<kver>.img
	if prof.PkgManagerName == "apt" || detect.IsDebianFamily(root) {
		return "/boot/initrd.img-" + kver
	}
	return "/boot/initramfs-" + kver + ".img"
}

func regenerateStandardDracut(prof *TargetProfile, out io.Writer) error {
	root := prof.TargetRoot
	machineID := ensureTargetMachineID(root, out)
	kvers := listTargetKernelVersions(root)

	// When the live ISO booted with `selinux=0`, openSUSE's `98selinux-microos` dracut module
	// (`if ! selinuxenabled; then return 255; fi`) is omitted by default unless explicitly added.
	var extraModules []string
	if prof.SELinux.NeedsTargetRelabel() && hasDracutModule(root, "selinux-microos") {
		extraModules = append(extraModules, "--add", "selinux-microos")
	}

	// If an ESP BLS layout (/boot/efi/loader/entries) exists on the target, pre-create
	// /boot/efi/<machine-id>/<kver> so dracut can write to a freshly formatted ESP without failing.
	if isTargetEFIBLSLayout(root) {
		if machineID != "" {
			if len(kvers) > 0 {
				for _, kver := range kvers {
					blsDir := filepath.Join(root, "boot/efi", machineID, kver)
					if err := os.MkdirAll(blsDir, 0755); err != nil {
						return fmt.Errorf("creating BLS directory %s: %w", blsDir, err)
					}
				}
			} else {
				_ = os.MkdirAll(filepath.Join(root, "boot/efi", machineID), 0755)
			}
		}
		baseArgs := append([]string{"-f", "--omit", "dmsquash-live"}, extraModules...)
		if len(kvers) == 0 {
			return chrootExec(root, out, "dracut", append(baseArgs, "--regenerate-all")...)
		}
		for _, kver := range kvers {
			if err := chrootExec(root, out, "dracut", append(baseArgs, "--kver", kver)...); err != nil {
				return err
			}
		}
		return nil
	}

	// GRUB-booted system (no /boot/efi/loader/entries BLS layout): explicitly pass the
	// classic /boot image path with --no-uefi so dracut never tries /boot/efi/<machine-id>/<kver>.
	if err := os.MkdirAll(filepath.Join(root, "boot"), 0755); err != nil {
		return err
	}
	baseArgs := append([]string{"-f", "--no-uefi", "--omit", "dmsquash-live"}, extraModules...)
	if len(kvers) == 0 {
		return chrootExec(root, out, "dracut", append(baseArgs, "--regenerate-all")...)
	}
	for _, kver := range kvers {
		outPath := resolveDracutBootImagePath(prof, kver)
		if err := chrootExec(root, out, "dracut", append(baseArgs, outPath, kver)...); err != nil {
			return err
		}
	}
	return nil
}

func ensureTargetMachineID(targetRoot string, out io.Writer) string {
	mid := filepath.Join(targetRoot, "etc/machine-id")
	if raw, err := os.ReadFile(mid); err == nil {
		if id := strings.TrimSpace(string(raw)); id != "" {
			return id
		}
	}
	if hasTargetBin(targetRoot, "systemd-machine-id-setup") {
		_ = chrootExec(targetRoot, out, "systemd-machine-id-setup")
		if raw, err := os.ReadFile(mid); err == nil {
			if id := strings.TrimSpace(string(raw)); id != "" {
				return id
			}
		}
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		id := hex.EncodeToString(b[:])
		if err := os.MkdirAll(filepath.Dir(mid), 0755); err == nil {
			_ = os.WriteFile(mid, []byte(id+"\n"), 0644)
			return id
		}
	}
	return ""
}

type pacmanKernelTarget struct {
	Kver    string
	PkgBase string
	Suffix  string
}

func resolvePacmanKernels(targetRoot string) ([]pacmanKernelTarget, error) {
	kvers := listTargetKernelModules(targetRoot)
	if len(kvers) == 0 {
		return nil, fmt.Errorf("no kernel module directory found in %s/lib/modules", targetRoot)
	}

	var kernels []pacmanKernelTarget
	for _, kver := range kvers {
		pkgBase := readKernelPkgBase(targetRoot, kver)
		suffix := pkgBase
		if suffix == "" {
			suffix = kver
		}
		kernels = append(kernels, pacmanKernelTarget{
			Kver:    kver,
			PkgBase: pkgBase,
			Suffix:  suffix,
		})
	}
	return kernels, nil
}

func readKernelPkgBase(targetRoot, kver string) string {
	for _, relPkgBase := range []string{
		filepath.Join("usr/lib/modules", kver, "pkgbase"),
		filepath.Join("lib/modules", kver, "pkgbase"),
	} {
		if raw, err := os.ReadFile(filepath.Join(targetRoot, relPkgBase)); err == nil {
			if pkgName := strings.TrimSpace(string(raw)); pkgName != "" {
				return pkgName
			}
		}
	}
	return ""
}

func regeneratePacmanDracut(prof *TargetProfile, out io.Writer) error {
	targetRoot := prof.TargetRoot
	kernels, err := resolvePacmanKernels(targetRoot)
	if err != nil {
		return err
	}

	bootDir := filepath.Join(targetRoot, "boot")
	if err := os.MkdirAll(bootDir, 0755); err != nil {
		return err
	}

	// Ensure /boot/vmlinuz-<pkgbase> (or vmlinuz-<kver>) is present for every kernel
	// before initramfs generation and grub-mkconfig / systemd-boot.
	ensurePacmanBootVmlinuz(targetRoot)

	// Remove any stale initramfs-* images inherited from the host/live session before regenerating.
	if entries, err := os.ReadDir(bootDir); err == nil {
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, "initramfs-") && strings.HasSuffix(name, ".img") {
				_ = os.Remove(filepath.Join(bootDir, name))
			}
		}
	}

	hasModulesDir := pathExists(filepath.Join(targetRoot, "usr/lib/dracut/modules.d")) ||
		pathExists(filepath.Join(targetRoot, "lib/dracut/modules.d"))
	wantBtrfs := prof.RootFsType == "btrfs" &&
		(!hasModulesDir || (hasDracutModule(targetRoot, "btrfs") && hasTargetBin(targetRoot, "btrfs")))
	wantCrypt := hasActiveTargetCrypttab(targetRoot) &&
		(!hasModulesDir || hasDracutModule(targetRoot, "crypt"))

	for _, kt := range kernels {
		targetRel := fmt.Sprintf("initramfs-%s.img", kt.Suffix)
		args := []string{
			"-N",
			"--no-hostonly-cmdline",
			"-f",
			"--omit", "dmsquash-live",
		}
		if wantBtrfs {
			args = append(args, "--add", "btrfs")
		}
		if wantCrypt {
			args = append(args, "--add", "crypt", "-I", "/etc/crypttab")
		}
		args = append(args, "--kver", kt.Kver, "/boot/"+targetRel)

		if err := chrootExec(targetRoot, out, "dracut", args...); err != nil {
			return err
		}

		// If /boot also contains a vmlinuz-<kver> distinct from vmlinuz-<pkgbase>, align
		// the matching initramfs to the exact same kernel (never cross-linking different kernels).
		if kt.PkgBase != "" && kt.PkgBase != kt.Kver && pathExists(filepath.Join(bootDir, "vmlinuz-"+kt.Kver)) {
			kverInitPath := filepath.Join(bootDir, fmt.Sprintf("initramfs-%s.img", kt.Kver))
			if !pathExists(kverInitPath) {
				if err := os.Symlink(targetRel, kverInitPath); err != nil {
					_ = sys.CopyFileStreaming(filepath.Join(bootDir, targetRel), kverInitPath)
				}
			}
		}
	}
	return nil
}

func hasDracutModule(targetRoot, modName string) bool {
	for _, base := range []string{"usr/lib/dracut/modules.d", "lib/dracut/modules.d"} {
		matches, err := filepath.Glob(filepath.Join(targetRoot, base, "[0-9][0-9]"+modName))
		if err == nil && len(matches) > 0 {
			return true
		}
	}
	return false
}

func hasActiveTargetCrypttab(targetRoot string) bool {
	raw, err := os.ReadFile(filepath.Join(targetRoot, "etc/crypttab"))
	if err != nil {
		return false
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(ln)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			return true
		}
	}
	return false
}

func ensureMkinitcpioBtrfsHook(confPath string) {
	raw, err := os.ReadFile(confPath)
	if err != nil {
		return
	}
	var lines []string
	changed := false
	for _, ln := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "HOOKS=") && !strings.Contains(trimmed, "btrfs") && strings.Contains(ln, "filesystems") {
			ln = strings.Replace(ln, "filesystems", "btrfs filesystems", 1)
			changed = true
		}
		lines = append(lines, ln)
	}
	if changed {
		_ = os.WriteFile(confPath, []byte(strings.Join(lines, "\n")), 0644)
	}
}

func prepareTargetMkinitcpio(prof *TargetProfile) {
	root := prof.TargetRoot
	cleanTargetBootUKIArtifacts(root)
	alignTargetKernelCmdline(prof)
	ensurePacmanBootVmlinuz(root)
	if prof.RootFsType == "btrfs" {
		ensureMkinitcpioBtrfsHook(filepath.Join(root, "etc/mkinitcpio.conf"))
	}
	normalizeMkinitcpioPresets(root)
}

// cleanTargetBootUKIArtifacts removes stale Unified Kernel Image directories (/boot/EFI)
// and host systemd-boot random seeds inherited when the source system had its ESP mounted
// directly at /boot, while strictly protecting the active /boot/efi mountpoint.
func cleanTargetBootUKIArtifacts(targetRoot string) {
	if targetRoot == "" {
		return
	}
	for _, rel := range []string{
		"boot/loader/random-seed",
		"boot/loader/boot-secret-mixin",
	} {
		_ = os.Remove(filepath.Join(targetRoot, rel))
	}
	_ = os.Remove(filepath.Join(targetRoot, "boot/loader/entries"))
	_ = os.Remove(filepath.Join(targetRoot, "boot/loader"))

	bootDir := filepath.Join(targetRoot, "boot")
	entries, err := os.ReadDir(bootDir)
	if err != nil {
		return
	}
	lowerEFI := filepath.Join(bootDir, "efi")
	stLower, errLower := os.Stat(lowerEFI)

	for _, e := range entries {
		if !e.IsDir() || e.Name() != "EFI" {
			continue
		}
		upperEFI := filepath.Join(bootDir, "EFI")
		stUpper, errUpper := os.Stat(upperEFI)
		if errUpper != nil {
			continue
		}
		if errLower == nil && os.SameFile(stUpper, stLower) {
			continue
		}
		if isMountedOrHasSubmounts(upperEFI) {
			continue
		}
		_ = os.RemoveAll(upperEFI)
	}
}

func isMountedOrHasSubmounts(dir string) bool {
	clean := filepath.Clean(dir)
	prefix := clean + "/"
	raw, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return false
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(ln)
		if len(fields) >= 2 && (fields[1] == clean || strings.HasPrefix(fields[1], prefix)) {
			return true
		}
	}
	return false
}

// alignTargetKernelCmdline idempotently rewrites /etc/kernel/cmdline (when present) so
// stale source-host root=PARTUUID/... / resume= / LUKS tokens never leak into the target,
// and Btrfs targets always carry rootflags=subvol=@.
func alignTargetKernelCmdline(prof *TargetProfile) {
	if prof == nil || prof.TargetRoot == "" {
		return
	}
	cmdlinePath := filepath.Join(prof.TargetRoot, "etc/kernel/cmdline")
	raw, err := os.ReadFile(cmdlinePath)
	if err != nil {
		return
	}
	updated := rewriteTargetKernelCmdline(
		string(raw),
		prof.RootDeviceSpec,
		prof.RootFsType,
		prof.SwapUUID,
		hasActiveTargetCrypttab(prof.TargetRoot),
	)
	if updated != string(raw) {
		_ = os.WriteFile(cmdlinePath, []byte(updated), 0644)
	}
}

func rewriteTargetKernelCmdline(content, rootSpec, rootFsType, swapUUID string, hasActiveCrypt bool) string {
	rootSpec = strings.TrimSpace(rootSpec)
	rootFsType = strings.ToLower(strings.TrimSpace(rootFsType))
	swapUUID = strings.TrimSpace(swapUUID)

	var commentLines []string
	var rawTokens []string
	for _, ln := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			commentLines = append(commentLines, ln)
			continue
		}
		rawTokens = append(rawTokens, strings.Fields(trimmed)...)
	}

	var tokens []string
	hasRoot := false
	hasRWOrRO := false
	hasRootFlags := false

	for _, tok := range rawTokens {
		switch {
		case strings.HasPrefix(tok, "root="):
			if rootSpec != "" {
				tokens = append(tokens, "root="+rootSpec)
			} else {
				tokens = append(tokens, tok)
			}
			hasRoot = true

		case strings.HasPrefix(tok, "rootfstype="):
			if rootFsType != "" {
				tokens = append(tokens, "rootfstype="+rootFsType)
			} else {
				tokens = append(tokens, tok)
			}

		case strings.HasPrefix(tok, "rootflags="):
			flagsRaw := strings.TrimPrefix(tok, "rootflags=")
			updatedFlags := alignRootFlagsForFs(flagsRaw, rootFsType)
			if updatedFlags != "" {
				tokens = append(tokens, "rootflags="+updatedFlags)
				hasRootFlags = true
			}

		case strings.HasPrefix(tok, "resume="):
			if swapUUID != "" {
				tokens = append(tokens, "resume=UUID="+swapUUID)
			}

		case strings.HasPrefix(tok, "resumeflags="):
			if swapUUID != "" {
				tokens = append(tokens, tok)
			}

		case !hasActiveCrypt && (strings.HasPrefix(tok, "rd.luks.") ||
			strings.HasPrefix(tok, "cryptdevice=") ||
			strings.HasPrefix(tok, "cryptkey=")):
			continue

		default:
			if tok == "rw" || tok == "ro" {
				hasRWOrRO = true
			}
			tokens = append(tokens, tok)
		}
	}

	if !hasRoot && rootSpec != "" {
		tokens = append([]string{"root=" + rootSpec}, tokens...)
	}
	if !hasRWOrRO && rootSpec != "" {
		tokens = append(tokens, "rw")
	}
	if rootFsType == "btrfs" && !hasRootFlags {
		tokens = append(tokens, "rootflags=subvol=@")
	}

	var outLines []string
	outLines = append(outLines, commentLines...)
	if len(tokens) > 0 {
		outLines = append(outLines, strings.Join(tokens, " "))
	}
	if len(outLines) == 0 {
		return ""
	}
	return strings.Join(outLines, "\n") + "\n"
}

func alignRootFlagsForFs(flagsCSV, rootFsType string) string {
	var parts []string
	for _, f := range strings.Split(flagsCSV, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		parts = append(parts, f)
	}

	if rootFsType == "btrfs" {
		var out []string
		wroteSubvol := false
		for _, f := range parts {
			if strings.HasPrefix(f, "subvol=") || strings.HasPrefix(f, "subvolid=") {
				if !wroteSubvol {
					out = append(out, "subvol=@")
					wroteSubvol = true
				}
				continue
			}
			out = append(out, f)
		}
		if !wroteSubvol {
			out = append([]string{"subvol=@"}, out...)
		}
		return strings.Join(out, ",")
	}

	if rootFsType != "" {
		var out []string
		for _, f := range parts {
			if strings.HasPrefix(f, "subvol=") || strings.HasPrefix(f, "subvolid=") {
				continue
			}
			out = append(out, f)
		}
		return strings.Join(out, ",")
	}

	return strings.Join(parts, ",")
}

// normalizeMkinitcpioPresets converts any UKI-only mkinitcpio presets (/etc/mkinitcpio.d/*.preset
// configured by archinstall when ESP was mounted at /boot) back to standard /boot/initramfs-*.img
// generation compatible with Krill/Calamares (/boot on rootfs, ESP at /boot/efi).
func normalizeMkinitcpioPresets(targetRoot string) {
	presetDir := filepath.Join(targetRoot, "etc/mkinitcpio.d")
	entries, err := os.ReadDir(presetDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".preset") {
			continue
		}
		pkgBase := strings.TrimSuffix(e.Name(), ".preset")
		if pkgBase == "" {
			continue
		}
		fullPath := filepath.Join(presetDir, e.Name())
		raw, rErr := os.ReadFile(fullPath)
		if rErr != nil {
			continue
		}
		if updated, changed := normalizeMkinitcpioPresetContent(pkgBase, string(raw)); changed {
			_ = os.WriteFile(fullPath, []byte(updated), 0644)
		}
	}
}

func normalizeMkinitcpioPresetContent(pkgBase, content string) (string, bool) {
	lines := strings.Split(content, "\n")

	var activePresets []string
	seenPreset := make(map[string]bool)
	addPreset := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && !seenPreset[p] {
			seenPreset[p] = true
			activePresets = append(activePresets, p)
		}
	}

	hasActiveUKIOrSplash := false
	activeImages := make(map[string]bool)
	var ukiPresets []string

	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "PRESETS=") {
			for _, p := range parseShellArrayTokens(strings.TrimPrefix(trimmed, "PRESETS=")) {
				addPreset(p)
			}
			continue
		}
		key, rawVal, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val := unquoteShellValue(rawVal)

		switch {
		case strings.HasSuffix(key, "_uki") && val != "":
			hasActiveUKIOrSplash = true
			p := strings.TrimSuffix(key, "_uki")
			if p != "" && p != "ALL" {
				ukiPresets = append(ukiPresets, p)
			}
		case strings.HasSuffix(key, "_efi_image") && val != "":
			hasActiveUKIOrSplash = true
			p := strings.TrimSuffix(key, "_efi_image")
			if p != "" && p != "ALL" {
				ukiPresets = append(ukiPresets, p)
			}
		case (key == "ALL_splash" || strings.HasSuffix(key, "_splash")) && val != "":
			hasActiveUKIOrSplash = true
		case strings.HasSuffix(key, "_options") && strings.Contains(val, "--splash"):
			hasActiveUKIOrSplash = true
		case strings.HasSuffix(key, "_image") && !strings.HasSuffix(key, "_efi_image") && val != "":
			p := strings.TrimSuffix(key, "_image")
			activeImages[p] = true
		}
	}

	if len(activePresets) == 0 {
		addPreset("default")
	}

	missingActiveImage := false
	for _, p := range activePresets {
		if !activeImages[p] {
			missingActiveImage = true
			break
		}
	}

	if !hasActiveUKIOrSplash && !missingActiveImage {
		return content, false
	}

	wantImageOrder := append([]string(nil), activePresets...)
	wantImageSet := make(map[string]bool, len(activePresets))
	for _, p := range activePresets {
		wantImageSet[p] = true
	}
	for _, p := range ukiPresets {
		if !wantImageSet[p] {
			wantImageSet[p] = true
			wantImageOrder = append(wantImageOrder, p)
		}
	}

	hasImageNow := make(map[string]bool)
	for k, v := range activeImages {
		hasImageNow[k] = v
	}

	out := make([]string, 0, len(lines)+len(wantImageOrder))
	changed := false

	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" {
			out = append(out, ln)
			continue
		}

		if strings.HasPrefix(trimmed, "#") {
			uncommented := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			if key, rawVal, ok := strings.Cut(uncommented, "="); ok {
				key = strings.TrimSpace(key)
				val := unquoteShellValue(rawVal)
				if strings.HasSuffix(key, "_image") && !strings.HasSuffix(key, "_efi_image") && val != "" {
					p := strings.TrimSuffix(key, "_image")
					if wantImageSet[p] && !hasImageNow[p] {
						out = append(out, uncommented)
						hasImageNow[p] = true
						changed = true
						continue
					}
				}
			}
			out = append(out, ln)
			continue
		}

		key, rawVal, ok := strings.Cut(trimmed, "=")
		if !ok {
			out = append(out, ln)
			continue
		}
		key = strings.TrimSpace(key)
		val := unquoteShellValue(rawVal)

		switch {
		case (strings.HasSuffix(key, "_uki") ||
			strings.HasSuffix(key, "_efi_image") ||
			key == "ALL_splash" ||
			strings.HasSuffix(key, "_splash")) && val != "":
			out = append(out, "#"+ln)
			changed = true

		case strings.HasSuffix(key, "_options") && strings.Contains(val, "--splash"):
			cleanedOpts := stripMkinitcpioSplashOption(val)
			if cleanedOpts == "" {
				out = append(out, "#"+ln)
			} else {
				out = append(out, fmt.Sprintf("%s=%q", key, cleanedOpts))
			}
			changed = true

		default:
			out = append(out, ln)
		}
	}

	var missingLines []string
	for _, p := range wantImageOrder {
		if hasImageNow[p] {
			continue
		}
		imgPath := fmt.Sprintf("/boot/initramfs-%s.img", pkgBase)
		if p != "default" {
			imgPath = fmt.Sprintf("/boot/initramfs-%s-%s.img", pkgBase, p)
		}
		missingLines = append(missingLines, fmt.Sprintf("%s_image=%q", p, imgPath))
		hasImageNow[p] = true
		changed = true
	}

	if len(missingLines) > 0 {
		if len(out) > 0 && out[len(out)-1] == "" {
			out = append(out[:len(out)-1], append(missingLines, "")...)
		} else {
			out = append(out, missingLines...)
		}
	}

	res := strings.Join(out, "\n")
	if res == content {
		return content, false
	}
	return res, changed
}

func parseShellArrayTokens(raw string) []string {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexByte(s, '('); idx >= 0 {
		s = s[idx+1:]
	}
	if idx := strings.IndexByte(s, ')'); idx >= 0 {
		s = s[:idx]
	}
	var out []string
	for _, tok := range strings.Fields(s) {
		tok = strings.Trim(tok, `"'`)
		if tok != "" {
			out = append(out, tok)
		}
	}
	return out
}

func unquoteShellValue(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func stripMkinitcpioSplashOption(opts string) string {
	fields := strings.Fields(opts)
	var kept []string
	for i := 0; i < len(fields); i++ {
		tok := fields[i]
		if tok == "--splash" {
			if i+1 < len(fields) {
				i++
			}
			continue
		}
		if strings.HasPrefix(tok, "--splash=") {
			continue
		}
		kept = append(kept, tok)
	}
	return strings.Join(kept, " ")
}

func regenerateAlpineMkinitfs(prof *TargetProfile, modKvers []string, out io.Writer) error {
	root := prof.TargetRoot
	mkinitfsConf := filepath.Join(root, "etc/mkinitfs/mkinitfs.conf")
	ensureAlpineMkinitfsConfig(root, mkinitfsConf, prof.RootFsType)

	if prof.RootFsType == "btrfs" && hasTargetBin(root, "rc-update") {
		if pathExists(filepath.Join(root, "etc/init.d/btrfs-scan")) {
			_ = chrootExec(root, out, "rc-update", "add", "btrfs-scan", "boot")
		}
	}

	kvers := modKvers
	if len(kvers) == 0 {
		if entries, err := os.ReadDir(filepath.Join(root, "boot")); err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasPrefix(e.Name(), "vmlinuz-") {
					kvers = append(kvers, strings.TrimPrefix(e.Name(), "vmlinuz-"))
				}
			}
		}
	}
	if len(kvers) == 0 {
		return fmt.Errorf("no kernel found in %s/lib/modules for mkinitfs", root)
	}

	built := 0
	for _, kver := range kvers {
		targets := alpineInitramfsTargetsForKernel(root, kver)
		for _, relOut := range targets {
			if err := chrootExec(root, out, "mkinitfs", "-o", relOut, kver); err != nil {
				return fmt.Errorf("mkinitfs (%s -> %s): %w", kver, relOut, err)
			}
			built++
		}
	}
	if built == 0 {
		return fmt.Errorf("no initramfs image generated by mkinitfs in %s", root)
	}
	return nil
}

func alpineInitramfsTargetsForKernel(targetRoot, kver string) []string {
	var targets []string
	seen := make(map[string]bool)
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			targets = append(targets, p)
		}
	}

	if dash := strings.LastIndexByte(kver, '-'); dash > 0 && dash+1 < len(kver) {
		flavor := kver[dash+1:]
		if pathExists(filepath.Join(targetRoot, "boot", "vmlinuz-"+flavor)) ||
			!pathExists(filepath.Join(targetRoot, "boot", "vmlinuz-"+kver)) {
			add("/boot/initramfs-" + flavor)
		}
	}
	if pathExists(filepath.Join(targetRoot, "boot", "vmlinuz-"+kver)) || len(targets) == 0 {
		add("/boot/initramfs-" + kver)
	}
	return targets
}

// ensureAlpineMkinitfsConfig strips any leftover oalive feature from /etc/mkinitfs/mkinitfs.conf,
// ensures standard storage controllers available in features.d (virtio, scsi, ata, nvme, usb) are enabled,
// and dynamically adds the root filesystem feature (e.g. btrfs, xfs, f2fs) when needed.
func ensureAlpineMkinitfsConfig(targetRoot, confPath, rootFsType string) {
	raw, err := os.ReadFile(confPath)
	if err != nil {
		return
	}
	var wantFeats []string
	for _, ctrl := range []string{"ata", "scsi", "virtio", "nvme", "usb"} {
		if targetHasMkinitfsFeature(targetRoot, ctrl) {
			wantFeats = append(wantFeats, ctrl)
		}
	}
	switch strings.ToLower(strings.TrimSpace(rootFsType)) {
	case "btrfs", "xfs", "f2fs", "ext4":
		wantFeats = append(wantFeats, strings.ToLower(strings.TrimSpace(rootFsType)))
	}

	lines := strings.Split(string(raw), "\n")
	changed := false
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if !strings.HasPrefix(trimmed, "features=") {
			continue
		}
		_, val, ok := strings.Cut(ln, "=")
		if !ok {
			continue
		}
		valTrim := strings.Trim(strings.TrimSpace(val), `"'`)
		fields := strings.Fields(valTrim)
		var kept []string
		seen := make(map[string]bool)
		for _, f := range fields {
			if f == "oalive" {
				changed = true
				continue
			}
			if !seen[f] {
				seen[f] = true
				kept = append(kept, f)
			}
		}
		for _, wf := range wantFeats {
			if wf != "" && !seen[wf] {
				seen[wf] = true
				kept = append(kept, wf)
				changed = true
			}
		}
		if changed {
			lines[i] = fmt.Sprintf("features=%q", strings.Join(kept, " "))
		}
	}
	if changed {
		_ = os.WriteFile(confPath, []byte(strings.Join(lines, "\n")), 0644)
	}
}

func targetHasMkinitfsFeature(targetRoot, feat string) bool {
	if targetRoot == "" {
		return false
	}
	for _, base := range []string{"etc/mkinitfs/features.d", "usr/share/mkinitfs/features.d"} {
		for _, ext := range []string{".modules", ".files"} {
			if pathExists(filepath.Join(targetRoot, base, feat+ext)) {
				return true
			}
		}
	}
	return false
}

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

var (
	efiMountedDeviceAt  = mountedDeviceAt
	efiResolvePartUUID  = resolveDevicePartUUID
	efiCollectPartUUIDs = collectActiveSystemPartUUIDs
	efiBootMgrQuery     = queryUEFIBootEntries
	efiBootMgrDelete    = deleteUEFIBootEntry
)

func pruneStaleUEFIBootEntries(prof *TargetProfile, out io.Writer) {
	if prof == nil || prof.TargetRoot == "" || prof.DistroID == "" {
		return
	}
	espDev := efiMountedDeviceAt(filepath.Join(prof.TargetRoot, "boot/efi"))
	if espDev == "" {
		return
	}
	newESPPartUUID := strings.ToLower(strings.TrimSpace(efiResolvePartUUID(espDev)))
	if !isCanonicalUUID(newESPPartUUID) {
		return
	}

	activePartUUIDs := efiCollectPartUUIDs()
	if activePartUUIDs == nil {
		activePartUUIDs = make(map[string]bool)
	}
	activePartUUIDs[newESPPartUUID] = true

	nvramOut, err := efiBootMgrQuery(prof.TargetRoot)
	if err != nil || strings.TrimSpace(nvramOut) == "" {
		return
	}

	staleNums := findStaleUEFIBootNums(nvramOut, prof.DistroID, newESPPartUUID, activePartUUIDs)
	for _, bootNum := range staleNums {
		if out != nil {
			fmt.Fprintf(out, "   [UEFI] Removing stale NVRAM Boot%s entry for %q (obsolete PARTUUID != %s)...\n",
				bootNum, prof.DistroID, newESPPartUUID)
		}
		_ = efiBootMgrDelete(prof.TargetRoot, out, bootNum)
	}
}

func mountedDeviceAt(mountPoint string) string {
	clean := filepath.Clean(mountPoint)
	raw, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(ln)
		if len(fields) >= 2 && fields[1] == clean {
			return fields[0]
		}
	}
	return ""
}

func resolveDevicePartUUID(device string) string {
	device = strings.TrimSpace(device)
	if device == "" {
		return ""
	}
	if blkidBin, err := lookupSystemBin("blkid"); err == nil {
		if out, bErr := exec.Command(blkidBin, "-s", "PARTUUID", "-o", "value", device).Output(); bErr == nil {
			if v := strings.TrimSpace(string(out)); isCanonicalUUID(v) {
				return strings.ToLower(v)
			}
		}
		if rawOut, bErr := exec.Command(blkidBin, device).Output(); bErr == nil {
			if v := parseBusyboxBlkidTag(string(rawOut), "PARTUUID"); isCanonicalUUID(v) {
				return strings.ToLower(v)
			}
		}
	}
	realDev, err := filepath.EvalSymlinks(device)
	if err != nil {
		realDev = device
	}
	entries, err := os.ReadDir("/dev/disk/by-partuuid")
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !isCanonicalUUID(e.Name()) {
			continue
		}
		if target, lErr := filepath.EvalSymlinks(filepath.Join("/dev/disk/by-partuuid", e.Name())); lErr == nil && target == realDev {
			return strings.ToLower(e.Name())
		}
	}
	return ""
}

func collectActiveSystemPartUUIDs() map[string]bool {
	active := make(map[string]bool)
	if entries, err := os.ReadDir("/dev/disk/by-partuuid"); err == nil {
		for _, e := range entries {
			name := strings.ToLower(strings.TrimSpace(e.Name()))
			if !isCanonicalUUID(name) {
				continue
			}
			if target, lErr := filepath.EvalSymlinks(filepath.Join("/dev/disk/by-partuuid", e.Name())); lErr == nil && pathExists(target) {
				active[name] = true
			}
		}
	}
	if blkidBin, err := lookupSystemBin("blkid"); err == nil {
		if rawOut, bErr := exec.Command(blkidBin).Output(); bErr == nil {
			for _, ln := range strings.Split(string(rawOut), "\n") {
				if v := strings.ToLower(parseBusyboxBlkidTag(ln, "PARTUUID")); isCanonicalUUID(v) {
					active[v] = true
				}
			}
		}
	}
	return active
}

func queryUEFIBootEntries(targetRoot string) (string, error) {
	if bin, err := lookupSystemBin("efibootmgr"); err == nil {
		cmd := exec.Command(bin, "-v")
		cmd.Env = append(os.Environ(), "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
		out, runErr := cmd.Output()
		if runErr == nil {
			return string(out), nil
		}
	}
	if hasTargetBin(targetRoot, "efibootmgr") {
		var sb strings.Builder
		if err := chrootRun(targetRoot, &sb, "efibootmgr", "-v"); err == nil {
			return sb.String(), nil
		}
	}
	return "", fmt.Errorf("efibootmgr unavailable")
}

func deleteUEFIBootEntry(targetRoot string, out io.Writer, bootNum string) error {
	if bin, err := lookupSystemBin("efibootmgr"); err == nil {
		return hostRun(out, bin, "-q", "-b", bootNum, "-B")
	}
	if hasTargetBin(targetRoot, "efibootmgr") {
		return chrootRun(targetRoot, out, "efibootmgr", "-q", "-b", bootNum, "-B")
	}
	return fmt.Errorf("efibootmgr unavailable")
}

// findStaleUEFIBootNums parses `efibootmgr -v` output and returns the 4-hex-digit boot numbers
// (e.g. "0004") whose label matches bootloaderID and whose GPT partition GUID does NOT match
// newESPPartUUID AND does NOT belong to any other active partition in activePartUUIDs.
// Valid entries for the current ESP or for other disks/OSes in dual-boot setups are never touched.
func findStaleUEFIBootNums(efibootmgrOut, bootloaderID, newESPPartUUID string, activePartUUIDs map[string]bool) []string {
	bootloaderID = strings.TrimSpace(bootloaderID)
	newESPPartUUID = strings.ToLower(strings.TrimSpace(newESPPartUUID))
	if bootloaderID == "" || !isCanonicalUUID(newESPPartUUID) {
		return nil
	}

	var stale []string
	seen := make(map[string]bool)

	for _, ln := range strings.Split(efibootmgrOut, "\n") {
		trimmed := strings.TrimRight(ln, "\r")
		if !strings.HasPrefix(trimmed, "Boot") || len(trimmed) < 9 {
			continue
		}
		bootNum := trimmed[4:8]
		if !isHex4(bootNum) {
			continue
		}
		nextCh := trimmed[8]
		if nextCh != '*' && nextCh != ' ' && nextCh != '\t' {
			continue
		}
		rest := trimmed[8:]
		if strings.HasPrefix(rest, "*") {
			rest = rest[1:]
		}
		rest = strings.TrimLeft(rest, " ")

		var label, detail string
		if tabIdx := strings.IndexByte(rest, '\t'); tabIdx >= 0 {
			label = strings.TrimSpace(rest[:tabIdx])
			detail = strings.TrimSpace(rest[tabIdx+1:])
		} else if hdIdx := indexCaseInsensitive(rest, "HD("); hdIdx > 0 {
			label = strings.TrimSpace(rest[:hdIdx])
			detail = strings.TrimSpace(rest[hdIdx:])
		} else {
			continue
		}

		if !strings.EqualFold(label, bootloaderID) {
			continue
		}

		entryPartUUID := extractEFIDevicePathGPTUUID(detail)
		if !isCanonicalUUID(entryPartUUID) {
			continue
		}
		if strings.EqualFold(entryPartUUID, newESPPartUUID) {
			continue
		}
		if activePartUUIDs[strings.ToLower(entryPartUUID)] {
			continue
		}
		if !seen[bootNum] {
			seen[bootNum] = true
			stale = append(stale, bootNum)
		}
	}
	return stale
}

func extractEFIDevicePathGPTUUID(detail string) string {
	idx := indexCaseInsensitive(detail, "HD(")
	if idx < 0 {
		return ""
	}
	after := detail[idx+3:]
	closeIdx := strings.IndexByte(after, ')')
	if closeIdx < 0 {
		return ""
	}
	fields := strings.Split(after[:closeIdx], ",")
	if len(fields) < 3 {
		return ""
	}
	if !strings.EqualFold(strings.TrimSpace(fields[1]), "GPT") {
		return ""
	}
	cand := strings.ToLower(strings.TrimSpace(fields[2]))
	if !isCanonicalUUID(cand) {
		return ""
	}
	return cand
}

func indexCaseInsensitive(s, sub string) int {
	return strings.Index(strings.ToLower(s), strings.ToLower(sub))
}

func isHex4(s string) bool {
	if len(s) != 4 {
		return false
	}
	for i := 0; i < 4; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func isCanonicalUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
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

// --- CHROOT, MOUNT, AND DISK DETECTION HELPERS ---

func ensureTargetVirtualMounts(targetRoot string, out io.Writer) error {
	return setupTargetVirtualMounts(
		targetRoot,
		func(args ...string) error { return hostRun(out, "mount", args...) },
		func(dir string) error { return syscall.Mount("", dir, "", uintptr(syscall.MS_SLAVE|syscall.MS_REC), "") },
		func(src, dir string) error {
			return syscall.Mount(src, dir, "", uintptr(syscall.MS_REMOUNT|syscall.MS_BIND|syscall.MS_RDONLY), "")
		},
		func(format string, a ...any) {
			if out != nil {
				fmt.Fprintf(out, format+"\n", a...)
			}
		},
	)
}

func restoreShadowedDnfEFI(targetRoot string, out io.Writer) {
	espMount := filepath.Join(targetRoot, "boot/efi")
	var espDev string
	if raw, err := os.ReadFile("/proc/mounts"); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(ln)
			if len(fields) >= 2 && fields[1] == espMount {
				espDev = fields[0]
				break
			}
		}
	}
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

func parseTargetFstab(fstabPath string) (rootSpec string, rootFs string, swapUUID string) {
	raw, err := os.ReadFile(fstabPath)
	if err != nil {
		return "", "", ""
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 3 {
			continue
		}
		if fields[1] == "/" && rootSpec == "" {
			rootSpec = fields[0]
			rootFs = fields[2]
		}
		if fields[2] == "swap" && strings.HasPrefix(fields[0], "UUID=") && swapUUID == "" {
			swapUUID = strings.TrimPrefix(fields[0], "UUID=")
		}
	}
	return rootSpec, rootFs, swapUUID
}

func detectInstalledTargetDisk(targetRoot string, explicitDevice string, fstabRootSpec string) string {
	for _, cand := range []string{explicitDevice, os.Getenv("KRILL_TARGET_DEVICE")} {
		cand = strings.TrimSpace(cand)
		if cand != "" {
			return parentDiskFromDevice(cand)
		}
	}

	var rootSrc string
	if raw, err := os.ReadFile("/proc/mounts"); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(ln)
			if len(fields) >= 2 && fields[1] == targetRoot {
				rootSrc = fields[0]
				break
			}
		}
	}
	if rootSrc == "" && fstabRootSpec != "" {
		rootSrc = resolveBlockSpec(fstabRootSpec)
	}
	if rootSrc == "" {
		return ""
	}

	if lsblkBin, err := lookupSystemBin("lsblk"); err == nil {
		if out, runErr := exec.Command(lsblkBin, "-ndo", "PKNAME", rootSrc).Output(); runErr == nil {
			for _, ln := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				pk := strings.TrimSpace(ln)
				if pk != "" {
					return parentDiskFromDevice("/dev/" + pk)
				}
			}
		}
	}
	return parentDiskFromDevice(rootSrc)
}

func parentDiskFromDevice(dev string) string {
	dev = strings.TrimSpace(dev)
	if idx := strings.IndexByte(dev, '['); idx > 0 {
		dev = dev[:idx]
	}
	base := filepath.Base(dev)
	hasPartP := strings.HasPrefix(base, "nvme") || strings.HasPrefix(base, "mmcblk") || strings.HasPrefix(base, "loop")
	if hasPartP {
		if pIdx := strings.LastIndexByte(dev, 'p'); pIdx > 0 && allDigits(dev[pIdx+1:]) {
			return dev[:pIdx]
		}
		return dev
	}
	end := len(dev)
	for end > 0 && dev[end-1] >= '0' && dev[end-1] <= '9' {
		end--
	}
	if end > 0 && end < len(dev) {
		return dev[:end]
	}
	return dev
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func resolveBlockSpec(spec string) string {
	spec = strings.TrimSpace(spec)
	if strings.HasPrefix(spec, "/dev/") {
		return spec
	}
	if strings.HasPrefix(spec, "UUID=") || strings.HasPrefix(spec, "LABEL=") {
		if findfsBin, err := lookupSystemBin("findfs"); err == nil {
			if out, runErr := exec.Command(findfsBin, spec).Output(); runErr == nil {
				return strings.TrimSpace(string(out))
			}
		}
	}
	return ""
}

func listTargetKernelModules(targetRoot string) []string {
	seen := make(map[string]bool)
	var validVers, allVers []string
	for _, rel := range []string{"lib/modules", "usr/lib/modules"} {
		baseDir := filepath.Join(targetRoot, rel)
		entries, err := os.ReadDir(baseDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || strings.Contains(name, "extramodules") || seen[name] {
				continue
			}
			seen[name] = true
			allVers = append(allVers, name)

			modDir := filepath.Join(baseDir, name)
			if hasAnyTargetFile(modDir, "vmlinuz", "pkgbase", "modules.dep", "modules.order", "modules.builtin") ||
				pathExists(filepath.Join(modDir, "kernel")) {
				validVers = append(validVers, name)
			}
		}
	}
	if len(validVers) > 0 {
		sort.Strings(validVers)
		return validVers
	}
	sort.Strings(allVers)
	return allVers
}

func currentEFIArchSpec() efiArchSpec {
	switch runtime.GOARCH {
	case "arm64":
		return efiArchSpec{"arm64-efi", "grubaa64.efi", "BOOTAA64.EFI", "shimaa64.efi"}
	case "riscv64":
		return efiArchSpec{"riscv64-efi", "grubriscv64.efi", "BOOTRISCV64.EFI", "shimriscv64.efi"}
	case "386":
		return efiArchSpec{"i386-efi", "grubia32.efi", "BOOTIA32.EFI", "shimia32.efi"}
	default:
		return efiArchSpec{"x86_64-efi", "grubx64.efi", "BOOTX64.EFI", "shimx64.efi"}
	}
}

func hasTargetBin(targetRoot, name string) bool {
	for _, dir := range []string{"usr/local/sbin", "usr/local/bin", "usr/sbin", "usr/bin", "sbin", "bin"} {
		cand := filepath.Join(targetRoot, dir, name)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

func hasAnyTargetFile(targetRoot string, rels ...string) bool {
	for _, rel := range rels {
		if pathExists(filepath.Join(targetRoot, rel)) {
			return true
		}
	}
	return false
}

func hostRun(out io.Writer, name string, args ...string) error {
	bin := name
	if resolved, err := lookupSystemBin(name); err == nil {
		bin = resolved
	}
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	cmd.Stdout = out
	cmd.Stderr = out
	return cmd.Run()
}

func chrootRun(targetRoot string, out io.Writer, name string, args ...string) error {
	chrootBin := "chroot"
	if resolved, err := lookupSystemBin("chroot"); err == nil {
		chrootBin = resolved
	}
	fullArgs := append([]string{
		targetRoot,
		"/usr/bin/env",
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		name,
	}, args...)
	cmd := exec.Command(chrootBin, fullArgs...)
	cmd.Env = append(os.Environ(), "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	cmd.Stdout = out
	cmd.Stderr = out
	return cmd.Run()
}

func orUnknown(s string) string {
	if s == "" {
		return "auto"
	}
	return s
}
