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

// ProduceOptions configura un ciclo completo di rimasterizzazione ISO live.
type ProduceOptions struct {
	WorkDir          string           // Default: "/home/eggs"
	TargetDir        string           // Directory esterna opzionale per isodir e file .iso
	OutputISO        string           // Percorso file .iso finale (se vuoto, generato in TargetDir o WorkDir)
	Prefix           string           // Prefisso personalizzato opzionale (se vuoto: auto egg-of-<distro>-<codename>-<host>-...)
	VolumeLabel      string           // VolID ISO9660 dinamico (se vuoto: generato da distro/hostname, max 32 char)
	IsoUUID          string           // UUID v4 univoco della singola build (se vuoto: generato all'avvio di Produce)
	Mode             sys.RemasterMode // standard (default), clone o crypted
	Compression      string           // zstd (default), xz, gzip
	CompressionLevel int              // Livello compressione zstd (default: 3)
	DisableRamMode   bool             // Se true, omette la voce menu "RAM mode"
	LiveUser         string           // Default: "live"
	LivePass         string           // Default: "evolution"
	LuksPassphrase   string           // Passphrase LUKS2 in modalità --crypted (mai scritta su disco)
	LuksConfig       LuksCryptoConfig // Configurazione algoritmica LUKS2 in modalità --crypted
	UseTmpfs         bool             // Monta tmpfs su liveroot/tmp
	KeepWork         bool             // Conserva isodir/.overlay dopo la creazione della ISO
	AssumeYes        bool             // Installa automaticamente eventuali prerequisiti mancanti senza chiedere [S/n]
	Anonymous        bool             // Disattiva la telemetria anonima census (--anonymous)
	AppVersion       string           // Versione di penguins-eggs inviata al census
	DryRun           bool             // Esegue solo il preflight di verifica senza montare né richiedere root
}

// PreflightReport riassume tutti gli elementi verificati prima di iniziare i mount.
type PreflightReport struct {
	Profile     *detect.SystemProfile
	Boot        detect.BootParams
	Kernel      *sys.KernelInfo
	WorkDir     string
	IsoDir      string
	OutputISO   string
	VolumeLabel string
	IsoUUID     string
	BootDir     string
}

// Preflight verifica profilo distro, kernel, tool host richiesti e percorsi di output
// senza modificare il sistema né richiedere privilegi di root (usabile anche con --dry-run).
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
			return nil, fmt.Errorf("generazione UUID ISO: %w", uErr)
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
		return nil, fmt.Errorf("%w (suggerimento su Debian: verifica che 'live-boot' e 'live-boot-initramfs-tools' siano installati)", err)
	}

	if opts.Mode == sys.ModeCrypted && profile.Initramfs.Name() != "live-boot" {
		return nil, fmt.Errorf("la modalità --crypted (BELL / LUKS2 live container) è supportata solo su sistemi Debian/Devuan basati su live-boot (driver rilevato: %s)", profile.Initramfs.Name())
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
			return nil, fmt.Errorf("target-dir non valida: %w", tErr)
		}
		snapshotDir = cleanTarget
	}

	outISO := strings.TrimSpace(opts.OutputISO)
	if outISO == "" {
		isoName := FormatISOName(hostID, opts.Prefix, opts.Mode, time.Now())
		outISO = filepath.Join(snapshotDir, isoName)
	}

	bootCfg := profile.BootConfig(volLabel)
	if opts.Mode == sys.ModeCrypted {
		bootCfg.KernelArgs = strings.TrimSpace(bootCfg.KernelArgs) + " live-media=/dev/mapper/live-root"
	}

	return &PreflightReport{
		Profile:     profile,
		Boot:        bootCfg,
		Kernel:      kernel,
		WorkDir:     cleanWork,
		IsoDir:      filepath.Join(snapshotDir, "isodir"),
		OutputISO:   outISO,
		VolumeLabel: volLabel,
		IsoUUID:     isoUUID,
		BootDir:     ResolveBootloadersDir(),
	}, nil
}

// Produce esegue l'intero ciclo di rimasterizzazione live sotto la protezione costante di Eternit.
func Produce(opts ProduceOptions) error {
	if !IsValidIsoUUID(strings.TrimSpace(opts.IsoUUID)) {
		isoUUID, err := GenerateIsoUUID()
		if err != nil {
			return fmt.Errorf("generazione UUID ISO: %w", err)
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
		opts.Compression = "zstd"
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
			fmt.Printf("[dry-run] Pacchetti mancanti (%s): %s\n", plan.PkgManager.Name(), strings.Join(plan.MissingPackages, ", "))
			if k, kErr := sys.DetectKernel("/"); kErr == nil {
				fmt.Printf("[dry-run] Kernel rilevato: %s (%s)\n", k.Version, k.VmlinuzPath)
			}
			modeFlag := ""
			if opts.Mode == sys.ModeCrypted {
				modeFlag = " --crypted"
			} else if opts.Mode == sys.ModeClone {
				modeFlag = " --clone"
			}
			fmt.Printf("[dry-run] Esegui 'sudo eggs produce%s' (o 'sudo eggs produce%s -y') per installarli e avviare la build.\n", modeFlag, modeFlag)
			return nil
		}
	} else {
		// Verifica ed eventuale installazione guidata ([S/n] o automatica con -y) dei prerequisiti mancanti
		if err := EnsurePrerequisitesForMode(runtime.GOARCH, opts.Mode, opts.AssumeYes, false, os.Stdin, os.Stdout); err != nil {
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
	if opts.Mode == sys.ModeCrypted && strings.TrimSpace(opts.LuksPassphrase) == "" {
		return fmt.Errorf("modalità --crypted richiede una passphrase LUKS valida (imposta EGGS_LUKS_PASSPHRASE o esegui in un terminale interattivo)")
	}

	// 1. Attiva la sentinella Eternit PRIMA di qualsiasi operazione sul filesystem
	guard, err := sys.StartEternitGuard(report.WorkDir)
	if err != nil {
		return err
	}
	defer guard.Close()

	// Assicura che eventuali mount residui di run precedenti vengano rimossi prima di pulire staging
	if err := sys.EternitDecontaminate(report.WorkDir); err != nil {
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
	if err := WriteIsoDiskMarkers(report.IsoDir, report.IsoUUID, readPrettyName("/")); err != nil {
		return fmt.Errorf("creazione marcatori .disk: %w", err)
	}

	// 2. Bootstrap isolato di liveroot (OverlayFS su /usr e /var + copie fisiche /etc e /boot)
	fmt.Println("==> [1/7] Preparazione ambiente isolato (liveroot + OverlayFS)...")
	liveRoot, err := sys.BootstrapLiveRoot(sys.BootstrapOptions{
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
	if err := SanitizeLiveSystem(liveRoot, ""); err != nil {
		return fmt.Errorf("sanitizzazione file sistema: %w", err)
	}
	if opts.Mode == sys.ModeStandard {
		if err := ConfigureStandardLiveUser(liveRoot, LiveUserOptions{
			Username: opts.LiveUser,
			Password: opts.LivePass,
		}); err != nil {
			return fmt.Errorf("configurazione utente live: %w", err)
		}
	}
	if err := krill.ProvisionLiveInstaller(liveRoot, krill.LiveMetadata{
		Mode:            opts.Mode,
		LiveUser:        opts.LiveUser,
		InitramfsDriver: report.Profile.Initramfs.Name(),
	}); err != nil {
		return fmt.Errorf("allestimento krill in liveroot: %w", err)
	}

	// 5. Copia kernel e generazione initramfs live tramite il driver rilevato
	liveMediaDir := filepath.Join(report.IsoDir, report.Boot.LiveDir)
	if err := os.MkdirAll(liveMediaDir, 0755); err != nil {
		return err
	}

	chrootKernel, err := sys.DetectKernel(liveRoot)
	if err != nil {
		return err
	}

	vmlinuzDest := filepath.Join(liveMediaDir, "vmlinuz")
	initrdDest := filepath.Join(liveMediaDir, report.Boot.InitramfsName)

	fmt.Printf("==> [4/7] Copia kernel (%s) e build initramfs (%s)...\n", chrootKernel.Version, report.Profile.Initramfs.Name())
	if err := sys.CopyFileStreaming(chrootKernel.VmlinuzPath, vmlinuzDest); err != nil {
		return fmt.Errorf("copia vmlinuz: %w", err)
	}
	if opts.Mode == sys.ModeCrypted {
		if err := BuildBellEncryptedInitramfs(liveRoot, chrootKernel.Version, initrdDest); err != nil {
			return fmt.Errorf("build initramfs LUKS (BELL): %w", err)
		}
	} else {
		if err := report.Profile.Initramfs.Build(liveRoot, chrootKernel.Version, initrdDest); err != nil {
			return fmt.Errorf("build initramfs: %w", err)
		}
	}

	// 6. Bootloader BIOS/UEFI, menu GRUB/ISOLINUX e immagine FAT efi.img
	fmt.Println("==> [5/7] Allestimento bootloader (BIOS/UEFI) e menu di avvio...")
	bootAssets, err := StageBootloaders(BootMenuParams{
		IsoDir:        report.IsoDir,
		RootDir:       liveRoot,
		VolumeLabel:   report.VolumeLabel,
		IsoUUID:       report.IsoUUID,
		LiveDir:       report.Boot.LiveDir,
		InitramfsName: report.Boot.InitramfsName,
		KernelArgs:    report.Boot.KernelArgs,
		EnableRamMode: !opts.DisableRamMode,
	})
	if err != nil {
		return fmt.Errorf("allestimento bootloader: %w", err)
	}

	// 7. Compressione SquashFS di liveroot
	// Propaga il parent-id (machine-id anonimizzato di questo host) nella ISO e nello SquashFS
	// per il tracciamento genealogico delle installazioni e rimasterizzazioni derivate.
	if opts.Mode != sys.ModeCrypted && !census.ShouldSkip(opts.Anonymous) {
		if parentID, pErr := census.InjectParentIDToLiveRoot(liveRoot); pErr == nil && parentID != "" {
			_ = os.WriteFile(filepath.Join(report.IsoDir, "parent_id"), []byte(parentID+"\n"), 0644)
			_ = os.WriteFile(filepath.Join(liveMediaDir, "parent_id"), []byte(parentID+"\n"), 0644)
		}
	}

	squashDest := filepath.Join(liveMediaDir, report.Boot.SquashFSName)
	fmt.Printf("==> [6/7] Compressione SquashFS (%s) -> %s...\n", opts.Compression, squashDest)
	excludesPath, err := WriteSquashfsExcludeFile(report.WorkDir, opts.Mode)
	if err != nil {
		return fmt.Errorf("generazione excludes.list: %w", err)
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

	// Smonta liveroot prima di xorriso/LUKS così l'host è già decontaminato durante il packing finale
	if err := sys.EternitDecontaminate(report.WorkDir); err != nil {
		return err
	}

	if opts.Mode == sys.ModeCrypted {
		rootImgDest := filepath.Join(liveMediaDir, "root.img")
		fmt.Printf("==> [6b/7] Cifratura SquashFS in container LUKS2 -> %s...\n", rootImgDest)
		if err := WrapSquashfsInLuks(LuksWrapOptions{
			SquashfsPath: squashDest,
			DestRootImg:  rootImgDest,
			InnerLiveDir: report.Boot.LiveDir,
			Passphrase:   opts.LuksPassphrase,
			Crypto:       opts.LuksConfig,
		}); err != nil {
			return fmt.Errorf("cifratura LUKS2 squashfs: %w", err)
		}
	}

	// 8. Creazione immagine ISO ibrida finale
	fmt.Printf("==> [7/7] Generazione ISO avviabile -> %s...\n", report.OutputISO)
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
		fmt.Printf("\nISO completata: %s (%.1f MiB)\n", report.OutputISO, float64(st.Size())/(1024*1024))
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

// Destroy smonta in sicurezza tutti i mount sotto workDir tramite Eternit e rimuove
// l'intero nido di lavoro (workDir, eventuale targetDir/isodir e log).
// Rifiuta tassativamente la rimozione fisica se anche un solo mount non è stato sganciato.
func Destroy(workDir string, targetDir string, out io.Writer) error {
	if workDir == "" {
		workDir = "/home/eggs"
	}
	cleanWork, err := sys.ValidateWorkDir(workDir)
	if err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("destroy richiede privilegi di root (esegui con sudo)")
	}

	fmt.Fprintf(out, "==> Smontaggio sicuro dei filesystem sotto %s (Eternit)...\n", cleanWork)
	if err := sys.EternitDecontaminate(cleanWork); err != nil {
		return fmt.Errorf("smontaggio fallito (%w): rimozione workspace annullata per sicurezza", err)
	}
	remaining, err := sys.FindWorkDirMounts(cleanWork)
	if err != nil {
		return fmt.Errorf("verifica mount attivi fallita: %w", err)
	}
	if len(remaining) > 0 {
		return fmt.Errorf("mount ancora attivi sotto %s (%v): rimozione workspace annullata", cleanWork, remaining)
	}

	if _, err := os.Stat(cleanWork); err == nil {
		fmt.Fprintf(out, "==> Rimozione nido di lavoro: %s\n", cleanWork)
		if err := os.RemoveAll(cleanWork); err != nil {
			return fmt.Errorf("rimozione %s fallita: %w", cleanWork, err)
		}
	} else if os.IsNotExist(err) {
		fmt.Fprintf(out, "==> Il nido %s è già vuoto.\n", cleanWork)
	}

	if strings.TrimSpace(targetDir) != "" {
		if cleanTarget, tErr := sys.ValidateWorkDir(targetDir); tErr == nil && cleanTarget != cleanWork {
			targetIsoDir := filepath.Join(cleanTarget, "isodir")
			if _, err := os.Stat(targetIsoDir); err == nil {
				fmt.Fprintf(out, "==> Rimozione isodir esterna: %s\n", targetIsoDir)
				_ = os.RemoveAll(targetIsoDir)
			}
		}
	}

	const logPath = "/var/log/penguins-eggs.log"
	if _, err := os.Stat(logPath); err == nil {
		_ = os.Remove(logPath)
	}

	fmt.Fprintln(out, "==> Nido libero. Sistema pulito.")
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
		return fmt.Errorf("tool di sistema mancanti (%s): su Debian installa squashfs-tools, xorriso, dosfstools, mtools", strings.Join(missing, ", "))
	}
	return nil
}


func printPreflightSummary(r *PreflightReport, opts ProduceOptions) {
	bootSrc := r.BootDir
	if bootSrc == "" {
		bootSrc = "pacchetti nativi host (/usr/lib/grub, /usr/lib/ISOLINUX)"
	}
	fmt.Println("=== Piano di Rimasterizzazione (penguins-eggs) ===")
	fmt.Printf("Profilo:          %s + %s\n", r.Profile.PkgManager.Name(), r.Profile.Initramfs.Name())
	if r.Profile.SELinux.Present {
		liveNote := ""
		if r.Profile.SELinux.NeedsLiveDisable() {
			liveNote = " -> ISO live con selinux=0"
		}
		fmt.Printf("SELinux:          %s%s\n", r.Profile.SELinux.Summary(), liveNote)
		if r.Profile.SELinux.RuntimeMode == detect.SELinuxEnforcing {
			fmt.Println("Avviso SELinux:   SELinux host è in modalità Enforcing; in caso di blocchi in chroot/overlay esegui 'sudo setenforce 0'")
		}
	}
	fmt.Printf("Kernel:           %s (%s)\n", r.Kernel.Version, r.Kernel.VmlinuzPath)
	fmt.Printf("Bootloader src:   %s\n", bootSrc)
	fmt.Printf("Modalità:         %s (compressione: %s)\n", opts.Mode, opts.Compression)
	if opts.Mode == sys.ModeStandard {
		fmt.Printf("Utente live:      %s\n", opts.LiveUser)
	} else if opts.Mode == sys.ModeCrypted {
		norm := opts.LuksConfig.Normalized()
		fmt.Printf("Cifratura LUKS2:  %s (%d-bit, %s, %s)\n", norm.Cipher, norm.KeySize, norm.Hash, norm.Pbkdf)
	}
	fmt.Printf("WorkDir:          %s\n", r.WorkDir)
	fmt.Printf("ISO UUID:         %s\n", r.IsoUUID)
	fmt.Printf("ISO Output:       %s (volid: %s)\n", r.OutputISO, r.VolumeLabel)
	fmt.Println("==================================================")
}
