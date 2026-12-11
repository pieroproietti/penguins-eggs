package main

import (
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
