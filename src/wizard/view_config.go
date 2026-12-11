package wizard

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var (
	configAlgos      = []string{"zstd", "xz", "gzip"}
	configInstallers = []string{"krill", "calamares"}
)

const (
	cfgViewWorkDir = iota
	cfgViewTargetDir
	cfgViewUser
	cfgViewPassword
	cfgViewAlgo
	cfgViewLevel
	cfgViewPrefix
	cfgViewInstaller
	cfgViewRamMode
	cfgViewAnonymous
	cfgViewActions
	cfgViewFieldCount
)

const (
	cfgActionSave = iota
	cfgActionDetect
	cfgActionPrereq
	cfgActionClean
	cfgActionCount
)

type configViewState struct {
	focus     int
	actionIdx int

	workDirInput   textinput.Model
	targetDirInput textinput.Model
	userInput      textinput.Model
	passInput      textinput.Model
	levelInput     textinput.Model
	prefixInput    textinput.Model

	algoIdx      int
	installerIdx int
	ramMode      bool
	anonymous    bool
}

func newConfigViewState(sys SystemStatus, cfg EggsConfig) configViewState {
	mk := func(placeholder, val string, width int) textinput.Model {
		ti := textinput.New()
		ti.Prompt = ""
		ti.Placeholder = placeholder
		ti.CharLimit = 96
		ti.Width = width
		ti.SetValue(val)
		return ti
	}

	algoIdx := 0
	for i, a := range configAlgos {
		if a == cfg.CompressionAlgo {
			algoIdx = i
			break
		}
	}
	instIdx := 0
	for i, inst := range configInstallers {
		if inst == cfg.Installer {
			instIdx = i
			break
		}
	}

	lvl := cfg.CompressionLevel
	if lvl <= 0 {
		lvl = 3
	}
	autoPrefix := cfg.AutoISOPrefix
	if autoPrefix == "" {
		autoPrefix = sys.AutoISOPrefix
	}
	if autoPrefix == "" {
		autoPrefix = "(auto)"
	}

	return configViewState{
		focus:          cfgViewWorkDir,
		actionIdx:      cfgActionSave,
		workDirInput:   mk("/home/eggs", cfg.WorkDir, 28),
		targetDirInput: mk("(opzionale)", cfg.TargetDir, 28),
		userInput:      mk("live", cfg.User, 22),
		passInput:      mk("evolution", cfg.Password, 22),
		levelInput:     mk("3", strconv.Itoa(lvl), 6),
		prefixInput:    mk(autoPrefix, cfg.ISOPrefix, 28),
		algoIdx:        algoIdx,
		installerIdx:   instIdx,
		ramMode:        cfg.RamMode,
		anonymous:      cfg.Anonymous,
	}
}

func (c configViewState) showLevel() bool {
	return configAlgos[c.algoIdx] == "zstd"
}

func (c *configViewState) blurAll() {
	c.workDirInput.Blur()
	c.targetDirInput.Blur()
	c.userInput.Blur()
	c.passInput.Blur()
	c.levelInput.Blur()
	c.prefixInput.Blur()
}

func (c *configViewState) syncFocus() tea.Cmd {
	c.blurAll()
	switch c.focus {
	case cfgViewWorkDir:
		return c.workDirInput.Focus()
	case cfgViewTargetDir:
		return c.targetDirInput.Focus()
	case cfgViewUser:
		return c.userInput.Focus()
	case cfgViewPassword:
		return c.passInput.Focus()
	case cfgViewLevel:
		if c.showLevel() {
			return c.levelInput.Focus()
		}
	case cfgViewPrefix:
		return c.prefixInput.Focus()
	}
	return nil
}

func (c configViewState) isTextFocused() bool {
	switch c.focus {
	case cfgViewWorkDir, cfgViewTargetDir, cfgViewUser, cfgViewPassword, cfgViewPrefix:
		return true
	case cfgViewLevel:
		return c.showLevel()
	}
	return false
}

func (c *configViewState) moveFocus(delta int) tea.Cmd {
	for {
		c.focus = wrapIdx(c.focus+delta, cfgViewFieldCount)
		if c.focus == cfgViewLevel && !c.showLevel() {
			continue
		}
		break
	}
	return c.syncFocus()
}

// BuildConfigSaveSpec costruisce il comando `eggs config --set ...` per salvare le modifiche via os/exec.
func (c configViewState) BuildConfigSaveSpec() CommandSpec {
	workDir := strings.TrimSpace(c.workDirInput.Value())
	if workDir == "" {
		workDir = "/home/eggs"
	}
	targetDir := strings.TrimSpace(c.targetDirInput.Value())
	user := strings.TrimSpace(c.userInput.Value())
	if user == "" {
		user = "live"
	}
	pass := c.passInput.Value()
	if pass == "" {
		pass = "evolution"
	}
	algo := configAlgos[c.algoIdx]
	lvl := 0
	if c.showLevel() {
		if n, err := strconv.Atoi(strings.TrimSpace(c.levelInput.Value())); err == nil && n > 0 {
			lvl = n
		} else {
			lvl = 3
		}
	}
	prefix := strings.TrimSpace(c.prefixInput.Value())
	installer := configInstallers[c.installerIdx]

	args := []string{
		"config",
		"--set", "work_dir=" + workDir,
		"--set", "target_dir=" + targetDir,
		"--set", "user=" + user,
		"--set", "password=" + pass,
		"--set", "compression=" + algo,
		"--set", fmt.Sprintf("level=%d", lvl),
		"--set", "iso_prefix=" + prefix,
		"--set", "installer=" + installer,
		"--set", fmt.Sprintf("ram_mode=%v", c.ramMode),
		"--set", fmt.Sprintf("anonymous=%v", c.anonymous),
	}

	return CommandSpec{
		Title:     "Salvataggio Configurazione (/etc/penguins-eggs.d/custom.yaml)",
		Binary:    "eggs",
		Args:      args,
		NeedsRoot: true,
		OnSuccess: hookReloadConfig,
	}
}

func (c configViewState) currentActionSpec() CommandSpec {
	switch c.actionIdx {
	case cfgActionDetect:
		return CommandSpec{
			Title:     "Diagnostica Completa di Sistema (eggs detect)",
			Binary:    "eggs",
			Args:      []string{"detect"},
			NeedsRoot: false,
		}
	case cfgActionPrereq:
		return CommandSpec{
			Title:     "Verifica e Installazione Prerequisiti Host (eggs prerequisites -y)",
			Binary:    "eggs",
			Args:      []string{"prerequisites", "-y"},
			NeedsRoot: true,
			OnSuccess: hookReloadAll,
		}
	case cfgActionClean:
		return CommandSpec{
			Title:     "Pulizia Cache e Log di Sistema (eggs tools clean)",
			Binary:    "eggs",
			Args:      []string{"tools", "clean"},
			NeedsRoot: true,
		}
	default:
		return c.BuildConfigSaveSpec()
	}
}

func (m Model) updateConfigView(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	switch key {
	case "up":
		return m, m.config.moveFocus(-1)
	case "down":
		return m, m.config.moveFocus(1)
	case "k":
		if !m.config.isTextFocused() {
			return m, m.config.moveFocus(-1)
		}
	case "j":
		if !m.config.isTextFocused() {
			return m, m.config.moveFocus(1)
		}
	}

	switch m.config.focus {
	case cfgViewAlgo:
		switch key {
		case "left", "h":
			m.config.algoIdx = wrapIdx(m.config.algoIdx-1, len(configAlgos))
		case "right", "l", " ":
			m.config.algoIdx = wrapIdx(m.config.algoIdx+1, len(configAlgos))
		case "enter":
			return m, m.config.moveFocus(1)
		}
		return m, nil

	case cfgViewInstaller:
		switch key {
		case "left", "h":
			m.config.installerIdx = wrapIdx(m.config.installerIdx-1, len(configInstallers))
		case "right", "l", " ":
			m.config.installerIdx = wrapIdx(m.config.installerIdx+1, len(configInstallers))
		case "enter":
			return m, m.config.moveFocus(1)
		}
		return m, nil

	case cfgViewRamMode:
		switch key {
		case " ", "left", "right", "h", "l":
			m.config.ramMode = !m.config.ramMode
		case "enter":
			return m, m.config.moveFocus(1)
		}
		return m, nil

	case cfgViewAnonymous:
		switch key {
		case " ", "left", "right", "h", "l":
			m.config.anonymous = !m.config.anonymous
		case "enter":
			return m, m.config.moveFocus(1)
		}
		return m, nil

	case cfgViewActions:
		switch key {
		case "left", "h":
			m.config.actionIdx = wrapIdx(m.config.actionIdx-1, cfgActionCount)
		case "right", "l":
			m.config.actionIdx = wrapIdx(m.config.actionIdx+1, cfgActionCount)
		case "enter", " ":
			return m, m.requestCommand(m.config.currentActionSpec())
		}
		return m, nil
	}

	if key == "enter" {
		return m, m.config.moveFocus(1)
	}

	if m.config.focus == cfgViewLevel && len(msg.Runes) == 1 && (msg.Runes[0] < '0' || msg.Runes[0] > '9') {
		return m, nil
	}

	var cmd tea.Cmd
	switch m.config.focus {
	case cfgViewWorkDir:
		m.config.workDirInput, cmd = m.config.workDirInput.Update(msg)
	case cfgViewTargetDir:
		m.config.targetDirInput, cmd = m.config.targetDirInput.Update(msg)
	case cfgViewUser:
		m.config.userInput, cmd = m.config.userInput.Update(msg)
	case cfgViewPassword:
		m.config.passInput, cmd = m.config.passInput.Update(msg)
	case cfgViewLevel:
		m.config.levelInput, cmd = m.config.levelInput.Update(msg)
	case cfgViewPrefix:
		m.config.prefixInput, cmd = m.config.prefixInput.Update(msg)
	}
	return m, cmd
}

func (m Model) renderConfigView() string {
	c := m.config
	innerW := m.innerWidth()
	const lw = 16

	var left []string
	left = append(left,
		inputRow(c.focus == cfgViewWorkDir, lw, "Work dir", c.workDirInput.View()),
		inputRow(c.focus == cfgViewTargetDir, lw, "Target dir", c.targetDirInput.View()),
		inputRow(c.focus == cfgViewUser, lw, "Live user", c.userInput.View()),
		inputRow(c.focus == cfgViewPassword, lw, "Live password", c.passInput.View()),
		selectorRow(c.focus == cfgViewAlgo, lw, "Algorithm", configAlgos[c.algoIdx]),
	)
	if c.showLevel() {
		left = append(left, inputRow(c.focus == cfgViewLevel, lw, "Level (zstd)", c.levelInput.View()))
	}
	left = append(left,
		inputRow(c.focus == cfgViewPrefix, lw, "ISO prefix", c.prefixInput.View()),
		selectorRow(c.focus == cfgViewInstaller, lw, "Installer", configInstallers[c.installerIdx]),
		checkboxRow(c.focus == cfgViewRamMode, lw, "RAM mode", c.ramMode, "boot live in RAM"),
		checkboxRow(c.focus == cfgViewAnonymous, lw, "Anonymous", c.anonymous, "census opt-out"),
	)

	okIcon := "✓"
	if isBasicTTY() {
		okIcon = "*"
	}
	prereqLine := wizGreen.Render(okIcon + " soddisfatti")
	if len(m.sys.MissingPrerequisites) > 0 {
		prereqLine = wizOrangeWarn.Render("mancanti: " + strings.Join(m.sys.MissingPrerequisites, ", "))
	}

	diag := []string{
		wizCyan.Bold(true).Render("Diagnostica Host"),
		fmt.Sprintf("%-13s: %s", "Config file", wizDim.Render(orFallback(m.cfg.ConfigPath, "/etc/penguins-eggs.d/custom.yaml"))),
		fmt.Sprintf("%-13s: %s", "Hostname", wizGreen.Render(orFallback(m.sys.Hostname, "-"))),
		fmt.Sprintf("%-13s: %s (%s)", "Distro", wizGreen.Render(m.sys.Distro), m.sys.Arch),
		fmt.Sprintf("%-13s: %s", "Kernel", wizGreen.Render(orFallback(m.sys.KernelVersion, "-"))),
		fmt.Sprintf("%-13s: %s / %s", "Drivers", wizCyan.Render(orFallback(m.sys.PkgManager, "-")), wizCyan.Render(orFallback(m.sys.InitramfsDriver, "n/a"))),
		fmt.Sprintf("%-13s: %s", "SELinux", wizCyan.Render(orFallback(m.sys.SELinux, "-"))),
		fmt.Sprintf("%-13s: %s", "Firmware", wizCyan.Render(orFallback(m.sys.Firmware, "-"))),
		fmt.Sprintf("%-13s: %s", "Prerequisiti", prereqLine),
	}

	leftW := maxInt(44, (innerW-4)/2)
	rightW := maxInt(26, innerW-leftW-4)
	columns := lipgloss.JoinHorizontal(lipgloss.Top,
		lipgloss.NewStyle().Width(leftW).Render(strings.Join(left, "\n")),
		"   ",
		lipgloss.NewStyle().Width(rightW).Render(strings.Join(diag, "\n")),
	)

	actions := []string{
		"Salva Config",
		"Detect",
		"Prerequisiti (-y)",
		"Clean",
	}
	preview := PreviewCommandLine(c.currentActionSpec(), m.sys)

	rows := []string{
		columns,
		"",
		"  " + renderActionRow(c.focus == cfgViewActions, c.actionIdx, actions),
		"",
		renderCommandPreview(preview),
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}
