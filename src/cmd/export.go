package main

import (
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"penguins-eggs/src/config"
	"penguins-eggs/src/krill"
	"penguins-eggs/src/ovary"
	"penguins-eggs/src/sys"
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
			fmt.Fprintf(os.Stderr, "Error in export iso: %v\n", err)
			return 1
		}
		return 0

	case "pkg":
		fs := flag.NewFlagSet("export pkg", flag.ContinueOnError)
		all := fs.Bool("all", false, "Export latest eggs-setup packages for all available architectures (eggs-setup-<ver>-<arch>)")
		allShort := fs.Bool("a", false, "Alias for --all")
		clean := fs.Bool("clean", false, "Clean old eggs-setup packages and binaries on remote server before exporting")
		host := fs.String("host", defaultExportHost, "Remote SSH user@host")
		dest := fs.String("dest", defaultExportPkgDest, "Remote destination directory")
		binFlag := fs.String("bin", "", "Path to the eggs-setup installer package or directory containing it (default: latest in ./dist)")
		fs.Usage = func() {
			fmt.Println("Usage:\n  eggs export pkg [--all] [--clean] [--host root@192.168.1.2] [--dest /eggs/] [--bin ./dist]")
			fs.PrintDefaults()
		}
		if err := fs.Parse(rest); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		exportAll := *all || *allShort
		var err error
		if exportAll {
			err = exportAllSetupPackages(*binFlag, *host, *dest, *clean)
		} else {
			err = exportSetupPackage(*binFlag, *host, *dest, *clean)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error in export pkg: %v\n", err)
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
			fmt.Fprintf(os.Stderr, "Error in export log: %v\n", err)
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

	fmt.Printf("==> Latest ISO detected: %s\n", latestFile)
	socketPath := fmt.Sprintf("/tmp/eggs-ssh-mux-%d", os.Getpid())
	_ = exec.Command("ssh", "-M", "-f", "-N", "-o", "ControlPath="+socketPath, remoteHost).Run()
	defer func() {
		_ = exec.Command("ssh", "-O", "exit", "-o", "ControlPath="+socketPath, remoteHost).Run()
		_ = os.Remove(socketPath)
	}()

	if clean {
		displayTarget, rmCmd := buildRemoteCleanISOCommand(remoteDir, pattern)
		fmt.Printf("==> Cleaning previous versions on %s (%s)...\n", remoteHost, displayTarget)
		_ = exec.Command("ssh", "-o", "ControlPath="+socketPath, remoteHost, rmCmd).Run()
	}

	fmt.Printf("==> Transferring %s -> %s:%s...\n", filepath.Base(latestFile), remoteHost, remoteDir)
	scp := exec.Command("scp", "-o", "ControlPath="+socketPath, latestFile, remoteHost+":"+remoteDir)
	scp.Stdout = os.Stdout
	scp.Stderr = os.Stderr
	if err := scp.Run(); err != nil {
		return fmt.Errorf("scp failed: %w", err)
	}
	fmt.Println("==> ISO export completed successfully.")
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
		return "", fmt.Errorf("no ISO found matching pattern %q in %v", pattern, searchDirs)
	}
	return latestFile, nil
}

func buildRemoteCleanISOCommand(remoteDir, pattern string) (displayTarget string, sshCmd string) {
	cleanDir := strings.TrimRight(strings.TrimSpace(remoteDir), "/")
	if cleanDir == "" {
		cleanDir = strings.TrimRight(defaultExportIsoDest, "/")
	}
	// Pattern is a filename glob inside cleanDir: strip any directory separators to prevent path traversal.
	safePattern := strings.ReplaceAll(strings.TrimSpace(pattern), "/", "_")
	displayTarget = cleanDir + "/" + safePattern
	quotedDir := shellQuoteLiteralPath(cleanDir)
	quotedGlob := shellQuoteGlobFilename(safePattern)
	return displayTarget, "rm -f " + quotedDir + "/" + quotedGlob
}

// shellQuoteGlobFilename quotes every literal segment of a filename glob with POSIX single quotes
// while preserving '*' wildcards unquoted so remote `sh` expands only '*' and never `$()`, backticks, or ';'.
func shellQuoteGlobFilename(pattern string) string {
	if pattern == "" || pattern == "." || pattern == ".." {
		return "''"
	}
	if !strings.ContainsRune(pattern, '*') {
		return shellQuoteLiteralPath(pattern)
	}
	parts := strings.Split(pattern, "*")
	// Reject bare "*" / "**" that would delete every file in remoteDir
	hasLiteral := false
	for _, seg := range parts {
		if seg != "" {
			hasLiteral = true
			break
		}
	}
	if !hasLiteral {
		return "''"
	}
	quotedParts := make([]string, len(parts))
	for i, seg := range parts {
		if seg == "" {
			quotedParts[i] = ""
		} else {
			quotedParts[i] = shellQuoteLiteralPath(seg)
		}
	}
	return strings.Join(quotedParts, "*")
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

type setupPkgCandidate struct {
	target  pkgBinaryTarget
	version string
	arch    string
	modTime time.Time
}

func isKnownSetupArch(arch string) bool {
	switch sys.NormalizeArch(arch) {
	case "amd64", "arm64", "riscv64", "loong64", "386", "arm", "ppc64le", "s390x", "mips64le":
		return true
	default:
		return false
	}
}

// parseSetupPackageName recognizes both versioned packages "eggs-setup-<version>-<arch>"
// (e.g. "eggs-setup-26.12.12-amd64") and the legacy format "eggs-setup-<arch>",
// ignoring auxiliary files such as ".sha256", ".sig", or "~" backups.
func parseSetupPackageName(base string) (version, arch string, ok bool) {
	prefix := exportPkgDefaultName + "-"
	if !strings.HasPrefix(base, prefix) || strings.HasSuffix(base, "~") {
		return "", "", false
	}
	rest := strings.TrimPrefix(base, prefix)
	if rest == "" {
		return "", "", false
	}
	if isKnownSetupArch(rest) {
		return "", sys.NormalizeArch(rest), true
	}
	lastDash := strings.LastIndexByte(rest, '-')
	if lastDash <= 0 {
		return "", "", false
	}
	ver := rest[:lastDash]
	archCand := rest[lastDash+1:]
	if ver == "" || !isKnownSetupArch(archCand) {
		return "", "", false
	}
	return ver, sys.NormalizeArch(archCand), true
}

func compareNaturalVersion(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return -1
	}
	if b == "" {
		return 1
	}
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		da := a[ia] >= '0' && a[ia] <= '9'
		db := b[ib] >= '0' && b[ib] <= '9'
		if da && db {
			sa, sb := ia, ib
			for ia < len(a) && a[ia] >= '0' && a[ia] <= '9' {
				ia++
			}
			for ib < len(b) && b[ib] >= '0' && b[ib] <= '9' {
				ib++
			}
			na := strings.TrimLeft(a[sa:ia], "0")
			nb := strings.TrimLeft(b[sb:ib], "0")
			if len(na) != len(nb) {
				if len(na) < len(nb) {
					return -1
				}
				return 1
			}
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
			continue
		}
		if a[ia] != b[ib] {
			if a[ia] < b[ib] {
				return -1
			}
			return 1
		}
		ia++
		ib++
	}
	if ia < len(a) {
		return 1
	}
	if ib < len(b) {
		return -1
	}
	return 0
}

func isNewerSetupCandidate(cand, cur setupPkgCandidate) bool {
	if cmp := compareNaturalVersion(cand.version, cur.version); cmp != 0 {
		return cmp > 0
	}
	if !cand.modTime.Equal(cur.modTime) {
		return cand.modTime.After(cur.modTime)
	}
	return cand.target.Name > cur.target.Name
}

func scanArchSetupCandidatesInDir(dir string) map[string]setupPkgCandidate {
	pattern := filepath.Join(dir, exportPkgDefaultName+"-*")
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) == 0 {
		return nil
	}
	bestByArch := make(map[string]setupPkgCandidate)
	for _, m := range matches {
		base := filepath.Base(m)
		ver, arch, ok := parseSetupPackageName(base)
		if !ok {
			continue
		}
		st, sErr := os.Stat(m)
		if sErr != nil || st.IsDir() {
			continue
		}
		localPath := m
		if abs, aErr := filepath.Abs(m); aErr == nil {
			localPath = abs
		}
		cand := setupPkgCandidate{
			target: pkgBinaryTarget{
				Name:      base,
				LocalPath: localPath,
			},
			version: ver,
			arch:    arch,
			modTime: st.ModTime(),
		}
		if prev, exists := bestByArch[arch]; !exists || isNewerSetupCandidate(cand, prev) {
			bestByArch[arch] = cand
		}
	}
	return bestByArch
}

func findArchSetupPackagesInDir(dir string) []pkgBinaryTarget {
	bestByArch := scanArchSetupCandidatesInDir(dir)
	if len(bestByArch) == 0 {
		return nil
	}
	archs := make([]string, 0, len(bestByArch))
	for arch := range bestByArch {
		archs = append(archs, arch)
	}
	sort.Strings(archs)
	targets := make([]pkgBinaryTarget, 0, len(archs))
	for _, arch := range archs {
		targets = append(targets, bestByArch[arch].target)
	}
	return targets
}

func collectPkgSearchDirs() []string {
	rawDirs := []string{"dist", "."}
	if self, err := os.Executable(); err == nil {
		if resolved, rErr := filepath.EvalSymlinks(self); rErr == nil {
			self = resolved
		}
		selfDir := filepath.Dir(self)
		rawDirs = append(rawDirs,
			filepath.Join(selfDir, "dist"),
			selfDir,
			filepath.Dir(selfDir),
		)
	}
	seen := make(map[string]bool, len(rawDirs))
	var dirs []string
	for _, d := range rawDirs {
		absDir := d
		if abs, err := filepath.Abs(d); err == nil {
			absDir = abs
		}
		if seen[absDir] {
			continue
		}
		seen[absDir] = true
		dirs = append(dirs, d)
	}
	return dirs
}

func resolveSetupPackageFromDir(dir string) (pkgBinaryTarget, bool) {
	if bestByArch := scanArchSetupCandidatesInDir(dir); len(bestByArch) > 0 {
		if cand, ok := bestByArch[runtime.GOARCH]; ok {
			return cand.target, true
		}
	}
	plain := filepath.Join(dir, exportPkgDefaultName)
	if st, err := os.Stat(plain); err == nil && !st.IsDir() {
		if abs, aErr := filepath.Abs(plain); aErr == nil {
			plain = abs
		}
		return pkgBinaryTarget{Name: exportPkgDefaultName, LocalPath: plain}, true
	}
	return pkgBinaryTarget{}, false
}

func resolveSetupPackage(binOverride string) (pkgBinaryTarget, error) {
	archPattern := exportPkgDefaultName + "-<ver>-" + runtime.GOARCH
	trimmed := strings.TrimSpace(binOverride)

	if trimmed != "" {
		st, err := os.Stat(trimmed)
		if err != nil {
			return pkgBinaryTarget{}, fmt.Errorf("specified path not found (%s): %w", trimmed, err)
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

		if target, ok := resolveSetupPackageFromDir(trimmed); ok {
			return target, nil
		}
		return pkgBinaryTarget{}, fmt.Errorf("package %q (or %q) not found in directory %s (build it with 'make release' or 'make setup')", archPattern, exportPkgDefaultName, trimmed)
	}

	searchDirs := collectPkgSearchDirs()
	var bestHost setupPkgCandidate
	foundHost := false
	for _, dir := range searchDirs {
		if bestByArch := scanArchSetupCandidatesInDir(dir); len(bestByArch) > 0 {
			if cand, ok := bestByArch[runtime.GOARCH]; ok {
				if !foundHost || isNewerSetupCandidate(cand, bestHost) {
					bestHost = cand
					foundHost = true
				}
			}
		}
	}
	if foundHost {
		return bestHost.target, nil
	}

	for _, dir := range searchDirs {
		plain := filepath.Join(dir, exportPkgDefaultName)
		if st, err := os.Stat(plain); err == nil && !st.IsDir() {
			if abs, aErr := filepath.Abs(plain); aErr == nil {
				plain = abs
			}
			return pkgBinaryTarget{Name: exportPkgDefaultName, LocalPath: plain}, nil
		}
	}

	if found, err := exec.LookPath(exportPkgDefaultName); err == nil {
		return pkgBinaryTarget{Name: exportPkgDefaultName, LocalPath: found}, nil
	}

	return pkgBinaryTarget{}, fmt.Errorf("package %q not found (build it with 'make release' or 'make setup', or pass --bin <path>)", archPattern)
}

func resolveAllSetupPackages(binOverride string) ([]pkgBinaryTarget, error) {
	trimmed := strings.TrimSpace(binOverride)
	if trimmed != "" {
		st, err := os.Stat(trimmed)
		if err != nil {
			return nil, fmt.Errorf("specified path not found (%s): %w", trimmed, err)
		}
		if !st.IsDir() {
			return nil, fmt.Errorf("--bin %s points to a single file: with --all specify a directory (e.g. --bin ./dist) or omit --bin", trimmed)
		}
		targets := findArchSetupPackagesInDir(trimmed)
		if len(targets) == 0 {
			return nil, fmt.Errorf("no %q package found in directory %s (build all architectures with 'make release')", exportPkgDefaultName+"-<ver>-<arch>", trimmed)
		}
		return targets, nil
	}

	for _, dir := range collectPkgSearchDirs() {
		if targets := findArchSetupPackagesInDir(dir); len(targets) > 0 {
			return targets, nil
		}
	}

	return nil, fmt.Errorf("no %q package found (build all architectures with 'make release' or pass --bin <directory>)", exportPkgDefaultName+"-<ver>-<arch>")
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

func buildRemoteChmodPkgCommand(remoteDir string, remoteNames ...string) string {
	cleanDir := normalizeRemotePkgDir(remoteDir)
	if len(remoteNames) == 0 {
		remoteNames = []string{exportPkgDefaultName}
	}
	var quotedFiles []string
	for _, name := range remoteNames {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			trimmed = exportPkgDefaultName
		}
		quotedFiles = append(quotedFiles, shellQuoteLiteralPath(cleanDir+"/"+trimmed))
	}
	return "chmod 0755 " + strings.Join(quotedFiles, " ")
}

func exportSetupPackage(binOverride, remoteHost, remoteDir string, clean bool) error {
	target, err := resolveSetupPackage(binOverride)
	if err != nil {
		return err
	}
	return transferSetupPackages([]pkgBinaryTarget{target}, remoteHost, remoteDir, clean)
}

func exportAllSetupPackages(binOverride, remoteHost, remoteDir string, clean bool) error {
	targets, err := resolveAllSetupPackages(binOverride)
	if err != nil {
		return err
	}
	return transferSetupPackages(targets, remoteHost, remoteDir, clean)
}

func transferSetupPackages(targets []pkgBinaryTarget, remoteHost, remoteDir string, clean bool) error {
	if len(targets) == 0 {
		return fmt.Errorf("no packages to export")
	}

	cleanRemoteDir, remotePrep := buildRemotePrepPkgCommand(remoteDir, clean)
	for _, target := range targets {
		fmt.Printf("==> Detected package %s: %s\n", target.Name, target.LocalPath)
	}

	socketPath := fmt.Sprintf("/tmp/eggs-ssh-mux-pkg-%d", os.Getpid())
	muxArgs := []string{"-o", "ControlMaster=auto", "-o", "ControlPath=" + socketPath, "-o", "ControlPersist=2m"}
	defer func() {
		_ = exec.Command("ssh", "-O", "exit", "-o", "ControlPath="+socketPath, remoteHost).Run()
		_ = os.Remove(socketPath)
	}()

	if clean {
		fmt.Printf("==> Cleaning previous versions on %s (%s)...\n", remoteHost, cleanRemoteDir)
	}
	prepArgs := append(append([]string{}, muxArgs...), remoteHost, remotePrep)
	if err := exec.Command("ssh", prepArgs...).Run(); err != nil {
		return fmt.Errorf("failed to prepare remote directory %s:%s: %w", remoteHost, cleanRemoteDir, err)
	}

	var remoteNames []string
	for _, target := range targets {
		remoteFile := cleanRemoteDir + "/" + target.Name
		fmt.Printf("==> Uploading %s -> %s:%s...\n", target.LocalPath, remoteHost, remoteFile)
		scpArgs := append(append([]string{}, muxArgs...), target.LocalPath, remoteHost+":"+remoteFile)
		scp := exec.Command("scp", scpArgs...)
		scp.Stdout = os.Stdout
		scp.Stderr = os.Stderr
		if err := scp.Run(); err != nil {
			return fmt.Errorf("failed to transfer %s: %w", target.LocalPath, err)
		}
		remoteNames = append(remoteNames, target.Name)
	}

	chmodArgs := append(append([]string{}, muxArgs...), remoteHost, buildRemoteChmodPkgCommand(cleanRemoteDir, remoteNames...))
	if err := exec.Command("ssh", chmodArgs...).Run(); err != nil {
		return fmt.Errorf("failed to set permissions on remote package(s): %w", err)
	}

	if len(remoteNames) == 1 {
		fmt.Printf("==> Package export (%s) completed.\n", remoteNames[0])
	} else {
		fmt.Printf("==> Packages export (%s) completed.\n", strings.Join(remoteNames, ", "))
	}
	return nil
}

func buildRemoteExportLogsScript(remoteDir string, remoteNames []string) string {
	var script strings.Builder
	qDir := shellQuoteLiteralPath(remoteDir)
	fmt.Fprintf(&script, "mkdir -p -- %s && cd -- %s || exit 1\n", qDir, qDir)
	for _, rawName := range remoteNames {
		qName := shellQuoteLiteralPath(filepath.Base(rawName))
		fmt.Fprintf(&script, "rm -f -- %s\nread size\ndd bs=1 count=\"$size\" 2>/dev/null | base64 -d > %s\nread dummy\n", qName, qName)
	}
	return script.String()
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
	var remoteNames []string
	for _, c := range candidates {
		if st, err := os.Stat(c.localPath); err == nil && !st.IsDir() {
			valid = append(valid, c)
			remoteNames = append(remoteNames, c.remoteName)
			fmt.Printf("==> Found: %s -> %s\n", c.localPath, c.remoteName)
		}
	}
	if len(valid) == 0 {
		return fmt.Errorf("no log or configuration files found to export")
	}

	sshCmd := exec.Command("ssh", remoteHost, buildRemoteExportLogsScript(remoteDir, remoteNames))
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
	fmt.Printf("==> %d file(s) exported to %s:%s.\n", len(valid), remoteHost, remoteDir)
	return nil
}
