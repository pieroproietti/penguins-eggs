package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"

	"penguins-eggs/src/remaster"
	"penguins-eggs/src/system"
)

func runProduce(args []string) int {
	fs := flag.NewFlagSet("produce", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Println("Uso:")
		fmt.Println("  sudo eggs produce [opzioni]")
		fmt.Println("\nVerifica i prerequisiti e genera una ISO live ibrida (BIOS/UEFI) del sistema corrente")
		fmt.Println("sotto la protezione automatica di Eternit.")
		fmt.Println("\nOpzioni:")
		fs.PrintDefaults()
	}

	workDir := fs.String("work-dir", defaultWorkDir, "Directory di lavoro temporanea e output ISO")
	outputISO := fs.String("output", "", "Percorso file .iso finale (default: <work-dir>/<prefix>-<distro>-<timestamp>.iso)")
	prefix := fs.String("prefix", "egg-of", "Prefisso del nome file ISO")
	volumeLabel := fs.String("label", "EGGS_LIVE", "Etichetta volume ISO9660")
	compression := fs.String("compression", "zstd", "Algoritmo compressione SquashFS (zstd, xz, gzip)")
	clone := fs.Bool("clone", false, "Modalità clone: preserva utenti e /home dell'host")
	liveUser := fs.String("user", "live", "Nome utente della sessione live (modalità standard)")
	livePass := fs.String("password", "evolution", "Password utente della sessione live (modalità standard)")
	assumeYes := fs.Bool("y", false, "Installa automaticamente eventuali prerequisiti mancanti senza conferma")
	assumeYesLong := fs.Bool("yes", false, "Alias di -y")
	dryRun := fs.Bool("dry-run", false, "Verifica preflight e prerequisiti senza montare né richiedere root")
	keepWork := fs.Bool("keep-work", false, "Conserva la directory isodir al termine della build")
	useTmpfs := fs.Bool("tmpfs", true, "Monta tmpfs su liveroot/tmp durante la build")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	mode := system.ModeStandard
	if *clone {
		mode = system.ModeClone
	}

	opts := remaster.ProduceOptions{
		WorkDir:     *workDir,
		OutputISO:   *outputISO,
		Prefix:      *prefix,
		VolumeLabel: *volumeLabel,
		Mode:        mode,
		Compression: *compression,
		LiveUser:    *liveUser,
		LivePass:    *livePass,
		UseTmpfs:    *useTmpfs,
		KeepWork:    *keepWork,
		AssumeYes:   *assumeYes || *assumeYesLong,
		DryRun:      *dryRun,
	}

	if err := remaster.Produce(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Errore produce: %v\n", err)
		return 1
	}
	return 0
}

func runPrerequisites(args []string) int {
	fs := flag.NewFlagSet("prerequisites", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Println("Uso:")
		fmt.Println("  eggs prerequisites [opzioni]")
		fmt.Println("\nControlla i pacchetti di sistema necessari a 'produce' (squashfs-tools, xorriso,")
		fmt.Println("dosfstools, mtools, hook initramfs live, bootloader BIOS/UEFI) e offre di installarli.")
		fmt.Println("\nOpzioni:")
		fs.PrintDefaults()
	}

	assumeYes := fs.Bool("y", false, "Installa automaticamente i pacchetti mancanti senza conferma [S/n]")
	assumeYesLong := fs.Bool("yes", false, "Alias di -y")
	dryRun := fs.Bool("dry-run", false, "Mostra solo i pacchetti mancanti senza installare")
	rootDir := fs.String("root", "/", "Percorso root da ispezionare (sola lettura se diverso da /)")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	if *rootDir != "/" {
		plan, err := remaster.CheckPrerequisites(*rootDir, runtime.GOARCH)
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

	plan, err := remaster.CheckPrerequisites("/", runtime.GOARCH)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Errore verifica prerequisiti: %v\n", err)
		return 1
	}
	if len(plan.MissingPackages) == 0 {
		fmt.Printf("Tutti i prerequisiti sono già soddisfatti (%s).\n", plan.PkgManager.Name())
		return 0
	}

	if err := remaster.EnsurePrerequisites(runtime.GOARCH, *assumeYes || *assumeYesLong, *dryRun, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "Errore prerequisites: %v\n", err)
		return 1
	}
	return 0
}
