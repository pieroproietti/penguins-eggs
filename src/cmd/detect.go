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

// DetectReportJSON rappresenta l'output diagnostico strutturato di `eggs detect --json`.
type DetectReportJSON struct {
	TargetRoot           string   `json:"target_root"`
	Distro               string   `json:"distro"`
	Arch                 string   `json:"arch"`
	PkgManager           string   `json:"pkg_manager"`
	InitramfsDriver      string   `json:"initramfs_driver,omitempty"`
	SELinux              string   `json:"selinux"`
	KernelVersion        string   `json:"kernel_version,omitempty"`
	VmlinuzPath          string   `json:"vmlinuz_path,omitempty"`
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
	Firmware             string   `json:"firmware,omitempty"`
	TableType            string   `json:"table_type,omitempty"`
	Hostname             string   `json:"hostname,omitempty"`
	AutoISOPrefix        string   `json:"auto_iso_prefix,omitempty"`
	Filesystems          []string `json:"filesystems,omitempty"`
	Disks                []string `json:"disks,omitempty"`
}

func runDetect(args []string) int {
	fs := flag.NewFlagSet("detect", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Println("Uso:")
		fmt.Println("  eggs detect [opzioni] [rootDir]")
		fmt.Println("\nEsegue la diagnostica del sistema: driver PackageManager/Initramfs, BootParams,")
		fmt.Println("stato della sessione live, configurazione di rete e dispositivi storage.")
		fmt.Println("\nOpzioni:")
		fs.PrintDefaults()
	}

	rootFlag := fs.String("root", "/", "Directory root da ispezionare (es. / oppure un chroot)")
	volLabel := fs.String("label", "", "Volume ID ISO9660 per l'anteprima dei BootParams (default: dinamico da distro/hostname)")
	asJSON := fs.Bool("json", false, "Emette il report diagnostico completo in formato JSON")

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
		fmt.Fprintf(os.Stderr, "Errore rilevamento su %s: %v\n", targetRoot, pkgErr)
		return 1
	}

	initDrv, initErr := detect.DetectInitramfsDriver(targetRoot, initDrivers)
	if cleanRoot != "/" && initErr != nil {
		fmt.Fprintf(os.Stderr, "Errore rilevamento su %s: %v\n", targetRoot, initErr)
		return 1
	}

	if *asJSON {
		rep := buildDetectReportJSON(targetRoot, cleanRoot, strings.TrimSpace(*volLabel), pkgMgr, initDrv, initErr)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintf(os.Stderr, "Errore serializzazione JSON: %v\n", err)
			return 1
		}
		return 0
	}

	// 1. Driver & BootParams
	fmt.Printf("Target root:      %s\n", targetRoot)
	if distro := readPrettyOSName(targetRoot); distro != "" {
		fmt.Printf("Distribuzione:    %s (%s)\n", distro, runtime.GOARCH)
	}
	fmt.Printf("Package Manager:  %s\n", pkgMgr.Name())
	if initErr == nil {
		fmt.Printf("Initramfs Driver: %s\n", initDrv.Name())
	} else {
		fmt.Printf("Initramfs Driver: (non ancora installato — esegui 'eggs prerequisites')\n")
	}
	selinux := detect.DetectSELinux(targetRoot)
	fmt.Printf("SELinux:          %s\n", selinux.Summary())

	if k, err := sys.DetectKernel(targetRoot); err == nil {
		fmt.Printf("Kernel:           %s (%s)\n", k.Version, k.VmlinuzPath)
	}
	if plan, err := ovary.CheckPrerequisites(targetRoot, runtime.GOARCH); err == nil && len(plan.MissingPackages) > 0 {
		fmt.Printf("Prerequisiti:     mancanti [%s]\n", strings.Join(plan.MissingPackages, ", "))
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

	// 2. Stato Live & Installer
	isLive := krill.IsLiveAt(targetRoot)
	fmt.Println("--- Stato Live ---")
	if isLive {
		fmt.Println("Sessione Live:    sì (ambiente live attivo)")
	} else {
		fmt.Println("Sessione Live:    no (sistema installato o chroot)")
	}
	if sqPath, err := krill.FindSquashfsPathAt(targetRoot); err == nil {
		meta := krill.ReadLiveMetadata(targetRoot, sqPath)
		fmt.Printf("SquashFS Live:    %s\n", sqPath)
		if meta.Mode == sys.ModeStandard && meta.LiveUser != "" {
			fmt.Printf("Modalità Live:    %s (utente temporaneo: %s)\n", meta.Mode, meta.LiveUser)
		} else {
			fmt.Printf("Modalità Live:    %s\n", meta.Mode)
		}
	}

	// Storage e rete dell'host hanno senso solo quando si ispeziona "/"
	if cleanRoot != "/" {
		return 0
	}

	hasCal := krill.HasCalamaresBinary()
	hasDisp := krill.HasActiveDisplay()
	recEngine, _ := krill.SelectEngine(krill.EngineAuto, false, hasCal, hasDisp)
	fmt.Printf("Installer:        %s (calamares=%v, display=%v)\n", recEngine, hasCal, hasDisp)

	// 3. Rete & Defaults di Sistema
	defs := krill.DetectSystemDefaults("")
	fw := "BIOS Legacy"
	if krill.IsUEFI() {
		fw = "UEFI"
	}
	fmt.Println("--- Rete & Sistema ---")
	fmt.Printf("Firmware:         %s (tabella default: %s)\n", fw, krill.DefaultTableType())
	fmt.Printf("Hostname:         %s\n", defs.Hostname)
	fmt.Printf("Localizzazione:   %s | %s/%s | tastiera %s (%s)\n",
		defs.Language, defs.Region, defs.Zone, defs.KbdLayout, defs.KbdModel)
	if defs.NetIface != "" {
		ipInfo := "nessun IPv4 attivo"
		if defs.NetAddress != "" {
			ipInfo = fmt.Sprintf("%s (mask %s)", defs.NetAddress, defs.NetNetmask)
		}
		fmt.Printf("Interfaccia:      %s — %s\n", defs.NetIface, ipInfo)
		if defs.NetGateway != "" || defs.NetDNS != "" {
			fmt.Printf("Gateway / DNS:    gw=%s dns=%s\n", orDash(defs.NetGateway), orDash(defs.NetDNS))
		}
	} else {
		fmt.Println("Interfaccia:      nessuna interfaccia attiva rilevata")
	}

	// 4. Storage
	fmt.Println("--- Storage ---")
	fmt.Printf("Filesystem:       %s\n", strings.Join(krill.AvailableFilesystems(), ", "))
	disks, parts, err := krill.DetectStorage()
	if err != nil {
		fmt.Printf("Dischi:           non rilevabili (%v)\n", err)
		return 0
	}
	if len(disks) == 0 {
		fmt.Println("Dischi target:    nessun disco installabile libero rilevato")
	} else {
		var diskLabels []string
		for _, d := range disks {
			lbl := d.Label()
			if d.IsLive {
				lbl += " [montato]"
			}
			diskLabels = append(diskLabels, lbl)
		}
		fmt.Printf("Dischi target:    %s\n", strings.Join(diskLabels, ", "))
	}

	candRoots := krill.CandidateRootPartitions(parts)
	candEFIs := krill.CandidateEFIPartitions(parts)
	fmt.Printf("Partizioni:       %d totali (%d candidate root, %d ESP UEFI)\n",
		len(parts), len(candRoots), len(candEFIs))

	return 0
}

func readPrettyOSName(rootDir string) string {
	raw, err := os.ReadFile(filepath.Join(rootDir, "etc/os-release"))
	if err != nil {
		return ""
	}
	var pretty, name string
	for _, ln := range strings.Split(string(raw), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(ln), "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch k {
		case "PRETTY_NAME":
			pretty = v
		case "NAME":
			name = v
		}
	}
	if pretty != "" {
		return pretty
	}
	return name
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func buildDetectReportJSON(targetRoot, cleanRoot, volLabel string, pkgMgr detect.PackageManager, initDrv detect.InitramfsDriver, initErr error) DetectReportJSON {
	selinux := detect.DetectSELinux(targetRoot)
	hostID := ovary.DetectHostIdentity(targetRoot)
	rep := DetectReportJSON{
		TargetRoot:           targetRoot,
		Distro:               readPrettyOSName(targetRoot),
		Arch:                 runtime.GOARCH,
		PkgManager:           pkgMgr.Name(),
		SELinux:              selinux.Summary(),
		MissingPrerequisites: []string{},
		IsLive:               krill.IsLiveAt(targetRoot),
		AutoISOPrefix:        strings.TrimRight(ovary.FormatISOPrefix(hostID, "", sys.ModeStandard), "-"),
	}
	if rep.Distro == "" {
		rep.Distro = hostID.Distro
	}
	if k, err := sys.DetectKernel(targetRoot); err == nil {
		rep.KernelVersion = k.Version
		rep.VmlinuzPath = k.VmlinuzPath
	}
	if plan, err := ovary.CheckPrerequisites(targetRoot, runtime.GOARCH); err == nil && len(plan.MissingPackages) > 0 {
		rep.MissingPrerequisites = plan.MissingPackages
	}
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
	if sqPath, err := krill.FindSquashfsPathAt(targetRoot); err == nil {
		meta := krill.ReadLiveMetadata(targetRoot, sqPath)
		rep.LiveSquashFS = sqPath
		rep.LiveMode = string(meta.Mode)
		rep.LiveUser = meta.LiveUser
	}
	if cleanRoot == "/" {
		rep.HasCalamares = krill.HasCalamaresBinary()
		rep.HasDisplay = krill.HasActiveDisplay()
		recEngine, _ := krill.SelectEngine(krill.EngineAuto, false, rep.HasCalamares, rep.HasDisplay)
		rep.RecommendedInstaller = string(recEngine)
		if krill.IsUEFI() {
			rep.Firmware = "UEFI"
		} else {
			rep.Firmware = "BIOS Legacy"
		}
		rep.TableType = krill.DefaultTableType()
		defs := krill.DetectSystemDefaults("")
		rep.Hostname = defs.Hostname
		rep.Filesystems = krill.AvailableFilesystems()
		if disks, _, err := krill.DetectStorage(); err == nil {
			for _, d := range disks {
				lbl := d.Label()
				if d.IsLive {
					lbl += " [montato]"
				}
				rep.Disks = append(rep.Disks, lbl)
			}
		}
	}
	return rep
}
