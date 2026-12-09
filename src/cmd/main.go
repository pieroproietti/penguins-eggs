package main

import (
	"fmt"
	"os"

	"penguins-eggs/src/drivers"
	"penguins-eggs/src/system"
)

const defaultWorkDir = "/home/eggs"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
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
	fmt.Println("  eggs [detect] [rootDir]   Rileva PackageManager, InitramfsDriver e BootParams (default: /)")
	fmt.Println("  eggs cleanup [workDir]    Smonta in sicurezza tutti i mount sotto workDir tramite Eternit (default: /home/eggs)")
}
