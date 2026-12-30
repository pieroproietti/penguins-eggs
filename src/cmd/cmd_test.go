package main

import (
	"bufio"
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
	"penguins-eggs/src/tools"
)

func TestDispatchSubcommands(t *testing.T) {
	if code := dispatch(nil); code != 0 {
		t.Fatalf("dispatch(nil) = %d, expected 0", code)
	}
	if code := dispatch([]string{"version"}); code != 0 {
		t.Fatalf("dispatch(version) = %d, expected 0", code)
	}
	if code := dispatch([]string{"--help"}); code != 0 {
		t.Fatalf("dispatch(--help) = %d, expected 0", code)
	}
	// Verify that 'prerequisites' is hidden from public help while still directly callable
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
		t.Fatalf("dispatch(--help) = %d, expected 0", helpCode)
	}
	if strings.Contains(helpBuf.String(), "prerequisites") {
		t.Fatalf("printUsage() must not display hidden command 'prerequisites':\n%s", helpBuf.String())
	}
	if strings.Contains(helpBuf.String(), "completion") {
		t.Fatalf("printUsage() must not display hidden command 'completion':\n%s", helpBuf.String())
	}
	if strings.Contains(helpBuf.String(), "detect") {
		t.Fatalf("printUsage() must not display hidden command 'detect':\n%s", helpBuf.String())
	}
	for _, sub := range []string{
		"adapt", "completion", "config", "destroy", "detect", "export",
		"mcp", "prerequisites", "produce", "sysinstall",
		"tools", "uninstall", "cleanup",
	} {
		if code := dispatch([]string{"help", sub}); code != 0 {
			t.Fatalf("dispatch(help %s) = %d, expected 0", sub, code)
		}
	}
	for _, sh := range []string{"bash", "zsh", "fish"} {
		if code := dispatch([]string{"completion", sh}); code != 0 {
			t.Fatalf("dispatch(completion %s) = %d, expected 0", sh, code)
		}
	}
	tmpRoot := t.TempDir()
	if code := dispatch([]string{"completion", "--install", "--root", tmpRoot}); code != 0 {
		t.Fatalf("dispatch(completion --install --root) = %d, expected 0", code)
	}
	if _, err := os.Stat(filepath.Join(tmpRoot, "usr/share/bash-completion/completions/eggs")); err != nil {
		t.Fatalf("bash completion file not installed: %v", err)
	}
	for _, toolSub := range []string{"clean", "grub40", "skel"} {
		if code := dispatch([]string{"tools", toolSub, "--help"}); code != 0 {
			t.Fatalf("dispatch(tools %s --help) = %d, expected 0", toolSub, code)
		}
	}
	if code := dispatch([]string{"tools", "build"}); code != 2 {
		t.Fatalf("dispatch(tools build) should have been removed (exit 2), got %d", code)
	}
	if code := dispatch([]string{"tools", "repo"}); code != 2 {
		t.Fatalf("dispatch(tools repo) should have been removed (exit 2), got %d", code)
	}
	if code := dispatch([]string{"remaster"}); code != 2 {
		t.Fatalf("dispatch(remaster) should have been removed (exit 2), got %d", code)
	}
	if code := dispatch([]string{"wizard"}); code != 2 {
		t.Fatalf("dispatch(wizard) should have been removed (exit 2), got %d", code)
	}
	if code := dispatch([]string{"kill"}); code != 2 {
		t.Fatalf("dispatch(kill) should have been removed (exit 2), got %d", code)
	}
	if code := dispatch([]string{"produce", "--wizard"}); code != 2 {
		t.Fatalf("dispatch(produce --wizard) should have been removed (exit 2), got %d", code)
	}
	if code := dispatch([]string{"produce", "--cryptedclone"}); code != 2 {
		t.Fatalf("dispatch(produce --cryptedclone) should have been removed (exit 2), got %d", code)
	}
	if code := dispatch([]string{"produce", "--path", "/tmp"}); code != 2 {
		t.Fatalf("dispatch(produce --path) should have been removed (exit 2), got %d", code)
	}
	if code := dispatch([]string{"destroy", "--path", "/tmp"}); code != 2 {
		t.Fatalf("dispatch(destroy --path) should have been removed (exit 2), got %d", code)
	}
	if code := dispatch([]string{"produce", "--clone", "--crypted"}); code != 2 {
		t.Fatalf("dispatch(produce --clone --crypted) should fail due to mutual exclusion (exit 2), got %d", code)
	}
	for _, expSub := range []string{"iso", "pkg", "log"} {
		if code := dispatch([]string{"export", expSub, "--help"}); code != 0 {
			t.Fatalf("dispatch(export %s --help) = %d, expected 0", expSub, code)
		}
	}
	if code := dispatch([]string{"config", "--show"}); code != 0 {
		t.Fatalf("dispatch(config --show) = %d, expected 0", code)
	}
	if code := dispatch([]string{"config", "--json"}); code != 0 {
		t.Fatalf("dispatch(config --json) = %d, expected 0", code)
	}
	if code := dispatch([]string{"mcp", "status"}); code != 0 {
		t.Fatalf("dispatch(mcp status) = %d, expected 0", code)
	}
	if code := dispatch([]string{"nonexistent-command"}); code != 2 {
		t.Fatalf("dispatch(nonexistent-command) = %d, expected 2", code)
	}
}

func TestDispatchDetectOnSimulatedRoots(t *testing.T) {
	garudaRoot := filepath.Join("..", "..", "testdata", "roots", "garuda")
	if _, err := os.Stat(garudaRoot); err != nil {
		t.Skipf("testdata not found in %s", garudaRoot)
	}

	if code := dispatch([]string{"detect", garudaRoot}); code != 0 {
		t.Fatalf("dispatch(detect garuda) = %d, expected 0", code)
	}
	if code := dispatch([]string{"detect", "--root", garudaRoot}); code != 0 {
		t.Fatalf("dispatch(detect --root garuda) = %d, expected 0", code)
	}
	if code := dispatch([]string{"detect", "--json", "--root", garudaRoot}); code != 0 {
		t.Fatalf("dispatch(detect --json --root garuda) = %d, expected 0", code)
	}
	// Direct positional compatibility `eggs <rootDir>`
	if code := dispatch([]string{garudaRoot}); code != 0 {
		t.Fatalf("dispatch(garudaRoot) = %d, expected 0", code)
	}

	// Simulated root with a kernel lacking CONFIG_SQUASHFS_ZSTD must report squashfs_zstd=false and recommended_compression=xz
	noZstdRoot := t.TempDir()
	kver := "6.6.0-openeuler"
	for rel, content := range map[string]string{
		"etc/os-release":                         "ID=openEuler\nPRETTY_NAME=\"openEuler 24.03\"\n",
		"usr/bin/dnf":                            "#!/bin/sh\n",
		"usr/bin/dracut":                         "#!/bin/sh\n",
		"usr/lib/dracut/modules.d/90dmsquash-live/module-setup.sh": "#!/bin/sh\n",
		"usr/lib/modules/" + kver + "/modules.dep":                 "",
		"boot/vmlinuz-" + kver:                                     "vmlinuz",
		"boot/config-" + kver:                                      "CONFIG_SQUASHFS=m\nCONFIG_SQUASHFS_XZ=y\n# CONFIG_SQUASHFS_ZSTD is not set\n",
	} {
		full := filepath.Join(noZstdRoot, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0755); err != nil {
			t.Fatal(err)
		}
	}

	origStdout := os.Stdout
	rPipe, wPipe, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = wPipe
	code := dispatch([]string{"detect", "--json", "--root", noZstdRoot})
	_ = wPipe.Close()
	os.Stdout = origStdout
	var outBuf bytes.Buffer
	_, _ = io.Copy(&outBuf, rPipe)
	_ = rPipe.Close()
	if code != 0 {
		t.Fatalf("dispatch(detect --json --root noZstdRoot) = %d, expected 0", code)
	}
	var rep DetectReportJSON
	if err := json.Unmarshal(outBuf.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal detect JSON failed: %v\n%s", err, outBuf.String())
	}
	if rep.SquashfsZstd || rep.RecommendedCompression != "xz" {
		t.Fatalf("expected SquashfsZstd=false RecommendedCompression=xz, got %+v", rep)
	}
}

func TestDispatchSysinstallDryRunWithKrill(t *testing.T) {
	squash := filepath.Join(t.TempDir(), "filesystem.squashfs")
	if err := os.WriteFile(squash, []byte("fake-squashfs"), 0644); err != nil {
		t.Fatal(err)
	}

	// Test both `eggs sysinstall krill --unattended --dry-run ...`
	// and `eggs sysinstall --unattended --dry-run ... krill`
	args1 := []string{
		"sysinstall", "krill",
		"--unattended",
		"--dry-run",
		"--device", "/dev/vda",
		"--squashfs", squash,
		"--hostname", "colibri",
	}
	if code := dispatch(args1); code != 0 {
		t.Fatalf("dispatch(sysinstall krill --unattended --dry-run) = %d, expected 0", code)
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
		t.Fatalf("dispatch(sysinstall --unattended ... krill) = %d, expected 0", code)
	}
}

func TestDispatchSysinstallFinalizeDryRun(t *testing.T) {
	garudaRoot := filepath.Join("..", "..", "testdata", "roots", "garuda")
	if _, err := os.Stat(garudaRoot); err != nil {
		t.Skipf("testdata not found in %s", garudaRoot)
	}

	// Simulate the exact invocation run by Calamares shellprocess@eggs-finalizer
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
		t.Fatalf("dispatch(sysinstall --finalize --initramfs dracut --dry-run) = %d, expected 0", code)
	}
}

func TestResolveAndExportSetupPackage(t *testing.T) {
	suiteDir := t.TempDir()
	setupPath := filepath.Join(suiteDir, "eggs-setup")
	if err := os.WriteFile(setupPath, []byte("#!/bin/sh\necho eggs-setup\n"), 0755); err != nil {
		t.Fatal(err)
	}

	// 1. Resolve from explicit directory (--bin <dir>) containing eggs-setup
	targetFromDir, err := resolveSetupPackage(suiteDir)
	if err != nil {
		t.Fatalf("resolveSetupPackage(dir) failed: %v", err)
	}
	if targetFromDir.Name != "eggs-setup" || targetFromDir.LocalPath != setupPath {
		t.Fatalf("targetFromDir = %+v, expected Name=eggs-setup LocalPath=%q", targetFromDir, setupPath)
	}

	// 2. Resolve from directory containing versioned packages (e.g. dist/):
	// selects the latest version available for runtime.GOARCH while preserving the versioned filename.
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
		t.Fatalf("resolveSetupPackage(distDir) failed: %v", err)
	}
	wantHostName := "eggs-setup-26.12.12-1040-" + runtime.GOARCH
	if targetFromDist.Name != wantHostName || targetFromDist.LocalPath != newVerArchFile {
		t.Fatalf("targetFromDist = %+v, expected Name=%s LocalPath=%q", targetFromDist, wantHostName, newVerArchFile)
	}

	// 3. Resolve from explicit file (--bin <file>) preserves basename (e.g. eggs-setup-26.12.12-1040-arm64)
	armFile := filepath.Join(distDir, "eggs-setup-26.12.12-1040-arm64")
	if err := os.WriteFile(armFile, []byte("arm64-pkg"), 0755); err != nil {
		t.Fatal(err)
	}
	targetFromFile, err := resolveSetupPackage(armFile)
	if err != nil {
		t.Fatalf("resolveSetupPackage(file) failed: %v", err)
	}
	if targetFromFile.Name != "eggs-setup-26.12.12-1040-arm64" || targetFromFile.LocalPath != armFile {
		t.Fatalf("targetFromFile = %+v, expected Name=eggs-setup-26.12.12-1040-arm64 LocalPath=%q", targetFromFile, armFile)
	}

	// 4. Directory missing eggs-setup or nonexistent file -> explicit error
	emptyDir := t.TempDir()
	if _, err := resolveSetupPackage(emptyDir); err == nil {
		t.Fatal("resolveSetupPackage on empty directory should have failed")
	}
	if _, err := resolveSetupPackage(filepath.Join(emptyDir, "does-not-exist")); err == nil {
		t.Fatal("resolveSetupPackage on nonexistent file should have failed")
	}

	// 5. Remote preparation (--clean) and chmod commands
	cleanDir, prepNoClean := buildRemotePrepPkgCommand("/eggs/", false)
	if cleanDir != "/eggs" || prepNoClean != "mkdir -p /eggs" {
		t.Errorf("prepNoClean = (%q, %q), expected (/eggs, mkdir -p /eggs)", cleanDir, prepNoClean)
	}
	_, prepClean := buildRemotePrepPkgCommand("/eggs/", true)
	wantClean := "mkdir -p /eggs && rm -f /eggs/eggs-setup /eggs/eggs-setup-* /eggs/eggs /eggs/chef /eggs/wizard /eggs/penguins-eggs*"
	if prepClean != wantClean {
		t.Errorf("prepClean = %q, expected %q", prepClean, wantClean)
	}
	gotChmod := buildRemoteChmodPkgCommand("/eggs/", "eggs-setup")
	wantChmod := "chmod 0755 /eggs/eggs-setup"
	if gotChmod != wantChmod {
		t.Errorf("chmodCmd = %q, expected %q", gotChmod, wantChmod)
	}

	// 6. Full exportSetupPackage execution with mocked ssh and scp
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
		t.Fatalf("exportSetupPackage with mocked ssh/scp failed: %v", err)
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
			t.Errorf("ssh/scp call log missing %q:\n%s", expected, calls)
		}
	}
	for _, forbidden := range []string{
		"root@192.168.1.2:/eggs/eggs\n",
		"root@192.168.1.2:/eggs/chef",
		"root@192.168.1.2:/eggs/wizard",
	} {
		if containsSubstring(calls, forbidden) {
			t.Errorf("ssh/scp call log must not transfer the three separate binaries (%q):\n%s", forbidden, calls)
		}
	}

	// 7. Versioned multi-architecture resolution and export (eggs export pkg --all)
	allDir := t.TempDir()
	for _, name := range []string{
		"eggs-setup-amd64",                      // unversioned legacy (superseded by newer version)
		"eggs-setup-26.12.11-1040-amd64",        // previous day
		"eggs-setup-26.12.12-0930-amd64",        // earlier build on the same day
		"eggs-setup-26.12.12-1040-amd64",        // latest amd64 version
		"eggs-setup-26.12.11-1040-arm64",        // previous arm64 version
		"eggs-setup-26.12.12-1040-arm64",        // latest arm64 version
		"eggs-setup-26.12.12-1040-loong64",      // latest loong64 version
		"eggs-setup-26.12.12-1040-riscv64",      // latest riscv64 version
		"eggs-setup",                            // must not duplicate binary without arch suffix
		"eggs-setup-26.12.12-1040-amd64.sha256", // auxiliary files with extensions must be ignored
		"eggs-setup-26.12.12-1040-amd64~",       // backup file to ignore
	} {
		if err := os.WriteFile(filepath.Join(allDir, name), []byte("pkg-"+name), 0755); err != nil {
			t.Fatal(err)
		}
	}

	allTargets, err := resolveAllSetupPackages(allDir)
	if err != nil {
		t.Fatalf("resolveAllSetupPackages(allDir) failed: %v", err)
	}
	wantNames := []string{
		"eggs-setup-26.12.12-1040-amd64",
		"eggs-setup-26.12.12-1040-arm64",
		"eggs-setup-26.12.12-1040-loong64",
		"eggs-setup-26.12.12-1040-riscv64",
	}
	if len(allTargets) != len(wantNames) {
		t.Fatalf("len(allTargets) = %d (%+v), expected %d (%v)", len(allTargets), allTargets, len(wantNames), wantNames)
	}
	for i, want := range wantNames {
		if allTargets[i].Name != want {
			t.Errorf("allTargets[%d].Name = %q, expected %q", i, allTargets[i].Name, want)
		}
	}

	if _, err := resolveAllSetupPackages(emptyDir); err == nil {
		t.Fatal("resolveAllSetupPackages on directory without eggs-setup-* should have failed")
	}
	if _, err := resolveAllSetupPackages(setupPath); err == nil {
		t.Fatal("resolveAllSetupPackages on single --bin file should have failed")
	}

	allLogFile := filepath.Join(t.TempDir(), "calls-all.log")
	allMockScript := "#!/bin/sh\nprintf '%s %s\\n' \"$(basename \"$0\")\" \"$*\" >> " + allLogFile + "\n"
	for _, tool := range []string{"ssh", "scp"} {
		if err := os.WriteFile(filepath.Join(mockBin, tool), []byte(allMockScript), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if code := dispatch([]string{"export", "pkg", "--all", "--clean", "--bin", allDir}); code != 0 {
		t.Fatalf("dispatch(export pkg --all --clean --bin ...) = %d, expected 0", code)
	}
	rawAllLog, err := os.ReadFile(allLogFile)
	if err != nil {
		t.Fatal(err)
	}
	allCalls := string(rawAllLog)
	for _, expected := range []string{
		"root@192.168.1.2:/eggs/eggs-setup-26.12.12-1040-amd64",
		"root@192.168.1.2:/eggs/eggs-setup-26.12.12-1040-arm64",
		"root@192.168.1.2:/eggs/eggs-setup-26.12.12-1040-loong64",
		"root@192.168.1.2:/eggs/eggs-setup-26.12.12-1040-riscv64",
		"chmod 0755 /eggs/eggs-setup-26.12.12-1040-amd64 /eggs/eggs-setup-26.12.12-1040-arm64 /eggs/eggs-setup-26.12.12-1040-loong64 /eggs/eggs-setup-26.12.12-1040-riscv64",
	} {
		if !containsSubstring(allCalls, expected) {
			t.Errorf("ssh/scp (--all) call log missing %q:\n%s", expected, allCalls)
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
			t.Fatalf("empty View() for tab %d", tab)
		}
	}
	built := m.buildSettings()
	if built.User != "artisan" || built.CompressionAlgo != "zstd" || built.Installer != "krill" {
		t.Fatalf("unexpected buildSettings result: %+v", built)
	}

	if err := applyConfigSetPairs(&built, []string{"compression=xz", "level=0", "anonymous=true", "ram_mode=false"}); err != nil {
		t.Fatalf("applyConfigSetPairs failed: %v", err)
	}
	if built.CompressionAlgo != "xz" || !built.Anonymous || built.RamMode {
		t.Fatalf("unexpected applyConfigSetPairs values: %+v", built)
	}
	var dummy DetectReportJSON
	if raw, err := json.Marshal(dummy); err != nil || len(raw) == 0 {
		t.Fatalf("marshal DetectReportJSON failed: %v", err)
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

	// Create newer ISOs from other hosts/distros: they MUST NOT be selected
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
		t.Fatalf("findLatestLocalISO failed: %v", err)
	}
	if gotLatest != newMatchingCloneISO {
		t.Errorf("findLatestLocalISO = %q, expected %q", gotLatest, newMatchingCloneISO)
	}

	displayTarget, rmCmd := buildRemoteCleanISOCommand("/var/lib/vz/template/iso/", pattern)
	wantTarget := "/var/lib/vz/template/iso/egg-of-debian-trixie-colibri*-amd64-*.iso"
	if displayTarget != wantTarget {
		t.Errorf("displayTarget = %q, expected %q", displayTarget, wantTarget)
	}
	if rmCmd != "rm -f "+wantTarget {
		t.Errorf("rmCmd = %q, expected %q", rmCmd, "rm -f "+wantTarget)
	}
}

func TestEggsUninstallCommand(t *testing.T) {
	// 1. Non-root against "/" requires sudo and suggests sudo eggs uninstall.
	var out, errOut bytes.Buffer
	code := runUninstallWithEnv([]string{"--purge"}, func() int { return 1000 }, os.Getenv, &out, &errOut)
	if code != 1 {
		t.Fatalf("expected exit code 1 when non-root on /, got %d", code)
	}
	if !strings.Contains(errOut.String(), "sudo eggs uninstall --purge") {
		t.Fatalf("expected sudo eggs uninstall --purge hint, got %q", errOut.String())
	}

	// 2. Conflicting --prefix and --usr-bin returns exit code 2.
	out.Reset()
	errOut.Reset()
	code = runUninstallWithEnv([]string{"--prefix", "/opt/custom", "--usr-bin"}, func() int { return 0 }, os.Getenv, &out, &errOut)
	if code != 2 {
		t.Fatalf("expected exit code 2 on conflicting --prefix and --usr-bin, got %d", code)
	}

	// 3. Populate a fake root with binaries in both /usr/local/bin and /usr/bin, completions, ~/.chef, and /etc/penguins-eggs.d.
	tmpRoot := t.TempDir()
	localBin := filepath.Join(tmpRoot, "usr/local/bin")
	usrBin := filepath.Join(tmpRoot, "usr/bin")
	etcConfig := filepath.Join(tmpRoot, "etc/penguins-eggs.d")
	userChef := filepath.Join(tmpRoot, "home/artisan/.chef")

	for _, dir := range []string{localBin, usrBin, etcConfig, userChef} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range tools.SuiteBinaries {
		if err := os.WriteFile(filepath.Join(localBin, name), []byte("bin"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(usrBin, name), []byte("bin-dup"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, sysPath := range tools.SystemCompletionPaths {
		full := filepath.Join(tmpRoot, strings.TrimPrefix(sysPath, "/"))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("# completion"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(userChef, "recipe.yaml"), []byte("name: test\n"), 0644); err != nil {
		t.Fatal(err)
	}
	customYAML := filepath.Join(etcConfig, "custom.yaml")
	if err := os.WriteFile(customYAML, []byte("anonymous: true\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// 4. `eggs uninstall --root <tmpRoot>` removes binaries, completions, and ~/.chef, while keeping /etc/penguins-eggs.d.
	out.Reset()
	errOut.Reset()
	if code := runUninstallWithEnv([]string{"--root", tmpRoot}, func() int { return 1000 }, os.Getenv, &out, &errOut); code != 0 {
		t.Fatalf("eggs uninstall --root failed with code %d: %s", code, errOut.String())
	}
	for _, dir := range []string{localBin, usrBin} {
		for _, name := range tools.SuiteBinaries {
			if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
				t.Fatalf("expected %s removed from %s, stat err=%v", name, dir, err)
			}
		}
	}
	for _, sysPath := range tools.SystemCompletionPaths {
		full := filepath.Join(tmpRoot, strings.TrimPrefix(sysPath, "/"))
		if _, err := os.Stat(full); !os.IsNotExist(err) {
			t.Fatalf("expected completion %s removed, stat err=%v", full, err)
		}
	}
	if _, err := os.Stat(userChef); !os.IsNotExist(err) {
		t.Fatalf("expected %s removed, stat err=%v", userChef, err)
	}
	if _, err := os.Stat(customYAML); err != nil {
		t.Fatalf("expected %s preserved without --purge: %v", customYAML, err)
	}
	if !strings.Contains(out.String(), "[KEPT]") || !strings.Contains(out.String(), "--purge") {
		t.Fatalf("expected [KEPT] --purge hint, got:\n%s", out.String())
	}

	// 5. `eggs uninstall --purge --root <tmpRoot>` also removes /etc/penguins-eggs.d.
	out.Reset()
	errOut.Reset()
	if code := runUninstallWithEnv([]string{"--purge", "--root", tmpRoot}, func() int { return 1000 }, os.Getenv, &out, &errOut); code != 0 {
		t.Fatalf("eggs uninstall --purge --root failed with code %d: %s", code, errOut.String())
	}
	if _, err := os.Stat(etcConfig); !os.IsNotExist(err) {
		t.Fatalf("expected %s purged, stat err=%v", etcConfig, err)
	}
	if !strings.Contains(out.String(), "[PURGED]") {
		t.Fatalf("expected [PURGED] in output, got:\n%s", out.String())
	}
}

func TestDispatchDetectRISCV64Diagnostics(t *testing.T) {
	riscvRoot := t.TempDir()
	for rel, content := range map[string]string{
		"etc/os-release":                         "ID=debian\nPRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nVERSION_CODENAME=trixie\n",
		"usr/bin/apt-get":                        "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/live": "#!/bin/sh\n",
		"proc/cpuinfo":                           "processor\t: 0\nisa\t\t: rv64imafdcv_zicbom_zicboz_zicond_zihintntl_zihintpause_zimop_zfa_zfhmin_zcb_zcmop_zba_zbb_zbs_zvbb_zvfhmin_zvkt_zawrs\nmmu\t\t: sv48\n",
	} {
		full := filepath.Join(riscvRoot, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"sys/firmware/efi/efivars", "sys/firmware/acpi/tables"} {
		if err := os.MkdirAll(filepath.Join(riscvRoot, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}

	captureDetect := func(args ...string) (int, string) {
		t.Helper()
		origStdout := os.Stdout
		rPipe, wPipe, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout = wPipe
		code := dispatch(args)
		_ = wPipe.Close()
		os.Stdout = origStdout
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, rPipe)
		_ = rPipe.Close()
		return code, buf.String()
	}

	code, jsonOut := captureDetect("detect", "--json", "--root", riscvRoot)
	if code != 0 {
		t.Fatalf("detect --json on simulated riscv64 root returned %d:\n%s", code, jsonOut)
	}
	var rep DetectReportJSON
	if err := json.Unmarshal([]byte(jsonOut), &rep); err != nil {
		t.Fatalf("unmarshal detect JSON failed: %v\n%s", err, jsonOut)
	}
	if rep.RISCV == nil || !rep.RISCV.RVA23Ready || rep.RISCV.ISAProfile != "RVA23U64" || !rep.RISCV.UEFI || !rep.RISCV.BRSReady || rep.RISCV.HWDesc != "acpi" {
		t.Fatalf("unexpected RISC-V JSON report: %+v", rep.RISCV)
	}

	codeText, textOut := captureDetect("detect", "--root", riscvRoot)
	if codeText != 0 {
		t.Fatalf("detect text on simulated riscv64 root returned %d", codeText)
	}
	if !strings.Contains(textOut, "RISC-V ISA:") || !strings.Contains(textOut, "RVA23U64") || !strings.Contains(textOut, "UEFI / BRS") {
		t.Fatalf("expected RISC-V ISA and UEFI/BRS lines in detect output, got:\n%s", textOut)
	}
}

func TestExportRemoteShellQuotingAndProduceStdinHelpers(t *testing.T) {
	// 1. buildRemoteCleanISOCommand must single-quote literal segments while keeping '*' glob wildcards
	_, rmCmd := buildRemoteCleanISOCommand("/var/lib/vz/template/iso", "my iso; $(reboot)`id`'x'*-amd64-*.iso")
	wantRm := `rm -f /var/lib/vz/template/iso/'my iso; $(reboot)` + "`id`" + `'\''x'\'''*-amd64-*.iso`
	if rmCmd != wantRm {
		t.Fatalf("buildRemoteCleanISOCommand injection not properly quoted:\ngot:  %s\nwant: %s", rmCmd, wantRm)
	}

	// Bare '*' or path traversal '/' in pattern must never wipe remoteDir or traverse upward
	_, bareStar := buildRemoteCleanISOCommand("/var/lib/vz/template/iso", "*")
	if bareStar != "rm -f /var/lib/vz/template/iso/''" {
		t.Fatalf("bare '*' pattern was not neutralized: %s", bareStar)
	}
	_, slashTraversal := buildRemoteCleanISOCommand("/var/lib/vz/template/iso", "../../etc/*.conf")
	if strings.Contains(slashTraversal, "../../") {
		t.Fatalf("directory separator in pattern allowed path traversal: %s", slashTraversal)
	}

	// 2. buildRemoteExportLogsScript must use POSIX single quotes (never Go %q double quotes)
	logScript := buildRemoteExportLogsScript("/tmp/$(whoami)/`pwn`/'dir'", []string{"penguins-eggs.log", "custom.yaml"})
	if strings.Contains(logScript, `"/tmp/$(whoami)`) {
		t.Fatalf("exportLogs script used double quotes allowing command substitution:\n%s", logScript)
	}
	wantDirQuoted := `'/tmp/$(whoami)/` + "`pwn`" + `/'\''dir'\'''`
	if !strings.Contains(logScript, "mkdir -p -- "+wantDirQuoted+" && cd -- "+wantDirQuoted) {
		t.Fatalf("exportLogs script missing POSIX single-quoted remoteDir:\n%s", logScript)
	}

	// 3. --luks-passphrase-stdin + --abort-on-stdin-eof streaming protocol
	rPipe, wPipe, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rPipe.Close()

	if _, err := wPipe.WriteString("MyStr0ng$Pass!\n"); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(rPipe)
	gotPass, err := readLuksPassphraseFromReader(br)
	if err != nil || gotPass != "MyStr0ng$Pass!" {
		t.Fatalf("readLuksPassphraseFromReader = (%q, %v), want (%q, nil)", gotPass, err, "MyStr0ng$Pass!")
	}

	eofTriggered := make(chan struct{}, 1)
	stopWatch := startStdinEOFAbortWatcher(br, func() {
		eofTriggered <- struct{}{}
	})
	defer stopWatch()

	// Closing the writer (as wizard does on Ctrl+X) must immediately fire the EOF abort callback
	_ = wPipe.Close()
	select {
	case <-eofTriggered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for stdin EOF abort watcher")
	}
}

func TestPrerequisitesCommandOptionalSshpassExitZero(t *testing.T) {
	capturePrereq := func(args ...string) (int, string) {
		t.Helper()
		origStdout := os.Stdout
		rPipe, wPipe, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout = wPipe
		code := dispatch(append([]string{"prerequisites"}, args...))
		_ = wPipe.Close()
		os.Stdout = origStdout
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, rPipe)
		_ = rPipe.Close()
		return code, buf.String()
	}

	tmpRoot := t.TempDir()
	for rel, content := range map[string]string{
		"etc/os-release":                         "ID=debian\n",
		"usr/bin/apt-get":                        "#!/bin/sh\n",
		"usr/bin/mksquashfs":                     "#!/bin/sh\n",
		"usr/bin/xorriso":                        "#!/bin/sh\n",
		"usr/sbin/mkfs.vfat":                     "#!/bin/sh\n",
		"usr/bin/mmd":                            "#!/bin/sh\n",
		"usr/bin/mcopy":                          "#!/bin/sh\n",
		"usr/bin/git":                            "#!/bin/sh\n",
		"usr/bin/rsync":                          "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/live": "# live\n",
		"usr/sbin/grub-install":                  "#!/bin/sh\n",
		"usr/lib/grub/x86_64-efi/monolithic/grubx64.efi": "efi",
		"usr/lib/ISOLINUX/isolinux.bin":                  "bios",
		"usr/lib/ISOLINUX/isohdpfx.bin":                  "mbr",
		"usr/lib/syslinux/modules/bios/ldlinux.c32":      "c32",
	} {
		full := filepath.Join(tmpRoot, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0755); err != nil {
			t.Fatal(err)
		}
	}

	// Without sshpass: all required prerequisites are present, optional sshpass reported, exit 0.
	code, out := capturePrereq("--root", tmpRoot)
	if code != 0 {
		t.Fatalf("eggs prerequisites --root without sshpass returned %d:\n%s", code, out)
	}
	if !strings.Contains(out, "All prerequisites are present") || !strings.Contains(out, "Optional packages missing") || !strings.Contains(out, "sshpass") {
		t.Fatalf("unexpected output without sshpass:\n%s", out)
	}

	// With sshpass present: no optional packages missing, exit 0.
	if err := os.WriteFile(filepath.Join(tmpRoot, "usr/bin/sshpass"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	code, out = capturePrereq("--root", tmpRoot)
	if code != 0 {
		t.Fatalf("eggs prerequisites --root with sshpass returned %d:\n%s", code, out)
	}
	if strings.Contains(out, "Optional packages missing") {
		t.Fatalf("unexpected optional missing line when sshpass is present:\n%s", out)
	}

	// Host --dry-run must also exit 0.
	codeDry, _ := capturePrereq("--dry-run")
	if codeDry != 0 {
		t.Fatalf("eggs prerequisites --dry-run returned %d, expected 0", codeDry)
	}
}
