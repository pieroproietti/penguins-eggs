package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"penguins-eggs/src/config"
	"penguins-eggs/src/ovary"
)

func TestDispatchSubcommands(t *testing.T) {
	if code := dispatch(nil); code != 0 {
		t.Fatalf("dispatch(nil) = %d, atteso 0", code)
	}
	if code := dispatch([]string{"version"}); code != 0 {
		t.Fatalf("dispatch(version) = %d, atteso 0", code)
	}
	if code := dispatch([]string{"--help"}); code != 0 {
		t.Fatalf("dispatch(--help) = %d, atteso 0", code)
	}
	// Verifica che 'prerequisites' sia nascosto dall'help pubblico ma ancora invocabile direttamente
	origStdout := os.Stdout
	rPipe, wPipe, pipeErr := os.Pipe()
	if pipeErr != nil {
		t.Fatal(pipeErr)
	}
	os.Stdout = wPipe
	helpCode := dispatch([]string{"--help"})
	_ = wPipe.Close()
	os.Stdout = origStdout
	var helpBuf bytes.Buffer
	_, _ = io.Copy(&helpBuf, rPipe)
	_ = rPipe.Close()
	if helpCode != 0 {
		t.Fatalf("dispatch(--help) = %d, atteso 0", helpCode)
	}
	if strings.Contains(helpBuf.String(), "prerequisites") {
		t.Fatalf("printUsage() non deve mostrare il comando nascosto 'prerequisites':\n%s", helpBuf.String())
	}
	if strings.Contains(helpBuf.String(), "completion") {
		t.Fatalf("printUsage() non deve mostrare il comando nascosto 'completion':\n%s", helpBuf.String())
	}
	if strings.Contains(helpBuf.String(), "detect") {
		t.Fatalf("printUsage() non deve mostrare il comando nascosto 'detect':\n%s", helpBuf.String())
	}
	for _, sub := range []string{
		"adapt", "completion", "config", "destroy", "detect", "export",
		"mcp", "prerequisites", "produce", "sysinstall",
		"tools", "cleanup",
	} {
		if code := dispatch([]string{"help", sub}); code != 0 {
			t.Fatalf("dispatch(help %s) = %d, atteso 0", sub, code)
		}
	}
	for _, sh := range []string{"bash", "zsh", "fish"} {
		if code := dispatch([]string{"completion", sh}); code != 0 {
			t.Fatalf("dispatch(completion %s) = %d, atteso 0", sh, code)
		}
	}
	tmpRoot := t.TempDir()
	if code := dispatch([]string{"completion", "--install", "--root", tmpRoot}); code != 0 {
		t.Fatalf("dispatch(completion --install --root) = %d, atteso 0", code)
	}
	if _, err := os.Stat(filepath.Join(tmpRoot, "usr/share/bash-completion/completions/eggs")); err != nil {
		t.Fatalf("file bash completion non installato: %v", err)
	}
	for _, toolSub := range []string{"clean", "grub40", "skel"} {
		if code := dispatch([]string{"tools", toolSub, "--help"}); code != 0 {
			t.Fatalf("dispatch(tools %s --help) = %d, atteso 0", toolSub, code)
		}
	}
	if code := dispatch([]string{"tools", "build"}); code != 2 {
		t.Fatalf("dispatch(tools build) doveva essere rimosso (exit 2), got %d", code)
	}
	if code := dispatch([]string{"tools", "repo"}); code != 2 {
		t.Fatalf("dispatch(tools repo) doveva essere rimosso (exit 2), got %d", code)
	}
	if code := dispatch([]string{"remaster"}); code != 2 {
		t.Fatalf("dispatch(remaster) doveva essere rimosso (exit 2), got %d", code)
	}
	if code := dispatch([]string{"wizard"}); code != 2 {
		t.Fatalf("dispatch(wizard) doveva essere rimosso (exit 2), got %d", code)
	}
	if code := dispatch([]string{"kill"}); code != 2 {
		t.Fatalf("dispatch(kill) doveva essere rimosso (exit 2), got %d", code)
	}
	if code := dispatch([]string{"produce", "--wizard"}); code != 2 {
		t.Fatalf("dispatch(produce --wizard) doveva essere rimosso (exit 2), got %d", code)
	}
	if code := dispatch([]string{"produce", "--clone", "--crypted"}); code != 2 {
		t.Fatalf("dispatch(produce --clone --crypted) doveva fallire per mutua esclusione (exit 2), got %d", code)
	}
	for _, expSub := range []string{"iso", "pkg", "log"} {
		if code := dispatch([]string{"export", expSub, "--help"}); code != 0 {
			t.Fatalf("dispatch(export %s --help) = %d, atteso 0", expSub, code)
		}
	}
	if code := dispatch([]string{"config", "--show"}); code != 0 {
		t.Fatalf("dispatch(config --show) = %d, atteso 0", code)
	}
	if code := dispatch([]string{"config", "--json"}); code != 0 {
		t.Fatalf("dispatch(config --json) = %d, atteso 0", code)
	}
	if code := dispatch([]string{"mcp", "status"}); code != 0 {
		t.Fatalf("dispatch(mcp status) = %d, atteso 0", code)
	}
	if code := dispatch([]string{"comando-inesistente"}); code != 2 {
		t.Fatalf("dispatch(comando-inesistente) = %d, atteso 2", code)
	}
}

func TestDispatchDetectOnSimulatedRoots(t *testing.T) {
	garudaRoot := filepath.Join("..", "..", "testdata", "roots", "garuda")
	if _, err := os.Stat(garudaRoot); err != nil {
		t.Skipf("testdata non trovato in %s", garudaRoot)
	}

	if code := dispatch([]string{"detect", garudaRoot}); code != 0 {
		t.Fatalf("dispatch(detect garuda) = %d, atteso 0", code)
	}
	if code := dispatch([]string{"detect", "--root", garudaRoot}); code != 0 {
		t.Fatalf("dispatch(detect --root garuda) = %d, atteso 0", code)
	}
	if code := dispatch([]string{"detect", "--json", "--root", garudaRoot}); code != 0 {
		t.Fatalf("dispatch(detect --json --root garuda) = %d, atteso 0", code)
	}
	// Compatibilità posizionale diretta `eggs <rootDir>`
	if code := dispatch([]string{garudaRoot}); code != 0 {
		t.Fatalf("dispatch(garudaRoot) = %d, atteso 0", code)
	}
}

func TestDispatchSysinstallDryRunWithKrill(t *testing.T) {
	squash := filepath.Join(t.TempDir(), "filesystem.squashfs")
	if err := os.WriteFile(squash, []byte("fake-squashfs"), 0644); err != nil {
		t.Fatal(err)
	}

	// Verifica sia `eggs sysinstall krill --unattended --dry-run ...`
	// sia `eggs sysinstall --unattended --dry-run ... krill`
	args1 := []string{
		"sysinstall", "krill",
		"--unattended",
		"--dry-run",
		"--device", "/dev/vda",
		"--squashfs", squash,
		"--hostname", "colibri",
	}
	if code := dispatch(args1); code != 0 {
		t.Fatalf("dispatch(sysinstall krill --unattended --dry-run) = %d, atteso 0", code)
	}

	args2 := []string{
		"sysinstall",
		"--unattended",
		"--anonymous",
		"--dry-run",
		"--device", "/dev/vda",
		"--squashfs", squash,
		"krill",
	}
	if code := dispatch(args2); code != 0 {
		t.Fatalf("dispatch(sysinstall --unattended ... krill) = %d, atteso 0", code)
	}
}

func TestDispatchSysinstallFinalizeDryRun(t *testing.T) {
	garudaRoot := filepath.Join("..", "..", "testdata", "roots", "garuda")
	if _, err := os.Stat(garudaRoot); err != nil {
		t.Skipf("testdata non trovato in %s", garudaRoot)
	}

	// Simula l'invocazione esatta eseguita da Calamares shellprocess@eggs-finalizer
	args := []string{
		"sysinstall",
		"--finalize",
		"--initramfs", "dracut",
		"--anonymous",
		"--dry-run",
		"--target-root", garudaRoot,
		"--device", "/dev/vda2",
	}
	if code := dispatch(args); code != 0 {
		t.Fatalf("dispatch(sysinstall --finalize --initramfs dracut --dry-run) = %d, atteso 0", code)
	}
}

func TestResolveAndExportSetupPackage(t *testing.T) {
	suiteDir := t.TempDir()
	setupPath := filepath.Join(suiteDir, "eggs-setup")
	if err := os.WriteFile(setupPath, []byte("#!/bin/sh\necho eggs-setup\n"), 0755); err != nil {
		t.Fatal(err)
	}

	// 1. Risoluzione da directory esplicita (--bin <dir>) contenente eggs-setup
	targetFromDir, err := resolveSetupPackage(suiteDir)
	if err != nil {
		t.Fatalf("resolveSetupPackage(dir) fallita: %v", err)
	}
	if targetFromDir.Name != "eggs-setup" || targetFromDir.LocalPath != setupPath {
		t.Fatalf("targetFromDir = %+v, atteso Name=eggs-setup LocalPath=%q", targetFromDir, setupPath)
	}

	// 2. Risoluzione da directory contenente pacchetti versionati (es. dist/):
	// seleziona l'ultima versione disponibile per runtime.GOARCH preservando il nome file versionato.
	distDir := t.TempDir()
	legacyArchFile := filepath.Join(distDir, "eggs-setup-"+runtime.GOARCH)
	oldVerArchFile := filepath.Join(distDir, "eggs-setup-26.12.12-0945-"+runtime.GOARCH)
	newVerArchFile := filepath.Join(distDir, "eggs-setup-26.12.12-1040-"+runtime.GOARCH)
	for _, p := range []string{legacyArchFile, oldVerArchFile, newVerArchFile} {
		if err := os.WriteFile(p, []byte("#!/bin/sh\necho arch-setup\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	targetFromDist, err := resolveSetupPackage(distDir)
	if err != nil {
		t.Fatalf("resolveSetupPackage(distDir) fallita: %v", err)
	}
	wantHostName := "eggs-setup-26.12.12-1040-" + runtime.GOARCH
	if targetFromDist.Name != wantHostName || targetFromDist.LocalPath != newVerArchFile {
		t.Fatalf("targetFromDist = %+v, atteso Name=%s LocalPath=%q", targetFromDist, wantHostName, newVerArchFile)
	}

	// 3. Risoluzione da file esplicito (--bin <file>) preserva il basename (es. eggs-setup-26.12.12-1040-arm64)
	armFile := filepath.Join(distDir, "eggs-setup-26.12.12-1040-arm64")
	if err := os.WriteFile(armFile, []byte("arm64-pkg"), 0755); err != nil {
		t.Fatal(err)
	}
	targetFromFile, err := resolveSetupPackage(armFile)
	if err != nil {
		t.Fatalf("resolveSetupPackage(file) fallita: %v", err)
	}
	if targetFromFile.Name != "eggs-setup-26.12.12-1040-arm64" || targetFromFile.LocalPath != armFile {
		t.Fatalf("targetFromFile = %+v, atteso Name=eggs-setup-26.12.12-1040-arm64 LocalPath=%q", targetFromFile, armFile)
	}

	// 4. Directory priva di eggs-setup o file inesistente -> errore esplicito
	emptyDir := t.TempDir()
	if _, err := resolveSetupPackage(emptyDir); err == nil {
		t.Fatal("resolveSetupPackage su directory vuota doveva fallire")
	}
	if _, err := resolveSetupPackage(filepath.Join(emptyDir, "non-esiste")); err == nil {
		t.Fatal("resolveSetupPackage su file inesistente doveva fallire")
	}

	// 5. Comandi remoti di preparazione (--clean) e chmod
	cleanDir, prepNoClean := buildRemotePrepPkgCommand("/eggs/", false)
	if cleanDir != "/eggs" || prepNoClean != "mkdir -p /eggs" {
		t.Errorf("prepNoClean = (%q, %q), atteso (/eggs, mkdir -p /eggs)", cleanDir, prepNoClean)
	}
	_, prepClean := buildRemotePrepPkgCommand("/eggs/", true)
	wantClean := "mkdir -p /eggs && rm -f /eggs/eggs-setup /eggs/eggs-setup-* /eggs/eggs /eggs/chef /eggs/wizard /eggs/penguins-eggs*"
	if prepClean != wantClean {
		t.Errorf("prepClean = %q, atteso %q", prepClean, wantClean)
	}
	gotChmod := buildRemoteChmodPkgCommand("/eggs/", "eggs-setup")
	wantChmod := "chmod 0755 /eggs/eggs-setup"
	if gotChmod != wantChmod {
		t.Errorf("chmodCmd = %q, atteso %q", gotChmod, wantChmod)
	}

	// 6. Esecuzione completa exportSetupPackage con mock ssh e scp
	mockBin := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "calls.log")
	mockScript := "#!/bin/sh\nprintf '%s %s\\n' \"$(basename \"$0\")\" \"$*\" >> " + logFile + "\n"
	for _, tool := range []string{"ssh", "scp"} {
		p := filepath.Join(mockBin, tool)
		if err := os.WriteFile(p, []byte(mockScript), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", mockBin+":"+os.Getenv("PATH"))

	if err := exportSetupPackage(suiteDir, "root@192.168.1.2", "/eggs/", true); err != nil {
		t.Fatalf("exportSetupPackage con mock ssh/scp fallita: %v", err)
	}
	rawLog, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	calls := string(rawLog)
	for _, expected := range []string{
		"rm -f /eggs/eggs-setup /eggs/eggs-setup-* /eggs/eggs /eggs/chef /eggs/wizard /eggs/penguins-eggs*",
		"root@192.168.1.2:/eggs/eggs-setup",
		"chmod 0755 /eggs/eggs-setup",
	} {
		if !containsSubstring(calls, expected) {
			t.Errorf("log chiamate ssh/scp non contiene %q:\n%s", expected, calls)
		}
	}
	for _, forbidden := range []string{
		"root@192.168.1.2:/eggs/eggs\n",
		"root@192.168.1.2:/eggs/chef",
		"root@192.168.1.2:/eggs/wizard",
	} {
		if containsSubstring(calls, forbidden) {
			t.Errorf("log chiamate ssh/scp non deve trasferire i tre binari separati (%q):\n%s", forbidden, calls)
		}
	}

	// 7. Risoluzione ed export multi-architettura versionato (eggs export pkg --all)
	allDir := t.TempDir()
	for _, name := range []string{
		"eggs-setup-amd64",                           // legacy non versionato (sostituito dalla versione più recente)
		"eggs-setup-26.12.11-1040-amd64",             // giorno precedente
		"eggs-setup-26.12.12-0930-amd64",             // build precedente stesso giorno
		"eggs-setup-26.12.12-1040-amd64",             // ultima versione amd64
		"eggs-setup-26.12.11-1040-arm64",             // versione precedente arm64
		"eggs-setup-26.12.12-1040-arm64",             // ultima versione arm64
		"eggs-setup-26.12.12-1040-riscv64",           // ultima versione riscv64
		"eggs-setup",                                 // non deve duplicare il binario senza suffisso arch
		"eggs-setup-26.12.12-1040-amd64.sha256",      // i file ausiliari con estensione devono essere ignorati
		"eggs-setup-26.12.12-1040-amd64~",            // backup da ignorare
	} {
		if err := os.WriteFile(filepath.Join(allDir, name), []byte("pkg-"+name), 0755); err != nil {
			t.Fatal(err)
		}
	}

	allTargets, err := resolveAllSetupPackages(allDir)
	if err != nil {
		t.Fatalf("resolveAllSetupPackages(allDir) fallita: %v", err)
	}
	wantNames := []string{
		"eggs-setup-26.12.12-1040-amd64",
		"eggs-setup-26.12.12-1040-arm64",
		"eggs-setup-26.12.12-1040-riscv64",
	}
	if len(allTargets) != len(wantNames) {
		t.Fatalf("len(allTargets) = %d (%+v), attesi %d (%v)", len(allTargets), allTargets, len(wantNames), wantNames)
	}
	for i, want := range wantNames {
		if allTargets[i].Name != want {
			t.Errorf("allTargets[%d].Name = %q, atteso %q", i, allTargets[i].Name, want)
		}
	}

	if _, err := resolveAllSetupPackages(emptyDir); err == nil {
		t.Fatal("resolveAllSetupPackages su directory priva di eggs-setup-* doveva fallire")
	}
	if _, err := resolveAllSetupPackages(setupPath); err == nil {
		t.Fatal("resolveAllSetupPackages su singolo file --bin doveva fallire")
	}

	allLogFile := filepath.Join(t.TempDir(), "calls-all.log")
	allMockScript := "#!/bin/sh\nprintf '%s %s\\n' \"$(basename \"$0\")\" \"$*\" >> " + allLogFile + "\n"
	for _, tool := range []string{"ssh", "scp"} {
		if err := os.WriteFile(filepath.Join(mockBin, tool), []byte(allMockScript), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if code := dispatch([]string{"export", "pkg", "--all", "--clean", "--bin", allDir}); code != 0 {
		t.Fatalf("dispatch(export pkg --all --clean --bin ...) = %d, atteso 0", code)
	}
	rawAllLog, err := os.ReadFile(allLogFile)
	if err != nil {
		t.Fatal(err)
	}
	allCalls := string(rawAllLog)
	for _, expected := range []string{
		"root@192.168.1.2:/eggs/eggs-setup-26.12.12-1040-amd64",
		"root@192.168.1.2:/eggs/eggs-setup-26.12.12-1040-arm64",
		"root@192.168.1.2:/eggs/eggs-setup-26.12.12-1040-riscv64",
		"chmod 0755 /eggs/eggs-setup-26.12.12-1040-amd64 /eggs/eggs-setup-26.12.12-1040-arm64 /eggs/eggs-setup-26.12.12-1040-riscv64",
	} {
		if !containsSubstring(allCalls, expected) {
			t.Errorf("log chiamate ssh/scp (--all) non contiene %q:\n%s", expected, allCalls)
		}
	}
}

func containsSubstring(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOfSubstring(s, sub) >= 0)
}

func indexOfSubstring(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestConfigBubbleTeaModelTabs(t *testing.T) {
	m := newConfigModel(config.Settings{
		WorkDir:          "/home/eggs",
		User:             "artisan",
		Password:         "evolution",
		CompressionAlgo:  "zstd",
		CompressionLevel: 3,
		Installer:        "krill",
		RamMode:          true,
	})
	for _, tab := range []int{cfgTabSettings, cfgTabExcludes, cfgTabSave} {
		m.tab = tab
		v := m.View()
		if v == "" {
			t.Fatalf("View() vuota per tab %d", tab)
		}
	}
	built := m.buildSettings()
	if built.User != "artisan" || built.CompressionAlgo != "zstd" || built.Installer != "krill" {
		t.Fatalf("buildSettings inatteso: %+v", built)
	}

	if err := applyConfigSetPairs(&built, []string{"compression=xz", "level=0", "anonymous=true", "ram_mode=false"}); err != nil {
		t.Fatalf("applyConfigSetPairs fallito: %v", err)
	}
	if built.CompressionAlgo != "xz" || !built.Anonymous || built.RamMode {
		t.Fatalf("applyConfigSetPairs valori inattesi: %+v", built)
	}
	var dummy DetectReportJSON
	if raw, err := json.Marshal(dummy); err != nil || len(raw) == 0 {
		t.Fatalf("marshal DetectReportJSON fallito: %v", err)
	}
}

func TestExportISOSearchAndRemoteCleanScoping(t *testing.T) {
	workDir := t.TempDir()
	hostID := ovary.HostIdentity{
		Distro:   "debian",
		Codename: "trixie",
		Hostname: "colibri",
		Arch:     "amd64",
	}
	pattern := ovary.FormatISOSearchPattern(hostID, "")

	// Crea ISO di altri host/distro più recenti: NON devono essere selezionate
	otherHostISO := filepath.Join(workDir, "egg-of-debian-trixie-naked-amd64-2026-12-11_0959.iso")
	otherDistroISO := filepath.Join(workDir, "egg-of-ubuntu-noble-colibri-amd64-2026-12-11_0959.iso")
	oldMatchingISO := filepath.Join(workDir, "egg-of-debian-trixie-colibri-amd64-2026-12-10_0800.iso")
	newMatchingCloneISO := filepath.Join(workDir, "egg-of-debian-trixie-colibri-clone-amd64-2026-12-11_0853.iso")

	for _, f := range []string{otherHostISO, otherDistroISO, oldMatchingISO, newMatchingCloneISO} {
		if err := os.WriteFile(f, []byte("iso"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now()
	_ = os.Chtimes(oldMatchingISO, now.Add(-2*time.Hour), now.Add(-2*time.Hour))
	_ = os.Chtimes(newMatchingCloneISO, now.Add(-1*time.Hour), now.Add(-1*time.Hour))
	_ = os.Chtimes(otherHostISO, now, now)
	_ = os.Chtimes(otherDistroISO, now, now)

	gotLatest, err := findLatestLocalISO([]string{workDir}, pattern)
	if err != nil {
		t.Fatalf("findLatestLocalISO fallita: %v", err)
	}
	if gotLatest != newMatchingCloneISO {
		t.Errorf("findLatestLocalISO = %q, atteso %q", gotLatest, newMatchingCloneISO)
	}

	displayTarget, rmCmd := buildRemoteCleanISOCommand("/var/lib/vz/template/iso/", pattern)
	wantTarget := "/var/lib/vz/template/iso/egg-of-debian-trixie-colibri*-amd64-*.iso"
	if displayTarget != wantTarget {
		t.Errorf("displayTarget = %q, atteso %q", displayTarget, wantTarget)
	}
	if rmCmd != "rm -f "+wantTarget {
		t.Errorf("rmCmd = %q, atteso %q", rmCmd, "rm -f "+wantTarget)
	}
}
