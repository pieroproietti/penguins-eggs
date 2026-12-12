package main

import (
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
		clean := fs.Bool("clean", false, "Clean old eggs-setup packages and binaries on remote server before exporting")
		host := fs.String("host", defaultExportHost, "Remote SSH user@host")
		dest := fs.String("dest", defaultExportPkgDest, "Remote destination directory")
		binFlag := fs.String("bin", "", "Path to the eggs-setup installer package or directory containing it (default: ./eggs-setup)")
		fs.Usage = func() {
			fmt.Println("Usage:\n  eggs export pkg [--clean] [--host root@192.168.1.2] [--dest /eggs/] [--bin ./eggs-setup]")
			fs.PrintDefaults()
		}
		if err := fs.Parse(rest); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		if err := exportSetupPackage(*binFlag, *host, *dest, *clean); err != nil {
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
  pkg         Export the self-contained eggs-setup installer package to Proxmox`)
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

const exportPkgDefaultName = "eggs-setup"

type pkgBinaryTarget struct {
	Name      string
	LocalPath string
}

func resolveSetupPackage(binOverride string) (pkgBinaryTarget, error) {
	archSetupName := exportPkgDefaultName + "-" + runtime.GOARCH
	trimmed := strings.TrimSpace(binOverride)

	if trimmed != "" {
		st, err := os.Stat(trimmed)
		if err != nil {
			return pkgBinaryTarget{}, fmt.Errorf("percorso specificato non trovato (%s): %w", trimmed, err)
		}
		if !st.IsDir() {
			localPath := trimmed
			if abs, aErr := filepath.Abs(trimmed); aErr == nil {
				localPath = abs
			}
			return pkgBinaryTarget{
				Name:      filepath.Base(localPath),
				LocalPath: localPath,
			}, nil
		}

		for _, candName := range []string{exportPkgDefaultName, archSetupName} {
			cand := filepath.Join(trimmed, candName)
			if cst, cErr := os.Stat(cand); cErr == nil && !cst.IsDir() {
				if abs, aErr := filepath.Abs(cand); aErr == nil {
					cand = abs
				}
				return pkgBinaryTarget{Name: exportPkgDefaultName, LocalPath: cand}, nil
			}
		}
		return pkgBinaryTarget{}, fmt.Errorf("pacchetto %q (o %q) non trovato nella directory %s (compilalo con 'make setup')", exportPkgDefaultName, archSetupName, trimmed)
	}

	candidates := []string{
		exportPkgDefaultName,
		archSetupName,
		filepath.Join("dist", exportPkgDefaultName),
		filepath.Join("dist", archSetupName),
	}
	if self, err := os.Executable(); err == nil {
		if resolved, rErr := filepath.EvalSymlinks(self); rErr == nil {
			self = resolved
		}
		selfDir := filepath.Dir(self)
		candidates = append(candidates,
			filepath.Join(selfDir, exportPkgDefaultName),
			filepath.Join(selfDir, archSetupName),
		)
	}

	for _, cand := range candidates {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			if abs, aErr := filepath.Abs(cand); aErr == nil {
				cand = abs
			}
			return pkgBinaryTarget{Name: exportPkgDefaultName, LocalPath: cand}, nil
		}
	}

	if found, err := exec.LookPath(exportPkgDefaultName); err == nil {
		return pkgBinaryTarget{Name: exportPkgDefaultName, LocalPath: found}, nil
	}

	return pkgBinaryTarget{}, fmt.Errorf("pacchetto %q non trovato (compilalo con 'make setup' o passa --bin <percorso>)", exportPkgDefaultName)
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
		"mkdir -p %s && rm -f %s/eggs-setup %s/eggs-setup-* %s/eggs %s/chef %s/wizard %s/penguins-eggs*",
		quotedDir, quotedDir, quotedDir, quotedDir, quotedDir, quotedDir, quotedDir,
	)
}

func buildRemoteChmodPkgCommand(remoteDir, remoteName string) string {
	cleanDir := normalizeRemotePkgDir(remoteDir)
	if strings.TrimSpace(remoteName) == "" {
		remoteName = exportPkgDefaultName
	}
	quotedFile := shellQuoteLiteralPath(cleanDir + "/" + remoteName)
	return "chmod 0755 " + quotedFile
}

func exportSetupPackage(binOverride, remoteHost, remoteDir string, clean bool) error {
	target, err := resolveSetupPackage(binOverride)
	if err != nil {
		return err
	}

	cleanRemoteDir, remotePrep := buildRemotePrepPkgCommand(remoteDir, clean)
	fmt.Printf("==> Pacchetto %s rilevato: %s\n", target.Name, target.LocalPath)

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

	remoteFile := cleanRemoteDir + "/" + target.Name
	fmt.Printf("==> Invio %s -> %s:%s...\n", target.LocalPath, remoteHost, remoteFile)
	scpArgs := append(append([]string{}, muxArgs...), target.LocalPath, remoteHost+":"+remoteFile)
	scp := exec.Command("scp", scpArgs...)
	scp.Stdout = os.Stdout
	scp.Stderr = os.Stderr
	if err := scp.Run(); err != nil {
		return fmt.Errorf("trasferimento %s fallito: %w", target.LocalPath, err)
	}

	chmodArgs := append(append([]string{}, muxArgs...), remoteHost, buildRemoteChmodPkgCommand(cleanRemoteDir, target.Name))
	if err := exec.Command("ssh", chmodArgs...).Run(); err != nil {
		return fmt.Errorf("impostazione permessi pacchetto remoto fallita: %w", err)
	}

	fmt.Printf("==> Export pacchetto (%s) completato.\n", target.Name)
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
