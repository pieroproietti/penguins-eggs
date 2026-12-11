package wizard

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var installEngines = []struct {
	Value string
	Label string
}{
	{"auto", "auto (Calamares GUI se attiva, altrimenti Krill TUI)"},
	{"krill", "krill (Installer TUI pure-Go in terminale)"},
	{"calamares", "calamares (Installer grafico desktop)"},
}

const (
	instFieldEngine = iota
	instFieldAnonymous
	instFieldActions
	instFieldCount
)

const (
	instActionDryRun = iota
	instActionLaunch
	instActionKrillDirect
	instActionCount
)

type installViewState struct {
	focus         int
	engineIdx     int
	anonymous     bool
	actionIdx     int
	hostActionIdx int // 0 = Vai a Produce, 1 = Ricontrolla stato Live
}

func newInstallViewState(sys SystemStatus, cfg EggsConfig) installViewState {
	engIdx := 0
	if cfg.Installer == "krill" && !sys.HasCalamares {
		engIdx = 1
	}
	return installViewState{
		focus:     instFieldActions,
		engineIdx: engIdx,
		anonymous: cfg.Anonymous,
		actionIdx: instActionLaunch,
	}
}

// BuildInstallSpec costruisce il comando `eggs sysinstall ...` in base al motore scelto.
func (v installViewState) BuildInstallSpec(sys SystemStatus, forceEngine string, dryRun bool) CommandSpec {
	engine := forceEngine
	if engine == "" {
		engine = installEngines[v.engineIdx].Value
	}

	args := []string{"sysinstall"}
	if engine != "" && engine != "auto" {
		args = append(args, engine)
	}
	if v.anonymous {
		args = append(args, "--anonymous")
	}
	if dryRun {
		args = append(args, "--dry-run")
	}

	// Quando non è dry-run, Krill TUI richiede il controllo diretto del terminale interattivo
	// (tea.ExecProcess). Anche con "auto" senza Calamares/display attivo il motore selezionato è Krill.
	interactiveTTY := false
	if !dryRun {
		if engine == "krill" || (engine == "auto" && (!sys.HasCalamares || !sys.HasDisplay)) {
			interactiveTTY = true
		}
	}

	title := fmt.Sprintf("Installazione Sistema su Disco (eggs sysinstall %s)", engine)
	if dryRun {
		title = fmt.Sprintf("Preflight Installer (eggs sysinstall %s --dry-run)", engine)
	}

	return CommandSpec{
		Title:          title,
		Binary:         "eggs",
		Args:           args,
		NeedsRoot:      !dryRun,
		InteractiveTTY: interactiveTTY,
	}
}

func (v installViewState) currentPreviewSpec(sys SystemStatus) CommandSpec {
	switch v.actionIdx {
	case instActionDryRun:
		return v.BuildInstallSpec(sys, "", true)
	case instActionKrillDirect:
		return v.BuildInstallSpec(sys, "krill", false)
	default:
		return v.BuildInstallSpec(sys, "", false)
	}
}

func (m Model) updateInstallView(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Se il sistema non è Live, gestiamo la schermata informativa di sicurezza host
	if !m.sys.IsLive {
		switch key {
		case "left", "right", "up", "down", "h", "l":
			m.install.hostActionIdx = 1 - m.install.hostActionIdx
		case "enter", " ":
			if m.install.hostActionIdx == 0 {
				return m.switchView(ViewProduce)
			}
			m.reloadAllExternalState()
			if m.sys.IsLive {
				m.bannerInfo = "Sessione Live rilevata: installer di sistema abilitato."
			} else {
				m.bannerInfo = "Sistema confermato in modalità Host installato."
			}
		}
		return m, nil
	}

	switch key {
	case "up", "k":
		m.install.focus = wrapIdx(m.install.focus-1, instFieldCount)
		return m, nil
	case "down", "j":
		m.install.focus = wrapIdx(m.install.focus+1, instFieldCount)
		return m, nil
	}

	switch m.install.focus {
	case instFieldEngine:
		switch key {
		case "left", "h":
			m.install.engineIdx = wrapIdx(m.install.engineIdx-1, len(installEngines))
		case "right", "l", " ":
			m.install.engineIdx = wrapIdx(m.install.engineIdx+1, len(installEngines))
		case "enter":
			m.install.focus = instFieldAnonymous
		}
	case instFieldAnonymous:
		switch key {
		case " ", "left", "right", "h", "l":
			m.install.anonymous = !m.install.anonymous
		case "enter":
			m.install.focus = instFieldActions
		}
	case instFieldActions:
		switch key {
		case "left", "h":
			m.install.actionIdx = wrapIdx(m.install.actionIdx-1, instActionCount)
		case "right", "l":
			m.install.actionIdx = wrapIdx(m.install.actionIdx+1, instActionCount)
		case "enter", " ":
			spec := m.install.currentPreviewSpec(m.sys)
			return m, m.requestCommand(spec)
		}
	}

	return m, nil
}

func (m Model) renderInstallView() string {
	const lw = 22

	if !m.sys.IsLive {
		hostActions := []string{"Vai a Produce ISO", "Ricontrolla Stato Live"}
		rows := []string{
			"  " + wizOrangeWarn.Render("(*) Sistema in modalità Host installato (nessuna sessione Live attiva)."),
			"",
			"  Per sicurezza l'installazione su disco (`eggs sysinstall` / `krill`) è disponibile",
			"  esclusivamente eseguendo il boot da un supporto ISO Live generato con `eggs produce`.",
			"",
			fmt.Sprintf("  %-18s: %s", "Firmware", wizCyan.Render(orFallback(m.sys.Firmware, "-"))),
			fmt.Sprintf("  %-18s: %s", "Filesystem pronti", wizCyan.Render(orFallback(strings.Join(m.sys.Filesystems, ", "), "-"))),
			fmt.Sprintf("  %-18s: %s", "Dischi rilevati", wizCyan.Render(orFallback(strings.Join(m.sys.Disks, ", "), "nessuno"))),
			"",
			"  " + renderActionRow(true, m.install.hostActionIdx, hostActions),
		}
		return lipgloss.JoinVertical(lipgloss.Left, rows...)
	}

	v := m.install
	okIcon := "✓"
	if isBasicTTY() {
		okIcon = "*"
	}

	rows := []string{
		"  " + wizGreen.Bold(true).Render(okIcon+" Sessione Live attiva — pronta per l'installazione su disco fisso"),
		"",
		fmt.Sprintf("  %-22s: %s", "SquashFS sorgente", wizCyan.Render(orFallback(m.sys.LiveSquashFS, "(auto)"))),
		fmt.Sprintf("  %-22s: %s", "Modalità Live", wizGreen.Render(orFallback(m.sys.LiveMode, "standard"))),
		fmt.Sprintf("  %-22s: %s", "Firmware", wizCyan.Render(orFallback(m.sys.Firmware, "-"))),
		fmt.Sprintf("  %-22s: %s (Calamares=%v, Display=%v)",
			"Motore consigliato",
			wizCyan.Render(orFallback(m.sys.RecommendedInstaller, "krill")),
			m.sys.HasCalamares,
			m.sys.HasDisplay,
		),
		fmt.Sprintf("  %-22s: %s", "Dischi disponibili", wizCyan.Render(orFallback(strings.Join(m.sys.Disks, ", "), "(rilevati dall'installer)"))),
		"",
		selectorRow(v.focus == instFieldEngine, lw, "Motore installer", installEngines[v.engineIdx].Label),
		checkboxRow(v.focus == instFieldAnonymous, lw, "Anonymous", v.anonymous, "opt-out telemetria census (--anonymous)"),
	}

	actions := []string{
		"Preflight (--dry-run)",
		"Avvia Installer",
		"Avvia Krill TUI",
	}
	rows = append(rows, "", "  "+renderActionRow(v.focus == instFieldActions, v.actionIdx, actions))

	preview := PreviewCommandLine(v.currentPreviewSpec(m.sys), m.sys)
	rows = append(rows, "", renderCommandPreview(preview))

	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}
