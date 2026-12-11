package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"

	"penguins-eggs/src/config"
	"penguins-eggs/src/krill"
	"penguins-eggs/src/ovary"
	"penguins-eggs/src/sys"
)

func runProduce(args []string) int {
	fs := flag.NewFlagSet("produce", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Println("Usage:")
		fmt.Println("  sudo eggs produce [options]")
		fmt.Println("\nStart a system remastering (hybrid BIOS/UEFI bootable live ISO production)")
		fmt.Println("under automatic Eternit mount protection.")
		fmt.Println("\nOptions:")
		fs.PrintDefaults()
	}

	cfg := config.Load(krill.HasCalamaresBinary())
	defWork := cfg.WorkDir
	if defWork == "" {
		defWork = defaultWorkDir
	}
	defPrefix := cfg.ISOPrefix
	defAlgo := cfg.CompressionAlgo
	if defAlgo == "" {
		defAlgo = "zstd"
	}
	defUser := cfg.User
	if defUser == "" {
		defUser = "live"
	}
	defPass := cfg.Password
	if defPass == "" {
		defPass = "evolution"
	}

	workDir := fs.String("work-dir", defWork, "Temporary working directory and default ISO output dir")
	pathAlias := fs.String("path", "", "Alias for --work-dir")
	targetDir := fs.String("target-dir", cfg.TargetDir, "Optional external target directory for isodir and final ISO")
	targetShort := fs.String("t", "", "Alias for --target-dir")
	outputISO := fs.String("output", "", "Explicit output .iso path (default: <work-dir>/egg-of-<distro>-<codename>-<host>-<arch>-<timestamp>.iso)")
	prefix := fs.String("prefix", defPrefix, "Custom ISO filename prefix override (default: auto egg-of-<distro>-<codename>-<host>[-mode]-<arch>)")
	volumeLabel := fs.String("label", "", "Custom ISO9660 volume ID override (default: dynamic from distro/hostname, max 32 chars)")
	compression := fs.String("compression", defAlgo, "SquashFS compression algorithm (zstd, xz, gzip)")
	clone := fs.Bool("clone", false, "Clone mode: preserve host users and /home")
	crypted := fs.Bool("crypted", false, "Crypted clone mode: preserve users and /home inside a LUKS2-encrypted live container (Debian/Devuan)")
	cryptedClone := fs.Bool("cryptedclone", false, "Alias for --crypted (legacy penguins-eggs compatibility)")
	wizard := fs.Bool("wizard", false, "Launch interactive 3-step remastering wizard")
	wizardShort := fs.Bool("w", false, "Alias for --wizard")
	liveUser := fs.String("user", defUser, "Live session username (standard mode)")
	livePass := fs.String("password", defPass, "Live session user password (standard mode)")
	assumeYes := fs.Bool("y", false, "Automatically install any missing prerequisites without confirmation")
	assumeYesLong := fs.Bool("yes", false, "Alias for -y")
	anonymous := fs.Bool("anonymous", cfg.Anonymous, "Opt out of anonymous census telemetry")
	dryRun := fs.Bool("dry-run", false, "Run preflight and prerequisites check without mounting or requiring root")
	keepWork := fs.Bool("keep-work", false, "Keep staging isodir after ISO build")
	useTmpfs := fs.Bool("tmpfs", true, "Mount tmpfs on liveroot/tmp during build")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	resolvedWork := *workDir
	if *pathAlias != "" {
		resolvedWork = *pathAlias
	}
	resolvedTarget := *targetDir
	if *targetShort != "" {
		resolvedTarget = *targetShort
	}

	if *wizard || *wizardShort {
		return runRemasterWizard(resolvedWork, *anonymous)
	}

	isCrypted := *crypted || *cryptedClone
	if *clone && isCrypted {
		fmt.Fprintln(os.Stderr, "Errore produce: i flag --clone e --crypted sono mutuamente esclusivi.")
		return 2
	}

	mode := sys.ModeStandard
	if *clone {
		mode = sys.ModeClone
	} else if isCrypted {
		mode = sys.ModeCrypted
	}

	isAssumeYes := *assumeYes || *assumeYesLong
	var luksPass string
	luksCfg := ovary.DefaultLuksCryptoConfig()
	if isCrypted && !*dryRun {
		var err error
		luksPass, luksCfg, err = promptLuksSettings(isAssumeYes)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Errore configurazione LUKS: %v\n", err)
			return 1
		}
	}

	opts := ovary.ProduceOptions{
		WorkDir:          resolvedWork,
		TargetDir:        resolvedTarget,
		OutputISO:        *outputISO,
		Prefix:           *prefix,
		VolumeLabel:      *volumeLabel,
		Mode:             mode,
		Compression:      *compression,
		CompressionLevel: cfg.CompressionLevel,
		DisableRamMode:   !cfg.RamMode,
		LiveUser:         *liveUser,
		LivePass:         *livePass,
		LuksPassphrase:   luksPass,
		LuksConfig:       luksCfg,
		UseTmpfs:         *useTmpfs,
		KeepWork:         *keepWork,
		AssumeYes:        isAssumeYes,
		Anonymous:        *anonymous,
		AppVersion:       AppVersion,
		DryRun:           *dryRun,
	}

	if err := ovary.Produce(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Errore produce: %v\n", err)
		return 1
	}
	return 0
}

func runPrerequisites(args []string) int {
	fs := flag.NewFlagSet("prerequisites", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Println("Usage:")
		fmt.Println("  eggs prerequisites [options]")
		fmt.Println("\nCheck system packages required for 'produce' (squashfs-tools, xorriso,")
		fmt.Println("dosfstools, mtools, live initramfs hooks, BIOS/UEFI bootloaders) and offer to install them.")
		fmt.Println("\nOptions:")
		fs.PrintDefaults()
	}

	assumeYes := fs.Bool("y", false, "Automatically install missing packages without [S/n] prompt")
	assumeYesLong := fs.Bool("yes", false, "Alias for -y")
	dryRun := fs.Bool("dry-run", false, "Only list missing packages without installing")
	rootDir := fs.String("root", "/", "Root directory to inspect (read-only if different from /)")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	if *rootDir != "/" {
		plan, err := ovary.CheckPrerequisites(*rootDir, runtime.GOARCH)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Errore verifica prerequisiti su %s: %v\n", *rootDir, err)
			return 1
		}
		if len(plan.MissingPackages) == 0 {
			fmt.Printf("Tutti i prerequisiti sono presenti in %s (%s).\n", *rootDir, plan.PkgManager.Name())
			return 0
		}
		fmt.Printf("Pacchetti mancanti in %s (%s): %s\n", *rootDir, plan.PkgManager.Name(), strings.Join(plan.MissingPackages, ", "))
		return 0
	}

	plan, err := ovary.CheckPrerequisites("/", runtime.GOARCH)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Errore verifica prerequisiti: %v\n", err)
		return 1
	}
	if len(plan.MissingPackages) == 0 {
		fmt.Printf("Tutti i prerequisiti sono già soddisfatti (%s).\n", plan.PkgManager.Name())
		return 0
	}

	if err := ovary.EnsurePrerequisites(runtime.GOARCH, *assumeYes || *assumeYesLong, *dryRun, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "Errore prerequisites: %v\n", err)
		return 1
	}
	return 0
}
