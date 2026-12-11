package main

import (
	"encoding/json"
	"os"
	"path/filepath"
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
	for _, sub := range []string{
		"adapt", "completion", "config", "destroy", "detect", "export", "kill",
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
	for _, toolSub := range []string{"clean", "grub40", "repo", "skel"} {
		if code := dispatch([]string{"tools", toolSub, "--help"}); code != 0 {
			t.Fatalf("dispatch(tools %s --help) = %d, atteso 0", toolSub, code)
		}
	}
	if code := dispatch([]string{"tools", "build"}); code != 2 {
		t.Fatalf("dispatch(tools build) doveva essere rimosso (exit 2), got %d", code)
	}
	if code := dispatch([]string{"remaster"}); code != 2 {
		t.Fatalf("dispatch(remaster) doveva essere rimosso (exit 2), got %d", code)
	}
	if code := dispatch([]string{"wizard"}); code != 2 {
		t.Fatalf("dispatch(wizard) doveva essere rimosso (exit 2), got %d", code)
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

func TestResolveEggsBinary(t *testing.T) {
	tmpDir := t.TempDir()
	fakeBin := filepath.Join(tmpDir, "eggs")
	if err := os.WriteFile(fakeBin, []byte("binary"), 0755); err != nil {
		t.Fatal(err)
	}

	got, err := resolveEggsBinary(fakeBin)
	if err != nil || got != fakeBin {
		t.Fatalf("resolveEggsBinary(explicit) = (%q, %v), atteso %q", got, err, fakeBin)
	}

	if _, err := resolveEggsBinary(tmpDir); err == nil {
		t.Fatal("resolveEggsBinary su directory doveva fallire")
	}
	if _, err := resolveEggsBinary(filepath.Join(tmpDir, "non-esiste")); err == nil {
		t.Fatal("resolveEggsBinary su file inesistente doveva fallire")
	}
}

func TestResolveAndExportPkgBinaries(t *testing.T) {
	suiteDir := t.TempDir()
	for _, name := range []string{"eggs", "chef", "wizard"} {
		p := filepath.Join(suiteDir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\necho "+name+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Risoluzione da directory esplicita (--bin <dir>)
	targetsFromDir, err := resolvePkgBinaries(suiteDir)
	if err != nil {
		t.Fatalf("resolvePkgBinaries(dir) fallita: %v", err)
	}
	if len(targetsFromDir) != 3 {
		t.Fatalf("attesi 3 binari, ottenuti %d", len(targetsFromDir))
	}
	wantNames := []string{"eggs", "chef", "wizard"}
	for i, want := range wantNames {
		if targetsFromDir[i].Name != want {
			t.Errorf("targets[%d].Name = %q, atteso %q", i, targetsFromDir[i].Name, want)
		}
		wantPath := filepath.Join(suiteDir, want)
		if targetsFromDir[i].LocalPath != wantPath {
			t.Errorf("targets[%d].LocalPath = %q, atteso %q", i, targetsFromDir[i].LocalPath, wantPath)
		}
	}

	// 2. Risoluzione da file eggs esplicito (--bin <dir>/eggs) trova i fratelli chef e wizard nella stessa directory
	targetsFromFile, err := resolvePkgBinaries(filepath.Join(suiteDir, "eggs"))
	if err != nil {
		t.Fatalf("resolvePkgBinaries(file) fallita: %v", err)
	}
	for i, want := range wantNames {
		wantPath := filepath.Join(suiteDir, want)
		if targetsFromFile[i].LocalPath != wantPath {
			t.Errorf("targetsFromFile[%d].LocalPath = %q, atteso %q", i, targetsFromFile[i].LocalPath, wantPath)
		}
	}

	// 3. Directory incompleta (manca wizard) -> errore esplicito
	incompleteDir := t.TempDir()
	for _, name := range []string{"eggs", "chef"} {
		if err := os.WriteFile(filepath.Join(incompleteDir, name), []byte("bin"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := resolvePkgBinaries(incompleteDir); err == nil {
		t.Fatal("resolvePkgBinaries su directory priva di wizard doveva fallire")
	}

	// 4. Comandi remoti di preparazione (--clean) e chmod
	cleanDir, prepNoClean := buildRemotePrepPkgCommand("/eggs/", false)
	if cleanDir != "/eggs" || prepNoClean != "mkdir -p /eggs" {
		t.Errorf("prepNoClean = (%q, %q), atteso (/eggs, mkdir -p /eggs)", cleanDir, prepNoClean)
	}
	_, prepClean := buildRemotePrepPkgCommand("/eggs/", true)
	wantClean := "mkdir -p /eggs && rm -f /eggs/eggs /eggs/chef /eggs/wizard /eggs/penguins-eggs*"
	if prepClean != wantClean {
		t.Errorf("prepClean = %q, atteso %q", prepClean, wantClean)
	}
	gotChmod := buildRemoteChmodPkgCommand("/eggs/")
	wantChmod := "chmod 0755 /eggs/eggs /eggs/chef /eggs/wizard"
	if gotChmod != wantChmod {
		t.Errorf("chmodCmd = %q, atteso %q", gotChmod, wantChmod)
	}

	// 5. Esecuzione completa exportPkgBinaries con mock ssh e scp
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

	if err := exportPkgBinaries(suiteDir, "root@192.168.1.2", "/eggs/", true); err != nil {
		t.Fatalf("exportPkgBinaries con mock ssh/scp fallita: %v", err)
	}
	rawLog, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	calls := string(rawLog)
	for _, expected := range []string{
		"rm -f /eggs/eggs /eggs/chef /eggs/wizard /eggs/penguins-eggs*",
		"root@192.168.1.2:/eggs/eggs",
		"root@192.168.1.2:/eggs/chef",
		"root@192.168.1.2:/eggs/wizard",
		"chmod 0755 /eggs/eggs /eggs/chef /eggs/wizard",
	} {
		if !containsSubstring(calls, expected) {
			t.Errorf("log chiamate ssh/scp non contiene %q:\n%s", expected, calls)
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
