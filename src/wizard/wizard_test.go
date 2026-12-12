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
		t.Fatalf("go list fallito: %v\n%s", err, string(out))
	}
	deps := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, pkg := range deps {
		pkg = strings.TrimSpace(pkg)
		if strings.HasPrefix(pkg, "penguins-eggs/") && pkg != "penguins-eggs/src/wizard" {
			t.Fatalf("violazione disaccoppiamento: wizard dipende dal pacchetto interno %s", pkg)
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
		t.Fatal("eggs doveva essere rilevato")
	}
	if m.sys.EnvironmentLabel() != "Desktop" {
		t.Fatalf("atteso ambiente Desktop, got %q", m.sys.EnvironmentLabel())
	}
	if !m.anonymous || produceCompressions[m.compIdx].Algo != "xz" {
		t.Fatalf("default da eggs config --json non applicati: compIdx=%d anonymous=%v", m.compIdx, m.anonymous)
	}

	rendered := m.View()
	for _, want := range []string{
		"PENGUINS-EGGS WIZARD (v-test)",
		"Debian GNU/Linux 13 (trixie)",
		"Desktop",
		"amd64",
		"Prefisso ISO",
		"Compressione",
		"Modalità",
		"Anonymous",
		"eggs produce --compression xz --anonymous -y",
		"Output live (stdout / stderr)",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("plancia principale priva di %q:\n%s", want, rendered)
		}
	}

	// Nessun riferimento a tab rimosse o chef
	for _, forbidden := range []string{"Install [LIVE]", "chef"} {
		if strings.Contains(rendered, forbidden) {
			t.Fatalf("la vista contiene ancora %q:\n%s", forbidden, rendered)
		}
	}

	if _, err := ResolveInvocation(CommandSpec{Binary: "chef", Args: []string{"list"}}, m.sys); err == nil {
		t.Fatal("ResolveInvocation doveva rifiutare binari diversi da 'eggs'")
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
		t.Fatalf("header CLI/arm64 non rilevato: env=%s arch=%s", m.sys.EnvironmentLabel(), m.sys.Arch)
	}
	if produceCompressions[m.compIdx].Algo != "gzip" || m.prefixInput.Value() != "custom-arch" || !m.anonymous {
		t.Fatalf("fallback eggs config --show non applicato: algo=%s prefix=%q anon=%v",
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
		t.Fatalf("fallback BasicTTY non coerente con src/krill/tui.go:\n%s", rendered)
	}

	// Tab avanza tra i campi del form (senza cambiare vista)
	for _, expField := range []int{fieldCompression, fieldMode, fieldAnonymous, fieldActions, fieldPrefix} {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyTab})
		m = next.(Model)
		if m.focus != expField {
			t.Fatalf("Tab doveva spostare il focus al campo %d, got %d", expField, m.focus)
		}
	}

	// Su un campo non testuale (es. fieldCompression), 'q' chiude wizard
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(Model)
	if m.isTextFocused() {
		t.Fatal("fieldCompression non doveva avere focus testuale")
	}
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	m = next.(Model)
	if !m.quitting || cmd == nil {
		t.Fatal("tasto 'q' fuori dal textinput doveva chiudere wizard")
	}

	// Esc chiude wizard anche quando il textinput del prefisso ha il focus
	m.quitting = false
	m.focus = fieldPrefix
	m.syncFocus()
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(Model)
	if !m.quitting || cmd == nil {
		t.Fatal("tasto Esc doveva chiudere wizard anche dal campo Prefisso ISO")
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
	m.prefixInput.SetValue("mia-iso")
	m.compIdx = 0 // zstd
	m.anonymous = true

	// 1. Modalità standard
	m.modeIdx = 0
	prevStd := PreviewCommandLine(m.BuildProduceSpec(false), sysUserSudo)
	if prevStd != "sudo eggs produce --prefix mia-iso --compression zstd --anonymous -y" {
		t.Fatalf("preview standard inattesa: %q", prevStd)
	}

	// 2. Modalità --clone (selettore con freccia destra)
	m.focus = fieldMode
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = next.(Model)
	prevClone := PreviewCommandLine(m.BuildProduceSpec(false), sysUserSudo)
	if prevClone != "sudo eggs produce --prefix mia-iso --compression zstd --clone --anonymous -y" {
		t.Fatalf("preview --clone inattesa: %q", prevClone)
	}

	// 3. Modalità --crypted
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = next.(Model)
	specCrypted := m.BuildProduceSpec(false)
	rcUser, err := ResolveInvocation(specCrypted, sysUserSudo)
	if err != nil {
		t.Fatalf("ResolveInvocation(user+sudo) fallito: %v", err)
	}
	if rcUser.DisplayLine != "sudo eggs produce --prefix mia-iso --compression zstd --crypted --anonymous -y" {
		t.Fatalf("DisplayLine --crypted inattesa: %q", rcUser.DisplayLine)
	}

	// Come root diretto non deve anteporre sudo
	rcRoot, err := ResolveInvocation(specCrypted, sysRoot)
	if err != nil {
		t.Fatalf("ResolveInvocation(root) fallito: %v", err)
	}
	if strings.HasPrefix(rcRoot.DisplayLine, "sudo ") {
		t.Fatalf("da root non deve usare sudo: %q", rcRoot.DisplayLine)
	}

	// --dry-run non richiede sudo
	rcDry, err := ResolveInvocation(m.BuildProduceSpec(true), sysUserSudo)
	if err != nil {
		t.Fatalf("ResolveInvocation(dry-run) fallito: %v", err)
	}
	if strings.HasPrefix(rcDry.DisplayLine, "sudo ") || !strings.HasSuffix(rcDry.DisplayLine, "--dry-run") {
		t.Fatalf("DisplayLine dry-run inattesa: %q", rcDry.DisplayLine)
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
  echo "errore simulato" >&2
  exit 42
fi
echo "==> Step 1 avvio produce"
printf "progresso 10%%\rprogresso 100%%\n"
echo "warning di test su stderr" >&2
exit 0
`)

	m := NewModel(Options{
		AppVersion: "v-test",
		EggsBin:    fakeEggs,
	})

	// Seleziona l'azione Simula (--dry-run) e premi Enter: avvio diretto senza modale di conferma
	m.focus = fieldActions
	m.actionIdx = actionDryRun
	m.syncFocus()

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if cmd == nil || m.runner.stage != runnerRunning {
		t.Fatalf("atteso avvio diretto in stato runnerRunning, got stage=%v cmd=%v", m.runner.stage, cmd)
	}

	drainRunnerChannel(t, &m)

	if m.runner.stage != runnerFinished || m.runner.exitCode != 0 {
		t.Fatalf("esecuzione non completata con exit 0: stage=%v code=%d err=%v", m.runner.stage, m.runner.exitCode, m.runner.runErr)
	}

	screen := m.View()
	for _, want := range []string{
		"Prefisso ISO",
		"==> Step 1 avvio produce",
		"progresso 100%",
		"warning di test su stderr",
		"Completato (exit 0",
	} {
		if !strings.Contains(screen, want) {
			t.Fatalf("la schermata unificata non mostra %q:\n%s", want, screen)
		}
	}

	// Verifica cattura exit code != 0
	_ = m.launchCommand(CommandSpec{
		Title:     "Test Exit Code",
		Binary:    "eggs",
		Args:      []string{"fail-test"},
		NeedsRoot: false,
	})
	drainRunnerChannel(t, &m)
	if m.runner.stage != runnerFinished || m.runner.exitCode != 42 {
		t.Fatalf("atteso exitCode=42, got stage=%v code=%d", m.runner.stage, m.runner.exitCode)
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
			t.Fatal("timeout in attesa dello streaming dal processo os/exec")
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
