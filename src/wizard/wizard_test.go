package wizard

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestWizardZeroInternalEngineDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", "{{join .Deps \"\\n\"}}", "penguins-eggs/src/cmd/wizard").CombinedOutput()
	if err != nil {
		t.Fatalf("go list failed: %v\n%s", err, string(out))
	}
	deps := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, pkg := range deps {
		pkg = strings.TrimSpace(pkg)
		if strings.HasPrefix(pkg, "penguins-eggs/") && pkg != "penguins-eggs/src/wizard" {
			t.Fatalf("decoupling violation: wizard depends on internal package %s", pkg)
		}
	}
}

func TestSingleScreenHeaderAndConfigDefaults(t *testing.T) {
	tmpBin := t.TempDir()
	fakeEggs := writeFakeScript(t, tmpBin, "eggs", `#!/bin/sh
case "$1 $2" in
  "detect --json")
    printf '%s\n' '{"distro":"Debian GNU/Linux 13 (trixie)","arch":"amd64","has_display":true,"auto_iso_prefix":"egg-of-debian-trixie-colibri-amd64"}'
    ;;
  "config --json")
    printf '%s\n' '{"compression_algo":"xz","anonymous":true}'
    ;;
esac
`)

	t.Setenv("PATH", tmpBin)

	m := NewModel(Options{
		AppVersion: "v-test",
		EggsBin:    fakeEggs,
	})
	if !m.sys.EggsFound {
		t.Fatal("eggs should have been detected")
	}
	if m.sys.EnvironmentLabel() != "Desktop" {
		t.Fatalf("expected Desktop environment, got %q", m.sys.EnvironmentLabel())
	}
	if !m.anonymous || produceCompressions[m.compIdx].Algo != "xz" {
		t.Fatalf("defaults from eggs config --json not applied: compIdx=%d anonymous=%v", m.compIdx, m.anonymous)
	}

	rendered := m.View()
	for _, want := range []string{
		"PENGUINS-EGGS WIZARD (v-test)",
		"Debian GNU/Linux 13 (trixie)",
		"Desktop",
		"amd64",
		"ISO Prefix",
		"Compression",
		"Mode",
		"Anonymous",
		"eggs produce --compression xz --anonymous -y",
		"Live output (stdout / stderr)",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("main dashboard is missing %q:\n%s", want, rendered)
		}
	}

	// No references to removed tabs or chef
	for _, forbidden := range []string{"Install [LIVE]", "chef"} {
		if strings.Contains(rendered, forbidden) {
			t.Fatalf("view still contains %q:\n%s", forbidden, rendered)
		}
	}

	if _, err := ResolveInvocation(CommandSpec{Binary: "chef", Args: []string{"list"}}, m.sys); err == nil {
		t.Fatal("ResolveInvocation should have rejected binaries other than 'eggs'")
	}
}

func TestConfigShowFallbackAndCLIEnvironment(t *testing.T) {
	tmpBin := t.TempDir()
	fakeEggs := writeFakeScript(t, tmpBin, "eggs", `#!/bin/sh
if [ "$1" = "detect" ] && [ "$2" = "--json" ]; then
  printf '%s\n' '{"distro":"Arch Linux","arch":"arm64","has_display":false}'
  exit 0
fi
if [ "$1" = "config" ] && [ "$2" = "--json" ]; then
  exit 1
fi
if [ "$1" = "config" ] && [ "$2" = "--show" ]; then
  cat <<'EOF'
Compression: gzip (level 6)
ISO Prefix: custom-arch
Anonymous: true
EOF
  exit 0
fi
exit 0
`)

	m := NewModel(Options{AppVersion: "v-test", EggsBin: fakeEggs})
	if m.sys.EnvironmentLabel() != "CLI" || m.sys.Arch != "arm64" {
		t.Fatalf("CLI/arm64 header not detected: env=%s arch=%s", m.sys.EnvironmentLabel(), m.sys.Arch)
	}
	if produceCompressions[m.compIdx].Algo != "gzip" || m.prefixInput.Value() != "custom-arch" || !m.anonymous {
		t.Fatalf("eggs config --show fallback not applied: algo=%s prefix=%q anon=%v",
			produceCompressions[m.compIdx].Algo, m.prefixInput.Value(), m.anonymous)
	}
}

func TestKrillStyleBasicTTYAndFormNavigation(t *testing.T) {
	t.Setenv("TERM", "linux")

	sys := SystemStatus{
		EggsPath:  "/usr/bin/eggs",
		EggsFound: true,
		Distro:    "Debian",
		Arch:      "amd64",
		EUID:      0,
	}
	m := newModelWithState(Options{AppVersion: "v-test"}, sys, EggsConfig{CompressionAlgo: "zstd"})

	rendered := m.View()
	if !strings.Contains(rendered, "+---") || !strings.Contains(rendered, "< zstd") || !strings.Contains(rendered, "< standard") {
		t.Fatalf("BasicTTY fallback inconsistent with src/krill/tui.go:\n%s", rendered)
	}

	// Tab advances across form fields (without switching views)
	for _, expField := range []int{fieldCompression, fieldMode, fieldAnonymous, fieldActions, fieldPrefix} {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyTab})
		m = next.(Model)
		if m.focus != expField {
			t.Fatalf("Tab should have moved focus to field %d, got %d", expField, m.focus)
		}
	}

	// On a non-text field (e.g. fieldCompression), 'q' quits wizard
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(Model)
	if m.isTextFocused() {
		t.Fatal("fieldCompression should not have text focus")
	}
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	m = next.(Model)
	if !m.quitting || cmd == nil {
		t.Fatal("pressing 'q' outside textinput should quit wizard")
	}

	// Esc quits wizard even when the prefix textinput is focused
	m.quitting = false
	m.focus = fieldPrefix
	m.syncFocus()
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(Model)
	if !m.quitting || cmd == nil {
		t.Fatal("pressing Esc should quit wizard even from the ISO Prefix field")
	}
}

func TestProduceModesAndPrivilegeResolution(t *testing.T) {
	sysUserSudo := SystemStatus{
		EggsPath:  "/usr/bin/eggs",
		EggsFound: true,
		Elevator:  "sudo",
		EUID:      1000,
	}
	sysRoot := sysUserSudo
	sysRoot.EUID = 0
	sysRoot.Elevator = ""

	m := NewModel(Options{AppVersion: "v-test"})
	m.sys = sysUserSudo
	m.prefixInput.SetValue("my-iso")
	m.compIdx = 0 // zstd
	m.anonymous = true

	// 1. Standard mode
	m.modeIdx = 0
	prevStd := PreviewCommandLine(m.BuildProduceSpec(false), sysUserSudo)
	if prevStd != "sudo eggs produce --prefix my-iso --compression zstd --anonymous -y" {
		t.Fatalf("unexpected standard preview: %q", prevStd)
	}

	// 2. --clone mode (selector with right arrow)
	m.focus = fieldMode
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = next.(Model)
	prevClone := PreviewCommandLine(m.BuildProduceSpec(false), sysUserSudo)
	if prevClone != "sudo eggs produce --prefix my-iso --compression zstd --clone --anonymous -y" {
		t.Fatalf("unexpected --clone preview: %q", prevClone)
	}

	// 3. --crypted mode
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = next.(Model)
	specCrypted := m.BuildProduceSpec(false)
	rcUser, err := ResolveInvocation(specCrypted, sysUserSudo)
	if err != nil {
		t.Fatalf("ResolveInvocation(user+sudo) failed: %v", err)
	}
	if rcUser.DisplayLine != "sudo eggs produce --prefix my-iso --compression zstd --crypted --anonymous -y" {
		t.Fatalf("unexpected --crypted DisplayLine: %q", rcUser.DisplayLine)
	}

	// Running directly as root must not prepend sudo
	rcRoot, err := ResolveInvocation(specCrypted, sysRoot)
	if err != nil {
		t.Fatalf("ResolveInvocation(root) failed: %v", err)
	}
	if strings.HasPrefix(rcRoot.DisplayLine, "sudo ") {
		t.Fatalf("running as root must not use sudo: %q", rcRoot.DisplayLine)
	}

	// --dry-run does not require sudo
	rcDry, err := ResolveInvocation(m.BuildProduceSpec(true), sysUserSudo)
	if err != nil {
		t.Fatalf("ResolveInvocation(dry-run) failed: %v", err)
	}
	if strings.HasPrefix(rcDry.DisplayLine, "sudo ") || !strings.HasSuffix(rcDry.DisplayLine, "--dry-run") {
		t.Fatalf("unexpected dry-run DisplayLine: %q", rcDry.DisplayLine)
	}
}

func TestDirectLaunchLiveStreamingAndExitCode(t *testing.T) {
	tmpBin := t.TempDir()
	fakeEggs := writeFakeScript(t, tmpBin, "eggs", `#!/bin/sh
if [ "$1" = "detect" ]; then
  printf '%s\n' '{"distro":"Debian","arch":"amd64","has_display":false}'
  exit 0
fi
if [ "$1" = "config" ]; then
  printf '%s\n' '{"compression_algo":"zstd","anonymous":false}'
  exit 0
fi
if [ "$1" = "fail-test" ]; then
  echo "simulated error" >&2
  exit 42
fi
echo "==> Step 1 starting produce"
printf "progress 10%%\rprogress 100%%\n"
echo "test warning on stderr" >&2
exit 0
`)

	m := NewModel(Options{
		AppVersion: "v-test",
		EggsBin:    fakeEggs,
	})

	// Select Dry run (--dry-run) action and press Enter: direct launch without confirmation modal
	m.focus = fieldActions
	m.actionIdx = actionDryRun
	m.syncFocus()

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if cmd == nil || m.runner.stage != runnerRunning {
		t.Fatalf("expected direct launch in runnerRunning state, got stage=%v cmd=%v", m.runner.stage, cmd)
	}

	drainRunnerChannel(t, &m)

	if m.runner.stage != runnerFinished || m.runner.exitCode != 0 {
		t.Fatalf("execution did not finish with exit 0: stage=%v code=%d err=%v", m.runner.stage, m.runner.exitCode, m.runner.runErr)
	}

	screen := m.View()
	for _, want := range []string{
		"ISO Prefix",
		"==> Step 1 starting produce",
		"progress 100%",
		"test warning on stderr",
		"Completed (exit 0",
	} {
		if !strings.Contains(screen, want) {
			t.Fatalf("unified screen does not display %q:\n%s", want, screen)
		}
	}

	// Verify non-zero exit code capture
	_ = m.launchCommand(CommandSpec{
		Title:     "Test Exit Code",
		Binary:    "eggs",
		Args:      []string{"fail-test"},
		NeedsRoot: false,
	})
	drainRunnerChannel(t, &m)
	if m.runner.stage != runnerFinished || m.runner.exitCode != 42 {
		t.Fatalf("expected exitCode=42, got stage=%v code=%d", m.runner.stage, m.runner.exitCode)
	}
}

func drainRunnerChannel(t *testing.T, m *Model) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for m.runner.stage == runnerRunning && time.Now().Before(deadline) {
		if m.runner.msgCh == nil {
			break
		}
		select {
		case msg, ok := <-m.runner.msgCh:
			if !ok {
				m.runner.msgCh = nil
				break
			}
			next, _ := m.Update(msg)
			*m = next.(Model)
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for streaming output from os/exec process")
		}
	}
}

func writeFakeScript(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWizardFallbackToXZWhenKernelLacksSquashfsZstd(t *testing.T) {
	tmpBin := t.TempDir()
	fakeEggs := writeFakeScript(t, tmpBin, "eggs", `#!/bin/sh
case "$1 $2" in
  "detect --json")
    printf '%s\n' '{"distro":"openEuler 24.03 (LTS-SP1)","arch":"amd64","squashfs_zstd":false,"recommended_compression":"xz"}'
    ;;
  "config --json")
    printf '%s\n' '{"compression_algo":"zstd","anonymous":false}'
    ;;
esac
`)

	t.Setenv("PATH", tmpBin)

	m := NewModel(Options{
		AppVersion: "v-test",
		EggsBin:    fakeEggs,
	})
	if produceCompressions[m.compIdx].Algo != "xz" {
		t.Fatalf("expected wizard to select xz when squashfs_zstd=false, got %q", produceCompressions[m.compIdx].Algo)
	}
	rendered := m.View()
	if !strings.Contains(rendered, "eggs produce --compression xz -y") {
		t.Fatalf("expected preview command to use --compression xz:\n%s", rendered)
	}
}
