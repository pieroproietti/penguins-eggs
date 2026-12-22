package wizard

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-isatty"
)

// Options configures startup of the standalone `wizard` executable.
type Options struct {
	AppVersion string
	EggsBin    string
	DryRun     bool
}

// SystemStatus holds essential system details detected via `eggs detect --json` and the `eggs` binary in PATH.
type SystemStatus struct {
	EggsPath  string
	EggsFound bool
	Elevator  string // "", "sudo", "pkexec", "none"
	EUID      int

	Distro        string `json:"distro"`
	Arch          string `json:"arch"`
	HasDisplay    bool   `json:"has_display"`
	AutoISOPrefix string `json:"auto_iso_prefix"`
	IsLive        bool   `json:"is_live"`
	SquashfsZstd  *bool  `json:"squashfs_zstd,omitempty"`
}

func (s SystemStatus) defaultCompression() string {
	if s.SquashfsZstd != nil && !*s.SquashfsZstd {
		return "xz"
	}
	return "zstd"
}

// EnvironmentLabel returns "Desktop" or "CLI" based on `eggs detect --json` results.
func (s SystemStatus) EnvironmentLabel() string {
	if s.HasDisplay {
		return "Desktop"
	}
	return "CLI"
}

// EggsConfig represents operational defaults loaded from `eggs config --json` (or `--show` fallback).
type EggsConfig struct {
	CompressionAlgo string `json:"compression_algo"`
	ISOPrefix       string `json:"iso_prefix"`
	AutoISOPrefix   string `json:"auto_iso_prefix"`
	Anonymous       bool   `json:"anonymous"`
}

var (
	produceCompressions = []struct {
		Algo string
		Desc string
	}{
		{"zstd", "zstd (fast and balanced)"},
		{"xz", "xz (maximum compression)"},
		{"gzip", "gzip (universal compatibility)"},
	}

	produceModes = []struct {
		Flag string
		Desc string
	}{
		{"", "standard (clean live session)"},
		{"--clone", "--clone (preserve users and /home)"},
		{"--crypted", "--crypted (LUKS2-encrypted clone)"},
	}
)

const (
	fieldPrefix = iota
	fieldCompression
	fieldMode
	fieldLuksPass
	fieldLuksConfirm
	fieldAnonymous
	fieldActions
	fieldCount
)

const (
	actionProduce = iota
	actionDryRun
	actionCount
)

// Color palette matching `src/krill/tui.go` (pure-Go, compatible with Linux console, SSH, and modern terminals).
var (
	wizTitleStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#C59B27")).Bold(true).MarginBottom(1)
	wizCyan       = lipgloss.NewStyle().Foreground(lipgloss.Color("#00FFFF"))
	wizGreen      = lipgloss.NewStyle().Foreground(lipgloss.Color("#00FF00"))
	wizOrangeWarn = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFA550")).Bold(true)
	wizRedBanner  = lipgloss.NewStyle().Background(lipgloss.Color("#FF0000")).Foreground(lipgloss.Color("#FFFFFF")).Bold(true)
	wizRedText    = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF5555")).Bold(true)
	wizDim        = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))

	wizMinWindowWidth = 76
)

func isBasicTTY() bool {
	term := os.Getenv("TERM")
	return term == "linux" || term == "dumb" || term == ""
}

func arrowMarker() string {
	if isBasicTTY() {
		return "> "
	}
	return "→ "
}

// Model is the single-screen `wizard` TUI dashboard for `eggs produce`, modeled after `src/krill/tui.go`.
type Model struct {
	opts Options
	sys  SystemStatus
	cfg  EggsConfig

	termWidth  int
	termHeight int
	bannerErr  string
	bannerInfo string
	quitting   bool

	focus            int
	actionIdx        int
	prefixInput      textinput.Model
	luksPassInput    textinput.Model
	luksConfirmInput textinput.Model
	compIdx          int
	modeIdx          int
	anonymous        bool

	runner RunnerState
}

// Run launches the standalone `wizard` binary (or prints a non-interactive summary in `--dry-run` mode).
func Run(opts Options) error {
	if opts.AppVersion == "" {
		opts.AppVersion = "devel"
	}

	m := NewModel(opts)
	if opts.DryRun {
		PrintDryRunSummary(os.Stdout, m)
		return nil
	}

	if !isatty.IsTerminal(os.Stdin.Fd()) && !isatty.IsCygwinTerminal(os.Stdin.Fd()) {
		return fmt.Errorf("wizard requires an interactive terminal (or use --dry-run)")
	}

	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err := p.Run()
	return err
}

// PrintDryRunSummary prints the non-interactive diagnostic summary for `wizard --dry-run`.
func PrintDryRunSummary(out io.Writer, m Model) {
	fmt.Fprintf(out, "penguins-wizard (wizard) %s\n", m.opts.AppVersion)
	fmt.Fprintf(out, "Distro:          %s\n", m.sys.Distro)
	fmt.Fprintf(out, "Environment:     %s\n", m.sys.EnvironmentLabel())
	fmt.Fprintf(out, "Architecture:    %s\n", m.sys.Arch)
	if m.sys.EggsFound {
		fmt.Fprintf(out, "Eggs binary:     %s\n", m.sys.EggsPath)
	} else {
		fmt.Fprintln(out, "Eggs binary:     not found in PATH")
	}
	fmt.Fprintf(out, "Command:         %s\n", PreviewCommandLine(m.BuildProduceSpec(false), m.sys))
}

// NewModel builds and initializes the TUI model by querying `eggs` exclusively via os/exec.
func NewModel(opts Options) Model {
	if opts.AppVersion == "" {
		opts.AppVersion = "devel"
	}
	sys := ProbeSystemStatus(opts.EggsBin)
	cfg := ProbeEggsConfig(sys)
	return newModelWithState(opts, sys, cfg)
}

func newModelWithState(opts Options, sys SystemStatus, cfg EggsConfig) Model {
	if opts.AppVersion == "" {
		opts.AppVersion = "devel"
	}

	ti := textinput.New()
	ti.Prompt = ""
	ti.CharLimit = 96
	ti.Width = 44
	ti.Placeholder = resolveAutoPrefixPlaceholder(sys, cfg)
	ti.SetValue(cfg.ISOPrefix)

	luksPass := textinput.New()
	luksPass.Prompt = ""
	luksPass.CharLimit = 128
	luksPass.Width = 44
	luksPass.Placeholder = "required for --crypted (never uses default)"
	luksPass.EchoMode = textinput.EchoPassword
	luksPass.EchoCharacter = '*'

	luksConfirm := textinput.New()
	luksConfirm.Prompt = ""
	luksConfirm.CharLimit = 128
	luksConfirm.Width = 44
	luksConfirm.Placeholder = "re-enter LUKS2 passphrase"
	luksConfirm.EchoMode = textinput.EchoPassword
	luksConfirm.EchoCharacter = '*'

	compIdx := 0
	for i, c := range produceCompressions {
		if c.Algo == cfg.CompressionAlgo {
			compIdx = i
			break
		}
	}

	m := Model{
		opts:             opts,
		sys:              sys,
		cfg:              cfg,
		termWidth:        90,
		termHeight:       26,
		focus:            fieldPrefix,
		actionIdx:        actionProduce,
		prefixInput:      ti,
		luksPassInput:    luksPass,
		luksConfirmInput: luksConfirm,
		compIdx:          compIdx,
		modeIdx:          0,
		anonymous:        cfg.Anonymous,
		runner:           newRunnerState(),
	}
	m.runner.syncViewportSize(m.innerWidth(), m.logViewportHeight())
	m.syncFocus()
	return m
}

func resolveAutoPrefixPlaceholder(sys SystemStatus, cfg EggsConfig) string {
	if cfg.AutoISOPrefix != "" {
		return cfg.AutoISOPrefix
	}
	if sys.AutoISOPrefix != "" {
		return sys.AutoISOPrefix
	}
	return "auto (egg-of-<distro>-<codename>-<host>-<arch>)"
}

// ProbeSystemStatus detects `eggs` and `sudo`/`pkexec` in PATH and queries `eggs detect --json`,
// falling back to pure stdlib probing if `eggs` is not installed.
func ProbeSystemStatus(eggsOverride string) SystemStatus {
	st := SystemStatus{
		EUID:       os.Geteuid(),
		Arch:       runtime.GOARCH,
		Distro:     readOSReleasePretty("/etc/os-release", "/usr/lib/os-release"),
		HasDisplay: os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "",
	}
	if st.Distro == "" {
		st.Distro = "Linux"
	}

	if st.EUID != 0 {
		if _, err := exec.LookPath("sudo"); err == nil {
			st.Elevator = "sudo"
		} else if _, err := exec.LookPath("pkexec"); err == nil {
			st.Elevator = "pkexec"
		} else {
			st.Elevator = "none"
		}
	}

	if p, ok := resolveBinary(eggsOverride, "eggs"); ok {
		st.EggsPath = p
		st.EggsFound = true
	}

	if st.EggsFound {
		out, err := exec.Command(st.EggsPath, "detect", "--json").Output()
		if err == nil {
			var parsed SystemStatus
			if jsonErr := json.Unmarshal(out, &parsed); jsonErr == nil {
				if parsed.Distro != "" {
					st.Distro = parsed.Distro
				}
				if parsed.Arch != "" {
					st.Arch = parsed.Arch
				}
				st.HasDisplay = parsed.HasDisplay
				st.AutoISOPrefix = parsed.AutoISOPrefix
				st.IsLive = parsed.IsLive
				st.SquashfsZstd = parsed.SquashfsZstd
				return st
			}
		}
	}

	return st
}

// ProbeEggsConfig reads current operational defaults via `eggs config --json` (or `--show` fallback).
func ProbeEggsConfig(sys SystemStatus) EggsConfig {
	defAlgo := sys.defaultCompression()
	cfg := EggsConfig{
		CompressionAlgo: defAlgo,
		AutoISOPrefix:   sys.AutoISOPrefix,
	}
	if !sys.EggsFound {
		return cfg
	}

	if out, err := exec.Command(sys.EggsPath, "config", "--json").Output(); err == nil {
		var parsed EggsConfig
		if json.Unmarshal(out, &parsed) == nil {
			if parsed.CompressionAlgo == "" || (parsed.CompressionAlgo == "zstd" && defAlgo == "xz") {
				parsed.CompressionAlgo = defAlgo
			}
			if parsed.AutoISOPrefix == "" {
				parsed.AutoISOPrefix = sys.AutoISOPrefix
			}
			return parsed
		}
	}

	if out, err := exec.Command(sys.EggsPath, "config", "--show").Output(); err == nil {
		parseConfigShowFallback(string(out), &cfg)
		if cfg.CompressionAlgo == "zstd" && defAlgo == "xz" {
			cfg.CompressionAlgo = "xz"
		}
	}
	return cfg
}

func parseConfigShowFallback(text string, cfg *EggsConfig) {
	for _, ln := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(ln, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		switch key {
		case "compression":
			if fields := strings.Fields(val); len(fields) > 0 {
				cfg.CompressionAlgo = fields[0]
			}
		case "iso prefix":
			if !strings.HasPrefix(val, "(auto") {
				cfg.ISOPrefix = val
			}
		case "anonymous":
			if b, err := strconv.ParseBool(val); err == nil {
				cfg.Anonymous = b
			}
		}
	}
}

func resolveBinary(override, name string) (string, bool) {
	if strings.TrimSpace(override) != "" {
		p := strings.TrimSpace(override)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			if abs, aErr := filepath.Abs(p); aErr == nil {
				return abs, true
			}
			return p, true
		}
		return "", false
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return "", false
	}
	return p, true
}

// readOSReleasePretty keeps a local stdlib-only fallback (without importing src/sys)
// to preserve the zero-internal-dependencies constraint of the standalone wizard binary.
func readOSReleasePretty(paths ...string) string {
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var pretty, name string
		for _, ln := range strings.Split(string(raw), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(ln), "=")
			if !ok {
				continue
			}
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			switch k {
			case "PRETTY_NAME":
				pretty = v
			case "NAME":
				name = v
			}
		}
		if pretty != "" {
			return pretty
		}
		if name != "" {
			return name
		}
	}
	return ""
}

func (m Model) isCryptedMode() bool {
	return m.modeIdx >= 0 && m.modeIdx < len(produceModes) && produceModes[m.modeIdx].Flag == "--crypted"
}

func (m Model) activeFields() []int {
	if m.isCryptedMode() {
		return []int{
			fieldPrefix,
			fieldCompression,
			fieldMode,
			fieldLuksPass,
			fieldLuksConfirm,
			fieldAnonymous,
			fieldActions,
		}
	}
	return []int{
		fieldPrefix,
		fieldCompression,
		fieldMode,
		fieldAnonymous,
		fieldActions,
	}
}

func (m Model) validateBeforeLaunch(dryRun bool) (errMsg string, errField int) {
	if dryRun || !m.isCryptedMode() {
		return "", -1
	}
	pass := m.luksPassInput.Value()
	if strings.TrimSpace(pass) == "" {
		return "Enter a LUKS2 passphrase for --crypted mode (will not fall back to default).", fieldLuksPass
	}
	if strings.ContainsAny(pass, "\r\n\x00") {
		return "LUKS2 passphrase must not contain newline or null characters.", fieldLuksPass
	}
	if pass != m.luksConfirmInput.Value() {
		return "LUKS2 passphrases do not match.", fieldLuksConfirm
	}
	return "", -1
}

// BuildProduceSpec builds the `eggs produce ...` CommandSpec matching the selected parameters.
// When `--crypted` is selected, `-y` is NEVER emitted on its own without an explicit TUI passphrase
// piped via `--luks-passphrase-stdin`, preventing silent fallback to the public "evolution" passphrase.
func (m Model) BuildProduceSpec(dryRun bool) CommandSpec {
	args := []string{"produce"}
	var execOnlyArgs []string
	var stdinPayload string

	if prefix := strings.TrimSpace(m.prefixInput.Value()); prefix != "" {
		args = append(args, "--prefix", prefix)
	}

	algo := produceCompressions[m.compIdx].Algo
	args = append(args, "--compression", algo)

	if modeFlag := produceModes[m.modeIdx].Flag; modeFlag != "" {
		args = append(args, modeFlag)
	}

	if m.anonymous {
		args = append(args, "--anonymous")
	}

	if dryRun {
		args = append(args, "--dry-run")
	} else if m.isCryptedMode() {
		// In --crypted mode, omit -y from the visible CLI preview so copying the command prompts
		// interactively for a passphrase; during TUI execution, pass the TUI passphrase via stdin.
		if pass := m.luksPassInput.Value(); strings.TrimSpace(pass) != "" {
			execOnlyArgs = append(execOnlyArgs, "--luks-passphrase-stdin", "-y")
			stdinPayload = pass + "\n"
		}
		execOnlyArgs = append(execOnlyArgs, "--abort-on-stdin-eof")
	} else {
		args = append(args, "-y")
		execOnlyArgs = append(execOnlyArgs, "--abort-on-stdin-eof")
	}

	title := "Live ISO Production (eggs produce)"
	if dryRun {
		title = "ISO Production Preflight (eggs produce --dry-run)"
	}

	return CommandSpec{
		Title:             title,
		Binary:            "eggs",
		Args:              args,
		ExecOnlyArgs:      execOnlyArgs,
		StdinPayload:      stdinPayload,
		KeepStdinLifeline: !dryRun,
		NeedsRoot:         !dryRun,
	}
}

func (m Model) currentPreviewSpec() CommandSpec {
	return m.BuildProduceSpec(m.actionIdx == actionDryRun)
}

func (m *Model) syncFocus() tea.Cmd {
	m.prefixInput.Blur()
	m.luksPassInput.Blur()
	m.luksConfirmInput.Blur()
	if m.runner.stage == runnerRunning {
		return nil
	}
	switch m.focus {
	case fieldPrefix:
		return m.prefixInput.Focus()
	case fieldLuksPass:
		if m.isCryptedMode() {
			return m.luksPassInput.Focus()
		}
	case fieldLuksConfirm:
		if m.isCryptedMode() {
			return m.luksConfirmInput.Focus()
		}
	}
	return nil
}

func (m Model) isTextFocused() bool {
	if m.runner.stage == runnerRunning {
		return false
	}
	if m.focus == fieldPrefix {
		return true
	}
	return m.isCryptedMode() && (m.focus == fieldLuksPass || m.focus == fieldLuksConfirm)
}

func (m *Model) moveFocus(delta int) tea.Cmd {
	fields := m.activeFields()
	curIdx := 0
	for i, f := range fields {
		if f == m.focus {
			curIdx = i
			break
		}
	}
	nextIdx := wrapIdx(curIdx+delta, len(fields))
	m.focus = fields[nextIdx]
	return m.syncFocus()
}

func (m *Model) reloadExternalState() {
	m.sys = ProbeSystemStatus(m.opts.EggsBin)
	m.cfg = ProbeEggsConfig(m.sys)
	m.prefixInput.Placeholder = resolveAutoPrefixPlaceholder(m.sys, m.cfg)
	m.anonymous = m.cfg.Anonymous
	for i, c := range produceCompressions {
		if c.Algo == m.cfg.CompressionAlgo {
			m.compIdx = i
			break
		}
	}
}

func (m Model) Init() tea.Cmd {
	return textinput.Blink
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.termWidth = msg.Width
		m.termHeight = msg.Height
		m.runner.syncViewportSize(m.innerWidth(), m.logViewportHeight())
		return m, nil

	case spinner.TickMsg:
		if m.runner.stage == runnerRunning {
			var cmd tea.Cmd
			m.runner.spinner, cmd = m.runner.spinner.Update(msg)
			return m, cmd
		}
		return m, nil

	case sudoPreAuthDoneMsg:
		if msg.err != nil {
			m.runner.stage = runnerFinished
			m.runner.exitCode = extractExitCode(msg.err)
			m.runner.runErr = msg.err
			m.runner.appendLog(LogEntry{
				Text:     fmt.Sprintf("sudo authentication canceled or failed: %v", msg.err),
				IsStderr: true,
			})
			return m, m.syncFocus()
		}
		return m, m.startStreamingProcess(msg.cmd)

	case runnerLogMsg:
		m.runner.appendLog(msg.entry)
		if m.runner.msgCh != nil {
			return m, waitForRunnerMsg(m.runner.msgCh)
		}
		return m, nil

	case runnerExitMsg:
		m.runner.stage = runnerFinished
		m.runner.exitCode = msg.exitCode
		m.runner.duration = msg.duration
		m.runner.runErr = msg.err
		m.runner.msgCh = nil
		return m, m.syncFocus()

	case tea.KeyMsg:
		key := msg.String()
		if key == "ctrl+c" {
			if m.runner.stage == runnerRunning {
				if m.runner.proc != nil {
					m.runner.proc.closeCancel()
				}
				m.runner.interruptProcess()
			}
			m.quitting = true
			return m, tea.Quit
		}

		// While a process is running, keys scroll the live log or send SIGINT (Ctrl+X)
		if m.runner.stage == runnerRunning {
			if key == "ctrl+x" {
				m.runner.appendLog(LogEntry{Text: "==> Sending SIGINT to running process...", IsStderr: true})
				m.runner.interruptProcess()
				return m, nil
			}
			m.runner.scrollByKey(key, true)
			return m, nil
		}

		// Quick scrolling of the output panel even when idle (PgUp/PgDn/Ctrl+U/Ctrl+D)
		if m.runner.scrollByKey(key, false) {
			return m, nil
		}

		switch key {
		case "esc":
			m.quitting = true
			return m, tea.Quit
		case "ctrl+r":
			m.reloadExternalState()
			m.bannerErr = ""
			m.bannerInfo = "Reloaded state detected from eggs."
			return m, nil
		case "up", "shift+tab":
			m.bannerErr = ""
			m.bannerInfo = ""
			return m, m.moveFocus(-1)
		case "down", "tab":
			m.bannerErr = ""
			m.bannerInfo = ""
			return m, m.moveFocus(1)
		}

		if !m.isTextFocused() {
			switch key {
			case "q":
				m.quitting = true
				return m, tea.Quit
			case "k":
				m.bannerErr = ""
				m.bannerInfo = ""
				return m, m.moveFocus(-1)
			case "j":
				m.bannerErr = ""
				m.bannerInfo = ""
				return m, m.moveFocus(1)
			}
		}

		m.bannerErr = ""
		m.bannerInfo = ""

		switch m.focus {
		case fieldPrefix:
			if key == "enter" {
				return m, m.moveFocus(1)
			}
			var cmd tea.Cmd
			m.prefixInput, cmd = m.prefixInput.Update(msg)
			return m, cmd

		case fieldCompression:
			switch key {
			case "left", "h":
				m.compIdx = wrapIdx(m.compIdx-1, len(produceCompressions))
			case "right", "l", " ":
				m.compIdx = wrapIdx(m.compIdx+1, len(produceCompressions))
			case "enter":
				return m, m.moveFocus(1)
			}
			return m, nil

		case fieldMode:
			switch key {
			case "left", "h":
				m.modeIdx = wrapIdx(m.modeIdx-1, len(produceModes))
			case "right", "l", " ":
				m.modeIdx = wrapIdx(m.modeIdx+1, len(produceModes))
			case "enter":
				return m, m.moveFocus(1)
			}
			return m, nil

		case fieldLuksPass:
			if key == "enter" {
				return m, m.moveFocus(1)
			}
			var cmd tea.Cmd
			m.luksPassInput, cmd = m.luksPassInput.Update(msg)
			return m, cmd

		case fieldLuksConfirm:
			if key == "enter" {
				return m, m.moveFocus(1)
			}
			var cmd tea.Cmd
			m.luksConfirmInput, cmd = m.luksConfirmInput.Update(msg)
			return m, cmd

		case fieldAnonymous:
			switch key {
			case " ", "left", "right", "h", "l":
				m.anonymous = !m.anonymous
			case "enter":
				return m, m.moveFocus(1)
			}
			return m, nil

		case fieldActions:
			switch key {
			case "left", "h":
				m.actionIdx = wrapIdx(m.actionIdx-1, actionCount)
			case "right", "l":
				m.actionIdx = wrapIdx(m.actionIdx+1, actionCount)
			case "enter", " ":
				isDryRun := m.actionIdx == actionDryRun
				if errMsg, errField := m.validateBeforeLaunch(isDryRun); errMsg != "" {
					m.bannerErr = errMsg
					if errField >= 0 {
						m.focus = errField
						return m, m.syncFocus()
					}
					return m, nil
				}
				return m, m.launchCommand(m.BuildProduceSpec(isDryRun))
			}
			return m, nil
		}
	}

	return m, nil
}

// --- LIPGLOSS RENDERING (CLASSIC KRILL STYLE WITH ROUNDED BORDER) ---

func (m Model) windowWidth() int {
	w := m.termWidth - 2
	if w < wizMinWindowWidth {
		w = wizMinWindowWidth
	}
	return w
}

func (m Model) innerWidth() int {
	w := m.windowWidth() - 4
	if w < 68 {
		w = 68
	}
	return w
}

func (m Model) View() string {
	if m.quitting {
		return ""
	}

	ver := orFallback(m.opts.AppVersion, "devel")
	title := wizTitleStyle.Render(fmt.Sprintf("PENGUINS-EGGS WIZARD (%s)", ver))

	header := m.renderHeader()
	form := m.renderProduceForm()
	output := m.renderOutputPanel()

	sections := []string{header, form}
	if m.bannerErr != "" {
		sections = append(sections, "  "+wizRedText.Render("Error: "+m.bannerErr))
	} else if m.bannerInfo != "" {
		sections = append(sections, "  "+wizGreen.Render(m.bannerInfo))
	}
	sections = append(sections, output)

	inside := lipgloss.JoinVertical(lipgloss.Left, sections...)

	border := lipgloss.RoundedBorder()
	if isBasicTTY() {
		border = lipgloss.ASCIIBorder()
	}
	winStyle := lipgloss.NewStyle().
		Border(border).
		Padding(0, 1).
		Width(m.windowWidth())

	mainWindow := winStyle.Render(inside)
	finalView := lipgloss.JoinVertical(lipgloss.Center, title, mainWindow)

	footer := m.renderFooterBar()
	return "\n" + finalView + "\n" + wizDim.Render(footer) + "\n"
}

func (m Model) renderHeader() string {
	okIcon, failIcon := "✓", "✗"
	ruleChar := "─"
	if isBasicTTY() {
		okIcon, failIcon = "*", "X"
		ruleChar = "-"
	}

	eggsInfo := wizGreen.Render("eggs:" + okIcon)
	if !m.sys.EggsFound {
		eggsInfo = wizRedText.Render("eggs:" + failIcon)
	}

	headerLine := fmt.Sprintf("%s · %s · %s · %s",
		wizCyan.Bold(true).Render(m.sys.Distro),
		wizCyan.Render(m.sys.EnvironmentLabel()),
		wizCyan.Render(m.sys.Arch),
		eggsInfo,
	)

	rule := wizDim.Render(strings.Repeat(ruleChar, m.innerWidth()))
	return lipgloss.JoinVertical(lipgloss.Left, headerLine, rule)
}

func (m Model) renderProduceForm() string {
	const lw = 18
	running := m.runner.stage == runnerRunning

	var rows []string
	if !m.sys.EggsFound {
		rows = append(rows, "  "+wizOrangeWarn.Render("(*) 'eggs' binary not found in PATH: install eggs to produce an ISO."))
	}

	rows = append(rows,
		inputRow(!running && m.focus == fieldPrefix, lw, "ISO Prefix", m.prefixInput.View()),
		selectorRow(!running && m.focus == fieldCompression, lw, "Compression", produceCompressions[m.compIdx].Desc),
		selectorRow(!running && m.focus == fieldMode, lw, "Mode", produceModes[m.modeIdx].Desc),
	)
	if m.isCryptedMode() {
		rows = append(rows,
			inputRow(!running && m.focus == fieldLuksPass, lw, "LUKS Passphrase", m.luksPassInput.View()),
			inputRow(!running && m.focus == fieldLuksConfirm, lw, "Confirm Passphrase", m.luksConfirmInput.View()),
		)
	}
	rows = append(rows,
		checkboxRow(!running && m.focus == fieldAnonymous, lw, "Anonymous", m.anonymous, "telemetry opt-out (--anonymous)"),
	)

	preview := PreviewCommandLine(m.currentPreviewSpec(), m.sys)
	rows = append(rows, renderCommandPreview(preview))

	actions := []string{
		"Produce ISO",
		"Dry run (--dry-run)",
	}
	rows = append(rows, "  "+renderActionRow(!running && m.focus == fieldActions, m.actionIdx, actions))

	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

func (m Model) renderFooterBar() string {
	if m.runner.stage == runnerRunning {
		return "↑/↓/PgUp/PgDn: scroll output | Ctrl+X: interrupt process | Ctrl+C: quit"
	}
	return "↑/↓/Tab: field | ←/→/Space: change | Enter: next/run | PgUp/PgDn: log | Esc/q: quit"
}

// --- KRILL-STYLE TUI COMPONENTS ---

func selectorRow(active bool, width int, label, value string) string {
	marker := "  "
	if active {
		marker = wizCyan.Render(arrowMarker())
	}
	lBrace, rBrace := "‹ ", " ›"
	if isBasicTTY() {
		lBrace, rBrace = "< ", " >"
	}
	return fmt.Sprintf("%s%-*s: %s", marker, width, label, wizCyan.Render(lBrace+value+rBrace))
}

func inputRow(active bool, width int, label, inputView string) string {
	marker := "  "
	if active {
		marker = wizCyan.Render(arrowMarker())
	}
	return fmt.Sprintf("%s%-*s: %s", marker, width, label, inputView)
}

func checkboxRow(active bool, width int, label string, checked bool, desc string) string {
	marker := "  "
	if active {
		marker = wizCyan.Render(arrowMarker())
	}
	box := "[ ]"
	descRendered := wizDim.Render(desc)
	if checked {
		box = "[x]"
		descRendered = wizGreen.Render(desc)
	}
	return fmt.Sprintf("%s%-*s: %s %s", marker, width, label, wizCyan.Render(box), descRendered)
}

func renderActionRow(focused bool, selectedIdx int, actions []string) string {
	arrow := arrowMarker()
	var parts []string
	for i, lbl := range actions {
		text := "[ " + lbl + " ]"
		switch {
		case focused && selectedIdx == i:
			parts = append(parts, wizCyan.Bold(true).Render(arrow+text))
		case selectedIdx == i:
			parts = append(parts, wizCyan.Render("  "+text))
		default:
			parts = append(parts, wizDim.Render("  "+text))
		}
	}
	return strings.Join(parts, "   ")
}

func renderCommandPreview(cmdLine string) string {
	return fmt.Sprintf("  %s %s", wizDim.Render("CLI:"), wizCyan.Bold(true).Render("$ "+cmdLine))
}

func wrapIdx(idx, length int) int {
	if length <= 0 {
		return 0
	}
	for idx < 0 {
		idx += length
	}
	return idx % length
}

func truncateLine(s string, maxRunes int) string {
	if maxRunes <= 4 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes-1]) + "…"
}

func orFallback(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
