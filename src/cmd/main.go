package main

import (
	"flag"
	"fmt"
	"os"

	"penguins-eggs/src/system"
)

// AppVersion identifica la versione del binario (sovrascrivibile via -ldflags "-X main.AppVersion=...").
var AppVersion = "devel"

const defaultWorkDir = "/home/eggs"

func main() {
	os.Exit(dispatch(os.Args[1:]))
}

func dispatch(args []string) int {
	if len(args) == 0 {
		return runDetect(nil)
	}

	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "detect", "status":
		return runDetect(rest)

	case "produce", "remaster":
		return runProduce(rest)

	case "sysinstall", "install", "krill":
		if cmd == "krill" {
			rest = append([]string{"krill"}, rest...)
		}
		return runSysinstall(rest)

	case "prerequisites", "deps":
		return runPrerequisites(rest)

	case "cleanup":
		return runCleanup(rest)

	case "version", "-v", "--version":
		printVersion()
		return 0

	case "help", "-h", "--help":
		if len(rest) > 0 {
			return dispatch([]string{rest[0], "--help"})
		}
		printUsage()
		return 0
	}

	// Compatibilità con `eggs <rootDir>` (es. `eggs testdata/roots/garuda`)
	if st, err := os.Stat(cmd); err == nil && st.IsDir() {
		return runDetect(args)
	}

	fmt.Fprintf(os.Stderr, "Comando sconosciuto: %q\n\n", cmd)
	printUsage()
	return 2
}

func runCleanup(args []string) int {
	fs := flag.NewFlagSet("cleanup", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Println("Uso:")
		fmt.Println("  eggs cleanup [--work-dir /home/eggs] [workDir]")
		fmt.Println("\nSmonta in sicurezza (bottom-up tramite Eternit) tutti i mount attivi sotto workDir.")
		fmt.Println("\nOpzioni:")
		fs.PrintDefaults()
	}
	workDir := fs.String("work-dir", defaultWorkDir, "Directory di lavoro da decontaminare")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	target := *workDir
	if fs.NArg() > 0 {
		target = fs.Arg(0)
	}

	if err := system.EternitDecontaminate(target); err != nil {
		fmt.Fprintf(os.Stderr, "Errore cleanup su %s: %v\n", target, err)
		return 1
	}
	fmt.Printf("Cleanup completato su %s\n", target)
	return 0
}

func printVersion() {
	fmt.Printf("penguins-eggs (eggs) %s\n", AppVersion)
}

func printUsage() {
	printVersion()
	fmt.Println("Sistema universale di rimasterizzazione ISO live e installazione su disco (Go puro, zero dipendenze).")
	fmt.Println("\nUso:")
	fmt.Println("  eggs <comando> [opzioni]")
	fmt.Println("\nComandi principali:")
	fmt.Println("  detect [rootDir]           Diagnostica driver, parametri boot, storage, rete e stato live")
	fmt.Println("  produce [opzioni]          Genera una ISO live avviabile (BIOS/UEFI) dal sistema corrente")
	fmt.Println("  sysinstall [motore] [opz]  Installa il sistema live su disco (Calamares GUI o Krill TUI)")
	fmt.Println("\nComandi di supporto:")
	fmt.Println("  prerequisites [-y]         Verifica e installa i pacchetti host richiesti per produce")
	fmt.Println("  cleanup [workDir]          Smonta in sicurezza eventuali mount residui sotto workDir (Eternit)")
	fmt.Println("  version                    Mostra la versione di eggs")
	fmt.Println("  help [comando]             Mostra questo aiuto o le opzioni di un singolo comando")
	fmt.Println("\nEsempi:")
	fmt.Println("  eggs detect")
	fmt.Println("  eggs produce --dry-run")
	fmt.Println("  sudo eggs produce -y")
	fmt.Println("  sudo eggs sysinstall")
	fmt.Println("  sudo eggs sysinstall krill --unattended")
	fmt.Println("\nUsa \"eggs <comando> --help\" per i dettagli sulle opzioni di ciascun comando.")
}
