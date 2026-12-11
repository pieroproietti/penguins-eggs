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
	deps := string(out)
	forbidden := []string{
		"penguins-eggs/src/ovary",
		"penguins-eggs/src/krill",
		"penguins-eggs/src/chef",
		"penguins-eggs/src/census",
		"penguins-eggs/src/mcp",
	}
	for _, pkg := range forbidden {
		if strings.Contains(deps, pkg) {
			t.Fatalf("violazione disaccoppiamento: wizard non deve dipendere da %s", pkg)
		}
	}
}

func TestChefGracefulAbsenceDoesNotBlockWizard(t *testing.T) {
	tmpBin := t.TempDir()
	fakeEggs := writeFakeScript(t, tmpBin, "eggs", `#!/bin/sh
case "$1 $2" in
  "detect --json")
    printf '%s\n' '{"distro":"Debian GNU/Linux 13 (trixie)","arch":"amd64","pkg_manager":"apt","initramfs_driver":"live-boot","is_live":false,"auto_iso_prefix":"egg-of-debian-trixie-colibri-amd64"}'
    ;;
  "config --json")
    printf '%s\n' '{"work_dir":"/home/eggs","user":"live","password":"evolution","compression_algo":"zstd","compression_level":3,"installer":"krill","ram_mode":true,"anonymous":true}'
    ;;
esac
`)

	t.Setenv("PATH", tmpBin) // Nessun `chef` in questo PATH isolato

	m := NewModel(Options{
		AppVersion: "v-test",
		EggsBin:    fakeEggs,
	})
	if !m.sys.EggsFound {
		t.Fatal("eggs doveva essere rilevato")
	}
	if m.sys.ChefFound {
		t.Fatalf("chef NON doveva essere rilevato nel PATH isolato (trovato %q)", m.sys.ChefPath)
	}
	if !m.produce.anonymous || !m.config.anonymous {
		t.Fatal("il flag anonymous=true letto da eggs config --json doveva propagarsi alle viste")
	}

	// Tutte le viste (inclusa Chef assente) devono renderizzarsi senza errori o panic
	for _, v := range []ViewID{ViewProduce, ViewInstall, ViewChef, ViewConfig, ViewLogs} {
		next, _ := m.switchView(v)
		m = next.(Model)
		rendered := m.View()
		if rendered == "" {
			t.Fatalf("View() vuota per scheda %d", v)
		}
		if v == ViewChef && !strings.Contains(rendered, "non è installato") {
			t.Fatalf("la vista Chef doveva segnalare garbatamente l'assenza di chef:\n%s", rendered)
		}
	}
}

func TestChefIntegrationAndViewsWithFakeBinaries(t *testing.T) {
	tmpBin := t.TempDir()
	fakeEggs := writeFakeScript(t, tmpBin, "eggs", `#!/bin/sh
if [ "$1" = "detect" ] && [ "$2" = "--json" ]; then
  cat <<'EOF'
{"distro":"Arch Linux","arch":"amd64","pkg_manager":"pacman","initramfs_driver":"archiso","is_live":true,"live_mode":"standard","live_squashfs":"/run/archiso/bootmnt/live/filesystem.squashfs","recommended_installer":"krill","has_calamares":false,"has_display":false,"firmware":"UEFI"}
EOF
  exit 0
fi
if [ "$1" = "config" ] && [ "$2" = "--json" ]; then
  cat <<'EOF'
{"work_dir":"/srv/eggs","user":"artisan","password":"evolution","compression_algo":"xz","compression_level":0,"installer":"krill","ram_mode":true,"anonymous":false}
EOF
  exit 0
fi
echo "==> [fake-eggs] eseguito: $*"
printf "Avanzamento squashfs 50%%\rAvanzamento squashfs 100%%\n"
echo "avviso su stderr" >&2
exit 0
`)

	fakeChef := writeFakeScript(t, tmpBin, "chef", `#!/bin/sh
if [ "$1" = "list" ] && [ "$2" = "--json" ]; then
  cat <<'EOF'
[{"id":"costumes/colibri","name":"colibri","category":"costumes","description":"Desktop XFCE leggero","path":"/etc/penguins-chef/recipes/costumes/colibri.yaml","version":1}]
EOF
  exit 0
fi
if [ "$1" = "show" ]; then
  cat <<'EOF'
{"version":1,"name":"colibri","category":"costumes","description":"Desktop XFCE leggero","variables":{"DESKTOP_USER":"artisan"},"steps":[{"kind":"packages:install","target":"common","detail":"xfce4, lightdm"},{"kind":"service","target":"lightdm","detail":"enable"}]}
EOF
  exit 0
fi
echo "==> [fake-chef] cook: $*"
exit 0
`)

	m := NewModel(Options{
		AppVersion:  "v-test",
		EggsBin:     fakeEggs,
		ChefBin:     fakeChef,
		InitialView: ViewChef,
	})

	if !m.sys.IsLive || m.sys.LiveMode != "standard" {
		t.Fatalf("stato Live non rilevato da eggs detect --json: %+v", m.sys)
	}
	if len(m.chef.recipes) != 1 || m.chef.recipes[0].ID != "costumes/colibri" {
		t.Fatalf("ricette chef non caricate: %+v", m.chef.recipes)
	}
	det, ok := m.chef.details["costumes/colibri"]
	if !ok || len(det.Steps) != 2 {
		t.Fatalf("dettagli chef show --json non caricati: %+v", det)
	}

	chefOut := m.View()
	if !strings.Contains(chefOut, "colibri") || !strings.Contains(chefOut, "xfce4") {
		t.Fatalf("la vista Chef non mostra i dettagli e gli step della ricetta:\n%s", chefOut)
	}

	// Verifica vista Install in modalità Live: Krill richiede InteractiveTTY=true
	instSpec := m.install.BuildInstallSpec(m.sys, "krill", false)
	if !instSpec.InteractiveTTY || !instSpec.NeedsRoot {
		t.Fatalf("sysinstall krill doveva richiedere InteractiveTTY e NeedsRoot: %+v", instSpec)
	}
	dryInstSpec := m.install.BuildInstallSpec(m.sys, "krill", true)
	if dryInstSpec.InteractiveTTY || dryInstSpec.NeedsRoot {
		t.Fatalf("sysinstall --dry-run NON doveva richiedere root né InteractiveTTY: %+v", dryInstSpec)
	}
}

func TestProduceCloneCryptedExclusivityAndPrivilegeResolution(t *testing.T) {
	sysUserSudo := SystemStatus{
		EggsPath:  "/usr/bin/eggs",
		EggsFound: true,
		ChefPath:  "/usr/bin/chef",
		ChefFound: true,
		Elevator:  "sudo",
		EUID:      1000,
	}
	sysRoot := sysUserSudo
	sysRoot.EUID = 0
	sysRoot.Elevator = ""

	m := Model{
		sys:     sysUserSudo,
		produce: newProduceViewState(sysUserSudo, EggsConfig{WorkDir: "/home/eggs", CompressionAlgo: "zstd"}),
		config:  newConfigViewState(sysUserSudo, EggsConfig{WorkDir: "/home/eggs", CompressionAlgo: "zstd", Anonymous: true}),
	}

	// Toggle --clone poi --crypted: devono essere mutuamente esclusivi
	m.produce.focus = prodFieldClone
	next, _ := m.updateProduceView(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	m = next.(Model)
	if !m.produce.clone || m.produce.crypted {
		t.Fatalf("atteso clone=true crypted=false, got clone=%v crypted=%v", m.produce.clone, m.produce.crypted)
	}

	m.produce.focus = prodFieldCrypted
	next, _ = m.updateProduceView(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	m = next.(Model)
	if m.produce.clone || !m.produce.crypted {
		t.Fatalf("atteso clone=false crypted=true, got clone=%v crypted=%v", m.produce.clone, m.produce.crypted)
	}

	// Passphrase LUKS2 custom: NON deve mai comparire nella CLI mostrata all'utente
	m.produce.luksInput.SetValue("SuperSegreta123!")
	m.produce.anonymous = true
	spec := m.produce.BuildProduceSpec(false)
	rcUser, err := ResolveInvocation(spec, sysUserSudo)
	if err != nil {
		t.Fatalf("ResolveInvocation(user+sudo) fallito: %v", err)
	}
	if !strings.HasPrefix(rcUser.DisplayLine, "sudo eggs produce ") {
		t.Fatalf("DisplayLine doveva iniziare con 'sudo eggs produce': %q", rcUser.DisplayLine)
	}
	if !strings.Contains(rcUser.DisplayLine, "--crypted") || !strings.Contains(rcUser.DisplayLine, "--anonymous") {
		t.Fatalf("DisplayLine priva di --crypted/--anonymous: %q", rcUser.DisplayLine)
	}
	if strings.Contains(rcUser.DisplayLine, "SuperSegreta123!") {
		t.Fatalf("la passphrase LUKS non deve MAI essere esposta in DisplayLine: %q", rcUser.DisplayLine)
	}
	if !strings.Contains(spec.StdinData, "SuperSegreta123!") {
		t.Fatal("StdinData doveva trasportare la passphrase LUKS al sottoprocesso")
	}

	// Come root diretto non deve anteporre sudo
	rcRoot, err := ResolveInvocation(spec, sysRoot)
	if err != nil {
		t.Fatalf("ResolveInvocation(root) fallito: %v", err)
	}
	if strings.HasPrefix(rcRoot.DisplayLine, "sudo ") {
		t.Fatalf("da root non deve usare sudo: %q", rcRoot.DisplayLine)
	}

	// --dry-run da utente normale NON deve richiedere sudo
	drySpec := m.produce.BuildProduceSpec(true)
	rcDry, err := ResolveInvocation(drySpec, sysUserSudo)
	if err != nil {
		t.Fatalf("ResolveInvocation(dry-run) fallito: %v", err)
	}
	if strings.HasPrefix(rcDry.DisplayLine, "sudo ") {
		t.Fatalf("dry-run non deve richiedere sudo: %q", rcDry.DisplayLine)
	}

	// Verifica generazione comando `eggs config --set ...` con anonymous=true
	cfgSpec := m.config.BuildConfigSaveSpec()
	cfgPreview := PreviewCommandLine(cfgSpec, sysUserSudo)
	if !strings.Contains(cfgPreview, "sudo eggs config") || !strings.Contains(cfgPreview, "anonymous=true") {
		t.Fatalf("anteprima config save inattesa: %q", cfgPreview)
	}
}

func TestRunnerConfirmationAndRealTimeStreaming(t *testing.T) {
	tmpBin := t.TempDir()
	fakeEggs := writeFakeScript(t, tmpBin, "eggs", `#!/bin/sh
echo "==> Step 1 avvio"
printf "progresso 10%%\rprogresso 100%%\n"
echo "warning di test su stderr" >&2
exit 0
`)

	m := NewModel(Options{
		AppVersion: "v-test",
		EggsBin:    fakeEggs,
	})

	// Richiedi esecuzione di un comando non-root (es. produce --dry-run)
	spec := m.produce.BuildProduceSpec(true)
	_ = m.requestCommand(spec)
	if m.runner.stage != runnerConfirming {
		t.Fatalf("stage atteso runnerConfirming, got %v", m.runner.stage)
	}
	modalView := m.View()
	if !strings.Contains(modalView, "CONFERMA ESECUZIONE") || !strings.Contains(modalView, "eggs produce") {
		t.Fatalf("modale conferma non mostra il comando CLI in chiaro:\n%s", modalView)
	}

	// Conferma con tasto 'y' -> avvia streaming
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	m = next.(Model)
	if cmd == nil {
		t.Fatal("atteso tea.Cmd di avvio streaming")
	}

	// Drena il canale di streaming finché arriva runnerExitMsg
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
			next, _ = m.Update(msg)
			m = next.(Model)
		case <-time.After(2 * time.Second):
			t.Fatal("timeout in attesa dello streaming dal processo os/exec")
		}
	}

	if m.runner.stage != runnerFinished || m.runner.exitCode != 0 {
		t.Fatalf("esecuzione non completata con exit 0: stage=%v code=%d err=%v", m.runner.stage, m.runner.exitCode, m.runner.runErr)
	}

	var allLogs []string
	hasStderr := false
	for _, entry := range m.runner.logs {
		allLogs = append(allLogs, entry.Text)
		if entry.IsStderr && strings.Contains(entry.Text, "warning di test su stderr") {
			hasStderr = true
		}
	}
	joined := strings.Join(allLogs, "\n")
	if !strings.Contains(joined, "==> Step 1 avvio") || !strings.Contains(joined, "progresso 100%") || !hasStderr {
		t.Fatalf("log streaming incompleto (stdout/\\r/stderr):\n%s", joined)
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
