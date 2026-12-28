package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"penguins-eggs/src/detect"
	"penguins-eggs/src/krill"
	"penguins-eggs/src/ovary"
	"penguins-eggs/src/sys"
)

// DetectReportJSON represents the structured diagnostic output of `eggs detect --json`.
type DetectReportJSON struct {
	TargetRoot           string   `json:"target_root"`
	Distro               string   `json:"distro"`
	Arch                 string   `json:"arch"`
	PkgManager           string   `json:"pkg_manager"`
	InitramfsDriver      string   `json:"initramfs_driver,omitempty"`
	SELinux              string   `json:"selinux"`
	KernelVersion          string   `json:"kernel_version,omitempty"`
	VmlinuzPath            string   `json:"vmlinuz_path,omitempty"`
	SquashfsZstd           bool     `json:"squashfs_zstd"`
	RecommendedCompression string   `json:"recommended_compression,omitempty"`
	MissingPrerequisites []string `json:"missing_prerequisites"`
	VolID                string   `json:"vol_id,omitempty"`
	LiveDir              string   `json:"live_dir,omitempty"`
	SquashFSName         string   `json:"squashfs_name,omitempty"`
	InitramfsName        string   `json:"initramfs_name,omitempty"`
	KernelArgs           string   `json:"kernel_args,omitempty"`
	IsLive               bool     `json:"is_live"`
	LiveSquashFS         string   `json:"live_squashfs,omitempty"`
	LiveMode             string   `json:"live_mode,omitempty"`
	LiveUser             string   `json:"live_user,omitempty"`
	RecommendedInstaller string   `json:"recommended_installer,omitempty"`
	HasCalamares         bool     `json:"has_calamares"`
	HasDisplay           bool     `json:"has_display"`
	Firmware             string                 `json:"firmware,omitempty"`
	TableType            string                 `json:"table_type,omitempty"`
	RISCV                *sys.RISCVPlatformInfo `json:"riscv,omitempty"`
	Hostname             string                 `json:"hostname,omitempty"`
	AutoISOPrefix        string                 `json:"auto_iso_prefix,omitempty"`
	Filesystems          []string               `json:"filesystems,omitempty"`
	Disks                []string               `json:"disks,omitempty"`
}

func runDetect(args []string) int {
	fs := flag.NewFlagSet("detect", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Println("Usage:")
		fmt.Println("  eggs detect [options] [rootDir]")
		fmt.Println("\nRun system diagnostics: PackageManager/Initramfs drivers, BootParams,")
		fmt.Println("live session state, network configuration, and storage devices.")
		fmt.Println("\nOptions:")
		fs.PrintDefaults()
	}

	rootFlag := fs.String("root", "/", "Root directory to inspect (e.g. / or a chroot)")
	volLabel := fs.String("label", "", "ISO9660 volume ID for BootParams preview (default: dynamic from distro/hostname)")
	asJSON := fs.Bool("json", false, "Output the full diagnostic report as JSON")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	targetRoot := *rootFlag
	if fs.NArg() > 0 {
		targetRoot = fs.Arg(0)
	}
	cleanRoot := filepath.Clean(targetRoot)

	pkgManagers := detect.DefaultPackageManagers()
	initDrivers := detect.DefaultInitramfsDrivers()

	pkgMgr, pkgErr := detect.DetectPackageManager(targetRoot, pkgManagers)
	if pkgErr != nil {
		fmt.Fprintf(os.Stderr, "Detection error on %s: %v\n", targetRoot, pkgErr)
		return 1
	}

	initDrv, initErr := detect.DetectInitramfsDriver(targetRoot, initDrivers)
	if cleanRoot != "/" && initErr != nil {
		fmt.Fprintf(os.Stderr, "Detection error on %s: %v\n", targetRoot, initErr)
		return 1
	}

	if *asJSON {
		rep := buildDetectReportJSON(targetRoot, cleanRoot, strings.TrimSpace(*volLabel), pkgMgr, initDrv, initErr)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintf(os.Stderr, "JSON serialization error: %v\n", err)
			return 1
		}
		return 0
	}

	// 1. Drivers & BootParams
	fmt.Printf("Target root:      %s\n", targetRoot)
	if distro := readPrettyOSName(targetRoot); distro != "" {
		fmt.Printf("Distribution:     %s (%s)\n", distro, runtime.GOARCH)
	}
	fmt.Printf("Package Manager:  %s\n", pkgMgr.Name())
	if initErr == nil {
		fmt.Printf("Initramfs Driver: %s\n", initDrv.Name())
	} else {
		fmt.Printf("Initramfs Driver: (not installed yet — run 'eggs prerequisites')\n")
	}
	selinux := detect.DetectSELinux(targetRoot)
	fmt.Printf("SELinux:          %s\n", selinux.Summary())

	if k, err := sys.DetectKernel(targetRoot); err == nil {
		zstdInfo := "squashfs zstd: yes"
		if !k.SquashfsZstd {
			zstdInfo = "squashfs zstd: no -> xz"
		}
		fmt.Printf("Kernel:           %s (%s) [%s]\n", k.Version, k.VmlinuzPath, zstdInfo)
	}
	if plan, err := ovary.CheckPrerequisites(targetRoot, runtime.GOARCH); err == nil && len(plan.MissingPackages) > 0 {
		fmt.Printf("Prerequisites:    missing [%s]\n", strings.Join(plan.MissingPackages, ", "))
	}
	if riscv := detectRISCVIfApplicable(targetRoot); riscv != nil {
		fmt.Printf("RISC-V ISA:       %s\n", riscv.ISASummary())
		fmt.Printf("RISC-V Firmware:  %s\n", riscv.FirmwareSummary())
		if !riscv.UEFI {
			fmt.Println("RISC-V Boot Warn: /sys/firmware/efi absent; ISO booting and 'eggs sysinstall' require UEFI/BRS firmware")
		}
	}

	if initErr == nil {
		resolvedVolID := strings.TrimSpace(*volLabel)
		if resolvedVolID == "" {
			resolvedVolID = ovary.FormatVolID(ovary.DetectHostIdentity(targetRoot), "")
		} else {
			resolvedVolID = ovary.SanitizeVolID(resolvedVolID)
		}
		boot := detect.ApplySELinuxBootParams(initDrv.BootConfig(resolvedVolID), selinux)
		fmt.Println("--- BootParams ---")
		fmt.Printf("VolID:            %s\n", resolvedVolID)
		fmt.Printf("LiveDir:          %s\n", boot.LiveDir)
		fmt.Printf("SquashFSName:     %s\n", boot.SquashFSName)
		fmt.Printf("InitramfsName:    %s\n", boot.InitramfsName)
		fmt.Printf("KernelArgs:       %s\n", boot.KernelArgs)
	}

	// 2. Live Status & Installer
	isLive := krill.IsLiveAt(targetRoot)
	fmt.Println("--- Live Status ---")
	if isLive {
		fmt.Println("Live Session:     yes (active live environment)")
	} else {
		fmt.Println("Live Session:     no (installed system or chroot)")
	}
	var liveMeta krill.LiveMetadata
	if sqPath, err := krill.FindSquashfsPathAt(targetRoot); err == nil {
		liveMeta = krill.ReadLiveMetadata(targetRoot, sqPath)
		fmt.Printf("Live SquashFS:    %s\n", sqPath)
		if liveMeta.Mode == sys.ModeStandard && liveMeta.LiveUser != "" {
			fmt.Printf("Live Mode:        %s (temporary user: %s)\n", liveMeta.Mode, liveMeta.LiveUser)
		} else {
			fmt.Printf("Live Mode:        %s\n", liveMeta.Mode)
		}
	}

	// Host storage and network only apply when inspecting "/"
	if cleanRoot != "/" {
		return 0
	}

	hasCal := krill.HasCalamaresBinary()
	hasDisp := krill.HasActiveDisplay()
	recEngine, _ := krill.SelectEngine(krill.EngineAuto, false, hasCal, hasDisp)
	fmt.Printf("Installer:        %s (calamares=%v, display=%v)\n", recEngine, hasCal, hasDisp)

	// 3. Network & System Defaults
	defs := krill.DetectLiveSystemDefaults(liveMeta)
	fw := krill.FirmwareLabel()
	fmt.Println("--- Network & System ---")
	fmt.Printf("Firmware:         %s (default table: %s)\n", fw, krill.DefaultTableType())
	fmt.Printf("Hostname:         %s\n", defs.Hostname)
	fmt.Printf("Localization:     %s | %s/%s | keyboard %s (%s)\n",
		defs.Language, defs.Region, defs.Zone, defs.KbdLayout, defs.KbdModel)
	if defs.NetIface != "" {
		ipInfo := "no active IPv4"
		if defs.NetAddress != "" {
			ipInfo = fmt.Sprintf("%s (mask %s)", defs.NetAddress, defs.NetNetmask)
		}
		fmt.Printf("Interface:        %s — %s\n", defs.NetIface, ipInfo)
		if defs.NetGateway != "" || defs.NetDNS != "" {
			fmt.Printf("Gateway / DNS:    gw=%s dns=%s\n", orDash(defs.NetGateway), orDash(defs.NetDNS))
		}
	} else {
		fmt.Println("Interface:        no active interface detected")
	}

	// 4. Storage
	fmt.Println("--- Storage ---")
	fmt.Printf("Filesystems:      %s\n", strings.Join(krill.AvailableFilesystems(), ", "))
	disks, parts, err := krill.DetectStorage()
	if err != nil {
		fmt.Printf("Disks:            unavailable (%v)\n", err)
		return 0
	}
	if len(disks) == 0 {
		fmt.Println("Target disks:     no free installable disk detected")
	} else {
		var diskLabels []string
		for _, d := range disks {
			lbl := d.Label()
			if d.IsLive {
				lbl += " [mounted]"
			}
			diskLabels = append(diskLabels, lbl)
		}
		fmt.Printf("Target disks:     %s\n", strings.Join(diskLabels, ", "))
	}

	candRoots := krill.CandidateRootPartitions(parts)
	candEFIs := krill.CandidateEFIPartitions(parts)
	fmt.Printf("Partitions:       %d total (%d root candidates, %d UEFI ESP)\n",
		len(parts), len(candRoots), len(candEFIs))

	return 0
}

func readPrettyOSName(rootDir string) string {
	return sys.ReadOSRelease(rootDir).DisplayName("")
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func detectRISCVIfApplicable(targetRoot string) *sys.RISCVPlatformInfo {
	info := sys.DetectRISCVPlatform(targetRoot)
	if runtime.GOARCH == "riscv64" || info.ISAProfile != sys.RISCVProfileUnknown || strings.HasPrefix(strings.ToLower(info.RawISA), "rv64") {
		return &info
	}
	return nil
}

func buildDetectReportJSON(targetRoot, cleanRoot, volLabel string, pkgMgr detect.PackageManager, initDrv detect.InitramfsDriver, initErr error) DetectReportJSON {
	selinux := detect.DetectSELinux(targetRoot)
	hostID := ovary.DetectHostIdentity(targetRoot)
	rep := DetectReportJSON{
		TargetRoot:             targetRoot,
		Distro:                 readPrettyOSName(targetRoot),
		Arch:                   runtime.GOARCH,
		PkgManager:             pkgMgr.Name(),
		SELinux:                selinux.Summary(),
		SquashfsZstd:           true,
		RecommendedCompression: "zstd",
		MissingPrerequisites:   []string{},
		IsLive:                 krill.IsLiveAt(targetRoot),
		AutoISOPrefix:          strings.TrimRight(ovary.FormatISOPrefix(hostID, "", sys.ModeStandard), "-"),
	}
	if rep.Distro == "" {
		rep.Distro = hostID.Distro
	}
	if k, err := sys.DetectKernel(targetRoot); err == nil {
		rep.KernelVersion = k.Version
		rep.VmlinuzPath = k.VmlinuzPath
		rep.SquashfsZstd = k.SquashfsZstd
		rep.RecommendedCompression = k.RecommendedCompression()
	}
	if plan, err := ovary.CheckPrerequisites(targetRoot, runtime.GOARCH); err == nil && len(plan.MissingPackages) > 0 {
		rep.MissingPrerequisites = plan.MissingPackages
	}
	rep.RISCV = detectRISCVIfApplicable(targetRoot)
	if initErr == nil && initDrv != nil {
		rep.InitramfsDriver = initDrv.Name()
		resolvedVolID := volLabel
		if resolvedVolID == "" {
			resolvedVolID = ovary.FormatVolID(hostID, "")
		} else {
			resolvedVolID = ovary.SanitizeVolID(resolvedVolID)
		}
		boot := detect.ApplySELinuxBootParams(initDrv.BootConfig(resolvedVolID), selinux)
		rep.VolID = resolvedVolID
		rep.LiveDir = boot.LiveDir
		rep.SquashFSName = boot.SquashFSName
		rep.InitramfsName = boot.InitramfsName
		rep.KernelArgs = boot.KernelArgs
	}
	var liveMeta krill.LiveMetadata
	if sqPath, err := krill.FindSquashfsPathAt(targetRoot); err == nil {
		liveMeta = krill.ReadLiveMetadata(targetRoot, sqPath)
		rep.LiveSquashFS = sqPath
		rep.LiveMode = string(liveMeta.Mode)
		rep.LiveUser = liveMeta.LiveUser
	}
	if cleanRoot == "/" {
		rep.HasCalamares = krill.HasCalamaresBinary()
		rep.HasDisplay = krill.HasActiveDisplay()
		recEngine, _ := krill.SelectEngine(krill.EngineAuto, false, rep.HasCalamares, rep.HasDisplay)
		rep.RecommendedInstaller = string(recEngine)
		rep.Firmware = krill.FirmwareLabel()
		rep.TableType = krill.DefaultTableType()
		defs := krill.DetectLiveSystemDefaults(liveMeta)
		rep.Hostname = defs.Hostname
		rep.Filesystems = krill.AvailableFilesystems()
		if disks, _, err := krill.DetectStorage(); err == nil {
			for _, d := range disks {
				lbl := d.Label()
				if d.IsLive {
					lbl += " [mounted]"
				}
				rep.Disks = append(rep.Disks, lbl)
			}
		}
	}
	return rep
}
