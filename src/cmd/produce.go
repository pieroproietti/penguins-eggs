package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"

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

	recAlgo := sys.RecommendedSquashfsCompression("/")
	cfg := config.LoadWithCompression(krill.HasCalamaresBinary(), recAlgo)
	defWork := cfg.WorkDir
	if defWork == "" {
		defWork = defaultWorkDir
	}
	defPrefix := cfg.ISOPrefix
	defAlgo := cfg.CompressionAlgo
	if defAlgo == "" {
		defAlgo = recAlgo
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
	targetDir := fs.String("target-dir", cfg.TargetDir, "Optional external target directory for isodir and final ISO")
	targetShort := fs.String("t", "", "Alias for --target-dir")
	outputISO := fs.String("output", "", "Explicit output .iso path (default: <work-dir>/egg-of-<distro>-<codename>-<host>-<arch>-<timestamp>.iso)")
	prefix := fs.String("prefix", defPrefix, "Custom ISO filename prefix override (default: auto egg-of-<distro>-<codename>-<host>[-mode]-<arch>)")
	volumeLabel := fs.String("label", "", "Custom ISO9660 volume ID override (default: dynamic from distro/hostname, max 32 chars)")
	compression := fs.String("compression", defAlgo, "SquashFS compression algorithm (zstd, xz, gzip)")
	clone := fs.Bool("clone", false, "Clone mode: preserve host users and /home")
	crypted := fs.Bool("crypted", false, "Crypted clone mode: preserve users and /home inside a LUKS2-encrypted live container (Debian/Devuan)")
	liveUser := fs.String("user", defUser, "Live session username (standard mode)")
	livePass := fs.String("password", defPass, "Live session user password (standard mode)")
	assumeYes := fs.Bool("y", false, "Automatically install any missing prerequisites without confirmation")
	assumeYesLong := fs.Bool("yes", false, "Alias for -y")
	anonymous := fs.Bool("anonymous", cfg.Anonymous, "Opt out of anonymous census telemetry")
	dryRun := fs.Bool("dry-run", false, "Run preflight and prerequisites check without mounting or requiring root")
	keepWork := fs.Bool("keep-work", false, "Keep staging isodir after ISO build")
	useTmpfs := fs.Bool("tmpfs", true, "Mount tmpfs on liveroot/tmp during build")
	luksPassStdin := fs.Bool("luks-passphrase-stdin", false, "Read LUKS2 passphrase from first line of stdin (--crypted)")
	abortOnStdinEOF := fs.Bool("abort-on-stdin-eof", false, "Deliver SIGINT to process group when stdin reaches EOF (used by wizard)")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	resolvedWork := *workDir
	resolvedTarget := *targetDir
	if *targetShort != "" {
		resolvedTarget = *targetShort
	}

	if *clone && *crypted {
		fmt.Fprintln(os.Stderr, "Produce error: --clone and --crypted flags are mutually exclusive.")
		return 2
	}

	mode := sys.ModeStandard
	if *clone {
		mode = sys.ModeClone
	} else if *crypted {
		mode = sys.ModeCrypted
	}

	stdinReader := bufio.NewReader(os.Stdin)
	isAssumeYes := *assumeYes || *assumeYesLong
	var luksPass string
	luksCfg := ovary.DefaultLuksCryptoConfig()
	if *crypted && !*dryRun {
		if *luksPassStdin {
			var err error
			luksPass, err = readLuksPassphraseFromReader(stdinReader)
			if err != nil {
				fmt.Fprintf(os.Stderr, "LUKS configuration error: %v\n", err)
				return 1
			}
			printLuksProfileSummary(luksCfg)
		} else {
			var err error
			luksPass, luksCfg, err = promptLuksSettings(isAssumeYes)
			if err != nil {
				fmt.Fprintf(os.Stderr, "LUKS configuration error: %v\n", err)
				return 1
			}
		}
	}

	if *abortOnStdinEOF && !*dryRun {
		stopStdinWatch := startStdinEOFAbortWatcher(stdinReader, func() {
			_ = syscall.Kill(0, syscall.SIGINT)
		})
		defer stopStdinWatch()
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
		fmt.Fprintf(os.Stderr, "Produce error: %v\n", err)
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
		fmt.Println("dosfstools, mtools, git, rsync, live initramfs hooks, BIOS/UEFI bootloaders)")
		fmt.Println("plus optional utilities (sshpass) and offer to install them.")
		fmt.Println("\nOptions:")
		fs.PrintDefaults()
	}

	assumeYes := fs.Bool("y", false, "Automatically install missing packages without [Y/n] prompt")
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
			fmt.Fprintf(os.Stderr, "Error checking prerequisites on %s: %v\n", *rootDir, err)
			return 1
		}
		if len(plan.MissingPackages) == 0 {
			fmt.Printf("All prerequisites are present in %s (%s).\n", *rootDir, plan.PkgManager.Name())
		} else {
			fmt.Printf("Missing packages in %s (%s): %s\n", *rootDir, plan.PkgManager.Name(), strings.Join(plan.MissingPackages, ", "))
		}
		if len(plan.OptionalPackages) > 0 {
			fmt.Printf("Optional packages missing in %s (%s): %s\n", *rootDir, plan.PkgManager.Name(), strings.Join(plan.OptionalPackages, ", "))
		}
		return 0
	}

	plan, err := ovary.CheckPrerequisites("/", runtime.GOARCH)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error checking prerequisites: %v\n", err)
		return 1
	}
	if len(plan.MissingPackages) == 0 && len(plan.OptionalPackages) == 0 {
		fmt.Printf("All prerequisites are already satisfied (%s).\n", plan.PkgManager.Name())
		return 0
	}

	if err := ovary.EnsurePrerequisites(runtime.GOARCH, *assumeYes || *assumeYesLong, *dryRun, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "Prerequisites error: %v\n", err)
		return 1
	}
	return 0
}

func readLuksPassphraseFromReader(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("failed reading LUKS passphrase from stdin: %w", err)
	}
	pass := strings.TrimRight(line, "\r\n")
	if strings.TrimSpace(pass) == "" {
		return "", fmt.Errorf("LUKS passphrase from stdin cannot be empty")
	}
	return pass, nil
}

func startStdinEOFAbortWatcher(r *bufio.Reader, onEOF func()) func() {
	done := make(chan struct{})
	go func() {
		for {
			_, err := r.ReadByte()
			if err != nil {
				select {
				case <-done:
					return
				default:
					if onEOF != nil {
						onEOF()
					}
					return
				}
			}
		}
	}()
	return func() {
		close(done)
	}
}
