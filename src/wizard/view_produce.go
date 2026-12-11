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

	luksIn := mkInput("vuoto = passphrase default con -y", "", 36)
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
		prefixInput:  mkInput(autoPrefix, cfg.ISOPrefix, 42),
		labelInput:   mkInput(autoVol, "", 36),
		workDirInput: mkInput("/home/eggs", workDir, 42),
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
		p.focus = wrapIdx(p.focus+delta, prodFieldCount)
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
			m.produce.compIdx = wrapIdx(m.produce.compIdx-1, len(produceCompressions))
		case "right", "l", " ":
			m.produce.compIdx = wrapIdx(m.produce.compIdx+1, len(produceCompressions))
		case "enter":
			return m, m.produce.moveFocus(1)
		}
		return m, nil

	case prodFieldClone:
		switch key {
		case " ", "left", "right", "h", "l":
			m.produce.clone = !m.produce.clone
			if m.produce.clone {
				m.produce.crypted = false
			}
		case "enter":
			return m, m.produce.moveFocus(1)
		}
		return m, nil

	case prodFieldCrypted:
		switch key {
		case " ", "left", "right", "h", "l":
			m.produce.crypted = !m.produce.crypted
			if m.produce.crypted {
				m.produce.clone = false
			}
		case "enter":
			return m, m.produce.moveFocus(1)
		}
		return m, nil

	case prodFieldAnonymous:
		switch key {
		case " ", "left", "right", "h", "l":
			m.produce.anonymous = !m.produce.anonymous
		case "enter":
			return m, m.produce.moveFocus(1)
		}
		return m, nil

	case prodFieldAssumeYes:
		switch key {
		case " ", "left", "right", "h", "l":
			m.produce.assumeYes = !m.produce.assumeYes
		case "enter":
			return m, m.produce.moveFocus(1)
		}
		return m, nil

	case prodFieldKeepWork:
		switch key {
		case " ", "left", "right", "h", "l":
			m.produce.keepWork = !m.produce.keepWork
		case "enter":
			return m, m.produce.moveFocus(1)
		}
		return m, nil

	case prodFieldActions:
		switch key {
		case "left", "h":
			m.produce.actionIdx = wrapIdx(m.produce.actionIdx-1, prodActionCount)
		case "right", "l":
			m.produce.actionIdx = wrapIdx(m.produce.actionIdx+1, prodActionCount)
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

func (m Model) renderProduceView() string {
	p := m.produce
	const lw = 22

	var rows []string
	if !m.sys.EggsFound {
		rows = append(rows, "  "+wizOrangeWarn.Render("(*) Binario 'eggs' non rilevato nel PATH: installa eggs per produrre la ISO."), "")
	} else if m.sys.IsLive {
		rows = append(rows, "  "+wizGreen.Render("(*) Sessione Live attiva: per installare il sistema su disco apri la scheda 'Install [LIVE]' (Tab / F2)."), "")
	}

	rows = append(rows,
		inputRow(p.focus == prodFieldPrefix, lw, "ISO prefix (--prefix)", p.prefixInput.View()),
		inputRow(p.focus == prodFieldLabel, lw, "Volume ID (--label)", p.labelInput.View()),
		inputRow(p.focus == prodFieldWorkDir, lw, "Work dir (--work-dir)", p.workDirInput.View()),
		selectorRow(p.focus == prodFieldCompression, lw, "Compression", produceCompressions[p.compIdx].Desc),
		checkboxRow(p.focus == prodFieldClone, lw, "Clone (--clone)", p.clone, "preserva utenti e /home"),
		checkboxRow(p.focus == prodFieldCrypted, lw, "Crypted (--crypted)", p.crypted, "contenitore cifrato LUKS2"),
	)
	if p.crypted {
		rows = append(rows, inputRow(p.focus == prodFieldLuksPass, lw, "Passphrase LUKS2", p.luksInput.View()))
	}
	rows = append(rows,
		checkboxRow(p.focus == prodFieldAnonymous, lw, "Anonymous", p.anonymous, "opt-out telemetria census (--anonymous)"),
		checkboxRow(p.focus == prodFieldAssumeYes, lw, "Auto-deps (-y)", p.assumeYes, "installa automaticamente pacchetti mancanti"),
		checkboxRow(p.focus == prodFieldKeepWork, lw, "Keep staging", p.keepWork, "mantieni directory di lavoro (--keep-work)"),
	)

	actions := []string{
		"Simula (--dry-run)",
		"Crea ISO Live",
		"Libera Nido (destroy)",
	}
	rows = append(rows, "", "  "+renderActionRow(p.focus == prodFieldActions, p.actionIdx, actions))

	preview := PreviewCommandLine(p.currentPreviewSpec(), m.sys)
	rows = append(rows, "", renderCommandPreview(preview))

	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}
