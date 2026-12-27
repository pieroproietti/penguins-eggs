package krill

import (
	"fmt"
	"io"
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
	TargetRoot            string    // Mount point of the installed system (auto-detected when empty or "@@ROOT@@")
	TargetDevice          string    // Optional physical disk (e.g. /dev/vda or $KRILL_TARGET_DEVICE)
	DistroID              string    // Optional bootloader ID (read from <TargetRoot>/etc/os-release when empty)
	InitramfsDriver       string    // Optional explicit initramfs driver (e.g. "dracut")
	PreserveStaticNetwork bool      // Preserve explicit static network configuration written by Krill stepNetwork
	DryRun                bool      // Only run target resolution and Detect-first inspection without modifying chroot
	Output                io.Writer // Log destination (default: os.Stdout)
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
		if mounts, err := sys.ReadProcMounts(""); err == nil {
			for _, m := range mounts {
				if m.FsType == "proc" &&
					strings.HasPrefix(m.MountPoint, "/tmp/calamares-root-") &&
					strings.HasSuffix(m.MountPoint, "/proc") {
					cand = strings.TrimSuffix(m.MountPoint, "/proc")
					break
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
	configureTargetSSHAndNetwork(prof.TargetRoot, opts.PreserveStaticNetwork, out)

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

	rootSrc := sys.MountedDeviceAt(targetRoot)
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
	return efiArchSpecFor(runtime.GOARCH)
}

func efiArchSpecFor(goarch string) efiArchSpec {
	switch goarch {
	case "arm64", "aarch64":
		return efiArchSpec{"arm64-efi", "grubaa64.efi", "BOOTAA64.EFI", "shimaa64.efi"}
	case "riscv64":
		return efiArchSpec{"riscv64-efi", "grubriscv64.efi", "BOOTRISCV64.EFI", "shimriscv64.efi"}
	case "loong64", "loongarch64":
		return efiArchSpec{"loongarch64-efi", "grubloongarch64.efi", "BOOTLOONGARCH64.EFI", "shimloongarch64.efi"}
	case "386", "i386", "i686":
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
	cmd.Env = append(os.Environ(), sys.SafeSystemPath)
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
		sys.SafeSystemPath,
		name,
	}, args...)
	cmd := exec.Command(chrootBin, fullArgs...)
	cmd.Env = append(os.Environ(), sys.SafeSystemPath)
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
