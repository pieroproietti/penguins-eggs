package ovary

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"penguins-eggs/src/census"
	"penguins-eggs/src/detect"
	"penguins-eggs/src/krill"
	"penguins-eggs/src/sys"
)

// ProduceOptions configures a complete live ISO remastering run.
type ProduceOptions struct {
	WorkDir          string           // Default: "/home/eggs"
	TargetDir        string           // Optional external directory for isodir and .iso file
	OutputISO        string           // Final .iso file path (if empty, generated in TargetDir or WorkDir)
	Prefix           string           // Optional custom prefix (if empty: auto egg-of-<distro>-<codename>-<host>-...)
	VolumeLabel      string           // Dynamic ISO9660 VolID (if empty: generated from distro/hostname, max 32 chars)
	IsoUUID          string           // Unique build UUID v4 (if empty: generated when Produce starts)
	Mode             sys.RemasterMode // standard (default), clone, or crypted
	Compression      string           // zstd (default), xz, gzip
	CompressionLevel int              // zstd compression level (default: 3)
	DisableRamMode   bool             // If true, omits the "RAM mode" menu entry
	LiveUser         string           // Default: "live"
	LivePass         string           // Default: "evolution"
	LuksPassphrase   string           // LUKS2 passphrase in --crypted mode (never written to disk)
	LuksConfig       LuksCryptoConfig // LUKS2 cipher configuration in --crypted mode
	UseTmpfs         bool             // Mounts tmpfs on liveroot/tmp
	KeepWork         bool             // Keeps isodir/.overlay after ISO creation
	AssumeYes        bool             // Automatically installs missing prerequisites without prompting [Y/n]
	Anonymous        bool             // Disables anonymous census telemetry (--anonymous)
	AppVersion       string           // penguins-eggs version reported to census
	DryRun           bool             // Runs verification preflight only without mounting or requiring root
}

// PreflightReport summarizes all elements verified before starting mounts.
type PreflightReport struct {
	Profile     *detect.SystemProfile
	Boot        detect.BootParams
	Kernel      *sys.KernelInfo
	RISCV       *sys.RISCVPlatformInfo
	WorkDir     string
	IsoDir      string
	OutputISO   string
	VolumeLabel string
	IsoUUID     string
	BootDir     string
}

// Preflight checks distro profile, kernel, required host tools, and output paths
// without modifying the system or requiring root privileges (also usable with --dry-run).
func Preflight(opts ProduceOptions) (*PreflightReport, error) {
	workDir := opts.WorkDir
	if workDir == "" {
		workDir = "/home/eggs"
	}
	cleanWork, err := sys.ValidateWorkDir(workDir)
	if err != nil {
		return nil, err
	}

	hostID := DetectHostIdentity("/")

	isoUUID := strings.ToLower(strings.TrimSpace(opts.IsoUUID))
	if !IsValidIsoUUID(isoUUID) {
		generated, uErr := GenerateIsoUUID()
		if uErr != nil {
			return nil, fmt.Errorf("generate ISO UUID: %w", uErr)
		}
		isoUUID = generated
	}

	volLabel := strings.TrimSpace(opts.VolumeLabel)
	if volLabel == "" {
		volLabel = FormatVolID(hostID, opts.Prefix)
	} else {
		volLabel = SanitizeVolID(volLabel)
	}

	profile, err := detect.DetectProfile("/", detect.DefaultPackageManagers(), detect.DefaultInitramfsDrivers())
	if err != nil {
		return nil, fmt.Errorf("%w (hint on Debian: verify that 'live-boot' and 'live-boot-initramfs-tools' are installed)", err)
	}

	if opts.Mode == sys.ModeCrypted && profile.Initramfs.Name() != "live-boot" {
		return nil, fmt.Errorf("--crypted mode (BELL / LUKS2 live container) is only supported on live-boot Debian/Devuan systems (detected driver: %s)", profile.Initramfs.Name())
	}

	kernel, err := sys.DetectKernel("/")
	if err != nil {
		return nil, err
	}

	if err := checkRequiredHostTools(opts.Mode); err != nil {
		return nil, err
	}

	snapshotDir := cleanWork
	if rawTarget := strings.TrimSpace(opts.TargetDir); rawTarget != "" {
		cleanTarget, tErr := sys.ValidateWorkDir(rawTarget)
		if tErr != nil {
			return nil, fmt.Errorf("invalid target-dir: %w", tErr)
		}
		snapshotDir = cleanTarget
	}

	outISO := strings.TrimSpace(opts.OutputISO)
	if outISO == "" {
		isoName := FormatISOName(hostID, opts.Prefix, opts.Mode, time.Now())
		outISO = filepath.Join(snapshotDir, isoName)
	}

	bootCfg := profile.BootConfig(volLabel)
	if profile.Initramfs.Name() == "casper" {
		if casperHost := sanitizeNamePart(hostID.Hostname); casperHost != "" && casperHost != "unknown" {
			bootCfg.KernelArgs = appendCasperHostnameArg(bootCfg.KernelArgs, casperHost)
		}
	}
	if opts.Mode == sys.ModeCrypted {
		bootCfg.KernelArgs = strings.TrimSpace(bootCfg.KernelArgs) + " live-media=/dev/mapper/live-root"
	}

	var riscvInfo *sys.RISCVPlatformInfo
	if runtime.GOARCH == "riscv64" {
		info := sys.DetectRISCVPlatform("/")
		riscvInfo = &info
	}

	return &PreflightReport{
		Profile:     profile,
		Boot:        bootCfg,
		Kernel:      kernel,
		RISCV:       riscvInfo,
		WorkDir:     cleanWork,
		IsoDir:      filepath.Join(snapshotDir, "isodir"),
		OutputISO:   outISO,
		VolumeLabel: volLabel,
		IsoUUID:     isoUUID,
		BootDir:     ResolveBootloadersDir(),
	}, nil
}

// Produce executes the complete live remastering lifecycle under constant Eternit protection.
func Produce(opts ProduceOptions) error {
	if !IsValidIsoUUID(strings.TrimSpace(opts.IsoUUID)) {
		isoUUID, err := GenerateIsoUUID()
		if err != nil {
			return fmt.Errorf("generate ISO UUID: %w", err)
		}
		opts.IsoUUID = isoUUID
	} else {
		opts.IsoUUID = strings.ToLower(strings.TrimSpace(opts.IsoUUID))
	}
	if strings.TrimSpace(opts.VolumeLabel) == "" {
		opts.VolumeLabel = FormatVolID(DetectHostIdentity("/"), opts.Prefix)
	} else {
		opts.VolumeLabel = SanitizeVolID(opts.VolumeLabel)
	}
	if opts.Mode == "" {
		opts.Mode = sys.ModeStandard
	}
	if opts.Compression == "" {
		opts.Compression = sys.RecommendedSquashfsCompression("/")
	}
	if opts.LiveUser == "" {
		opts.LiveUser = "live"
	}
	if opts.LivePass == "" {
		opts.LivePass = "evolution"
	}

	if opts.DryRun {
		var (
			plan *PrerequisitesPlan
			err  error
		)
		if opts.Mode == sys.ModeCrypted {
			plan, err = CheckCryptedPrerequisites("/", runtime.GOARCH)
		} else {
			plan, err = CheckPrerequisites("/", runtime.GOARCH)
		}
		if err != nil {
			return err
		}
		if len(plan.MissingPackages) > 0 {
			fmt.Printf("[dry-run] Missing packages (%s): %s\n", plan.PkgManager.Name(), strings.Join(plan.MissingPackages, ", "))
			if k, kErr := sys.DetectKernel("/"); kErr == nil {
				fmt.Printf("[dry-run] Detected kernel: %s (%s)\n", k.Version, k.VmlinuzPath)
			}
			modeFlag := ""
			if opts.Mode == sys.ModeCrypted {
				modeFlag = " --crypted"
			} else if opts.Mode == sys.ModeClone {
				modeFlag = " --clone"
			}
			fmt.Printf("[dry-run] Run 'sudo eggs produce%s' (or 'sudo eggs produce%s -y') to install them and start the build.\n", modeFlag, modeFlag)
			return nil
		}
	} else {
		// Check and optionally prompt to install ([Y/n] or automatic with -y) missing prerequisites
		if err := EnsurePrerequisitesForMode(runtime.GOARCH, opts.Mode, opts.AssumeYes, false, os.Stdin, os.Stdout); err != nil {
			return err
		}
	}

	report, err := Preflight(opts)
	if err != nil {
		return err
	}
	if opts.Compression == "zstd" && report.Kernel != nil && !report.Kernel.SquashfsZstd {
		fmt.Printf("==> Kernel %s lacks SquashFS zstd support: falling back to --compression xz\n", report.Kernel.Version)
		opts.Compression = "xz"
	}

	printPreflightSummary(report, opts)

	if opts.DryRun {
		fmt.Println("[dry-run] Preflight passed successfully. No mounts performed.")
		return nil
	}

	if os.Geteuid() != 0 {
		return fmt.Errorf("produce requires root privileges (run with sudo)")
	}
	if opts.Mode == sys.ModeCrypted && strings.TrimSpace(opts.LuksPassphrase) == "" {
		return fmt.Errorf("--crypted mode requires a valid LUKS passphrase (set EGGS_LUKS_PASSPHRASE or run in an interactive terminal)")
	}

	// 1. Activate the Eternit guard BEFORE any filesystem operations
	guard, err := sys.StartEternitGuard(report.WorkDir)
	if err != nil {
		return err
	}
	defer guard.Close()

	// Ensure any leftover mounts from previous runs are detached before cleaning staging
	if err := sys.EternitDecontaminate(report.WorkDir); err != nil {
		return err
	}

	// Clean isodir and overlay from any previous builds
	for _, stale := range []string{
		report.IsoDir,
		filepath.Join(report.WorkDir, ".overlay"),
		filepath.Join(report.WorkDir, "liveroot"),
	} {
		_ = os.RemoveAll(stale)
	}
	if err := os.MkdirAll(report.IsoDir, 0755); err != nil {
		return err
	}
	if err := WriteIsoDiskMarkers(report.IsoDir, report.IsoUUID, readPrettyName("/")); err != nil {
		return fmt.Errorf("create .disk markers: %w", err)
	}

	// 2. Isolated liveroot bootstrap (OverlayFS on /usr and /var + physical copies of /etc and /boot)
	fmt.Println("==> [1/7] Preparing isolated environment (liveroot + OverlayFS)...")
	liveRoot, err := sys.BootstrapLiveRoot(sys.BootstrapOptions{
		WorkDir:  report.WorkDir,
		Mode:     opts.Mode,
		UseTmpfs: opts.UseTmpfs,
	})
	if err != nil {
		return fmt.Errorf("bootstrap liveroot: %w", err)
	}

	// 3. Clean package cache inside OverlayFS (does not touch the host cache)
	fmt.Printf("==> [2/7] Cleaning package cache (%s) in liveroot...\n", report.Profile.PkgManager.Name())
	if err := report.Profile.PkgManager.CleanCache(liveRoot); err != nil {
		fmt.Fprintf(os.Stderr, "    cache cleanup warning: %v\n", err)
	}

	// 4. Sanitize system files and configure live user
	fmt.Printf("==> [3/7] Sanitizing system and live identity (mode: %s)...\n", opts.Mode)
	if err := SanitizeLiveSystem(liveRoot, ""); err != nil {
		return fmt.Errorf("sanitize system files: %w", err)
	}
	if opts.Mode == sys.ModeStandard {
		if err := ConfigureStandardLiveUser(liveRoot, LiveUserOptions{
			Username: opts.LiveUser,
			Password: opts.LivePass,
		}); err != nil {
			return fmt.Errorf("configure live user: %w", err)
		}
	}
	if err := krill.ProvisionLiveInstaller(liveRoot, krill.LiveMetadata{
		Mode:            opts.Mode,
		LiveUser:        opts.LiveUser,
		InitramfsDriver: report.Profile.Initramfs.Name(),
	}); err != nil {
		return fmt.Errorf("provision krill in liveroot: %w", err)
	}

	// 5. Copy kernel and build live initramfs using the detected driver
	liveMediaDir := filepath.Join(report.IsoDir, report.Boot.LiveDir)
	if err := os.MkdirAll(liveMediaDir, 0755); err != nil {
		return err
	}

	chrootKernel, err := sys.DetectKernel(liveRoot)
	if err != nil {
		return err
	}
	if opts.Compression == "zstd" && !chrootKernel.SquashfsZstd {
		fmt.Printf("==> Kernel %s lacks SquashFS zstd support: falling back to --compression xz\n", chrootKernel.Version)
		opts.Compression = "xz"
	}

	vmlinuzDest := filepath.Join(liveMediaDir, "vmlinuz")
	initrdDest := filepath.Join(liveMediaDir, report.Boot.InitramfsName)

	fmt.Printf("==> [4/7] Copying kernel (%s) and building initramfs (%s)...\n", chrootKernel.Version, report.Profile.Initramfs.Name())
	if err := sys.CopyFileStreaming(chrootKernel.VmlinuzPath, vmlinuzDest); err != nil {
		return fmt.Errorf("copy vmlinuz: %w", err)
	}
	if opts.Mode == sys.ModeCrypted {
		if err := BuildBellEncryptedInitramfs(liveRoot, chrootKernel.Version, initrdDest); err != nil {
			return fmt.Errorf("build LUKS initramfs (BELL): %w", err)
		}
	} else {
		if err := report.Profile.Initramfs.Build(liveRoot, chrootKernel.Version, initrdDest); err != nil {
			return fmt.Errorf("build initramfs: %w", err)
		}
	}

	// 6. BIOS/UEFI bootloaders, GRUB/ISOLINUX menus, and efi.img FAT image
	fmt.Println("==> [5/7] Staging bootloaders (BIOS/UEFI) and boot menus...")
	bootAssets, err := StageBootloaders(BootMenuParams{
		IsoDir:        report.IsoDir,
		RootDir:       liveRoot,
		VolumeLabel:   report.VolumeLabel,
		IsoUUID:       report.IsoUUID,
		LiveDir:       report.Boot.LiveDir,
		InitramfsName: report.Boot.InitramfsName,
		KernelArgs:    report.Boot.KernelArgs,
		RamKernelArg:  report.Boot.RamKernelArg,
		EnableRamMode: !opts.DisableRamMode,
	})
	if err != nil {
		return fmt.Errorf("stage bootloaders: %w", err)
	}

	// 7. SquashFS compression of liveroot
	// Propagate parent-id (anonymized machine-id of this host) into the ISO and SquashFS
	// for lineage tracking of downstream installations and remasters.
	if opts.Mode != sys.ModeCrypted && !census.ShouldSkip(opts.Anonymous) {
		if parentID, pErr := census.InjectParentIDToLiveRoot(liveRoot); pErr == nil && parentID != "" {
			_ = os.WriteFile(filepath.Join(report.IsoDir, "parent_id"), []byte(parentID+"\n"), 0644)
			_ = os.WriteFile(filepath.Join(liveMediaDir, "parent_id"), []byte(parentID+"\n"), 0644)
		}
	}

	squashDest := filepath.Join(liveMediaDir, report.Boot.SquashFSName)
	fmt.Printf("==> [6/7] Compressing SquashFS (%s) -> %s...\n", opts.Compression, squashDest)
	excludesPath, err := WriteSquashfsExcludeFile(report.WorkDir, opts.Mode, opts.TargetDir, report.IsoDir, report.OutputISO)
	if err != nil {
		return fmt.Errorf("generate excludes.list: %w", err)
	}
	if err := BuildSquashfs(SquashfsOptions{
		LiveRoot:     liveRoot,
		DestFile:     squashDest,
		Algorithm:    opts.Compression,
		Level:        opts.CompressionLevel,
		ExcludesFile: excludesPath,
	}); err != nil {
		return err
	}

	// Unmount liveroot before xorriso/LUKS so the host is already decontaminated during final packing
	if err := sys.EternitDecontaminate(report.WorkDir); err != nil {
		return err
	}

	if opts.Mode == sys.ModeCrypted {
		rootImgDest := filepath.Join(liveMediaDir, "root.img")
		fmt.Printf("==> [6b/7] Encrypting SquashFS into LUKS2 container -> %s...\n", rootImgDest)
		if err := WrapSquashfsInLuks(LuksWrapOptions{
			SquashfsPath: squashDest,
			DestRootImg:  rootImgDest,
			InnerLiveDir: report.Boot.LiveDir,
			Passphrase:   opts.LuksPassphrase,
			Crypto:       opts.LuksConfig,
		}); err != nil {
			return fmt.Errorf("encrypt LUKS2 squashfs: %w", err)
		}
	}

	// 8. Final hybrid ISO image creation
	fmt.Printf("==> [7/7] Building bootable ISO -> %s...\n", report.OutputISO)
	if err := BuildISO(XorrisoOptions{
		SourceDir:   report.IsoDir,
		OutputFile:  report.OutputISO,
		VolumeLabel: report.VolumeLabel,
		IsolinuxBin: bootAssets.IsolinuxBin,
		IsolinuxCat: bootAssets.IsolinuxCat,
		Isohdpfx:    bootAssets.Isohdpfx,
		EfiImg:      bootAssets.EfiImg,
	}); err != nil {
		return err
	}

	if !opts.KeepWork {
		_ = os.RemoveAll(report.IsoDir)
		_ = os.RemoveAll(filepath.Join(report.WorkDir, ".overlay"))
		_ = os.RemoveAll(filepath.Join(report.WorkDir, "liveroot"))
		_ = os.Remove(excludesPath)
	}

	st, err := os.Stat(report.OutputISO)
	if err == nil {
		fmt.Printf("\nISO completed: %s (%.1f MiB)\n", report.OutputISO, float64(st.Size())/(1024*1024))
	}

	if opts.Mode != sys.ModeCrypted {
		census.Send(census.EventOptions{
			Action:      "remaster",
			EggsVersion: opts.AppVersion,
			Anonymous:   opts.Anonymous,
			Clone:       opts.Mode == sys.ModeClone,
			ParentID:    census.DetectParentIDFromSource(""),
		})
	}
	return nil
}

// Destroy safely unmounts all mounts under workDir via Eternit and removes
// the entire workspace nest (workDir, optional targetDir/isodir, and logs).
// Strictly refuses physical removal if even a single mount fails to detach.
func Destroy(workDir string, targetDir string, out io.Writer) error {
	if workDir == "" {
		workDir = "/home/eggs"
	}
	cleanWork, err := sys.ValidateWorkDir(workDir)
	if err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("destroy requires root privileges (run with sudo)")
	}

	fmt.Fprintf(out, "==> Safely unmounting filesystems under %s (Eternit)...\n", cleanWork)
	if err := sys.EternitDecontaminate(cleanWork); err != nil {
		return fmt.Errorf("unmount failed (%w): workspace removal aborted for safety", err)
	}
	remaining, err := sys.FindWorkDirMounts(cleanWork)
	if err != nil {
		return fmt.Errorf("active mount check failed: %w", err)
	}
	if len(remaining) > 0 {
		return fmt.Errorf("mounts still active under %s (%v): workspace removal aborted", cleanWork, remaining)
	}

	if _, err := os.Stat(cleanWork); err == nil {
		fmt.Fprintf(out, "==> Removing workspace nest: %s\n", cleanWork)
		if err := os.RemoveAll(cleanWork); err != nil {
			return fmt.Errorf("remove %s failed: %w", cleanWork, err)
		}
	} else if os.IsNotExist(err) {
		fmt.Fprintf(out, "==> Nest %s is already empty.\n", cleanWork)
	}

	if strings.TrimSpace(targetDir) != "" {
		if cleanTarget, tErr := sys.ValidateWorkDir(targetDir); tErr == nil && cleanTarget != cleanWork {
			targetIsoDir := filepath.Join(cleanTarget, "isodir")
			if _, err := os.Stat(targetIsoDir); err == nil {
				fmt.Fprintf(out, "==> Removing external isodir: %s\n", targetIsoDir)
				_ = os.RemoveAll(targetIsoDir)
			}
		}
	}

	const logPath = "/var/log/penguins-eggs.log"
	if _, err := os.Stat(logPath); err == nil {
		_ = os.Remove(logPath)
	}

	fmt.Fprintln(out, "==> Nest cleared. System clean.")
	return nil
}

func checkRequiredHostTools(mode sys.RemasterMode) error {
	required := []string{"mksquashfs", "xorriso", "mkfs.vfat", "mmd", "mcopy"}
	if mode == sys.ModeCrypted {
		required = append(required, "cryptsetup", "mkfs.ext4")
	}
	searchDirs := []string{"/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin"}

	var missing []string
	for _, bin := range required {
		found := false
		for _, d := range searchDirs {
			st, err := os.Stat(filepath.Join(d, bin))
			if err == nil && !st.IsDir() {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, bin)
		}
	}

	if len(missing) > 0 {
		return fmt.Errorf("missing system tools (%s): on Debian install squashfs-tools, xorriso, dosfstools, mtools", strings.Join(missing, ", "))
	}
	return nil
}

func printPreflightSummary(r *PreflightReport, opts ProduceOptions) {
	bootSrc := r.BootDir
	if bootSrc == "" {
		bootSrc = "native host packages (/usr/lib/grub, /usr/lib/ISOLINUX)"
	}
	fmt.Println("=== Remastering Plan (penguins-eggs) ===")
	fmt.Printf("Profile:          %s + %s\n", r.Profile.PkgManager.Name(), r.Profile.Initramfs.Name())
	if r.Profile.SELinux.Present {
		liveNote := ""
		if r.Profile.SELinux.NeedsLiveDisable() {
			liveNote = " -> Live ISO with selinux=0"
		}
		fmt.Printf("SELinux:          %s%s\n", r.Profile.SELinux.Summary(), liveNote)
		if r.Profile.SELinux.RuntimeMode == detect.SELinuxEnforcing {
			fmt.Println("SELinux Warning:  Host SELinux is in Enforcing mode; if chroot/overlay denials occur, run 'sudo setenforce 0'")
		}
	}
	zstdNote := "squashfs zstd: yes"
	if !r.Kernel.SquashfsZstd {
		zstdNote = "squashfs zstd: no -> xz"
	}
	fmt.Printf("Kernel:           %s (%s) [%s]\n", r.Kernel.Version, r.Kernel.VmlinuzPath, zstdNote)
	if r.RISCV != nil {
		fmt.Printf("RISC-V ISA:       %s\n", r.RISCV.ISASummary())
		fmt.Printf("RISC-V Firmware:  %s\n", r.RISCV.FirmwareSummary())
		if !r.RISCV.UEFI {
			fmt.Println("RISC-V Warning:   Host /sys/firmware/efi is absent; generated Pure-UEFI ISO (BOOTRISCV64.EFI) requires UEFI/BRS firmware to boot and install")
		}
	}
	fmt.Printf("Bootloader src:   %s\n", bootSrc)
	fmt.Printf("Mode:             %s (compression: %s)\n", opts.Mode, opts.Compression)
	if opts.Mode == sys.ModeStandard {
		fmt.Printf("Live user:        %s\n", opts.LiveUser)
	} else if opts.Mode == sys.ModeCrypted {
		norm := opts.LuksConfig.Normalized()
		fmt.Printf("LUKS2 encryption: %s (%d-bit, %s, %s)\n", norm.Cipher, norm.KeySize, norm.Hash, norm.Pbkdf)
	}
	fmt.Printf("WorkDir:          %s\n", r.WorkDir)
	fmt.Printf("ISO UUID:         %s\n", r.IsoUUID)
	fmt.Printf("ISO Output:       %s (volid: %s)\n", r.OutputISO, r.VolumeLabel)
	fmt.Println("========================================")
}

func appendCasperHostnameArg(kernelArgs, hostname string) string {
	hostname = strings.TrimSpace(hostname)
	if hostname == "" {
		return kernelArgs
	}
	fields := strings.Fields(kernelArgs)
	for _, f := range fields {
		if strings.HasPrefix(f, "hostname=") {
			return kernelArgs
		}
	}
	var out []string
	inserted := false
	for _, f := range fields {
		out = append(out, f)
		if !inserted && f == "boot=casper" {
			out = append(out, "hostname="+hostname)
			inserted = true
		}
	}
	if !inserted {
		out = append(out, "hostname="+hostname)
	}
	return strings.Join(out, " ")
}
