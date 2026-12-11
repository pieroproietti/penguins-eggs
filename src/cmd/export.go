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
	"penguins-eggs/src/krill"
	"penguins-eggs/src/ovary"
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
		clean := fs.Bool("clean", false, "Clean old matching ISOs (same distro/codename/host/arch) on remote server before exporting")
		host := fs.String("host", defaultExportHost, "Remote SSH user@host")
		dest := fs.String("dest", defaultExportIsoDest, "Remote destination directory")
		prefix := fs.String("prefix", "", "Optional custom ISO prefix override (default: custom.yaml iso_prefix or auto egg-of-<distro>-<codename>-<host>)")
		fs.Usage = func() {
			fmt.Println("Usage:\n  eggs export iso [--clean] [--host root@192.168.1.2] [--dest /var/lib/vz/template/iso/] [--prefix custom]")
			fs.PrintDefaults()
		}
		if err := fs.Parse(rest); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		if err := exportLatestISO(*host, *dest, *prefix, *clean); err != nil {
			fmt.Fprintf(os.Stderr, "Errore export iso: %v\n", err)
			return 1
		}
		return 0

	case "pkg":
		fs := flag.NewFlagSet("export pkg", flag.ContinueOnError)
		clean := fs.Bool("clean", false, "Clean old eggs, chef, and wizard binaries/artifacts on remote server before exporting")
		host := fs.String("host", defaultExportHost, "Remote SSH user@host")
		dest := fs.String("dest", defaultExportPkgDest, "Remote destination directory")
		binFlag := fs.String("bin", "", "Directory containing eggs, chef, and wizard or explicit path to eggs executable (default: local build or installed binaries)")
		fs.Usage = func() {
			fmt.Println("Usage:\n  eggs export pkg [--clean] [--host root@192.168.1.2] [--dest /eggs/] [--bin ./]")
			fs.PrintDefaults()
		}
		if err := fs.Parse(rest); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		if err := exportPkgBinaries(*binFlag, *host, *dest, *clean); err != nil {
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
  pkg         Export the self-contained eggs, chef, and wizard executables to Proxmox`)
}

func exportLatestISO(remoteHost, remoteDir, prefixOverride string, clean bool) error {
	cfg := config.Load(krill.HasCalamaresBinary())
	effectivePrefix := strings.TrimSpace(prefixOverride)
	if effectivePrefix == "" {
		effectivePrefix = strings.TrimSpace(cfg.ISOPrefix)
	}

	hostID := ovary.DetectHostIdentity("/")
	pattern := ovary.FormatISOSearchPattern(hostID, effectivePrefix)
	searchDirs := collectISOSearchDirs(cfg)

	latestFile, err := findLatestLocalISO(searchDirs, pattern)
	if err != nil {
		return err
	}

	fmt.Printf("==> Ultima ISO rilevata: %s\n", latestFile)
	socketPath := fmt.Sprintf("/tmp/eggs-ssh-mux-%d", os.Getpid())
	_ = exec.Command("ssh", "-M", "-f", "-N", "-o", "ControlPath="+socketPath, remoteHost).Run()
	defer func() {
		_ = exec.Command("ssh", "-O", "exit", "-o", "ControlPath="+socketPath, remoteHost).Run()
		_ = os.Remove(socketPath)
	}()

	if clean {
		displayTarget, rmCmd := buildRemoteCleanISOCommand(remoteDir, pattern)
		fmt.Printf("==> Pulizia versioni precedenti su %s (%s)...\n", remoteHost, displayTarget)
		_ = exec.Command("ssh", "-o", "ControlPath="+socketPath, remoteHost, rmCmd).Run()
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

func collectISOSearchDirs(cfg config.Settings) []string {
	var dirs []string
	addUnique := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		for _, existing := range dirs {
			if existing == clean {
				return
			}
		}
		dirs = append(dirs, clean)
	}
	addUnique(cfg.WorkDir)
	addUnique(defaultWorkDir)
	addUnique(cfg.TargetDir)
	return dirs
}

func findLatestLocalISO(searchDirs []string, pattern string) (string, error) {
	var latestFile string
	var latestTime time.Time
	for _, d := range searchDirs {
		matches, _ := filepath.Glob(filepath.Join(d, pattern))
		for _, m := range matches {
			if st, err := os.Stat(m); err == nil && !st.IsDir() && (latestFile == "" || st.ModTime().After(latestTime)) {
				latestTime = st.ModTime()
				latestFile = m
			}
		}
	}
	if latestFile == "" {
		return "", fmt.Errorf("nessuna ISO trovata con pattern %q in %v", pattern, searchDirs)
	}
	return latestFile, nil
}

func buildRemoteCleanISOCommand(remoteDir, pattern string) (displayTarget string, sshCmd string) {
	cleanDir := strings.TrimRight(strings.TrimSpace(remoteDir), "/")
	if cleanDir == "" {
		cleanDir = strings.TrimRight(defaultExportIsoDest, "/")
	}
	displayTarget = cleanDir + "/" + pattern
	quotedDir := shellQuoteLiteralPath(cleanDir)
	return displayTarget, "rm -f " + quotedDir + "/" + pattern
}

func shellQuoteLiteralPath(p string) string {
	safe := true
	for _, r := range p {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '/' || r == '.' || r == '_' || r == '-') {
			safe = false
			break
		}
	}
	if safe && p != "" {
		return p
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}

var exportPkgBinaryNames = []string{"eggs", "chef", "wizard"}

type pkgBinaryTarget struct {
	Name      string
	LocalPath string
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
		if abs, aErr := filepath.Abs(explicitPath); aErr == nil {
			return abs, nil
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

func resolveCompanionBinary(name, preferredDir string) (string, error) {
	// 1. Stessa directory del binario eggs selezionato (es. repo root, /usr/bin o dist/linux-*)
	if strings.TrimSpace(preferredDir) != "" {
		cand := filepath.Join(preferredDir, name)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			if abs, aErr := filepath.Abs(cand); aErr == nil {
				return abs, nil
			}
			return cand, nil
		}
	}

	// 2. Directory corrente (./chef, ./wizard)
	if st, err := os.Stat(name); err == nil && !st.IsDir() {
		if abs, aErr := filepath.Abs(name); aErr == nil {
			return abs, nil
		}
		return name, nil
	}

	// 3. Fratello dell'eseguibile attualmente in esecuzione
	if self, err := os.Executable(); err == nil {
		if resolved, rErr := filepath.EvalSymlinks(self); rErr == nil {
			self = resolved
		}
		cand := filepath.Join(filepath.Dir(self), name)
		if st, sErr := os.Stat(cand); sErr == nil && !st.IsDir() {
			return cand, nil
		}
	}

	// 4. Fallback nel PATH di sistema
	if found, err := exec.LookPath(name); err == nil {
		return found, nil
	}

	return "", fmt.Errorf("eseguibile %q non trovato (compilalo con './build.sh' o 'make', oppure passa --bin <directory>)", name)
}

func resolvePkgBinaries(binOverride string) ([]pkgBinaryTarget, error) {
	trimmed := strings.TrimSpace(binOverride)
	if trimmed != "" {
		st, err := os.Stat(trimmed)
		if err != nil {
			return nil, fmt.Errorf("percorso specificato non trovato (%s): %w", trimmed, err)
		}
		if st.IsDir() {
			targets := make([]pkgBinaryTarget, 0, len(exportPkgBinaryNames))
			for _, name := range exportPkgBinaryNames {
				cand := filepath.Join(trimmed, name)
				cst, cErr := os.Stat(cand)
				if cErr != nil || cst.IsDir() {
					return nil, fmt.Errorf("eseguibile %q non trovato nella directory %s", name, trimmed)
				}
				if abs, aErr := filepath.Abs(cand); aErr == nil {
					cand = abs
				}
				targets = append(targets, pkgBinaryTarget{Name: name, LocalPath: cand})
			}
			return targets, nil
		}
	}

	eggsPath, err := resolveEggsBinary(trimmed)
	if err != nil {
		return nil, err
	}
	preferredDir := filepath.Dir(eggsPath)

	targets := make([]pkgBinaryTarget, 0, len(exportPkgBinaryNames))
	targets = append(targets, pkgBinaryTarget{Name: "eggs", LocalPath: eggsPath})
	for _, name := range exportPkgBinaryNames[1:] {
		compPath, cErr := resolveCompanionBinary(name, preferredDir)
		if cErr != nil {
			return nil, cErr
		}
		targets = append(targets, pkgBinaryTarget{Name: name, LocalPath: compPath})
	}
	return targets, nil
}

func normalizeRemotePkgDir(remoteDir string) string {
	cleanRemoteDir := strings.TrimRight(strings.TrimSpace(remoteDir), "/")
	if cleanRemoteDir == "" {
		return "/eggs"
	}
	return cleanRemoteDir
}

func buildRemotePrepPkgCommand(remoteDir string, clean bool) (cleanDir string, sshCmd string) {
	cleanDir = normalizeRemotePkgDir(remoteDir)
	quotedDir := shellQuoteLiteralPath(cleanDir)
	if !clean {
		return cleanDir, "mkdir -p " + quotedDir
	}
	return cleanDir, fmt.Sprintf(
		"mkdir -p %s && rm -f %s/eggs %s/chef %s/wizard %s/penguins-eggs*",
		quotedDir, quotedDir, quotedDir, quotedDir, quotedDir,
	)
}

func buildRemoteChmodPkgCommand(remoteDir string) string {
	cleanDir := normalizeRemotePkgDir(remoteDir)
	quotedDir := shellQuoteLiteralPath(cleanDir)
	return fmt.Sprintf("chmod 0755 %s/eggs %s/chef %s/wizard", quotedDir, quotedDir, quotedDir)
}

func exportPkgBinaries(binOverride, remoteHost, remoteDir string, clean bool) error {
	targets, err := resolvePkgBinaries(binOverride)
	if err != nil {
		return err
	}

	cleanRemoteDir, remotePrep := buildRemotePrepPkgCommand(remoteDir, clean)

	for _, t := range targets {
		fmt.Printf("==> Eseguibile %s rilevato: %s\n", t.Name, t.LocalPath)
	}

	socketPath := fmt.Sprintf("/tmp/eggs-ssh-mux-pkg-%d", os.Getpid())
	muxArgs := []string{"-o", "ControlMaster=auto", "-o", "ControlPath=" + socketPath, "-o", "ControlPersist=2m"}
	defer func() {
		_ = exec.Command("ssh", "-O", "exit", "-o", "ControlPath="+socketPath, remoteHost).Run()
		_ = os.Remove(socketPath)
	}()

	if clean {
		fmt.Printf("==> Pulizia versioni precedenti su %s (%s)...\n", remoteHost, cleanRemoteDir)
	}
	prepArgs := append(append([]string{}, muxArgs...), remoteHost, remotePrep)
	if err := exec.Command("ssh", prepArgs...).Run(); err != nil {
		return fmt.Errorf("preparazione directory remota %s:%s fallita: %w", remoteHost, cleanRemoteDir, err)
	}

	for _, t := range targets {
		remoteFile := cleanRemoteDir + "/" + t.Name
		fmt.Printf("==> Invio %s -> %s:%s...\n", t.LocalPath, remoteHost, remoteFile)
		scpArgs := append(append([]string{}, muxArgs...), t.LocalPath, remoteHost+":"+remoteFile)
		scp := exec.Command("scp", scpArgs...)
		scp.Stdout = os.Stdout
		scp.Stderr = os.Stderr
		if err := scp.Run(); err != nil {
			return fmt.Errorf("trasferimento %s fallito: %w", t.LocalPath, err)
		}
	}

	chmodArgs := append(append([]string{}, muxArgs...), remoteHost, buildRemoteChmodPkgCommand(cleanRemoteDir))
	if err := exec.Command("ssh", chmodArgs...).Run(); err != nil {
		return fmt.Errorf("impostazione permessi eseguibili remoti fallita: %w", err)
	}

	fmt.Println("==> Export eseguibili (eggs, chef, wizard) completato.")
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
