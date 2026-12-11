package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"penguins-eggs/src/census"
	"penguins-eggs/src/krill"
)

func runSysinstall(args []string) int {
	// Consente il sottocomando motore sia prima dei flag (`eggs sysinstall krill --unattended`)
	// sia dopo i flag (`eggs sysinstall --unattended krill`), usando solo `flag` della stdlib.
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
		fmt.Println("Uso:")
		fmt.Println("  sudo eggs sysinstall [auto|calamares|krill] [opzioni]")
		fmt.Println("\nInstalla il sistema live su disco fisso:")
		fmt.Println("  - senza argomenti seleziona automaticamente Calamares (se installato con sessione")
		fmt.Println("    grafica X11/Wayland attiva) oppure ripiega sull'installer testuale Krill TUI;")
		fmt.Println("  - specificando 'calamares' o 'krill' forza il motore richiesto.")
		fmt.Println("\nOpzioni:")
		fs.PrintDefaults()
		fmt.Println("\nEsempi:")
		fmt.Println("  sudo eggs sysinstall")
		fmt.Println("  sudo eggs sysinstall calamares")
		fmt.Println("  sudo eggs sysinstall krill")
		fmt.Println("  sudo eggs sysinstall krill --unattended --fstype btrfs --hostname colibri")
	}

	engineFlag := fs.String("engine", "", "Motore installer: auto, calamares o krill (default: auto)")
	unattended := fs.Bool("unattended", false, "Installazione non interattiva con Krill (ATTENZIONE: formatta il disco target)")
	unattendedShort := fs.Bool("u", false, "Alias di --unattended")
	device := fs.String("device", "", "Disco di destinazione per Krill (es. /dev/vda, /dev/sda)")
	fsType := fs.String("fstype", "", "Filesystem root per Krill (ext4, btrfs, xfs, f2fs)")
	swapChoice := fs.String("swap", "none", "Modalità swap per Krill (none, small, suspend, file)")
	hostname := fs.String("hostname", "", "Hostname del sistema installato")
	login := fs.String("user", krill.DefaultKrillUser, "Username amministratore in modalità standard (Krill)")
	password := fs.String("password", krill.DefaultKrillPass, "Password utente in modalità standard (Krill)")
	rootPassword := fs.String("root-password", "", "Password di root per Krill (default: uguale alla password utente)")
	autologin := fs.Bool("autologin", true, "Abilita login automatico per il nuovo utente (Krill)")
	squashPath := fs.String("squashfs", "", "Percorso immagine SquashFS sorgente (default: rilevamento automatico live)")
	noPoweroff := fs.Bool("no-poweroff", false, "Non spegnere/riavviare automaticamente al termine di --unattended")
	noCountdown := fs.Bool("no-countdown", false, "Salta il conto alla rovescia iniziale di 3 secondi in --unattended")
	finalize := fs.Bool("finalize", false, "Finalizza un sistema già estratto (Detect-first: pulizia live, initramfs e bootloader)")
	targetRoot := fs.String("target-root", "", "Percorso mount root del sistema installato per --finalize (default: $ROOT o /tmp/calamares-root-*)")
	initramfsFlag := fs.String("initramfs", "", "Driver initramfs per --finalize (es. dracut; default: auto-rilevato)")
	anonymous := fs.Bool("anonymous", false, "Disattiva l'invio della telemetria anonima census")
	dryRun := fs.Bool("dry-run", false, "Valida ambiente, motore e piano senza modificare dischi né richiedere root")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	// Hook interno / di ripristino invocato da Calamares (`eggs sysinstall --finalize --target-root @@ROOT@@`)
	if *finalize {
		if !*dryRun && os.Geteuid() != 0 {
			fmt.Fprintln(os.Stderr, "Errore sysinstall --finalize: sono richiesti privilegi di root.")
			return 1
		}
		if err := krill.FinalizeInstalledSystem(krill.FinalizeOptions{
			TargetRoot:      strings.TrimSpace(*targetRoot),
			TargetDevice:    strings.TrimSpace(*device),
			InitramfsDriver: strings.TrimSpace(*initramfsFlag),
			DryRun:          *dryRun,
			Output:          os.Stdout,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "Errore finalizzazione sistema installato: %v\n", err)
			return 1
		}
		if !*dryRun {
			krill.DispatchSysinstallCensus(strings.TrimSpace(*targetRoot), strings.TrimSpace(*squashPath), AppVersion, *anonymous)
			_ = os.WriteFile(census.CalamaresCensusMarker, []byte("ok\n"), 0644)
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
		fmt.Fprintf(os.Stderr, "Errore selezione installer: %v\n", err)
		return 1
	}

	if !krill.IsLive() && strings.TrimSpace(*squashPath) == "" {
		fmt.Fprintln(os.Stderr, "Errore sysinstall: il sistema corrente non è una sessione live attiva (avvia dalla ISO generata con 'eggs produce').")
		return 1
	}

	if !*dryRun && os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "Errore sysinstall: sono richiesti privilegi di root (esegui con 'sudo eggs sysinstall').")
		return 1
	}

	switch selected {
	case krill.EngineCalamares:
		if *dryRun {
			sq := strings.TrimSpace(*squashPath)
			if sq == "" {
				found, fErr := krill.FindSquashfsPath()
				if fErr != nil {
					fmt.Fprintf(os.Stderr, "Errore preflight Calamares: %v\n", fErr)
					return 1
				}
				sq = found
			}
			tmpCfg, tErr := os.MkdirTemp("", "eggs-calamares-dryrun-")
			if tErr != nil {
				fmt.Fprintf(os.Stderr, "Errore creazione temp dir: %v\n", tErr)
				return 1
			}
			defer os.RemoveAll(tmpCfg)

			if err := krill.SetupCalamaresConfig(krill.CalamaresOptions{
				ConfigDir:  tmpCfg,
				SquashPath: sq,
				AppVersion: AppVersion,
				Anonymous:  *anonymous,
			}); err != nil {
				fmt.Fprintf(os.Stderr, "Errore generazione configurazione Calamares: %v\n", err)
				return 1
			}
			fmt.Printf("[dry-run] Motore selezionato: Calamares GUI (squashfs: %s)\n", sq)
			fmt.Println("[dry-run] Configurazione Calamares validata con successo.")
			return 0
		}

		if err := krill.RunCalamares(krill.CalamaresOptions{
			SquashPath: strings.TrimSpace(*squashPath),
			AppVersion: AppVersion,
			Anonymous:  *anonymous,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "Errore Calamares: %v\n", err)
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
			fmt.Fprintf(os.Stderr, "Errore Krill: %v\n", runErr)
			return 1
		}
		return 0
	}

	return 1
}
