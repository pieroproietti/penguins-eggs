package main

import (
	"flag"
	"fmt"
	"os"

	"penguins-eggs/src/config"
	"penguins-eggs/src/krill"
	"penguins-eggs/src/ovary"
	"penguins-eggs/src/sys"
)

func runWizard(args []string) int {
	fs := flag.NewFlagSet("wizard", flag.ContinueOnError)
	cfg := config.Load(krill.HasCalamaresBinary())
	defWork := cfg.WorkDir
	if defWork == "" {
		defWork = defaultWorkDir
	}

	workPath := fs.String("path", defWork, "Working directory for live ISO build")
	workDirAlias := fs.String("work-dir", "", "Alias for --path")
	anonymous := fs.Bool("anonymous", cfg.Anonymous, "Opt out of anonymous census telemetry")
	fs.Usage = func() {
		fmt.Println("Usage:")
		fmt.Println("  sudo eggs wizard [--path /home/eggs] [--anonymous]")
		fmt.Println("\nInteractive 3-step wizard to configure remaster mode, compression, and launch ISO production.")
		fmt.Println("\nOptions:")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	destPath := *workPath
	if *workDirAlias != "" {
		destPath = *workDirAlias
	}
	return runRemasterWizard(destPath, *anonymous)
}

func runRemasterWizard(destPath string, anonymous bool) int {
	cfg := config.Load(krill.HasCalamaresBinary())
	if destPath == "" {
		destPath = cfg.WorkDir
	}
	if destPath == "" {
		destPath = defaultWorkDir
	}

	// Step 1/3: Mode selection
	modeOpts := []tuiOption{
		{Label: "Standard Live  (Distributable image: cleans users, history, auth files)", Value: string(sys.ModeStandard)},
		{Label: "System Clone   (Full live backup preserving users, /home, and auth)", Value: string(sys.ModeClone)},
		{Label: "Crypted Clone  (LUKS2-encrypted full system clone — Debian/Devuan live-boot)", Value: string(sys.ModeCrypted)},
	}
	selectedMode, err := tuiSelect("Step 1/3: Select Remaster Mode", modeOpts, 0)
	if err != nil {
		fmt.Println("Wizard annullato.")
		return 0
	}

	// Step 2/3: Compression selection
	compOpts := []tuiOption{
		{Label: "Fast      (Rapid compression, zstd level 1)", Value: "fast"},
		{Label: "Standard  (Balanced compression, zstd level 3)", Value: "standard"},
		{Label: "Maximum   (Highest compression ratio, xz)", Value: "maximum"},
	}
	selectedComp, err := tuiSelect("Step 2/3: Select Compression Level", compOpts, 1)
	if err != nil {
		fmt.Println("Wizard annullato.")
		return 0
	}

	compAlgo := "zstd"
	compLevel := 3
	compDisplay := "Standard (zstd, level 3)"
	switch selectedComp {
	case "fast":
		compAlgo = "zstd"
		compLevel = 1
		compDisplay = "Fast (zstd, level 1)"
	case "standard":
		if cfg.CompressionAlgo != "" {
			compAlgo = cfg.CompressionAlgo
		}
		if cfg.CompressionLevel > 0 {
			compLevel = cfg.CompressionLevel
		}
		compDisplay = fmt.Sprintf("Standard (%s, level %d)", compAlgo, compLevel)
	case "maximum":
		compAlgo = "xz"
		compLevel = 0
		compDisplay = "Maximum (xz)"
	}

	modeDisplay := "Standard Live"
	switch selectedMode {
	case string(sys.ModeClone):
		modeDisplay = "System Clone"
	case string(sys.ModeCrypted):
		modeDisplay = "Crypted Clone (LUKS2)"
	}

	var luksPass string
	luksCfg := ovary.DefaultLuksCryptoConfig()
	if selectedMode == string(sys.ModeCrypted) {
		var lErr error
		luksPass, luksCfg, lErr = promptLuksSettings(false)
		if lErr != nil {
			fmt.Println("Wizard annullato.")
			return 0
		}
	}

	fmt.Println("=== Flight Summary ===")
	fmt.Printf("  Mode:        %s\n", modeDisplay)
	fmt.Printf("  Compression: %s\n", compDisplay)
	fmt.Printf("  Destination: %s\n", destPath)

	confirmed, err := tuiConfirm("Proceed with hatching?", true)
	if err != nil || !confirmed {
		fmt.Println("Remaster annullato.")
		return 0
	}

	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "Errore wizard: la produzione ISO richiede privilegi di root (riesegui con 'sudo eggs wizard').")
		return 1
	}

	opts := ovary.ProduceOptions{
		WorkDir:          destPath,
		TargetDir:        cfg.TargetDir,
		Prefix:           cfg.ISOPrefix,
		Mode:             sys.RemasterMode(selectedMode),
		Compression:      compAlgo,
		CompressionLevel: compLevel,
		DisableRamMode:   !cfg.RamMode,
		LiveUser:         cfg.User,
		LivePass:         cfg.Password,
		LuksPassphrase:   luksPass,
		LuksConfig:       luksCfg,
		UseTmpfs:         true,
		Anonymous:        anonymous || cfg.Anonymous,
		AppVersion:       AppVersion,
	}
	if err := ovary.Produce(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Errore produce: %v\n", err)
		return 1
	}
	return 0
}
