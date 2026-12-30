package ovary

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"penguins-eggs/src/detect"
	"penguins-eggs/src/sys"
)

// PrerequisitesPlan describes the detected package manager, any missing
// required packages to complete an ISO remaster on the target system, and
// any missing optional packages (installed on a best-effort, non-blocking basis).
type PrerequisitesPlan struct {
	PkgManager       detect.PackageManager
	MissingPackages  []string
	OptionalPackages []string
}

// CheckPrerequisites inspects rootDir to verify the actual presence on disk
// of build and suite binaries (mksquashfs, xorriso, mkfs.vfat, mtools, git, rsync), live initramfs hooks,
// and BIOS/UEFI bootloaders, mapping only what is missing to native package names.
func CheckPrerequisites(rootDir string, goarch string) (*PrerequisitesPlan, error) {
	if rootDir == "" {
		rootDir = "/"
	}
	goarch = sys.NormalizeArch(goarch)

	pkgMgr, err := detect.DetectPackageManager(rootDir, detect.DefaultPackageManagers())
	if err != nil {
		return nil, err
	}

	var missing []string
	addPkg := func(pkgs ...string) {
		for _, p := range pkgs {
			if p == "" {
				continue
			}
			dup := false
			for _, existing := range missing {
				if existing == p {
					dup = true
					break
				}
			}
			if !dup {
				missing = append(missing, p)
			}
		}
	}

	// 1. Universal compression and ISO/FAT creation binaries
	if !hasSystemBinary(rootDir, "mksquashfs") {
		if pkgMgr.Name() == "zypper" {
			addPkg("squashfs")
		} else {
			addPkg("squashfs-tools")
		}
	}

	if !hasSystemBinary(rootDir, "xorriso") {
		if pkgMgr.Name() == "pacman" {
			addPkg("libisoburn")
		} else {
			addPkg("xorriso")
		}
	}

	if !hasNonBusyboxBinary(rootDir, "mkfs.vfat") && !hasNonBusyboxBinary(rootDir, "mkfs.fat") {
		addPkg("dosfstools")
	}

	if !hasSystemBinary(rootDir, "mmd") || !hasSystemBinary(rootDir, "mcopy") {
		addPkg("mtools")
	}

	if !hasSystemBinary(rootDir, "git") {
		addPkg("git")
	}

	if !hasSystemBinary(rootDir, "rsync") {
		addPkg("rsync")
	}

	// 2. Live Initramfs hooks / modules
	addPkg(missingInitramfsPackages(rootDir, pkgMgr.Name(), goarch)...)

	// 3. UEFI and BIOS bootloaders (required only if neither penguins-bootloaders nor native host files are present)
	if !hasBundledBootloaders(rootDir) {
		if !hasUsableUEFI(rootDir, goarch) {
			addPkg(missingUEFIPackages(rootDir, pkgMgr.Name(), goarch)...)
		}
		if (goarch == "amd64" || goarch == "386") && !hasUsableBIOS(rootDir) {
			addPkg(missingBIOSPackages(pkgMgr.Name())...)
		}
	}
	// On Debian/Ubuntu/Devuan families, grub-efi-*-bin + grub-common provide modules and grub-mkstandalone
	// for ISO staging, whereas /usr/sbin/grub-install and update-grub (needed by krill on disk installation)
	// live in grub2-common (which may be absent on minimal/cloud arm64, riscv64, and loong64 images).
	if pkgMgr.Name() == "apt" && !hasSystemBinary(rootDir, "grub-install") {
		addPkg("grub2-common")
	}

	// 4. On Alpine Linux (apk / BusyBox), partitioning, formatting, user management tools,
	// and GRUB modules for subsequent disk installation (krill) are not part of base
	// BusyBox: verify their actual presence on disk.
	if pkgMgr.Name() == "apk" {
		if !hasNonBusyboxBinary(rootDir, "lsblk") {
			addPkg("lsblk")
		}
		if !hasNonBusyboxBinary(rootDir, "sfdisk") {
			addPkg("sfdisk")
		}
		if !hasNonBusyboxBinary(rootDir, "wipefs") {
			addPkg("wipefs")
		}
		if !hasNonBusyboxBinary(rootDir, "blkid") {
			addPkg("blkid")
		}
		if !hasNonBusyboxBinary(rootDir, "mkfs.ext4") {
			addPkg("e2fsprogs")
		}
		if !hasSystemBinary(rootDir, "useradd") {
			addPkg("shadow")
		}
		if !hasSystemBinary(rootDir, "sudo") {
			addPkg("sudo")
		}
		if !hasSystemBinary(rootDir, "efibootmgr") {
			addPkg("efibootmgr")
		}
		if !dirExists(filepath.Join(rootDir, "usr/share/bkeymaps")) {
			addPkg("kbd-bkeymaps")
		}
		if (goarch == "amd64" || goarch == "386") && !dirExists(filepath.Join(rootDir, "usr/lib/grub/i386-pc")) {
			addPkg("grub-bios")
		}
	}

	// 5. Optional convenience utilities (installed separately on a best-effort,
	// non-blocking basis so unavailable optional packages never abort setup).
	var optional []string
	if !hasSystemBinary(rootDir, "sshpass") {
		optional = append(optional, "sshpass")
	}

	return &PrerequisitesPlan{
		PkgManager:       pkgMgr,
		MissingPackages:  missing,
		OptionalPackages: optional,
	}, nil
}

// CheckCryptedPrerequisites extends CheckPrerequisites by adding the packages required
// for --crypted mode (BELL / LUKS2 live container on Debian/Devuan: cryptsetup, cryptsetup-initramfs, e2fsprogs).
func CheckCryptedPrerequisites(rootDir string, goarch string) (*PrerequisitesPlan, error) {
	plan, err := CheckPrerequisites(rootDir, goarch)
	if err != nil {
		return nil, err
	}
	if rootDir == "" {
		rootDir = "/"
	}

	addMissing := func(pkg string) {
		for _, existing := range plan.MissingPackages {
			if existing == pkg {
				return
			}
		}
		plan.MissingPackages = append(plan.MissingPackages, pkg)
	}

	if !hasSystemBinary(rootDir, "cryptsetup") {
		addMissing("cryptsetup")
	}
	if plan.PkgManager.Name() == "apt" {
		if !fileExistsIn(filepath.Join(rootDir, "usr/share/initramfs-tools/hooks/cryptroot")) &&
			!fileExistsIn(filepath.Join(rootDir, "usr/share/initramfs-tools/hooks/cryptsetup")) {
			addMissing("cryptsetup-initramfs")
		}
	}
	if !hasSystemBinary(rootDir, "mkfs.ext4") {
		addMissing("e2fsprogs")
	}
	return plan, nil
}

// EnsurePrerequisitesForMode checks (and optionally installs) prerequisites for the selected mode.
func EnsurePrerequisitesForMode(goarch string, mode sys.RemasterMode, assumeYes bool, dryRun bool, in io.Reader, out io.Writer) error {
	var (
		plan *PrerequisitesPlan
		err  error
	)
	if mode == sys.ModeCrypted {
		plan, err = CheckCryptedPrerequisites("/", goarch)
	} else {
		plan, err = CheckPrerequisites("/", goarch)
	}
	if err != nil {
		return err
	}
	return runEnsurePlan(plan, false, assumeYes, dryRun, os.Geteuid, in, out)
}

// EnsurePrerequisites checks prerequisites on "/" and, if anything is missing:
// - with dryRun=true: prints the list without installing anything;
// - with assumeYes=true: installs required packages via the detected PackageManager,
//   then attempts optional packages (such as sshpass) in a separate best-effort step;
// - otherwise: displays the list and prompts for interactive confirmation [Y/n] on in/out.
func EnsurePrerequisites(goarch string, assumeYes bool, dryRun bool, in io.Reader, out io.Writer) error {
	plan, err := CheckPrerequisites("/", goarch)
	if err != nil {
		return err
	}
	return runEnsurePlan(plan, true, assumeYes, dryRun, os.Geteuid, in, out)
}

func isAffirmativeAnswer(line string) bool {
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "" || ans == "s" || ans == "si" || ans == "sì" || ans == "y" || ans == "yes"
}

func installOptionalPackages(pkgMgr detect.PackageManager, optionalPkgs []string, out io.Writer) {
	for _, optPkg := range optionalPkgs {
		if optPkg == "" {
			continue
		}
		fmt.Fprintf(out, "==> Installing optional package (%s): %s\n", pkgMgr.Name(), optPkg)
		if err := pkgMgr.Install("/", optPkg); err != nil {
			fmt.Fprintf(out, "  [WARN] Optional package '%s' could not be installed. Continuing anyway.\n", optPkg)
		} else {
			fmt.Fprintf(out, "  [OK] Optional package '%s' installed.\n", optPkg)
		}
	}
}

func runEnsurePlan(plan *PrerequisitesPlan, includeOptional bool, assumeYes bool, dryRun bool, geteuid func() int, in io.Reader, out io.Writer) error {
	var optionalMissing []string
	if includeOptional {
		optionalMissing = plan.OptionalPackages
	}

	if len(plan.MissingPackages) == 0 && len(optionalMissing) == 0 {
		return nil
	}

	if dryRun {
		if len(plan.MissingPackages) > 0 {
			fmt.Fprintf(out, "[dry-run] Missing packages (%s): %s\n", plan.PkgManager.Name(), strings.Join(plan.MissingPackages, ", "))
		} else {
			fmt.Fprintf(out, "[dry-run] All required prerequisites are already satisfied (%s).\n", plan.PkgManager.Name())
		}
		if len(optionalMissing) > 0 {
			fmt.Fprintf(out, "[dry-run] Optional packages missing (%s): %s\n", plan.PkgManager.Name(), strings.Join(optionalMissing, ", "))
		}
		return nil
	}

	reader := bufio.NewReader(in)

	if len(plan.MissingPackages) > 0 {
		pkgList := strings.Join(plan.MissingPackages, ", ")
		if geteuid() != 0 {
			return fmt.Errorf("missing packages [%s]: re-run with sudo to install them via %s", pkgList, plan.PkgManager.Name())
		}

		if !assumeYes {
			fmt.Fprintf(out, "Missing packages detected (%s): %s\n", plan.PkgManager.Name(), pkgList)
			if len(optionalMissing) > 0 {
				fmt.Fprintf(out, "Optional packages missing (%s): %s\n", plan.PkgManager.Name(), strings.Join(optionalMissing, ", "))
			}
			fmt.Fprintf(out, "Install them automatically now? [Y/n]: ")

			line, readErr := reader.ReadString('\n')
			if readErr != nil && len(strings.TrimSpace(line)) == 0 {
				return fmt.Errorf("non-interactive input: pass the -y flag to authorize automatic installation of [%s]", pkgList)
			}
			if !isAffirmativeAnswer(line) {
				return fmt.Errorf("prerequisite installation canceled by user")
			}
		} else {
			fmt.Fprintf(out, "==> Automatically installing prerequisites (%s): %s\n", plan.PkgManager.Name(), pkgList)
		}

		if err := plan.PkgManager.Install("/", plan.MissingPackages...); err != nil {
			return fmt.Errorf("prerequisite installation via %s failed: %w", plan.PkgManager.Name(), err)
		}
		fmt.Fprintf(out, "  [OK] Required prerequisites installed (%s).\n", plan.PkgManager.Name())

		installOptionalPackages(plan.PkgManager, optionalMissing, out)
		return nil
	}

	// Required packages are all satisfied; handle optional packages on a strictly non-blocking basis.
	fmt.Fprintf(out, "All required prerequisites are already satisfied (%s).\n", plan.PkgManager.Name())
	optList := strings.Join(optionalMissing, ", ")
	if geteuid() != 0 {
		fmt.Fprintf(out, "  [WARN] Optional package(s) not installed (%s): %s (run with sudo to attempt installation). Continuing anyway.\n", plan.PkgManager.Name(), optList)
		return nil
	}

	if !assumeYes {
		fmt.Fprintf(out, "Optional packages missing (%s): %s\n", plan.PkgManager.Name(), optList)
		fmt.Fprintf(out, "Install optional packages automatically now? [Y/n]: ")

		line, readErr := reader.ReadString('\n')
		if readErr != nil && len(strings.TrimSpace(line)) == 0 {
			fmt.Fprintf(out, "\n  [WARN] Non-interactive input: skipping optional package(s) [%s]. Continuing anyway.\n", optList)
			return nil
		}
		if !isAffirmativeAnswer(line) {
			fmt.Fprintf(out, "  [WARN] Skipping optional package(s) [%s]. Continuing anyway.\n", optList)
			return nil
		}
	}

	installOptionalPackages(plan.PkgManager, optionalMissing, out)
	return nil
}

func missingInitramfsPackages(rootDir, pkgMgrName, goarch string) []string {
	goarch = sys.NormalizeArch(goarch)
	osRel := sys.ReadOSRelease(rootDir)
	isKylin := osRel.HasToken("openkylin") || fileExistsIn(filepath.Join(rootDir, "usr/bin/kylin-os-installer"))

	// On mkinitcpio-based Arch/Manjaro and derivatives (excluding dracut-based ones such as
	// Garuda, EndeavourOS, or Arch systems with dracut-hook), explicitly verify the presence
	// of live mkinitcpio hooks even if 'dracut' happens to be installed as an incidental dependency.
	if pkgMgrName == "pacman" && hasSystemBinary(rootDir, "mkinitcpio") && !detect.IsDracutSystem(rootDir) && !osRel.HasToken("garuda", "endeavouros") {
		if osRel.HasToken("manjaro", "biglinux", "bigcommunity") {
			if !(&detect.MisoDriver{}).Detect(rootDir) {
				return []string{"manjaro-tools-iso"}
			}
			return nil
		}
		if !(&detect.ArchisoDriver{}).Detect(rootDir) {
			return []string{"archiso", "mkinitcpio-archiso", "mkinitcpio-nfs-utils"}
		}
		return nil
	}

	initDrv, err := detect.DetectInitramfsDriver(rootDir, detect.DefaultInitramfsDrivers())
	if err == nil {
		// Note: on Fedora/openSUSE/Garuda the 'dracut' binary is always present,
		// whereas the 'dmsquash-live' module may live in a separate 'dracut-live' package.
		if initDrv.Name() == "dracut" && !hasDracutLiveModule(rootDir) {
			if pkgMgrName == "dnf" {
				return []string{"dracut-live"}
			}
			return []string{"dracut"}
		}
		// Note: on openKylin/Ubuntu, busybox-static provides /bin/busybox and "Provides: busybox",
		// but does NOT include the initramfs-tools hook (without busybox-initramfs, mkinitramfs with BUSYBOX=y
		// either fails or falls back to klibc-utils lacking tail/grep/sed/tr).
		// When casper is already installed on openKylin (e.g. huanghe arm64 where live-boot is absent
		// from the repository), DetectInitramfsDriver selects "casper": honor it without forcing live-boot,
		// while still verifying the busybox-initramfs hook.
		if initDrv.Name() == "openkylin" {
			var kylinMissing []string
			if !hasLiveBootInitramfsBackend(rootDir) || (hasLiveBootInitramfsHook(rootDir) && !hasLiveBootCoreBinary(rootDir)) {
				kylinMissing = append(kylinMissing, "live-boot", "live-boot-initramfs-tools")
			}
			if !hasInitramfsBusybox(rootDir) {
				kylinMissing = append(kylinMissing, "busybox-initramfs")
			}
			return kylinMissing
		}
		if initDrv.Name() == "casper" && !hasInitramfsBusybox(rootDir) {
			return []string{"busybox-initramfs"}
		}
		if initDrv.Name() == "live-boot" {
			var lbMissing []string
			if !hasLiveBootInitramfsBackend(rootDir) {
				lbMissing = append(lbMissing, "live-boot-initramfs-tools")
			}
			if hasLiveBootInitramfsHook(rootDir) && !hasLiveBootCoreBinary(rootDir) {
				lbMissing = append(lbMissing, "live-boot")
			}
			if !hasInitramfsBusybox(rootDir) {
				if osRel.HasToken("ubuntu") {
					lbMissing = append(lbMissing, "busybox-initramfs")
				} else if hasSystemBinary(rootDir, "mkinitramfs") ||
					fileExistsIn(filepath.Join(rootDir, "bin/busybox")) ||
					fileExistsIn(filepath.Join(rootDir, "usr/bin/busybox")) {
					lbMissing = append(lbMissing, "busybox")
				}
			}
			return lbMissing
		}
		if initDrv.Name() == "alpine" && !fileExistsIn(filepath.Join(rootDir, "usr/share/mkinitfs/initramfs-init")) {
			return []string{"mkinitfs"}
		}
		return nil
	}

	// No live initramfs hook present yet (virgin system):
	// consult /etc/os-release (and APT package availability when present) to choose the distro's native live package.
	switch pkgMgrName {
	case "apt":
		if isKylin {
			hasLiveBoot, hasCasper, known := detectAptLivePackages(rootDir)
			// On openKylin huanghe arm64, live-boot and live-boot-initramfs-tools are absent from the
			// repository whereas casper is available: fall back to casper whenever APT lists show live-boot
			// is unavailable (or on arm64 when APT lists have not been downloaded yet).
			useCasper := (known && !hasLiveBoot && hasCasper) || (!known && goarch == "arm64")
			var kylinPkgs []string
			if useCasper {
				kylinPkgs = append(kylinPkgs, "casper")
			} else {
				kylinPkgs = append(kylinPkgs, "live-boot", "live-boot-initramfs-tools")
			}
			if !hasInitramfsBusybox(rootDir) {
				kylinPkgs = append(kylinPkgs, "busybox-initramfs")
			}
			return kylinPkgs
		}
		if osRel.HasToken("ubuntu") {
			return []string{"casper"}
		}
		if hasLiveBoot, hasCasper, known := detectAptLivePackages(rootDir); known && !hasLiveBoot && hasCasper {
			return []string{"casper"}
		}
		return []string{"live-boot", "live-boot-initramfs-tools"}

	case "pacman":
		switch {
		case osRel.HasToken("manjaro", "biglinux", "bigcommunity"):
			return []string{"manjaro-tools-iso"}
		case osRel.HasToken("garuda", "endeavouros"):
			return []string{"dracut"}
		default:
			return []string{"archiso", "mkinitcpio-archiso", "mkinitcpio-nfs-utils"}
		}

	case "dnf":
		return []string{"dracut-live"}

	case "zypper":
		return []string{"dracut"}

	case "apk":
		return []string{"mkinitfs"}
	}

	return nil
}

func missingUEFIPackages(rootDir, pkgMgrName, goarch string) []string {
	goarch = sys.NormalizeArch(goarch)
	switch pkgMgrName {
	case "apt":
		switch goarch {
		case "amd64", "386":
			return []string{"grub-efi-amd64-bin", "grub-common", "grub2-common"}
		case "arm64":
			return []string{"grub-efi-arm64-bin", "grub-common", "grub2-common"}
		case "riscv64":
			return []string{"grub-efi-riscv64-bin", "grub-common", "grub2-common"}
		case "loong64":
			return []string{detectAptLoongGrubPkg(rootDir), "grub-common", "grub2-common"}
		}
	case "pacman":
		return []string{"grub"}
	case "dnf":
		switch goarch {
		case "arm64":
			return []string{"grub2-efi-aa64", "grub2-efi-aa64-modules", "grub2-tools-extra"}
		case "riscv64":
			return []string{"grub2-efi-riscv64", "grub2-efi-riscv64-modules", "grub2-tools-extra"}
		case "loong64":
			return []string{"grub2-efi-loongarch64", "grub2-efi-loongarch64-modules", "grub2-tools-extra"}
		default:
			return []string{"grub2-efi-x64", "grub2-efi-x64-modules", "grub2-tools-extra"}
		}
	case "zypper":
		switch goarch {
		case "arm64":
			return []string{"grub2-arm64-efi"}
		case "riscv64":
			return []string{"grub2-riscv64-efi"}
		case "loong64":
			return []string{"grub2-loongarch64-efi"}
		default:
			return []string{"grub2-x86_64-efi"}
		}
	case "apk":
		return []string{"grub", "grub-efi", "efibootmgr"}
	}
	return nil
}

// detectAptLoongGrubPkg resolves the Debian/openKylin/Loongnix GRUB EFI binary package name
// on LoongArch64, defaulting to Debian's canonical "grub-efi-loong64-bin" while honoring
// legacy "loongarch64" dpkg architectures ("grub-efi-loongarch64-bin") when configured in dpkg.
func detectAptLoongGrubPkg(rootDir string) string {
	if rootDir == "" {
		rootDir = "/"
	}
	if raw, err := os.ReadFile(filepath.Join(rootDir, "var/lib/dpkg/arch")); err == nil {
		hasLoong64 := false
		hasLoongArch64 := false
		for _, ln := range strings.Split(string(raw), "\n") {
			switch strings.TrimSpace(ln) {
			case "loong64":
				hasLoong64 = true
			case "loongarch64":
				hasLoongArch64 = true
			}
		}
		if hasLoongArch64 && !hasLoong64 {
			return "grub-efi-loongarch64-bin"
		}
		if hasLoong64 {
			return "grub-efi-loong64-bin"
		}
	}
	if f, err := os.Open(filepath.Join(rootDir, "var/lib/dpkg/status")); err == nil {
		defer f.Close()
		scanner := bufio.NewScanner(f)
		for i := 0; i < 400 && scanner.Scan(); i++ {
			ln := strings.TrimSpace(scanner.Text())
			if strings.HasPrefix(ln, "Architecture:") {
				switch strings.TrimSpace(strings.TrimPrefix(ln, "Architecture:")) {
				case "loongarch64":
					return "grub-efi-loongarch64-bin"
				case "loong64":
					return "grub-efi-loong64-bin"
				}
			}
		}
	}
	return "grub-efi-loong64-bin"
}

func missingBIOSPackages(pkgMgrName string) []string {
	switch pkgMgrName {
	case "apt":
		return []string{"isolinux", "syslinux-common"}
	case "pacman":
		return []string{"syslinux"}
	case "zypper":
		return []string{"syslinux"}
	case "apk":
		return []string{"syslinux", "grub-bios"}
	}
	// On recent Fedora releases, isolinux is not always available or pure-UEFI is used
	return nil
}

func hasBundledBootloaders(rootDir string) bool {
	if rootDir == "/" && ResolveBootloadersDir() != "" {
		return true
	}
	return dirExists(filepath.Join(rootDir, "usr/share/penguins-eggs/bootloaders")) ||
		dirExists(filepath.Join(rootDir, "var/cache/penguins-eggs/bootloaders"))
}

func hasUsableBIOS(rootDir string) bool {
	hasBin := fileExistsIn(filepath.Join(rootDir, "usr/lib/ISOLINUX/isolinux.bin")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/lib/syslinux/bios/isolinux.bin")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/share/syslinux/isolinux.bin"))
	hasMbr := fileExistsIn(filepath.Join(rootDir, "usr/lib/ISOLINUX/isohdpfx.bin")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/lib/syslinux/bios/isohdpfx.bin")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/share/syslinux/isohdpfx.bin"))
	hasC32 := fileExistsIn(filepath.Join(rootDir, "usr/lib/syslinux/modules/bios/ldlinux.c32")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/lib/syslinux/bios/ldlinux.c32")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/share/syslinux/ldlinux.c32")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/share/syslinux/vesamenu.c32")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/share/syslinux/menu.c32"))
	return hasBin && hasMbr && hasC32
}

func hasUsableUEFI(rootDir, goarch string) bool {
	grubFormat := "x86_64-efi"
	switch sys.NormalizeArch(goarch) {
	case "arm64":
		grubFormat = "arm64-efi"
	case "riscv64":
		grubFormat = "riscv64-efi"
	case "loong64":
		grubFormat = "loongarch64-efi"
	}

	hasModules := dirExists(filepath.Join(rootDir, "usr/lib/grub", grubFormat)) ||
		dirExists(filepath.Join(rootDir, "usr/share/grub2", grubFormat))
	hasMkstandalone := hasSystemBinary(rootDir, "grub-mkstandalone") || hasSystemBinary(rootDir, "grub2-mkstandalone")
	if hasModules && hasMkstandalone {
		return true
	}

	monolithicCandidates := []string{
		filepath.Join(rootDir, "usr/lib/grub", grubFormat, "monolithic/gcdx64.efi"),
		filepath.Join(rootDir, "usr/lib/grub", grubFormat, "monolithic/grubx64.efi"),
		filepath.Join(rootDir, "usr/lib/grub", grubFormat, "monolithic/gcdaa64.efi"),
		filepath.Join(rootDir, "usr/lib/grub", grubFormat, "monolithic/grubaa64.efi"),
		filepath.Join(rootDir, "usr/lib/grub", grubFormat, "monolithic/gcdriscv64.efi"),
		filepath.Join(rootDir, "usr/lib/grub", grubFormat, "monolithic/grubriscv64.efi"),
		filepath.Join(rootDir, "usr/lib/grub", grubFormat, "monolithic/gcdloongarch64.efi"),
		filepath.Join(rootDir, "usr/lib/grub", grubFormat, "monolithic/grubloongarch64.efi"),
		filepath.Join(rootDir, "usr/lib/grub", grubFormat+"-signed", "gcdloongarch64.efi.signed"),
		filepath.Join(rootDir, "usr/lib/grub", grubFormat+"-signed", "grubloongarch64.efi.signed"),
	}
	for _, c := range monolithicCandidates {
		if fileExistsIn(c) {
			return true
		}
	}
	return false
}

func hasDracutLiveModule(rootDir string) bool {
	for _, base := range []string{"usr/lib/dracut/modules.d", "lib/dracut/modules.d"} {
		matches, _ := filepath.Glob(filepath.Join(rootDir, base, "*dmsquash-live*"))
		if len(matches) > 0 {
			return true
		}
	}
	return false
}

func hasLiveBootInitramfsBackend(rootDir string) bool {
	return fileExistsIn(filepath.Join(rootDir, "usr/share/initramfs-tools/scripts/live")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/lib/initramfs-tools/scripts/live"))
}

func hasLiveBootInitramfsHook(rootDir string) bool {
	return fileExistsIn(filepath.Join(rootDir, "usr/share/initramfs-tools/hooks/live")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/lib/initramfs-tools/hooks/live"))
}

func hasLiveBootCoreBinary(rootDir string) bool {
	for _, rel := range []string{
		"usr/bin/live-boot",
		"bin/live-boot",
		"sbin/live-boot",
		"usr/sbin/live-boot",
	} {
		if fileExistsIn(filepath.Join(rootDir, rel)) {
			return true
		}
	}
	return false
}

// detectAptLivePackages checks whether APT metadata in rootDir offers installable candidates
// for live-boot (+ live-boot-initramfs-tools) and/or casper.
// Returns known=true only when at least one of the two live frameworks is visible in APT metadata.
func detectAptLivePackages(rootDir string) (hasLiveBoot, hasCasper, known bool) {
	if rootDir == "" {
		rootDir = "/"
	}
	cleanRoot := filepath.Clean(rootDir)
	listsDir := filepath.Join(cleanRoot, "var/lib/apt/lists")
	entries, err := os.ReadDir(listsDir)
	if err != nil {
		return false, false, false
	}

	hasIndexFiles := false
	var plainPackagesFiles []string
	for _, e := range entries {
		if e.IsDir() || e.Name() == "lock" {
			continue
		}
		hasIndexFiles = true
		if strings.HasSuffix(e.Name(), "Packages") {
			plainPackagesFiles = append(plainPackagesFiles, filepath.Join(listsDir, e.Name()))
		}
	}
	if !hasIndexFiles {
		return false, false, false
	}

	// On the live host ("/"), prefer apt-cache policy so compressed index formats (.lz4/.gz)
	// and binary pkgcache.bin are queried in a few milliseconds without scanning raw lists.
	if cleanRoot == "/" && hasSystemBinary("/", "apt-cache") {
		cmd := exec.Command("apt-cache", "policy", "live-boot", "live-boot-initramfs-tools", "casper")
		cmd.Env = append(os.Environ(), "LC_ALL=C", sys.SafeSystemPath)
		if out, cErr := cmd.Output(); cErr == nil {
			avail := parseAptCachePolicyCandidates(string(out))
			hasLiveBoot = avail["live-boot"] && avail["live-boot-initramfs-tools"]
			hasCasper = avail["casper"]
			if hasLiveBoot || hasCasper {
				return hasLiveBoot, hasCasper, true
			}
		}
	}

	if len(plainPackagesFiles) == 0 {
		return false, false, false
	}
	found := scanAptPackagesFiles(plainPackagesFiles)
	hasLiveBoot = found["live-boot"] && found["live-boot-initramfs-tools"]
	hasCasper = found["casper"]
	return hasLiveBoot, hasCasper, hasLiveBoot || hasCasper
}

func parseAptCachePolicyCandidates(out string) map[string]bool {
	avail := make(map[string]bool)
	currentPkg := ""
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if line == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' && strings.HasSuffix(line, ":") {
			name := strings.TrimSuffix(line, ":")
			if idx := strings.IndexByte(name, ':'); idx > 0 {
				name = name[:idx]
			}
			currentPkg = strings.TrimSpace(name)
			continue
		}
		if currentPkg == "" {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Candidate:") {
			cand := strings.TrimSpace(strings.TrimPrefix(trimmed, "Candidate:"))
			if cand != "" && cand != "(none)" {
				avail[currentPkg] = true
			}
		}
	}
	return avail
}

func scanAptPackagesFiles(paths []string) map[string]bool {
	found := make(map[string]bool, 3)
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		buf := make([]byte, 0, 64*1024)
		scanner.Buffer(buf, 1024*1024)
		for scanner.Scan() {
			ln := scanner.Text()
			if !strings.HasPrefix(ln, "Package:") {
				continue
			}
			switch strings.TrimSpace(strings.TrimPrefix(ln, "Package:")) {
			case "live-boot":
				found["live-boot"] = true
			case "live-boot-initramfs-tools":
				found["live-boot-initramfs-tools"] = true
			case "casper":
				found["casper"] = true
			}
			if found["live-boot"] && found["live-boot-initramfs-tools"] && found["casper"] {
				break
			}
		}
		f.Close()
		if found["live-boot"] && found["live-boot-initramfs-tools"] && found["casper"] {
			break
		}
	}
	return found
}

// hasInitramfsBusybox verifies that busybox is actually wired into initramfs-tools
// (dedicated binary in lib/initramfs-tools or zz-busybox* hook/conf-hook).
// It MUST NEVER accept the system's /bin/busybox or /usr/bin/busybox alone: on openKylin and Ubuntu,
// the preinstalled busybox-static package provides /bin/busybox (satisfying "Provides: busybox"
// for live-boot-initramfs-tools) without initramfs-tools hooks, leaving the initrd with only
// klibc-utils (lacking tail, grep, sed, tr, awk), which prevents live-boot from finding the ISO.
func hasInitramfsBusybox(rootDir string) bool {
	for _, rel := range []string{
		"usr/lib/initramfs-tools/bin/busybox",
		"lib/initramfs-tools/bin/busybox",
		"usr/share/initramfs-tools/hooks/zz-busybox",
		"usr/share/initramfs-tools/hooks/zz-busybox-initramfs",
		"usr/share/initramfs-tools/conf-hooks.d/busybox",
		"usr/share/initramfs-tools/conf-hooks.d/busybox-initramfs",
	} {
		if fileExistsIn(filepath.Join(rootDir, rel)) {
			return true
		}
	}
	return false
}

func hasSystemBinary(rootDir, name string) bool {
	for _, dir := range []string{"usr/local/sbin", "usr/local/bin", "usr/sbin", "usr/bin", "sbin", "bin"} {
		if fileExistsIn(filepath.Join(rootDir, dir, name)) {
			return true
		}
	}
	return false
}

// hasNonBusyboxBinary verifies that the command exists as a standalone binary (e.g., apk packages
// "lsblk", "blkid", "dosfstools" with full support for -J / -s / FAT12-16) and is not merely
// a minimal applet symlinked to /bin/busybox.
func hasNonBusyboxBinary(rootDir, name string) bool {
	for _, dir := range []string{"usr/local/sbin", "usr/local/bin", "usr/sbin", "usr/bin", "sbin", "bin"} {
		cand := filepath.Join(rootDir, dir, name)
		st, err := os.Lstat(cand)
		if err != nil || st.IsDir() {
			continue
		}
		if st.Mode()&os.ModeSymlink != 0 {
			target, lErr := os.Readlink(cand)
			if lErr != nil || strings.Contains(strings.ToLower(filepath.Base(target)), "busybox") {
				continue
			}
			resolved := target
			if filepath.IsAbs(target) {
				resolved = filepath.Join(rootDir, strings.TrimPrefix(target, "/"))
			} else {
				resolved = filepath.Join(filepath.Dir(cand), target)
			}
			if !fileExistsIn(resolved) {
				continue
			}
		}
		return true
	}
	return false
}

func fileExistsIn(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func dirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}
