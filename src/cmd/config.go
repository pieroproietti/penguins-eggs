package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"penguins-eggs/src/config"
	"penguins-eggs/src/krill"
	"penguins-eggs/src/ovary"
	"penguins-eggs/src/sys"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ConfigReportJSON rappresenta l'output strutturato di `eggs config --json`.
type ConfigReportJSON struct {
	ConfigPath       string `json:"config_path"`
	ExcludePath      string `json:"exclude_path"`
	WorkDir          string `json:"work_dir"`
	TargetDir        string `json:"target_dir"`
	User             string `json:"user"`
	Password         string `json:"password"`
	CompressionAlgo  string `json:"compression_algo"`
	CompressionLevel int    `json:"compression_level"`
	ISOPrefix        string `json:"iso_prefix"`
	AutoISOPrefix    string `json:"auto_iso_prefix"`
	Installer        string `json:"installer"`
	RamMode          bool   `json:"ram_mode"`
	Anonymous        bool   `json:"anonymous"`
}

type configSetList []string

func (l *configSetList) String() string { return strings.Join(*l, ",") }
func (l *configSetList) Set(v string) error {
	if !strings.Contains(v, "=") {
		return fmt.Errorf("formato non valido %q (atteso chiave=valore)", v)
	}
	*l = append(*l, v)
	return nil
}

const (
	cfgTabSettings = iota
	cfgTabExcludes
	cfgTabSave
	cfgTabCount
)

const (
	cfgFieldUser = iota
	cfgFieldPassword
	cfgFieldAlgorithm
	cfgFieldLevel
	cfgFieldISOPrefix
	cfgFieldRamMode
	cfgFieldInstaller
	cfgFieldAnonymous
	cfgFieldCount
)

var (
	cfgTitleStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#C59B27")).Bold(true).MarginBottom(1)
	cfgCyan       = lipgloss.NewStyle().Foreground(lipgloss.Color("#00FFFF"))
	cfgRed        = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF5555")).Bold(true)
	cfgDim        = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	cfgWindow     = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			Height(14).
			Padding(0, 1)

	cfgAlgorithms = []string{"zstd", "xz", "gzip"}
	cfgInstallers = []string{"krill", "calamares"}
)

type cfgEditorDoneMsg struct{}

type configModel struct {
	base      config.Settings
	tab       int
	termWidth int

	focus        int
	inputs       []textinput.Model // 0=User, 1=Password, 2=Level, 3=ISOPrefix
	algoIdx      int
	ramMode      bool
	installerIdx int
	anonymous    bool

	saveFocus int
	saveErr   string

	saved    bool
	quitting bool
}

func runConfig(args []string) int {
	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	showOnly := fs.Bool("show", false, "Print current configuration without launching the interactive TUI")
	asJSON := fs.Bool("json", false, "Print current configuration as structured JSON")
	var setPairs configSetList
	fs.Var(&setPairs, "set", "Set configuration key=value non-interactively (work_dir, target_dir, user, password, compression, level, iso_prefix, installer, ram_mode, anonymous)")
	fs.Usage = func() {
		fmt.Println("Usage:")
		fmt.Println("  sudo eggs config [--show] [--json] [--set key=value ...]")
		fmt.Println("\nView and edit penguins-eggs configuration (/etc/penguins-eggs.d/custom.yaml and custom.exclude.list).")
		fmt.Println("\nOptions:")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	cfg := config.Load(krill.HasCalamaresBinary())

	if len(setPairs) > 0 {
		if err := applyConfigSetPairs(&cfg, setPairs); err != nil {
			fmt.Fprintf(os.Stderr, "Errore config --set: %v\n", err)
			return 2
		}
		if os.Geteuid() != 0 {
			fmt.Fprintln(os.Stderr, "Errore config: la modifica di /etc/penguins-eggs.d richiede root (esegui con 'sudo eggs config --set ...').")
			return 1
		}
		if err := config.Save(cfg); err != nil {
			fmt.Fprintf(os.Stderr, "Errore salvataggio configurazione: %v\n", err)
			return 1
		}
		if *asJSON {
			return printConfigJSON(cfg)
		}
		fmt.Printf("==> Configurazione salvata in %s\n", config.CustomYAMLPath)
		printConfigSummary(cfg)
		return 0
	}

	if *asJSON {
		return printConfigJSON(cfg)
	}
	if *showOnly {
		printConfigSummary(cfg)
		return 0
	}

	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "Errore config: la modifica di /etc/penguins-eggs.d richiede root (usa 'sudo eggs config' oppure 'eggs config --show').")
		return 1
	}

	if !isStdinTTY() {
		printConfigSummary(cfg)
		fmt.Fprintln(os.Stderr, "Terminale non interattivo: modifica direttamente "+config.CustomYAMLPath)
		return 1
	}

	m := newConfigModel(cfg)
	p := tea.NewProgram(m, tea.WithAltScreen())
	final, err := p.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Errore config: %v\n", err)
		return 1
	}

	fm := final.(configModel)
	if fm.saved {
		fmt.Printf("==> Configurazione salvata in %s\n", config.CustomYAMLPath)
	} else {
		fmt.Println("==> Uscita senza modifiche.")
	}
	return 0
}

func autoISOPrefixValue() string {
	return strings.TrimRight(ovary.FormatISOPrefix(ovary.DetectHostIdentity("/"), "", sys.ModeStandard), "-")
}

func autoISOPrefixLabel() string {
	return fmt.Sprintf("(auto: %s)", autoISOPrefixValue())
}

func printConfigJSON(s config.Settings) int {
	rep := ConfigReportJSON{
		ConfigPath:       config.CustomYAMLPath,
		ExcludePath:      config.CustomExcludePath,
		WorkDir:          s.WorkDir,
		TargetDir:        s.TargetDir,
		User:             s.User,
		Password:         s.Password,
		CompressionAlgo:  s.CompressionAlgo,
		CompressionLevel: s.CompressionLevel,
		ISOPrefix:        s.ISOPrefix,
		AutoISOPrefix:    autoISOPrefixValue(),
		Installer:        s.Installer,
		RamMode:          s.RamMode,
		Anonymous:        s.Anonymous,
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		fmt.Fprintf(os.Stderr, "Errore serializzazione JSON: %v\n", err)
		return 1
	}
	return 0
}

func applyConfigSetPairs(s *config.Settings, pairs []string) error {
	for _, pair := range pairs {
		rawKey, rawVal, ok := strings.Cut(pair, "=")
		if !ok {
			return fmt.Errorf("coppia non valida %q (atteso chiave=valore)", pair)
		}
		key := strings.ToLower(strings.TrimSpace(rawKey))
		val := strings.TrimSpace(rawVal)

		switch key {
		case "work_dir", "workdir":
			if val == "" {
				val = "/home/eggs"
			}
			s.WorkDir = val
		case "target_dir", "targetdir":
			s.TargetDir = val
		case "user":
			if val == "" {
				val = "live"
			}
			s.User = val
		case "password":
			if val == "" {
				val = "evolution"
			}
			s.Password = val
		case "compression", "compression_algo", "algorithm":
			switch val {
			case "zstd", "xz", "gzip":
				s.CompressionAlgo = val
			default:
				return fmt.Errorf("algoritmo di compressione non valido %q (valori: zstd, xz, gzip)", val)
			}
		case "level", "compression_level":
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 || n > 22 {
				return fmt.Errorf("livello di compressione non valido %q (atteso intero 0..22)", val)
			}
			s.CompressionLevel = n
		case "iso_prefix", "prefix":
			s.ISOPrefix = val
		case "installer":
			switch val {
			case "krill", "calamares":
				s.Installer = val
			default:
				return fmt.Errorf("installer non valido %q (valori: krill, calamares)", val)
			}
		case "ram_mode":
			b, err := strconv.ParseBool(val)
			if err != nil {
				return fmt.Errorf("valore booleano non valido per ram_mode: %q", val)
			}
			s.RamMode = b
		case "anonymous":
			b, err := strconv.ParseBool(val)
			if err != nil {
				return fmt.Errorf("valore booleano non valido per anonymous: %q", val)
			}
			s.Anonymous = b
		default:
			return fmt.Errorf("chiave sconosciuta %q", rawKey)
		}
	}
	return nil
}

func printConfigSummary(s config.Settings) {
	prefix := s.ISOPrefix
	if prefix == "" {
		prefix = autoISOPrefixLabel()
	}
	fmt.Printf("=== Configurazione penguins-eggs (%s) ===\n", config.CustomYAMLPath)
	fmt.Printf("WorkDir:          %s\n", s.WorkDir)
	if s.TargetDir != "" {
		fmt.Printf("TargetDir:        %s\n", s.TargetDir)
	}
	fmt.Printf("Live User:        %s\n", s.User)
	fmt.Printf("Live Password:    %s\n", s.Password)
	fmt.Printf("Compression:      %s (level %d)\n", s.CompressionAlgo, s.CompressionLevel)
	fmt.Printf("ISO Prefix:       %s\n", prefix)
	fmt.Printf("RAM Mode:         %v\n", s.RamMode)
	fmt.Printf("Installer:        %s\n", s.Installer)
	fmt.Printf("Anonymous:        %v\n", s.Anonymous)
}

func cfgInputIdx(field int) int {
	switch field {
	case cfgFieldUser:
		return 0
	case cfgFieldPassword:
		return 1
	case cfgFieldLevel:
		return 2
	case cfgFieldISOPrefix:
		return 3
	}
	return -1
}

func newConfigModel(state config.Settings) configModel {
	inputs := make([]textinput.Model, 4)
	for i := range inputs {
		inputs[i] = textinput.New()
		inputs[i].Prompt = ""
		inputs[i].CharLimit = 64
		inputs[i].Width = 32
	}
	inputs[0].SetValue(state.User)
	inputs[0].Focus()
	inputs[1].SetValue(state.Password)

	lvl := state.CompressionLevel
	if lvl <= 0 {
		lvl = 3
	}
	inputs[2].SetValue(strconv.Itoa(lvl))
	inputs[3].SetValue(state.ISOPrefix)

	algoIdx := 0
	for i, a := range cfgAlgorithms {
		if a == state.CompressionAlgo {
			algoIdx = i
			break
		}
	}

	instIdx := 0
	for i, inst := range cfgInstallers {
		if inst == state.Installer {
			instIdx = i
			break
		}
	}

	return configModel{
		base:         state,
		inputs:       inputs,
		algoIdx:      algoIdx,
		ramMode:      state.RamMode,
		installerIdx: instIdx,
		anonymous:    state.Anonymous,
	}
}

func (m configModel) Init() tea.Cmd {
	return textinput.Blink
}

func (m configModel) showLevel() bool {
	return cfgAlgorithms[m.algoIdx] == "zstd"
}

func (m configModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.termWidth = msg.Width
		return m, nil

	case cfgEditorDoneMsg:
		return m, nil

	case tea.KeyMsg:
		key := msg.String()
		switch key {
		case "ctrl+c", "esc":
			m.quitting = true
			return m, tea.Quit
		case "tab":
			m.tab = (m.tab + 1) % cfgTabCount
			return m, m.onTabSwitch()
		case "shift+tab":
			m.tab = (m.tab - 1 + cfgTabCount) % cfgTabCount
			return m, m.onTabSwitch()
		}

		switch m.tab {
		case cfgTabSettings:
			return m.updateSettings(msg)
		case cfgTabExcludes:
			return m.updateExcludes(key)
		case cfgTabSave:
			return m.updateSave(key)
		}
	}
	return m, nil
}

func (m *configModel) onTabSwitch() tea.Cmd {
	m.focus = 0
	m.saveFocus = 0
	m.saveErr = ""
	for i := range m.inputs {
		m.inputs[i].Blur()
	}
	if m.tab == cfgTabSettings {
		return m.inputs[0].Focus()
	}
	return nil
}

func (m *configModel) focusField(idx, direction int) tea.Cmd {
	m.focus = (idx + cfgFieldCount) % cfgFieldCount
	for {
		if m.focus == cfgFieldLevel && !m.showLevel() {
			m.focus = (m.focus + direction + cfgFieldCount) % cfgFieldCount
			continue
		}
		break
	}
	for i := range m.inputs {
		m.inputs[i].Blur()
	}
	if ii := cfgInputIdx(m.focus); ii >= 0 {
		return m.inputs[ii].Focus()
	}
	return nil
}

func (m configModel) updateSettings(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "up":
		return m, m.focusField(m.focus-1, -1)
	case "down", "enter":
		return m, m.focusField(m.focus+1, 1)
	case "left", "right":
		delta := 1
		if key == "left" {
			delta = -1
		}
		switch m.focus {
		case cfgFieldAlgorithm:
			m.algoIdx = (m.algoIdx + delta + len(cfgAlgorithms)) % len(cfgAlgorithms)
			return m, nil
		case cfgFieldRamMode:
			m.ramMode = !m.ramMode
			return m, nil
		case cfgFieldInstaller:
			m.installerIdx = (m.installerIdx + delta + len(cfgInstallers)) % len(cfgInstallers)
			return m, nil
		case cfgFieldAnonymous:
			m.anonymous = !m.anonymous
			return m, nil
		}
	}

	if ii := cfgInputIdx(m.focus); ii >= 0 {
		if m.focus == cfgFieldLevel && len(msg.Runes) == 1 && (msg.Runes[0] < '0' || msg.Runes[0] > '9') {
			return m, nil
		}
		var cmd tea.Cmd
		m.inputs[ii], cmd = m.inputs[ii].Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m configModel) updateExcludes(key string) (tea.Model, tea.Cmd) {
	if key == "enter" {
		if _, err := os.Stat(config.CustomExcludePath); os.IsNotExist(err) {
			_ = os.MkdirAll("/etc/penguins-eggs.d", 0755)
			_ = os.WriteFile(config.CustomExcludePath, []byte(config.DefaultExcludeTemplate()), 0644)
		}
		editor := resolveSystemEditor()
		if editor == "" {
			return m, nil
		}
		c := exec.Command(editor, config.CustomExcludePath)
		return m, tea.ExecProcess(c, func(err error) tea.Msg {
			return cfgEditorDoneMsg{}
		})
	}
	return m, nil
}

func (m configModel) updateSave(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "up", "down", "left", "right":
		m.saveFocus = 1 - m.saveFocus
		m.saveErr = ""
	case "enter":
		if m.saveFocus == 0 {
			next := m.buildSettings()
			if err := config.Save(next); err != nil {
				m.saveErr = fmt.Sprintf("Salvataggio fallito: %v", err)
				return m, nil
			}
			m.saved = true
		}
		m.quitting = true
		return m, tea.Quit
	}
	return m, nil
}

func (m configModel) buildSettings() config.Settings {
	out := m.base
	out.User = strings.TrimSpace(m.inputs[0].Value())
	if out.User == "" {
		out.User = "live"
	}
	out.Password = m.inputs[1].Value()
	if out.Password == "" {
		out.Password = "evolution"
	}
	out.CompressionAlgo = cfgAlgorithms[m.algoIdx]
	if m.showLevel() {
		if lvl, err := strconv.Atoi(strings.TrimSpace(m.inputs[2].Value())); err == nil && lvl > 0 {
			out.CompressionLevel = lvl
		} else {
			out.CompressionLevel = 3
		}
	} else {
		out.CompressionLevel = 0
	}
	out.ISOPrefix = strings.TrimSpace(m.inputs[3].Value())
	out.RamMode = m.ramMode
	out.Installer = cfgInstallers[m.installerIdx]
	out.Anonymous = m.anonymous
	return out
}

func (m configModel) View() string {
	if m.saved || m.quitting {
		return ""
	}

	title := cfgTitleStyle.Render("PENGUINS-EGGS CONFIGURATION")

	var content string
	switch m.tab {
	case cfgTabSettings:
		content = m.viewSettings()
	case cfgTabExcludes:
		content = m.viewExcludes()
	case cfgTabSave:
		content = m.viewSave()
	}

	width := m.termWidth - 2
	if width < 72 {
		width = 72
	}
	box := cfgWindow.Width(width).Render(content)
	view := lipgloss.JoinVertical(lipgloss.Center, title, box)

	footer := cfgDim.Render("\nTab: switch section · Esc / Ctrl+C: quit")
	return "\n" + view + "\n" + footer + "\n"
}

func (m configModel) renderTabs() string {
	tabs := []string{"Settings", "Excludes", "Save"}
	var parts []string
	for i, t := range tabs {
		if i == m.tab {
			parts = append(parts, cfgCyan.Bold(true).Render(t))
		} else {
			parts = append(parts, cfgDim.Render(t))
		}
	}
	bar := strings.Join(parts, "   ")
	rule := cfgDim.Render(strings.Repeat("─", lipgloss.Width(bar)))
	return lipgloss.JoinVertical(lipgloss.Left, bar, rule)
}

func (m configModel) viewSettings() string {
	tabs := m.renderTabs()

	type fieldDef struct {
		id    int
		label string
	}
	fields := []fieldDef{
		{cfgFieldUser, "Live user"},
		{cfgFieldPassword, "Live password"},
		{cfgFieldAlgorithm, "Algorithm"},
	}
	if m.showLevel() {
		fields = append(fields, fieldDef{cfgFieldLevel, "Level (zstd)"})
	}
	fields = append(fields,
		fieldDef{cfgFieldISOPrefix, "ISO prefix"},
		fieldDef{cfgFieldRamMode, "RAM mode"},
		fieldDef{cfgFieldInstaller, "Installer"},
		fieldDef{cfgFieldAnonymous, "Anonymous"},
	)

	var rows []string
	for _, f := range fields {
		marker := "  "
		if m.focus == f.id {
			marker = cfgCyan.Render("→ ")
		}

		var val string
		switch f.id {
		case cfgFieldUser:
			val = m.inputs[0].View()
		case cfgFieldPassword:
			val = m.inputs[1].View()
		case cfgFieldAlgorithm:
			val = cfgCyan.Render("‹ " + cfgAlgorithms[m.algoIdx] + " ›")
		case cfgFieldLevel:
			val = m.inputs[2].View()
		case cfgFieldISOPrefix:
			if m.inputs[3].Value() == "" && m.focus != cfgFieldISOPrefix {
				val = cfgDim.Render(autoISOPrefixLabel())
			} else {
				val = m.inputs[3].View()
			}
		case cfgFieldRamMode:
			lbl := "disabled"
			if m.ramMode {
				lbl = "enabled"
			}
			val = cfgCyan.Render("‹ " + lbl + " ›")
		case cfgFieldInstaller:
			lbl := cfgInstallers[m.installerIdx]
			if lbl == "calamares" && !krill.HasCalamaresBinary() {
				lbl = "calamares (fallback krill if absent)"
			}
			val = cfgCyan.Render("‹ " + lbl + " ›")
		case cfgFieldAnonymous:
			lbl := "disabled (census active)"
			if m.anonymous {
				lbl = "enabled (census opt-out)"
			}
			val = cfgCyan.Render("‹ " + lbl + " ›")
		}
		rows = append(rows, fmt.Sprintf("%s%-15s: %s", marker, f.label, val))
	}

	help := cfgDim.Render("\n↑/↓ move · ←/→ change option · type to edit")
	content := lipgloss.JoinVertical(lipgloss.Left, rows...)
	return lipgloss.JoinVertical(lipgloss.Left, tabs, "", content, help)
}

func (m configModel) viewExcludes() string {
	tabs := m.renderTabs()

	lines := []string{
		fmt.Sprintf("File: %s", cfgCyan.Render(config.CustomExcludePath)),
		"",
	}

	data, err := os.ReadFile(config.CustomExcludePath)
	if err != nil {
		lines = append(lines, cfgDim.Render("(file not found — will be created on first edit)"))
	} else {
		count := 0
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			lines = append(lines, cfgDim.Render("  "+line))
			count++
			if count >= 6 {
				lines = append(lines, cfgDim.Render("  ..."))
				break
			}
		}
		if count == 0 {
			lines = append(lines, cfgDim.Render("(no active custom exclusion patterns)"))
		}
	}

	lines = append(lines, "", "Press "+cfgCyan.Render("Enter")+" to open in $EDITOR")
	content := lipgloss.JoinVertical(lipgloss.Left, lines...)
	return lipgloss.JoinVertical(lipgloss.Left, tabs, "", content)
}

func (m configModel) viewSave() string {
	tabs := m.renderTabs()

	opts := []string{"Save configuration and exit", "Exit without saving"}
	var rows []string
	for i, o := range opts {
		if i == m.saveFocus {
			rows = append(rows, cfgCyan.Bold(true).Render("→ "+o))
		} else {
			rows = append(rows, cfgDim.Render("  "+o))
		}
	}
	if m.saveErr != "" {
		rows = append(rows, "", cfgRed.Render(m.saveErr))
	}
	rows = append(rows, "", cfgDim.Render("↑/↓ select · Enter confirm"))

	content := lipgloss.JoinVertical(lipgloss.Left, rows...)
	return lipgloss.JoinVertical(lipgloss.Left, tabs, "", content)
}

func resolveSystemEditor() string {
	editor := strings.TrimSpace(os.Getenv("EDITOR"))
	if editor != "" {
		return editor
	}
	for _, cand := range []string{"nano", "vim", "vi"} {
		if p, err := exec.LookPath(cand); err == nil {
			return p
		}
	}
	return ""
}
