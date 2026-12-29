package krill

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"penguins-eggs/src/detect"
	"penguins-eggs/src/sys"
)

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
		pathExists(filepath.Join(targetRoot, "usr/sbin/update-initramfs.orig.initramfs-tools")) ||
		pathExists(filepath.Join(targetRoot, "usr/sbin/update-initramfs.distrib"))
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
	updateConf := filepath.Join(root, "etc/initramfs-tools/update-initramfs.conf")
	if raw, err := os.ReadFile(updateConf); err == nil {
		var updated []string
		changed := false
		for _, ln := range strings.Split(string(raw), "\n") {
			trimmed := strings.TrimSpace(ln)
			if strings.HasPrefix(trimmed, "update_initramfs=") && strings.Trim(strings.TrimPrefix(trimmed, "update_initramfs="), `"' `) == "no" {
				updated = append(updated, "update_initramfs=yes")
				changed = true
			} else {
				updated = append(updated, ln)
			}
		}
		if changed {
			_ = os.WriteFile(updateConf, []byte(strings.Join(updated, "\n")), 0644)
		}
	}

	_ = os.MkdirAll(filepath.Join(root, "boot"), 0755)

	var updateBin string
	switch {
	case pathExists(filepath.Join(root, "usr/sbin/update-initramfs.orig.initramfs-tools")):
		updateBin = "/usr/sbin/update-initramfs.orig.initramfs-tools"
	case pathExists(filepath.Join(root, "usr/sbin/update-initramfs.distrib")):
		updateBin = "/usr/sbin/update-initramfs.distrib"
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
	return sys.HasMountOrSubmounts(dir)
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
