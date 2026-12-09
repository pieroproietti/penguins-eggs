package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"

	"penguins-eggs/src/drivers"
	"penguins-eggs/src/remaster"
	"penguins-eggs/src/system"
)

const defaultWorkDir = "/home/eggs"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "produce", "remaster":
			runProduce(os.Args[2:])
			return

		case "prerequisites", "deps":
			runPrerequisites(os.Args[2:])
			return

		case "cleanup":
			workDir := defaultWorkDir
			if len(os.Args) > 2 {
				workDir = os.Args[2]
			}
			if err := system.EternitDecontaminate(workDir); err != nil {
				fmt.Fprintf(os.Stderr, "Errore cleanup su %s: %v\n", workDir, err)
				os.Exit(1)
			}
			fmt.Printf("Cleanup completato su %s\n", workDir)
			return

		case "detect":
			targetRoot := "/"
			if len(os.Args) > 2 {
				targetRoot = os.Args[2]
			}
			runDetect(targetRoot)
			return

		case "-h", "--help", "help":
			printUsage()
			return
		}
	}

	targetRoot := "/"
	if len(os.Args) > 1 {
		targetRoot = os.Args[1]
	}
	runDetect(targetRoot)
}

func runProduce(args []string) {
	fs := flag.NewFlagSet("produce", flag.ExitOnError)
	workDir := fs.String("work-dir", defaultWorkDir, "Directory di lavoro temporanea e output ISO")
	outputISO := fs.String("output", "", "Percorso file .iso finale (default: <work-dir>/egg-of-<distro>-<timestamp>.iso)")
	prefix := fs.String("prefix", "egg-of", "Prefisso del nome file ISO")
	compression := fs.String("compression", "zstd", "Algoritmo compressione SquashFS (zstd, xz, gzip)")
	clone := fs.Bool("clone", false, "Modalità clone: preserva utenti e /home dell'host")
	liveUser := fs.String("user", "live", "Nome utente della sessione live (modalità standard)")
	livePass := fs.String("password", "evolution", "Password utente della sessione live (modalità standard)")
	assumeYes := fs.Bool("y", false, "Installa automaticamente eventuali prerequisiti mancanti senza conferma")
	assumeYesLong := fs.Bool("yes", false, "Alias di -y")
	dryRun := fs.Bool("dry-run", false, "Verifica preflight e prerequisiti senza montare né installare nulla")
	keepWork := fs.Bool("keep-work", false, "Conserva la directory isodir al termine della build")
	useTmpfs := fs.Bool("tmpfs", true, "Monta tmpfs su liveroot/tmp durante la build")

	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}

	mode := system.ModeStandard
	if *clone {
		mode = system.ModeClone
	}

	opts := remaster.ProduceOptions{
		WorkDir:     *workDir,
		OutputISO:   *outputISO,
		Prefix:      *prefix,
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
		os.Exit(1)
	}
}

func runPrerequisites(args []string) {
	fs := flag.NewFlagSet("prerequisites", flag.ExitOnError)
	assumeYes := fs.Bool("y", false, "Installa automaticamente senza conferma [S/n]")
	assumeYesLong := fs.Bool("yes", false, "Alias di -y")
	dryRun := fs.Bool("dry-run", false, "Mostra solo i pacchetti mancanti senza installare")
	rootDir := fs.String("root", "/", "Percorso root da ispezionare (solo con --dry-run)")

	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}

	if *rootDir != "/" {
		plan, err := remaster.CheckPrerequisites(*rootDir, runtime.GOARCH)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Errore verifica prerequisiti su %s: %v\n", *rootDir, err)
			os.Exit(1)
		}
		if len(plan.MissingPackages) == 0 {
			fmt.Printf("Tutti i prerequisiti sono presenti in %s (%s).\n", *rootDir, plan.PkgManager.Name())
			return
		}
		fmt.Printf("Pacchetti mancanti in %s (%s): %s\n", *rootDir, plan.PkgManager.Name(), strings.Join(plan.MissingPackages, ", "))
		return
	}

	plan, err := remaster.CheckPrerequisites("/", runtime.GOARCH)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Errore verifica prerequisiti: %v\n", err)
		os.Exit(1)
	}
	if len(plan.MissingPackages) == 0 {
		fmt.Printf("Tutti i prerequisiti sono già soddisfatti (%s).\n", plan.PkgManager.Name())
		return
	}

	if err := remaster.EnsurePrerequisites(runtime.GOARCH, *assumeYes || *assumeYesLong, *dryRun, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "Errore prerequisites: %v\n", err)
		os.Exit(1)
	}
}

func runDetect(targetRoot string) {
	pkgManagers := drivers.DefaultPackageManagers()
	initDrivers := drivers.DefaultInitramfsDrivers()

	profile, err := drivers.DetectProfile(targetRoot, pkgManagers, initDrivers)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Errore rilevamento su %s: %v\n", targetRoot, err)
		os.Exit(1)
	}

	boot := profile.Initramfs.BootConfig("EGGS_LIVE")

	fmt.Printf("Target root:      %s\n", targetRoot)
	fmt.Printf("Package Manager:  %s\n", profile.PkgManager.Name())
	fmt.Printf("Initramfs Driver: %s\n", profile.Initramfs.Name())
	fmt.Println("--- BootParams ---")
	fmt.Printf("LiveDir:          %s\n", boot.LiveDir)
	fmt.Printf("SquashFSName:     %s\n", boot.SquashFSName)
	fmt.Printf("InitramfsName:    %s\n", boot.InitramfsName)
	fmt.Printf("KernelArgs:       %s\n", boot.KernelArgs)
}

func printUsage() {
	fmt.Println("Uso:")
	fmt.Println("  eggs [detect] [rootDir]    Rileva PackageManager, InitramfsDriver e BootParams (default: /)")
	fmt.Println("  eggs produce [opzioni]     Verifica prerequisiti e genera una ISO live avviabile (BIOS/UEFI)")
	fmt.Println("  eggs prerequisites [-y]    Controlla e installa eventuali pacchetti di sistema mancanti")
	fmt.Println("  eggs cleanup [workDir]     Smonta in sicurezza tutti i mount sotto workDir tramite Eternit (default: /home/eggs)")
	fmt.Println("\nOpzioni principali per 'produce':")
	fmt.Println("  -y, --yes                  Installa automaticamente eventuali prerequisiti mancanti senza conferma")
	fmt.Println("  --dry-run                  Esegue solo il preflight senza privilegi di root né modifiche")
	fmt.Println("  --work-dir /home/eggs      Directory di lavoro e output")
	fmt.Println("  --compression zstd         Compressione SquashFS (zstd, xz, gzip)")
	fmt.Println("  --clone                    Preserva utenti e /home dell'host")
	fmt.Println("  --user live                Utente della sessione live (default: live, password: evolution)")
}
