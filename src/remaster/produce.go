package remaster

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"penguins-eggs/src/drivers"
	"penguins-eggs/src/sysinstall"
	"penguins-eggs/src/system"
)

// ProduceOptions configura un ciclo completo di rimasterizzazione ISO live.
type ProduceOptions struct {
	WorkDir     string              // Default: "/home/eggs"
	OutputISO   string              // Percorso file .iso finale (se vuoto, generato in WorkDir)
	Prefix      string              // Prefisso nome ISO (default: "egg-of")
	VolumeLabel string              // Label ISO9660 (default: "EGGS_LIVE")
	Mode        system.RemasterMode // standard (default) o clone
	Compression string              // zstd (default), xz, gzip
	LiveUser    string              // Default: "live"
	LivePass    string              // Default: "evolution"
	UseTmpfs    bool                // Monta tmpfs su liveroot/tmp
	KeepWork    bool                // Conserva isodir/.overlay dopo la creazione della ISO
	AssumeYes   bool                // Installa automaticamente eventuali prerequisiti mancanti senza chiedere [S/n]
	DryRun      bool                // Esegue solo il preflight di verifica senza montare né richiedere root
}

// PreflightReport riassume tutti gli elementi verificati prima di iniziare i mount.
type PreflightReport struct {
	Profile     *drivers.SystemProfile
	Boot        drivers.BootParams
	Kernel      *system.KernelInfo
	WorkDir     string
	IsoDir      string
	OutputISO   string
	VolumeLabel string
	BootDir     string
}

// Preflight verifica profilo distro, kernel, tool host richiesti e percorsi di output
// senza modificare il sistema né richiedere privilegi di root (usabile anche con --dry-run).
func Preflight(opts ProduceOptions) (*PreflightReport, error) {
	workDir := opts.WorkDir
	if workDir == "" {
		workDir = "/home/eggs"
	}
	cleanWork, err := system.ValidateWorkDir(workDir)
	if err != nil {
		return nil, err
	}

	volLabel := strings.TrimSpace(opts.VolumeLabel)
	if volLabel == "" {
		volLabel = "EGGS_LIVE"
	}

	profile, err := drivers.DetectProfile("/", drivers.DefaultPackageManagers(), drivers.DefaultInitramfsDrivers())
	if err != nil {
		return nil, fmt.Errorf("%w (suggerimento su Debian: verifica che 'live-boot' e 'live-boot-initramfs-tools' siano installati)", err)
	}

	kernel, err := system.DetectKernel("/")
	if err != nil {
		return nil, err
	}

	if err := checkRequiredHostTools(); err != nil {
		return nil, err
	}

	outISO := strings.TrimSpace(opts.OutputISO)
	if outISO == "" {
		prefix := strings.TrimSpace(opts.Prefix)
		if prefix == "" {
			prefix = "egg-of"
		}
		distroID := readDistroID("/")
		stamp := time.Now().Format("2006-01-02_1504")
		outISO = filepath.Join(cleanWork, fmt.Sprintf("%s-%s-%s.iso", prefix, distroID, stamp))
	}

	return &PreflightReport{
		Profile:     profile,
		Boot:        profile.Initramfs.BootConfig(volLabel),
		Kernel:      kernel,
		WorkDir:     cleanWork,
		IsoDir:      filepath.Join(cleanWork, "isodir"),
		OutputISO:   outISO,
		VolumeLabel: volLabel,
		BootDir:     system.ResolveBootloadersDir(),
	}, nil
}

// Produce esegue l'intero ciclo di rimasterizzazione live sotto la protezione costante di Eternit.
func Produce(opts ProduceOptions) error {
	if opts.Mode == "" {
		opts.Mode = system.ModeStandard
	}
	if opts.Compression == "" {
		opts.Compression = "zstd"
	}
	if opts.LiveUser == "" {
		opts.LiveUser = "live"
	}
	if opts.LivePass == "" {
		opts.LivePass = "evolution"
	}

	if opts.DryRun {
		plan, err := CheckPrerequisites("/", runtime.GOARCH)
		if err != nil {
			return err
		}
		if len(plan.MissingPackages) > 0 {
			fmt.Printf("[dry-run] Pacchetti mancanti (%s): %s\n", plan.PkgManager.Name(), strings.Join(plan.MissingPackages, ", "))
			if k, kErr := system.DetectKernel("/"); kErr == nil {
				fmt.Printf("[dry-run] Kernel rilevato: %s (%s)\n", k.Version, k.VmlinuzPath)
			}
			fmt.Println("[dry-run] Esegui 'sudo ./eggs produce' (o 'sudo ./eggs produce -y') per installarli e avviare la build.")
			return nil
		}
	} else {
		// Verifica ed eventuale installazione guidata ([S/n] o automatica con -y) dei prerequisiti mancanti
		if err := EnsurePrerequisites(runtime.GOARCH, opts.AssumeYes, false, os.Stdin, os.Stdout); err != nil {
			return err
		}
	}

	report, err := Preflight(opts)
	if err != nil {
		return err
	}

	printPreflightSummary(report, opts)

	if opts.DryRun {
		fmt.Println("[dry-run] Preflight superato con successo. Nessun mount eseguito.")
		return nil
	}

	if os.Geteuid() != 0 {
		return fmt.Errorf("produce richiede privilegi di root (esegui con sudo)")
	}

	// 1. Attiva la sentinella Eternit PRIMA di qualsiasi operazione sul filesystem
	guard, err := system.StartEternitGuard(report.WorkDir)
	if err != nil {
		return err
	}
	defer guard.Close()

	// Assicura che eventuali mount residui di run precedenti vengano rimossi prima di pulire staging
	if err := system.EternitDecontaminate(report.WorkDir); err != nil {
		return err
	}

	// Pulisce isodir e overlay da eventuali build precedenti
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

	// 2. Bootstrap isolato di liveroot (OverlayFS su /usr e /var + copie fisiche /etc e /boot)
	fmt.Println("==> [1/7] Preparazione ambiente isolato (liveroot + OverlayFS)...")
	liveRoot, err := system.BootstrapLiveRoot(system.BootstrapOptions{
		WorkDir:  report.WorkDir,
		Mode:     opts.Mode,
		UseTmpfs: opts.UseTmpfs,
	})
	if err != nil {
		return fmt.Errorf("bootstrap liveroot: %w", err)
	}

	// 3. Pulizia cache pacchetti dentro l'OverlayFS (non tocca la cache dell'host)
	fmt.Printf("==> [2/7] Pulizia cache pacchetti (%s) in liveroot...\n", report.Profile.PkgManager.Name())
	if err := report.Profile.PkgManager.CleanCache(liveRoot); err != nil {
		fmt.Fprintf(os.Stderr, "    avviso pulizia cache: %v\n", err)
	}

	// 4. Sanitizzazione file di sistema e configurazione utente live
	fmt.Printf("==> [3/7] Sanitizzazione sistema e identità live (mode: %s)...\n", opts.Mode)
	if err := system.SanitizeLiveSystem(liveRoot, ""); err != nil {
		return fmt.Errorf("sanitizzazione file sistema: %w", err)
	}
	if opts.Mode == system.ModeStandard {
		if err := system.ConfigureStandardLiveUser(liveRoot, system.LiveUserOptions{
			Username: opts.LiveUser,
			Password: opts.LivePass,
		}); err != nil {
			return fmt.Errorf("configurazione utente live: %w", err)
		}
	}
	if err := sysinstall.ProvisionLiveInstaller(liveRoot, sysinstall.LiveMetadata{
		Mode:     opts.Mode,
		LiveUser: opts.LiveUser,
	}); err != nil {
		return fmt.Errorf("allestimento sysinstall in liveroot: %w", err)
	}

	// 5. Copia kernel e generazione initramfs live tramite il driver rilevato
	liveMediaDir := filepath.Join(report.IsoDir, report.Boot.LiveDir)
	if err := os.MkdirAll(liveMediaDir, 0755); err != nil {
		return err
	}

	chrootKernel, err := system.DetectKernel(liveRoot)
	if err != nil {
		return err
	}

	vmlinuzDest := filepath.Join(liveMediaDir, "vmlinuz")
	initrdDest := filepath.Join(liveMediaDir, report.Boot.InitramfsName)

	fmt.Printf("==> [4/7] Copia kernel (%s) e build initramfs (%s)...\n", chrootKernel.Version, report.Profile.Initramfs.Name())
	if err := system.CopyFileStreaming(chrootKernel.VmlinuzPath, vmlinuzDest); err != nil {
		return fmt.Errorf("copia vmlinuz: %w", err)
	}
	if err := report.Profile.Initramfs.Build(liveRoot, chrootKernel.Version, initrdDest); err != nil {
		return fmt.Errorf("build initramfs: %w", err)
	}

	// 6. Bootloader BIOS/UEFI, menu GRUB/ISOLINUX e immagine FAT efi.img
	fmt.Println("==> [5/7] Allestimento bootloader (BIOS/UEFI) e menu di avvio...")
	bootAssets, err := system.StageBootloaders(system.BootMenuParams{
		IsoDir:        report.IsoDir,
		RootDir:       liveRoot,
		VolumeLabel:   report.VolumeLabel,
		LiveDir:       report.Boot.LiveDir,
		InitramfsName: report.Boot.InitramfsName,
		KernelArgs:    report.Boot.KernelArgs,
		EnableRamMode: true,
	})
	if err != nil {
		return fmt.Errorf("allestimento bootloader: %w", err)
	}

	// 7. Compressione SquashFS di liveroot
	squashDest := filepath.Join(liveMediaDir, report.Boot.SquashFSName)
	fmt.Printf("==> [6/7] Compressione SquashFS (%s) -> %s...\n", opts.Compression, squashDest)
	excludesPath, err := system.WriteSquashfsExcludeFile(report.WorkDir, opts.Mode)
	if err != nil {
		return fmt.Errorf("generazione excludes.list: %w", err)
	}
	if err := system.BuildSquashfs(system.SquashfsOptions{
		LiveRoot:     liveRoot,
		DestFile:     squashDest,
		Algorithm:    opts.Compression,
		ExcludesFile: excludesPath,
	}); err != nil {
		return err
	}

	// Smonta liveroot prima di xorriso così l'host è già decontaminato durante il packing ISO
	if err := system.EternitDecontaminate(report.WorkDir); err != nil {
		return err
	}

	// 8. Creazione immagine ISO ibrida finale
	fmt.Printf("==> [7/7] Generazione ISO avviabile -> %s...\n", report.OutputISO)
	if err := system.BuildISO(system.XorrisoOptions{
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
		fmt.Printf("\nISO completata: %s (%.1f MiB)\n", report.OutputISO, float64(st.Size())/(1024*1024))
	}
	return nil
}

func checkRequiredHostTools() error {
	required := []string{"mksquashfs", "xorriso", "mkfs.vfat", "mmd", "mcopy"}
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
		return fmt.Errorf("tool di sistema mancanti (%s): su Debian installa squashfs-tools, xorriso, dosfstools, mtools", strings.Join(missing, ", "))
	}
	return nil
}

func readDistroID(rootDir string) string {
	raw, err := os.ReadFile(filepath.Join(rootDir, "etc/os-release"))
	if err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(ln, "ID=") {
				id := strings.Trim(strings.TrimPrefix(ln, "ID="), "\"'")
				if id != "" {
					return id
				}
			}
		}
	}
	return "linux"
}

func printPreflightSummary(r *PreflightReport, opts ProduceOptions) {
	bootSrc := r.BootDir
	if bootSrc == "" {
		bootSrc = "pacchetti nativi host (/usr/lib/grub, /usr/lib/ISOLINUX)"
	}
	fmt.Println("=== Piano di Rimasterizzazione (penguins-eggs) ===")
	fmt.Printf("Profilo:          %s + %s\n", r.Profile.PkgManager.Name(), r.Profile.Initramfs.Name())
	fmt.Printf("Kernel:           %s (%s)\n", r.Kernel.Version, r.Kernel.VmlinuzPath)
	fmt.Printf("Bootloader src:   %s\n", bootSrc)
	fmt.Printf("Modalità:         %s (compressione: %s)\n", opts.Mode, opts.Compression)
	if opts.Mode == system.ModeStandard {
		fmt.Printf("Utente live:      %s\n", opts.LiveUser)
	}
	fmt.Printf("WorkDir:          %s\n", r.WorkDir)
	fmt.Printf("ISO Output:       %s (label: %s)\n", r.OutputISO, r.VolumeLabel)
	fmt.Println("==================================================")
}
