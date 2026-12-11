package wizard

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var produceCompressions = []struct {
	Algo string
	Desc string
}{
	{"zstd", "zstd (veloce e bilanciata)"},
	{"xz", "xz (massima compressione)"},
	{"gzip", "gzip (compatibilità universale)"},
}

const (
	prodFieldPrefix = iota
	prodFieldLabel
	prodFieldWorkDir
	prodFieldCompression
	prodFieldClone
	prodFieldCrypted
	prodFieldLuksPass
	prodFieldAnonymous
	prodFieldAssumeYes
	prodFieldKeepWork
	prodFieldActions
	prodFieldCount
)

const (
	prodActionDryRun = iota
	prodActionProduce
	prodActionDestroy
	prodActionCount
)

type produceViewState struct {
	focus     int
	actionIdx int

	prefixInput  textinput.Model
	labelInput   textinput.Model
	workDirInput textinput.Model
	luksInput    textinput.Model

	compIdx   int
	clone     bool
	crypted   bool
	anonymous bool
	assumeYes bool
	keepWork  bool
}

func newProduceViewState(sys SystemStatus, cfg EggsConfig) produceViewState {
	mkInput := func(placeholder, val string, width int) textinput.Model {
		ti := textinput.New()
		ti.Prompt = ""
		ti.Placeholder = placeholder
		ti.CharLimit = 96
		ti.Width = width
		ti.SetValue(val)
		return ti
	}

	autoPrefix := cfg.AutoISOPrefix
	if autoPrefix == "" {
		autoPrefix = sys.AutoISOPrefix
	}
	if autoPrefix == "" {
		autoPrefix = "auto (egg-of-<distro>-<codename>-<host>-<arch>)"
	}

	autoVol := sys.VolID
	if autoVol == "" {
		autoVol = "auto (Volume ID dinamico)"
	}

	workDir := cfg.WorkDir
	if workDir == "" {
		workDir = "/home/eggs"
	}

	luksIn := mkInput("(vuoto = default con -y)", "", 36)
	luksIn.EchoMode = textinput.EchoPassword
	luksIn.EchoCharacter = '*'

	compIdx := 0
	for i, c := range produceCompressions {
		if c.Algo == cfg.CompressionAlgo {
			compIdx = i
			break
		}
	}

	return produceViewState{
		focus:        prodFieldPrefix,
		actionIdx:    prodActionProduce,
		prefixInput:  mkInput(autoPrefix, cfg.ISOPrefix, 44),
		labelInput:   mkInput(autoVol, "", 36),
		workDirInput: mkInput("/home/eggs", workDir, 44),
		luksInput:    luksIn,
		compIdx:      compIdx,
		anonymous:    cfg.Anonymous,
		assumeYes:    true,
	}
}

func (p *produceViewState) applyConfigDefaults(cfg EggsConfig) {
	if strings.TrimSpace(p.workDirInput.Value()) == "" && cfg.WorkDir != "" {
		p.workDirInput.SetValue(cfg.WorkDir)
	}
	p.anonymous = cfg.Anonymous
	for i, c := range produceCompressions {
		if c.Algo == cfg.CompressionAlgo {
			p.compIdx = i
			break
		}
	}
}

func (p *produceViewState) blurAll() {
	p.prefixInput.Blur()
	p.labelInput.Blur()
	p.workDirInput.Blur()
	p.luksInput.Blur()
}

func (p *produceViewState) syncFocus() tea.Cmd {
	p.blurAll()
	switch p.focus {
	case prodFieldPrefix:
		return p.prefixInput.Focus()
	case prodFieldLabel:
		return p.labelInput.Focus()
	case prodFieldWorkDir:
		return p.workDirInput.Focus()
	case prodFieldLuksPass:
		if p.crypted {
			return p.luksInput.Focus()
		}
	}
	return nil
}

func (p produceViewState) isTextFocused() bool {
	switch p.focus {
	case prodFieldPrefix, prodFieldLabel, prodFieldWorkDir:
		return true
	case prodFieldLuksPass:
		return p.crypted
	}
	return false
}

func (p *produceViewState) moveFocus(delta int) tea.Cmd {
	for {
		p.focus = (p.focus + delta + prodFieldCount) % prodFieldCount
		if p.focus == prodFieldLuksPass && !p.crypted {
			continue
		}
		break
	}
	return p.syncFocus()
}

// BuildProduceSpec costruisce il CommandSpec `eggs produce ...` corrispondente allo stato della vista.
func (p produceViewState) BuildProduceSpec(dryRun bool) CommandSpec {
	args := []string{"produce"}

	workDir := strings.TrimSpace(p.workDirInput.Value())
	if workDir != "" {
		args = append(args, "--work-dir", workDir)
	}
	if prefix := strings.TrimSpace(p.prefixInput.Value()); prefix != "" {
		args = append(args, "--prefix", prefix)
	}
	if label := strings.TrimSpace(p.labelInput.Value()); label != "" {
		args = append(args, "--label", label)
	}

	algo := produceCompressions[p.compIdx].Algo
	args = append(args, "--compression", algo)

	if p.clone {
		args = append(args, "--clone")
	} else if p.crypted {
		args = append(args, "--crypted")
	}

	if p.anonymous {
		args = append(args, "--anonymous")
	}

	var stdinData, redactedNote string
	customPass := p.luksInput.Value()
	if p.crypted && !dryRun && strings.TrimSpace(customPass) != "" {
		// Quando è fornita una passphrase custom, non forziamo -y (che userebbe la passphrase di default)
		// ma alimentiamo in modo sicuro lo stdin del prompt non-TTY di eggs produce --crypted.
		stdinData = fmt.Sprintf("y\nn\n%s\n%s\n", customPass, customPass)
		redactedNote = "Passphrase LUKS2 personalizzata trasmessa via stdin protetto (non esposta negli argomenti CLI)"
	} else if p.assumeYes && !dryRun {
		args = append(args, "-y")
	}

	if p.keepWork && !dryRun {
		args = append(args, "--keep-work")
	}
	if dryRun {
		args = append(args, "--dry-run")
	}

	title := "Produzione ISO Live (eggs produce)"
	if dryRun {
		title = "Preflight Produzione ISO (eggs produce --dry-run)"
	}

	return CommandSpec{
		Title:        title,
		Binary:       "eggs",
		Args:         args,
		NeedsRoot:    !dryRun,
		StdinData:    stdinData,
		RedactedNote: redactedNote,
	}
}

func (p produceViewState) buildDestroySpec() CommandSpec {
	workDir := strings.TrimSpace(p.workDirInput.Value())
	if workDir == "" {
		workDir = "/home/eggs"
	}
	return CommandSpec{
		Title:     "Pulizia del Nido e Smontaggio Eternit (eggs destroy)",
		Binary:    "eggs",
		Args:      []string{"destroy", "--work-dir", workDir},
		NeedsRoot: true,
	}
}

func (p produceViewState) currentPreviewSpec() CommandSpec {
	switch p.actionIdx {
	case prodActionDryRun:
		return p.BuildProduceSpec(true)
	case prodActionDestroy:
		return p.buildDestroySpec()
	default:
		return p.BuildProduceSpec(false)
	}
}

func (m Model) updateProduceView(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	switch key {
	case "up":
		return m, m.produce.moveFocus(-1)
	case "down":
		return m, m.produce.moveFocus(1)
	}

	switch m.produce.focus {
	case prodFieldCompression:
		switch key {
		case "left", "h":
			m.produce.compIdx = (m.produce.compIdx - 1 + len(produceCompressions)) % len(produceCompressions)
		case "right", "l", " ":
			m.produce.compIdx = (m.produce.compIdx + 1) % len(produceCompressions)
		case "enter":
			return m, m.produce.moveFocus(1)
		}
		return m, nil

	case prodFieldClone:
		if key == " " || key == "left" || key == "right" || key == "enter" {
			m.produce.clone = !m.produce.clone
			if m.produce.clone {
				m.produce.crypted = false
			}
		}
		return m, nil

	case prodFieldCrypted:
		if key == " " || key == "left" || key == "right" || key == "enter" {
			m.produce.crypted = !m.produce.crypted
			if m.produce.crypted {
				m.produce.clone = false
			}
		}
		return m, nil

	case prodFieldAnonymous:
		if key == " " || key == "left" || key == "right" || key == "enter" {
			m.produce.anonymous = !m.produce.anonymous
		}
		return m, nil

	case prodFieldAssumeYes:
		if key == " " || key == "left" || key == "right" || key == "enter" {
			m.produce.assumeYes = !m.produce.assumeYes
		}
		return m, nil

	case prodFieldKeepWork:
		if key == " " || key == "left" || key == "right" || key == "enter" {
			m.produce.keepWork = !m.produce.keepWork
		}
		return m, nil

	case prodFieldActions:
		switch key {
		case "left", "h":
			m.produce.actionIdx = (m.produce.actionIdx - 1 + prodActionCount) % prodActionCount
		case "right", "l":
			m.produce.actionIdx = (m.produce.actionIdx + 1) % prodActionCount
		case "enter", " ":
			spec := m.produce.currentPreviewSpec()
			return m, m.requestCommand(spec)
		}
		return m, nil
	}

	if key == "enter" {
		return m, m.produce.moveFocus(1)
	}

	var cmd tea.Cmd
	switch m.produce.focus {
	case prodFieldPrefix:
		m.produce.prefixInput, cmd = m.produce.prefixInput.Update(msg)
	case prodFieldLabel:
		m.produce.labelInput, cmd = m.produce.labelInput.Update(msg)
	case prodFieldWorkDir:
		m.produce.workDirInput, cmd = m.produce.workDirInput.Update(msg)
	case prodFieldLuksPass:
		m.produce.luksInput, cmd = m.produce.luksInput.Update(msg)
	}
	return m, cmd
}

func (m Model) renderProduceView(width int) string {
	p := m.produce
	row := func(id int, label, val string) string {
		cur := "  "
		lblStyle := styleDim
		if p.focus == id {
			cur = styleCyan.Bold(true).Render("→ ")
			lblStyle = styleBold
		}
		return fmt.Sprintf("%s%-24s %s", cur, lblStyle.Render(label+":"), val)
	}

	var rows []string
	rows = append(rows, styleSection.Render("CREAZIONE IMMAGINE ISO LIVE (EGGS PRODUCE)"))
	if !m.sys.EggsFound {
		rows = append(rows, styleWarn.Render("Attenzione: binario 'eggs' non rilevato nel PATH. Installa eggs per eseguire la produzione."))
	}
	rows = append(rows, "")

	rows = append(rows,
		row(prodFieldPrefix, "Prefisso ISO (--prefix)", p.prefixInput.View()),
		row(prodFieldLabel, "Volume ID (--label)", p.labelInput.View()),
		row(prodFieldWorkDir, "Work Dir (--work-dir)", p.workDirInput.View()),
		row(prodFieldCompression, "Compressione", styleCyan.Render("‹ "+produceCompressions[p.compIdx].Desc+" ›")),
		row(prodFieldClone, "System Clone (--clone)", renderToggle(p.clone, "attivo (preserva utenti e /home)", "disattivo (live standard pulita)")),
		row(prodFieldCrypted, "Crypted Clone (--crypted)", renderToggle(p.crypted, "attivo (contenitore cifrato LUKS2)", "disattivo")),
	)
	if p.crypted {
		rows = append(rows, row(prodFieldLuksPass, "Passphrase LUKS2", p.luksInput.View()))
	}
	rows = append(rows,
		row(prodFieldAnonymous, "Anonymous (--anonymous)", renderToggle(p.anonymous, "attivo (opt-out telemetria census)", "disattivo (telemetria anonima attiva)")),
		row(prodFieldAssumeYes, "Auto-prerequisiti (-y)", renderToggle(p.assumeYes, "attivo (installa pacchetti mancanti)", "disattivo")),
		row(prodFieldKeepWork, "Mantieni staging", renderToggle(p.keepWork, "attivo (--keep-work)", "disattivo")),
	)

	actions := []string{
		"Simula (--dry-run)",
		"Crea ISO Live",
		"Libera Nido (destroy)",
	}
	var btns []string
	for i, a := range actions {
		if p.focus == prodFieldActions && p.actionIdx == i {
			btns = append(btns, styleButtonActive.Render("▶ "+a+" ◀"))
		} else if p.actionIdx == i {
			btns = append(btns, styleCyan.Render("[ "+a+" ]"))
		} else {
			btns = append(btns, styleButtonIdle.Render(a))
		}
	}
	actCursor := "  "
	if p.focus == prodFieldActions {
		actCursor = styleCyan.Bold(true).Render("→ ")
	}
	rows = append(rows, "", actCursor+strings.Join(btns, "  "))

	preview := PreviewCommandLine(p.currentPreviewSpec(), m.sys)
	rows = append(rows, "", renderCommandPreviewBox(width, preview))
	rows = append(rows, styleDim.Render("↑/↓ sposta · ←/→/Spazio cambia opzione · Enter conferma/avvia"))

	return stylePanelBox.Width(width).Render(lipgloss.JoinVertical(lipgloss.Left, rows...))
}
