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
	{"auto", "auto (Calamares GUI se disponibile, altrimenti Krill TUI)"},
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

	// Se il sistema non è Live, gestiamo la scheda informativa di sicurezza host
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
				m.bannerInfo = "Sessione Live rilevata: installer abilitato."
			} else {
				m.bannerInfo = "Sistema confermato in modalità Host installato."
			}
		}
		return m, nil
	}

	switch key {
	case "up", "k":
		m.install.focus = (m.install.focus - 1 + instFieldCount) % instFieldCount
		return m, nil
	case "down", "j":
		m.install.focus = (m.install.focus + 1) % instFieldCount
		return m, nil
	}

	switch m.install.focus {
	case instFieldEngine:
		switch key {
		case "left", "h":
			m.install.engineIdx = (m.install.engineIdx - 1 + len(installEngines)) % len(installEngines)
		case "right", "l", " ":
			m.install.engineIdx = (m.install.engineIdx + 1) % len(installEngines)
		case "enter":
			m.install.focus = instFieldAnonymous
		}
	case instFieldAnonymous:
		if key == " " || key == "left" || key == "right" || key == "enter" {
			m.install.anonymous = !m.install.anonymous
		}
	case instFieldActions:
		switch key {
		case "left", "h":
			m.install.actionIdx = (m.install.actionIdx - 1 + instActionCount) % instActionCount
		case "right", "l":
			m.install.actionIdx = (m.install.actionIdx + 1) % instActionCount
		case "enter", " ":
			spec := m.install.currentPreviewSpec(m.sys)
			return m, m.requestCommand(spec)
		}
	}

	return m, nil
}

func (m Model) renderInstallView(width int) string {
	var rows []string
	rows = append(rows, styleSection.Render("INSTALLAZIONE SISTEMA SU DISCO (EGGS SYSINSTALL / KRILL)"))
	rows = append(rows, "")

	if !m.sys.IsLive {
		rows = append(rows,
			styleWarn.Render("Sistema corrente in modalità HOST INSTALLATO (nessuna sessione Live attiva)."),
			"",
			"Per sicurezza l'installazione su disco (`eggs sysinstall` / `krill`) può essere avviata",
			"esclusivamente eseguendo il boot da un supporto ISO Live generato con `eggs produce`.",
			"",
			fmt.Sprintf("  Firmware rilevato:   %s", orFallback(m.sys.Firmware, "-")),
			fmt.Sprintf("  Filesystem pronti:   %s", orFallback(strings.Join(m.sys.Filesystems, ", "), "-")),
			fmt.Sprintf("  Dischi rilevati:     %s", orFallback(strings.Join(m.sys.Disks, ", "), "nessuno")),
			"",
		)

		btnProd := styleButtonIdle.Render("Vai a Produce ISO")
		btnRefresh := styleButtonIdle.Render("Ricontrolla Stato Live")
		if m.install.hostActionIdx == 0 {
			btnProd = styleButtonActive.Render("▶ Vai a Produce ISO ◀")
		} else {
			btnRefresh = styleButtonActive.Render("▶ Ricontrolla Stato Live ◀")
		}
		rows = append(rows, "  "+btnProd+"   "+btnRefresh)
		rows = append(rows, "", styleDim.Render("←/→ seleziona · Enter conferma"))
		return stylePanelBox.Width(width).Render(lipgloss.JoinVertical(lipgloss.Left, rows...))
	}

	// Vista attiva in modalità Live
	v := m.install
	rows = append(rows,
		styleGreen.Bold(true).Render("✓ Sessione Live attiva — sistema pronto per l'installazione su disco"),
		fmt.Sprintf("  SquashFS sorgente:    %s", orFallback(m.sys.LiveSquashFS, "(auto)")),
		fmt.Sprintf("  Modalità Live:        %s", orFallback(m.sys.LiveMode, "standard")),
		fmt.Sprintf("  Firmware:             %s", orFallback(m.sys.Firmware, "-")),
		fmt.Sprintf("  Motore consigliato:   %s (Calamares=%v, Display=%v)",
			orFallback(m.sys.RecommendedInstaller, "krill"), m.sys.HasCalamares, m.sys.HasDisplay),
		fmt.Sprintf("  Dischi disponibili:   %s", orFallback(strings.Join(m.sys.Disks, ", "), "(rilevati da Krill/Calamares)")),
		"",
	)

	row := func(id int, label, val string) string {
		cur := "  "
		lblStyle := styleDim
		if v.focus == id {
			cur = styleCyan.Bold(true).Render("→ ")
			lblStyle = styleBold
		}
		return fmt.Sprintf("%s%-24s %s", cur, lblStyle.Render(label+":"), val)
	}

	rows = append(rows,
		row(instFieldEngine, "Motore Installer", styleCyan.Render("‹ "+installEngines[v.engineIdx].Label+" ›")),
		row(instFieldAnonymous, "Anonymous (--anonymous)", renderToggle(v.anonymous, "attivo (opt-out census)", "disattivo (telemetria anonima attiva)")),
	)

	actions := []string{
		"Preflight (--dry-run)",
		"Avvia Installer",
		"Apri Krill TUI",
	}
	var btns []string
	for i, a := range actions {
		if v.focus == instFieldActions && v.actionIdx == i {
			btns = append(btns, styleButtonActive.Render("▶ "+a+" ◀"))
		} else if v.actionIdx == i {
			btns = append(btns, styleCyan.Render("[ "+a+" ]"))
		} else {
			btns = append(btns, styleButtonIdle.Render(a))
		}
	}
	actCur := "  "
	if v.focus == instFieldActions {
		actCur = styleCyan.Bold(true).Render("→ ")
	}
	rows = append(rows, "", actCur+strings.Join(btns, "  "))

	preview := PreviewCommandLine(v.currentPreviewSpec(m.sys), m.sys)
	rows = append(rows, "", renderCommandPreviewBox(width, preview))
	rows = append(rows, styleDim.Render("↑/↓ sposta · ←/→ cambia motore/azione · Enter conferma e lancia"))

	return stylePanelBox.Width(width).Render(lipgloss.JoinVertical(lipgloss.Left, rows...))
}
