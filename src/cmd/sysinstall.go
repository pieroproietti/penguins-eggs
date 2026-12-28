package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"penguins-eggs/src/krill"
)

func runSysinstall(args []string) int {
	// Allow the engine subcommand either before flags (`eggs sysinstall krill --unattended`)
	// or after flags (`eggs sysinstall --unattended krill`), using only stdlib `flag`.
	positionalEngine := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		switch strings.ToLower(args[0]) {
		case "auto", "calamares", "krill":
			positionalEngine = strings.ToLower(args[0])
			args = args[1:]
		}
	}

	fs := flag.NewFlagSet("sysinstall", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Println("Usage:")
		fmt.Println("  sudo eggs sysinstall [auto|calamares|krill] [options]")
		fmt.Println("\nInstall the live system onto local disk storage:")
		fmt.Println("  - with no arguments, automatically selects Calamares (when installed inside an")
		fmt.Println("    active X11/Wayland graphical session) or falls back to the Krill TUI installer;")
		fmt.Println("  - passing 'calamares' or 'krill' forces the requested engine.")
		fmt.Println("\nOptions:")
		fs.PrintDefaults()
		fmt.Println("\nExamples:")
		fmt.Println("  sudo eggs sysinstall")
		fmt.Println("  sudo eggs sysinstall calamares")
		fmt.Println("  sudo eggs sysinstall krill")
		fmt.Println("  sudo eggs sysinstall krill --unattended --fstype btrfs --hostname colibri")
	}

	engineFlag := fs.String("engine", "", "Installer engine: auto, calamares, or krill (default: auto)")
	unattended := fs.Bool("unattended", false, "Non-interactive installation with Krill (WARNING: formats the target disk)")
	unattendedShort := fs.Bool("u", false, "Alias for --unattended")
	device := fs.String("device", "", "Target disk for Krill (e.g. /dev/vda, /dev/sda)")
	fsType := fs.String("fstype", "", "Root filesystem for Krill (ext4, btrfs, xfs, f2fs)")
	swapChoice := fs.String("swap", "none", "Swap mode for Krill (none, small, suspend, file)")
	hostname := fs.String("hostname", "", "Hostname for the installed system (default: current hostname)")
	login := fs.String("user", krill.DefaultKrillUser, "Administrator username in standard mode (Krill)")
	password := fs.String("password", krill.DefaultKrillPass, "User password in standard mode (Krill)")
	rootPassword := fs.String("root-password", "", "Root password for Krill (default: same as user password)")
	autologin := fs.Bool("autologin", true, "Enable automatic login for the new user (Krill)")
	squashPath := fs.String("squashfs", "", "Source SquashFS image path (default: automatic live detection)")
	noPoweroff := fs.Bool("no-poweroff", false, "Do not power off or reboot automatically after --unattended")
	noCountdown := fs.Bool("no-countdown", false, "Skip the initial 3-second countdown in --unattended")
	finalize := fs.Bool("finalize", false, "Finalize an already-extracted system (detect-first: live cleanup, initramfs, and bootloader)")
	targetRoot := fs.String("target-root", "", "Mounted root path of the installed system for --finalize (default: $ROOT or /tmp/calamares-root-*)")
	initramfsFlag := fs.String("initramfs", "", "Initramfs driver for --finalize (e.g. dracut; default: auto-detected)")
	anonymous := fs.Bool("anonymous", false, "Opt out of anonymous census telemetry")
	dryRun := fs.Bool("dry-run", false, "Validate environment, engine, and plan without modifying disks or requiring root")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	// Internal / recovery hook invoked by Calamares (`eggs sysinstall --finalize --target-root @@ROOT@@`)
	if *finalize {
		if !*dryRun && os.Geteuid() != 0 {
			fmt.Fprintln(os.Stderr, "Error in sysinstall --finalize: root privileges are required.")
			return 1
		}
		if err := krill.FinalizeInstalledSystem(krill.FinalizeOptions{
			TargetRoot:      strings.TrimSpace(*targetRoot),
			TargetDevice:    strings.TrimSpace(*device),
			InitramfsDriver: strings.TrimSpace(*initramfsFlag),
			DryRun:          *dryRun,
			Output:          os.Stdout,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "Error finalizing installed system: %v\n", err)
			return 1
		}
		if !*dryRun {
			krill.DispatchSysinstallCensus(strings.TrimSpace(*targetRoot), strings.TrimSpace(*squashPath), AppVersion, *anonymous)
		}
		return 0
	}

	if positionalEngine == "" && fs.NArg() > 0 {
		positionalEngine = strings.ToLower(strings.TrimSpace(fs.Arg(0)))
	}

	reqStr := strings.ToLower(strings.TrimSpace(*engineFlag))
	if reqStr == "" {
		reqStr = positionalEngine
	}
	if reqStr == "" {
		reqStr = string(krill.EngineAuto)
	}

	isUnattended := *unattended || *unattendedShort

	selected, err := krill.SelectEngine(
		krill.InstallerEngine(reqStr),
		isUnattended,
		krill.HasCalamaresBinary(),
		krill.HasActiveDisplay(),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Installer selection error: %v\n", err)
		return 1
	}

	if !krill.IsLive() && strings.TrimSpace(*squashPath) == "" {
		fmt.Fprintln(os.Stderr, "Sysinstall error: the current system is not an active live session (boot from an ISO created with 'eggs produce').")
		return 1
	}

	if !*dryRun && os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "Sysinstall error: root privileges are required (run with 'sudo eggs sysinstall').")
		return 1
	}

	switch selected {
	case krill.EngineCalamares:
		if *dryRun {
			sq := strings.TrimSpace(*squashPath)
			if sq == "" {
				found, fErr := krill.FindSquashfsPath()
				if fErr != nil {
					fmt.Fprintf(os.Stderr, "Calamares preflight error: %v\n", fErr)
					return 1
				}
				sq = found
			}
			tmpCfg, tErr := os.MkdirTemp("", "eggs-calamares-dryrun-")
			if tErr != nil {
				fmt.Fprintf(os.Stderr, "Error creating temp dir: %v\n", tErr)
				return 1
			}
			defer os.RemoveAll(tmpCfg)

			if err := krill.SetupCalamaresConfig(krill.CalamaresOptions{
				ConfigDir:  tmpCfg,
				SquashPath: sq,
				AppVersion: AppVersion,
				Anonymous:  *anonymous,
			}); err != nil {
				fmt.Fprintf(os.Stderr, "Error generating Calamares configuration: %v\n", err)
				return 1
			}
			fmt.Printf("[dry-run] Selected engine: Calamares GUI (squashfs: %s)\n", sq)
			fmt.Println("[dry-run] Calamares configuration validated successfully.")
			return 0
		}

		if err := krill.RunCalamares(krill.CalamaresOptions{
			SquashPath: strings.TrimSpace(*squashPath),
			AppVersion: AppVersion,
			Anonymous:  *anonymous,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "Calamares error: %v\n", err)
			return 1
		}
		return 0

	case krill.EngineKrill:
		krillOpts := krill.KrillOptions{
			Unattended:  isUnattended,
			NoCountdown: *noCountdown,
			NoPoweroff:  *noPoweroff,
			Anonymous:   *anonymous,
			DryRun:      *dryRun,
			Device:      strings.TrimSpace(*device),
			FsType:      strings.TrimSpace(*fsType),
			Swap:        strings.TrimSpace(*swapChoice),
			Hostname:    strings.TrimSpace(*hostname),
			Login:       strings.TrimSpace(*login),
			Fullname:    strings.TrimSpace(*login),
			UserPass:    *password,
			RootPass:    *rootPassword,
			Autologin:   *autologin,
			SquashPath:  strings.TrimSpace(*squashPath),
			AppVersion:  AppVersion,
		}
		var runErr error
		if isUnattended {
			runErr = krill.RunKrillUnattended(krillOpts)
		} else {
			runErr = krill.RunKrillTUI(krillOpts)
		}
		if runErr != nil {
			fmt.Fprintf(os.Stderr, "Krill error: %v\n", runErr)
			return 1
		}
		return 0
	}

	return 1
}
