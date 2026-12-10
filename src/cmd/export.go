package main

import (
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"penguins-eggs/src/config"
	"penguins-eggs/src/sysinstall"
)

const (
	defaultExportHost    = "root@192.168.1.2"
	defaultExportIsoDest = "/var/lib/vz/template/iso/"
	defaultExportPkgDest = "/eggs/"
)

func runExport(args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printExportUsage()
		return 0
	}

	sub := args[0]
	rest := args[1:]

	switch sub {
	case "iso":
		fs := flag.NewFlagSet("export iso", flag.ContinueOnError)
		clean := fs.Bool("clean", false, "Clean old matching ISOs on remote server before exporting")
		host := fs.String("host", defaultExportHost, "Remote SSH user@host")
		dest := fs.String("dest", defaultExportIsoDest, "Remote destination directory")
		fs.Usage = func() {
			fmt.Println("Usage:\n  eggs export iso [--clean] [--host root@192.168.1.2] [--dest /var/lib/vz/template/iso/]")
			fs.PrintDefaults()
		}
		if err := fs.Parse(rest); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		if err := exportLatestISO(*host, *dest, *clean); err != nil {
			fmt.Fprintf(os.Stderr, "Errore export iso: %v\n", err)
			return 1
		}
		return 0

	case "pkg":
		fs := flag.NewFlagSet("export pkg", flag.ContinueOnError)
		clean := fs.Bool("clean", false, "Clean old eggs binaries/artifacts on remote server before exporting")
		host := fs.String("host", defaultExportHost, "Remote SSH user@host")
		dest := fs.String("dest", defaultExportPkgDest, "Remote destination directory")
		binFlag := fs.String("bin", "", "Explicit path to the eggs executable (default: ./eggs or running binary)")
		fs.Usage = func() {
			fmt.Println("Usage:\n  eggs export pkg [--clean] [--host root@192.168.1.2] [--dest /eggs/] [--bin ./eggs]")
			fs.PrintDefaults()
		}
		if err := fs.Parse(rest); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		if err := exportEggsBinary(*binFlag, *host, *dest, *clean); err != nil {
			fmt.Fprintf(os.Stderr, "Errore export pkg: %v\n", err)
			return 1
		}
		return 0

	case "log":
		fs := flag.NewFlagSet("export log", flag.ContinueOnError)
		user := fs.String("user", "artisan", "Destination SSH user")
		userShort := fs.String("u", "", "Alias for --user")
		ip := fs.String("ip", "192.168.1.2", "Destination IP address")
		ipShort := fs.String("i", "", "Alias for --ip")
		dir := fs.String("dir", "/home/artisan", "Destination directory")
		dirShort := fs.String("d", "", "Alias for --dir")
		fs.Usage = func() {
			fmt.Println("Usage:\n  eggs export log [-u artisan] [-i 192.168.1.2] [-d /home/artisan]")
			fs.PrintDefaults()
		}
		if err := fs.Parse(rest); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		u := *user
		if *userShort != "" {
			u = *userShort
		}
		targetIP := *ip
		if *ipShort != "" {
			targetIP = *ipShort
		}
		targetDir := *dir
		if *dirShort != "" {
			targetDir = *dirShort
		}
		if err := exportLogs(u+"@"+targetIP, targetDir); err != nil {
			fmt.Fprintf(os.Stderr, "Errore export log: %v\n", err)
			return 1
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "Unknown export command %q\n\n", sub)
		printExportUsage()
		return 2
	}
}

func printExportUsage() {
	fmt.Println(`Export artifacts (iso, pkg, log) to a remote Proxmox storage

Usage:
  eggs export [command]

Available Commands:
  iso         Export the latest ISO to a remote Proxmox storage
  log         Export logs and configuration to a remote host
  pkg         Export the self-contained eggs executable to Proxmox`)
}

func exportLatestISO(remoteHost, remoteDir string, clean bool) error {
	cfg := config.Load(sysinstall.HasCalamaresBinary())
	prefix := cfg.ISOPrefix
	if prefix == "" {
		prefix = "egg-of"
	}
	pattern := prefix + "-*.iso"

	searchDirs := []string{defaultWorkDir}
	if cfg.WorkDir != "" && cfg.WorkDir != defaultWorkDir {
		searchDirs = append([]string{cfg.WorkDir}, searchDirs...)
	}
	if cfg.TargetDir != "" {
		searchDirs = append(searchDirs, cfg.TargetDir)
	}

	var latestFile string
	var latestTime time.Time
	for _, d := range searchDirs {
		matches, _ := filepath.Glob(filepath.Join(d, pattern))
		for _, m := range matches {
			if st, err := os.Stat(m); err == nil && !st.IsDir() && st.ModTime().After(latestTime) {
				latestTime = st.ModTime()
				latestFile = m
			}
		}
	}
	if latestFile == "" {
		return fmt.Errorf("nessuna ISO trovata con pattern %q in %v", pattern, searchDirs)
	}

	fmt.Printf("==> Ultima ISO rilevata: %s\n", latestFile)
	socketPath := fmt.Sprintf("/tmp/eggs-ssh-mux-%d", os.Getpid())
	_ = exec.Command("ssh", "-M", "-f", "-N", "-o", "ControlPath="+socketPath, remoteHost).Run()
	defer func() {
		_ = exec.Command("ssh", "-O", "exit", "-o", "ControlPath="+socketPath, remoteHost).Run()
		_ = os.Remove(socketPath)
	}()

	if clean {
		rmTarget := strings.TrimRight(remoteDir, "/") + "/" + pattern
		fmt.Printf("==> Pulizia versioni precedenti su %s (%s)...\n", remoteHost, rmTarget)
		_ = exec.Command("ssh", "-o", "ControlPath="+socketPath, remoteHost, "rm -f "+rmTarget).Run()
	}

	fmt.Printf("==> Trasferimento %s -> %s:%s...\n", filepath.Base(latestFile), remoteHost, remoteDir)
	scp := exec.Command("scp", "-o", "ControlPath="+socketPath, latestFile, remoteHost+":"+remoteDir)
	scp.Stdout = os.Stdout
	scp.Stderr = os.Stderr
	if err := scp.Run(); err != nil {
		return fmt.Errorf("scp fallito: %w", err)
	}
	fmt.Println("==> Export ISO completato con successo.")
	return nil
}

func resolveEggsBinary(explicitPath string) (string, error) {
	if strings.TrimSpace(explicitPath) != "" {
		st, err := os.Stat(explicitPath)
		if err != nil {
			return "", fmt.Errorf("eseguibile specificato non trovato (%s): %w", explicitPath, err)
		}
		if st.IsDir() {
			return "", fmt.Errorf("il percorso %s è una directory, non un eseguibile", explicitPath)
		}
		return explicitPath, nil
	}

	// 1. Preferisce ./eggs nella directory corrente (es. appena compilato nel repository)
	if st, err := os.Stat("eggs"); err == nil && !st.IsDir() {
		if abs, aErr := filepath.Abs("eggs"); aErr == nil {
			return abs, nil
		}
		return "eggs", nil
	}

	// 2. Il binario stesso attualmente in esecuzione (es. /usr/bin/eggs)
	if self, err := os.Executable(); err == nil {
		if resolved, rErr := filepath.EvalSymlinks(self); rErr == nil {
			self = resolved
		}
		base := filepath.Base(self)
		if base == "eggs" {
			if st, sErr := os.Stat(self); sErr == nil && !st.IsDir() {
				return self, nil
			}
		}
	}

	// 3. Fallback nel PATH di sistema
	if found, err := exec.LookPath("eggs"); err == nil {
		return found, nil
	}

	return "", fmt.Errorf("eseguibile 'eggs' non trovato (compilalo con './build.sh' o passa --bin <percorso>)")
}

func exportEggsBinary(binOverride, remoteHost, remoteDir string, clean bool) error {
	binPath, err := resolveEggsBinary(binOverride)
	if err != nil {
		return err
	}

	cleanRemoteDir := strings.TrimRight(strings.TrimSpace(remoteDir), "/")
	if cleanRemoteDir == "" {
		cleanRemoteDir = "/eggs"
	}
	remoteFile := cleanRemoteDir + "/eggs"

	fmt.Printf("==> Eseguibile eggs rilevato: %s\n", binPath)

	socketPath := fmt.Sprintf("/tmp/eggs-ssh-mux-pkg-%d", os.Getpid())
	muxArgs := []string{"-o", "ControlMaster=auto", "-o", "ControlPath=" + socketPath, "-o", "ControlPersist=2m"}
	defer func() {
		_ = exec.Command("ssh", "-O", "exit", "-o", "ControlPath="+socketPath, remoteHost).Run()
		_ = os.Remove(socketPath)
	}()

	remotePrep := fmt.Sprintf("mkdir -p %q", cleanRemoteDir)
	if clean {
		fmt.Printf("==> Pulizia versioni precedenti su %s (%s)...\n", remoteHost, cleanRemoteDir)
		remotePrep = fmt.Sprintf("mkdir -p %q && rm -f %q/eggs %q/penguins-eggs*", cleanRemoteDir, cleanRemoteDir, cleanRemoteDir)
	}
	prepArgs := append(append([]string{}, muxArgs...), remoteHost, remotePrep)
	if err := exec.Command("ssh", prepArgs...).Run(); err != nil {
		return fmt.Errorf("preparazione directory remota %s:%s fallita: %w", remoteHost, cleanRemoteDir, err)
	}

	fmt.Printf("==> Invio %s -> %s:%s...\n", binPath, remoteHost, remoteFile)
	scpArgs := append(append([]string{}, muxArgs...), binPath, remoteHost+":"+remoteFile)
	scp := exec.Command("scp", scpArgs...)
	scp.Stdout = os.Stdout
	scp.Stderr = os.Stderr
	if err := scp.Run(); err != nil {
		return fmt.Errorf("trasferimento %s fallito: %w", binPath, err)
	}

	chmodArgs := append(append([]string{}, muxArgs...), remoteHost, fmt.Sprintf("chmod 0755 %q", remoteFile))
	_ = exec.Command("ssh", chmodArgs...).Run()

	fmt.Println("==> Export eseguibile eggs completato.")
	return nil
}

func exportLogs(remoteHost, remoteDir string) error {
	candidates := []struct {
		localPath  string
		remoteName string
	}{
		{"/var/log/penguins-eggs.log", "penguins-eggs.log"},
		{config.CustomYAMLPath, "custom.yaml"},
		{config.CustomExcludePath, "custom.exclude.list"},
	}

	var valid []struct {
		localPath  string
		remoteName string
	}
	for _, c := range candidates {
		if st, err := os.Stat(c.localPath); err == nil && !st.IsDir() {
			valid = append(valid, c)
			fmt.Printf("==> Trovato: %s -> %s\n", c.localPath, c.remoteName)
		}
	}
	if len(valid) == 0 {
		return fmt.Errorf("nessun file di log o configurazione trovato da esportare")
	}

	var script strings.Builder
	fmt.Fprintf(&script, "mkdir -p %q && cd %q || exit 1\n", remoteDir, remoteDir)
	for _, f := range valid {
		fmt.Fprintf(&script, "rm -f %q\nread size\ndd bs=1 count=\"$size\" 2>/dev/null | base64 -d > %q\nread dummy\n", f.remoteName, f.remoteName)
	}

	sshCmd := exec.Command("ssh", remoteHost, script.String())
	sshCmd.Stderr = os.Stderr
	stdin, err := sshCmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := sshCmd.Start(); err != nil {
		return err
	}
	for _, f := range valid {
		raw, rErr := os.ReadFile(f.localPath)
		if rErr != nil {
			_ = stdin.Close()
			return rErr
		}
		enc := base64.StdEncoding.EncodeToString(raw)
		_, _ = fmt.Fprintf(stdin, "%d\n%s\n", len(enc), enc)
	}
	_ = stdin.Close()
	if err := sshCmd.Wait(); err != nil {
		return err
	}
	fmt.Printf("==> %d file esportati in %s:%s.\n", len(valid), remoteHost, remoteDir)
	return nil
}
