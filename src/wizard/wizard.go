package wizard

import (
	"encoding/json"
	"fmt"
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

// ViewID identifica le viste principali del frontend TUI `wizard`.
type ViewID int

const (
	ViewProduce ViewID = iota
	ViewInstall
	ViewChef
	ViewConfig
	ViewLogs
	viewCount
)

// Options configura l'avvio del binario autonomo `wizard`.
type Options struct {
	AppVersion  string
	EggsBin     string
	ChefBin     string
	DryRun      bool
	InitialView ViewID
}

// SystemStatus contiene lo stato host/live e i binari esterni rilevati nel PATH.
type SystemStatus struct {
	EggsPath  string
	EggsFound bool
	ChefPath  string
	ChefFound bool
	Elevator  string // "", "sudo", "pkexec", "none"
	EUID      int

	Distro               string   `json:"distro"`
	Arch                 string   `json:"arch"`
	Hostname             string   `json:"hostname"`
	KernelVersion        string   `json:"kernel_version"`
	Firmware             string   `json:"firmware"`
	PkgManager           string   `json:"pkg_manager"`
	InitramfsDriver      string   `json:"initramfs_driver"`
	SELinux              string   `json:"selinux"`
	MissingPrerequisites []string `json:"missing_prerequisites"`
	VolID                string   `json:"vol_id"`
	AutoISOPrefix        string   `json:"auto_iso_prefix"`

	IsLive               bool     `json:"is_live"`
	LiveSquashFS         string   `json:"live_squashfs"`
	LiveMode             string   `json:"live_mode"`
	LiveUser             string   `json:"live_user"`
	RecommendedInstaller string   `json:"recommended_installer"`
	HasCalamares         bool     `json:"has_calamares"`
	HasDisplay           bool     `json:"has_display"`
	Filesystems          []string `json:"filesystems"`
	Disks                []string `json:"disks"`
}

// EggsConfig rappresenta la configurazione letta tramite `eggs config --json` (o `--show`).
type EggsConfig struct {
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

// Palette TUI coerente con Krill (CGO_ENABLED=0, compatibile TTY/SSH/terminali moderni).
var (
	styleTitle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#C59B27")).Bold(true)
	styleSection = lipgloss.NewStyle().Foreground(lipgloss.Color("#C59B27")).Bold(true)
	styleBold    = lipgloss.NewStyle().Bold(true)
	styleCyan    = lipgloss.NewStyle().Foreground(lipgloss.Color("#00FFFF"))
	styleGreen   = lipgloss.NewStyle().Foreground(lipgloss.Color("#00FF00"))
	styleWarn    = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFA550")).Bold(true)
	styleErr     = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF5555")).Bold(true)
	styleDim     = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))

	styleBadgeLive = lipgloss.NewStyle().Background(lipgloss.Color("#00875F")).Foreground(lipgloss.Color("#FFFFFF")).Bold(true).Padding(0, 1)
	styleBadgeHost = lipgloss.NewStyle().Background(lipgloss.Color("#5F5F00")).Foreground(lipgloss.Color("#FFFFFF")).Bold(true).Padding(0, 1)

	styleTabActive = lipgloss.NewStyle().Foreground(lipgloss.Color("#000000")).Background(lipgloss.Color("#00FFFF")).Bold(true).Padding(0, 1)
	styleTabIdle   = lipgloss.NewStyle().Foreground(lipgloss.Color("248")).Padding(0, 1)

	styleButtonActive = lipgloss.NewStyle().Foreground(lipgloss.Color("#000000")).Background(lipgloss.Color("#00FFFF")).Bold(true).Padding(0, 1)
	styleButtonIdle   = lipgloss.NewStyle().Foreground(lipgloss.Color("250")).Border(lipgloss.NormalBorder(), false, true, false, true).Padding(0, 1)

	styleHeaderBox = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("#C59B27")).Padding(0, 1)
	stylePanelBox  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
	styleModalBox  = lipgloss.NewStyle().Border(lipgloss.DoubleBorder()).BorderForeground(lipgloss.Color("#00FFFF")).Padding(1, 2)
	styleCmdBox    = lipgloss.NewStyle().Border(lipgloss.NormalBorder()).BorderForeground(lipgloss.Color("240")).Padding(0, 1)
)

// Model è il modello principale Bubble Tea di `wizard`.
type Model struct {
	opts       Options
	sys        SystemStatus
	cfg        EggsConfig
	activeView ViewID

	termWidth  int
	termHeight int
	bannerErr  string
	bannerInfo string
	quitting   bool

	produce produceViewState
	install installViewState
	chef    chefViewState
	config  configViewState
	runner  RunnerState
}

// Run avvia il binario autonomo `wizard` (oppure stampa il riepilogo non interattivo in `--dry-run`).
func Run(opts Options) error {
	if opts.AppVersion == "" {
		opts.AppVersion = "devel"
	}

	m := NewModel(opts)
	if opts.DryRun {
		printDryRunSummary(m)
		return nil
	}

	if !isatty.IsTerminal(os.Stdin.Fd()) && !isatty.IsCygwinTerminal(os.Stdin.Fd()) {
		return fmt.Errorf("wizard richiede un terminale interattivo (oppure usa --dry-run)")
	}

	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err := p.Run()
	return err
}

func printDryRunSummary(m Model) {
	fmt.Printf("penguins-wizard (wizard) %s\n", m.opts.AppVersion)
	fmt.Printf("Distro / Arch:   %s (%s)\n", m.sys.Distro, m.sys.Arch)
	fmt.Printf("Sessione Live:   %v\n", m.sys.IsLive)
	if m.sys.EggsFound {
		fmt.Printf("Binario eggs:    %s\n", m.sys.EggsPath)
	} else {
		fmt.Println("Binario eggs:    non trovato nel PATH")
	}
	if m.sys.ChefFound {
		fmt.Printf("Binario chef:    %s (%d ricette rilevate)\n", m.sys.ChefPath, len(m.chef.recipes))
	} else {
		fmt.Println("Binario chef:    non installato (sezione Chef in modalità informativa)")
	}
	fmt.Printf("Elevazione:      %s\n", orFallback(m.sys.Elevator, "root diretto"))
}

// NewModel costruisce e inizializza il modello interrogando `eggs` e `chef` via os/exec.
func NewModel(opts Options) Model {
	if opts.AppVersion == "" {
		opts.AppVersion = "devel"
	}

	sys := ProbeSystemStatus(opts.EggsBin, opts.ChefBin)
	cfg := ProbeEggsConfig(sys)

	m := Model{
		opts:       opts,
		sys:        sys,
		cfg:        cfg,
		activeView: opts.InitialView,
		termWidth:  92,
		termHeight: 28,
		runner:     newRunnerState(),
	}
	m.produce = newProduceViewState(sys, cfg)
	m.install = newInstallViewState(sys, cfg)
	m.chef = newChefViewState(sys)
	m.config = newConfigViewState(sys, cfg)
	m.syncFocusForActiveView()
	return m
}

// ProbeSystemStatus rileva `eggs`, `chef`, `sudo`/`pkexec` nel PATH e interroga `eggs detect --json`
// con fallback stdlib puro se `eggs` non è installato.
func ProbeSystemStatus(eggsOverride, chefOverride string) SystemStatus {
	st := SystemStatus{
		EUID:     os.Geteuid(),
		Arch:     runtime.GOARCH,
		Distro:   readOSReleasePretty("/etc/os-release"),
		Firmware: detectLocalFirmware(),
	}
	if h, err := os.Hostname(); err == nil {
		st.Hostname = h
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
	if p, ok := resolveBinary(chefOverride, "chef"); ok {
		st.ChefPath = p
		st.ChefFound = true
	}

	if st.EggsFound {
		out, err := exec.Command(st.EggsPath, "detect", "--json").Output()
		if err == nil {
			var parsed SystemStatus
			if jsonErr := json.Unmarshal(out, &parsed); jsonErr == nil {
				mergeDetectedStatus(&st, parsed)
				return st
			}
		}
	}

	st.IsLive = detectLocalLiveMount()
	return st
}

func mergeDetectedStatus(dst *SystemStatus, src SystemStatus) {
	if src.Distro != "" {
		dst.Distro = src.Distro
	}
	if src.Arch != "" {
		dst.Arch = src.Arch
	}
	if src.Hostname != "" {
		dst.Hostname = src.Hostname
	}
	if src.KernelVersion != "" {
		dst.KernelVersion = src.KernelVersion
	}
	if src.Firmware != "" {
		dst.Firmware = src.Firmware
	}
	dst.PkgManager = src.PkgManager
	dst.InitramfsDriver = src.InitramfsDriver
	dst.SELinux = src.SELinux
	dst.MissingPrerequisites = src.MissingPrerequisites
	dst.VolID = src.VolID
	dst.AutoISOPrefix = src.AutoISOPrefix
	dst.IsLive = src.IsLive
	dst.LiveSquashFS = src.LiveSquashFS
	dst.LiveMode = src.LiveMode
	dst.LiveUser = src.LiveUser
	dst.RecommendedInstaller = src.RecommendedInstaller
	dst.HasCalamares = src.HasCalamares
	dst.HasDisplay = src.HasDisplay
	dst.Filesystems = src.Filesystems
	dst.Disks = src.Disks
}

// ProbeEggsConfig legge la configurazione corrente tramite `eggs config --json` (o fallback `--show`).
func ProbeEggsConfig(sys SystemStatus) EggsConfig {
	cfg := EggsConfig{
		ConfigPath:       "/etc/penguins-eggs.d/custom.yaml",
		ExcludePath:      "/etc/penguins-eggs.d/custom.exclude.list",
		WorkDir:          "/home/eggs",
		User:             "live",
		Password:         "evolution",
		CompressionAlgo:  "zstd",
		CompressionLevel: 3,
		Installer:        "krill",
		RamMode:          true,
		AutoISOPrefix:    sys.AutoISOPrefix,
	}
	if sys.HasCalamares {
		cfg.Installer = "calamares"
	}
	if !sys.EggsFound {
		return cfg
	}

	if out, err := exec.Command(sys.EggsPath, "config", "--json").Output(); err == nil {
		var parsed EggsConfig
		if json.Unmarshal(out, &parsed) == nil {
			if parsed.WorkDir == "" {
				parsed.WorkDir = "/home/eggs"
			}
			if parsed.User == "" {
				parsed.User = "live"
			}
			if parsed.Password == "" {
				parsed.Password = "evolution"
			}
			if parsed.CompressionAlgo == "" {
				parsed.CompressionAlgo = "zstd"
			}
			if parsed.CompressionLevel <= 0 {
				parsed.CompressionLevel = 3
			}
			if parsed.Installer == "" {
				parsed.Installer = "krill"
			}
			if parsed.AutoISOPrefix == "" {
				parsed.AutoISOPrefix = sys.AutoISOPrefix
			}
			return parsed
		}
	}

	// Fallback testuale se la versione di `eggs` nel PATH supporta solo `--show`
	if out, err := exec.Command(sys.EggsPath, "config", "--show").Output(); err == nil {
		parseConfigShowFallback(string(out), &cfg)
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
		case "workdir":
			if val != "" {
				cfg.WorkDir = val
			}
		case "targetdir":
			cfg.TargetDir = val
		case "live user":
			if val != "" {
				cfg.User = val
			}
		case "live password":
			if val != "" {
				cfg.Password = val
			}
		case "compression":
			fields := strings.Fields(val)
			if len(fields) > 0 {
				cfg.CompressionAlgo = fields[0]
			}
		case "iso prefix":
			if !strings.HasPrefix(val, "(auto") {
				cfg.ISOPrefix = val
			}
		case "ram mode":
			if b, err := strconv.ParseBool(val); err == nil {
				cfg.RamMode = b
			}
		case "installer":
			if val != "" {
				cfg.Installer = val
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
			abs, aErr := filepath.Abs(p)
			if aErr == nil {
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

func readOSReleasePretty(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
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
	return name
}

func detectLocalFirmware() string {
	if st, err := os.Stat("/sys/firmware/efi"); err == nil && st.IsDir() {
		return "UEFI"
	}
	return "BIOS Legacy"
}

func detectLocalLiveMount() bool {
	for _, marker := range []string{"/run/live/medium", "/lib/live/mount/medium", "/cdrom", "/run/archiso/bootmnt", "/run/miso/bootmnt"} {
		if st, err := os.Stat(marker); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

func (m Model) Init() tea.Cmd {
	return textinput.Blink
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.termWidth = msg.Width
		m.termHeight = msg.Height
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
				Text:     fmt.Sprintf("Autenticazione sudo annullata o fallita: %v", msg.err),
				IsStderr: true,
			}, m.logViewportHeight())
			return m, nil
		}
		return m, m.startStreamingProcess(msg.cmd)

	case interactiveExecDoneMsg:
		m.runner.stage = runnerFinished
		m.runner.duration = msg.duration
		m.runner.exitCode = extractExitCode(msg.err)
		m.runner.runErr = msg.err
		if msg.err == nil {
			m.runner.appendLog(LogEntry{Text: "==> Sessione interattiva completata con successo (exit 0)."}, m.logViewportHeight())
			m.applyPostRunHook(msg.cmd.Spec.OnSuccess)
		} else {
			m.runner.appendLog(LogEntry{
				Text:     fmt.Sprintf("Sessione interattiva terminata con errore (exit %d): %v", m.runner.exitCode, msg.err),
				IsStderr: true,
			}, m.logViewportHeight())
		}
		return m, nil

	case runnerLogMsg:
		m.runner.appendLog(msg.entry, m.logViewportHeight())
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
		if msg.exitCode == 0 && msg.err == nil {
			m.applyPostRunHook(m.runner.active.Spec.OnSuccess)
		}
		return m, nil

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			if m.runner.stage == runnerRunning {
				m.runner.interruptProcess()
			}
			m.quitting = true
			return m, tea.Quit
		}

		// Finestra modale di conferma esecuzione comando
		if m.runner.stage == runnerConfirming {
			return m.updateConfirmModal(msg)
		}

		// Mentre un comando è in streaming, la vista Log gestisce scroll e SIGINT
		if m.runner.stage == runnerRunning && m.activeView == ViewLogs {
			return m.updateLogsView(msg)
		}

		// Scorciatoie globali di navigazione viste
		switch msg.String() {
		case "f1":
			return m.switchView(ViewProduce)
		case "f2":
			return m.switchView(ViewInstall)
		case "f3":
			return m.switchView(ViewChef)
		case "f4":
			return m.switchView(ViewConfig)
		case "f5", "ctrl+l":
			return m.switchView(ViewLogs)
		case "ctrl+r":
			m.reloadAllExternalState()
			m.bannerInfo = "Stato di sistema, configurazione e ricette ricaricati."
			return m, nil
		case "tab":
			next := ViewID((int(m.activeView) + 1) % int(viewCount))
			return m.switchView(next)
		case "shift+tab":
			prev := ViewID((int(m.activeView) - 1 + int(viewCount)) % int(viewCount))
			return m.switchView(prev)
		}

		// Tasti rapidi numerici e 'q' attivi solo quando nessun campo textinput sta ricevendo testo
		if !m.isEditingTextInput() {
			switch msg.String() {
			case "1":
				return m.switchView(ViewProduce)
			case "2":
				return m.switchView(ViewInstall)
			case "3":
				return m.switchView(ViewChef)
			case "4":
				return m.switchView(ViewConfig)
			case "5":
				return m.switchView(ViewLogs)
			case "q":
				if m.runner.stage != runnerRunning {
					m.quitting = true
					return m, tea.Quit
				}
			}
		}

		m.bannerErr = ""
		m.bannerInfo = ""

		switch m.activeView {
		case ViewProduce:
			return m.updateProduceView(msg)
		case ViewInstall:
			return m.updateInstallView(msg)
		case ViewChef:
			return m.updateChefView(msg)
		case ViewConfig:
			return m.updateConfigView(msg)
		case ViewLogs:
			return m.updateLogsView(msg)
		}
	}

	return m, nil
}

func (m Model) switchView(target ViewID) (tea.Model, tea.Cmd) {
	m.activeView = target
	m.bannerErr = ""
	m.bannerInfo = ""
	cmd := m.syncFocusForActiveView()
	return m, cmd
}

func (m *Model) syncFocusForActiveView() tea.Cmd {
	m.produce.blurAll()
	m.chef.blurAll()
	m.config.blurAll()

	switch m.activeView {
	case ViewProduce:
		return m.produce.syncFocus()
	case ViewChef:
		return m.chef.syncFocus()
	case ViewConfig:
		return m.config.syncFocus()
	}
	return nil
}

func (m Model) isEditingTextInput() bool {
	switch m.activeView {
	case ViewProduce:
		return m.produce.isTextFocused()
	case ViewChef:
		return m.chef.isTextFocused()
	case ViewConfig:
		return m.config.isTextFocused()
	}
	return false
}

func (m *Model) applyPostRunHook(h postRunHook) {
	switch h {
	case hookReloadConfig:
		m.cfg = ProbeEggsConfig(m.sys)
		m.config = newConfigViewState(m.sys, m.cfg)
		m.produce.applyConfigDefaults(m.cfg)
		m.install.anonymous = m.cfg.Anonymous
	case hookReloadChef:
		m.sys = ProbeSystemStatus(m.opts.EggsBin, m.opts.ChefBin)
		m.chef.reload(m.sys)
	case hookReloadAll:
		m.reloadAllExternalState()
	}
}

func (m *Model) reloadAllExternalState() {
	m.sys = ProbeSystemStatus(m.opts.EggsBin, m.opts.ChefBin)
	m.cfg = ProbeEggsConfig(m.sys)
	m.config = newConfigViewState(m.sys, m.cfg)
	m.produce.applyConfigDefaults(m.cfg)
	m.install = newInstallViewState(m.sys, m.cfg)
	m.chef.reload(m.sys)
}

func (m Model) View() string {
	if m.quitting {
		return ""
	}

	width := m.termWidth - 2
	if width < 76 {
		width = 76
	}

	header := m.renderStatusBar(width)
	nav := m.renderNavBar(width)

	var body string
	if m.runner.stage == runnerConfirming {
		body = m.renderConfirmModal(width)
	} else {
		switch m.activeView {
		case ViewProduce:
			body = m.renderProduceView(width)
		case ViewInstall:
			body = m.renderInstallView(width)
		case ViewChef:
			body = m.renderChefView(width)
		case ViewConfig:
			body = m.renderConfigView(width)
		case ViewLogs:
			body = m.renderLogsView(width)
		}
	}

	var alerts []string
	if m.bannerErr != "" {
		alerts = append(alerts, styleErr.Render("  ✗ "+m.bannerErr))
	}
	if m.bannerInfo != "" {
		alerts = append(alerts, styleGreen.Render("  ✓ "+m.bannerInfo))
	}

	footer := styleDim.Render("  Tab/F1..F5 (o 1..5): cambia vista · Ctrl+R: ricarica stato · q / Ctrl+C: esci")

	sections := []string{header, nav, body}
	sections = append(sections, alerts...)
	sections = append(sections, footer)
	return lipgloss.JoinVertical(lipgloss.Left, sections...)
}

func (m Model) renderStatusBar(width int) string {
	modeBadge := styleBadgeHost.Render("HOST")
	if m.sys.IsLive {
		lbl := "LIVE"
		if m.sys.LiveMode != "" {
			lbl = "LIVE:" + strings.ToUpper(m.sys.LiveMode)
		}
		modeBadge = styleBadgeLive.Render(lbl)
	}

	eggsBadge := styleGreen.Render("eggs:✓")
	if !m.sys.EggsFound {
		eggsBadge = styleErr.Render("eggs:✗")
	}
	chefBadge := styleGreen.Render("chef:✓")
	if !m.sys.ChefFound {
		chefBadge = styleWarn.Render("chef:assente")
	}
	privBadge := styleCyan.Render("root")
	if m.sys.EUID != 0 {
		privBadge = styleDim.Render("priv:" + orFallback(m.sys.Elevator, "user"))
	}

	line1 := fmt.Sprintf("%s %s   %s   %s · %s · %s",
		styleTitle.Render("PENGUINS-WIZARD"),
		styleDim.Render(m.opts.AppVersion),
		modeBadge,
		eggsBadge,
		chefBadge,
		privBadge,
	)

	kernelPart := ""
	if m.sys.KernelVersion != "" {
		kernelPart = " · kernel " + m.sys.KernelVersion
	}
	fwPart := ""
	if m.sys.Firmware != "" {
		fwPart = " · " + m.sys.Firmware
	}
	drvPart := ""
	if m.sys.PkgManager != "" {
		drvPart = " · " + m.sys.PkgManager
		if m.sys.InitramfsDriver != "" {
			drvPart += "/" + m.sys.InitramfsDriver
		}
	}

	line2 := styleDim.Render(fmt.Sprintf("%s (%s)%s%s%s",
		m.sys.Distro, m.sys.Arch, fwPart, kernelPart, drvPart))

	return styleHeaderBox.Width(width).Render(line1 + "\n" + line2)
}

func (m Model) renderNavBar(width int) string {
	tabs := []struct {
		id    ViewID
		label string
	}{
		{ViewProduce, "1:Produce ISO"},
		{ViewInstall, "2:Installa"},
		{ViewChef, "3:Chef"},
		{ViewConfig, "4:Config & Sistema"},
		{ViewLogs, "5:Log"},
	}

	var rendered []string
	for _, t := range tabs {
		lbl := t.label
		if t.id == ViewLogs && m.runner.stage == runnerRunning {
			lbl += " ●"
		}
		if m.activeView == t.id {
			rendered = append(rendered, styleTabActive.Render(lbl))
		} else {
			rendered = append(rendered, styleTabIdle.Render(lbl))
		}
	}
	return " " + strings.Join(rendered, " ")
}

func renderToggle(on bool, trueLabel, falseLabel string) string {
	if on {
		return styleGreen.Bold(true).Render("[x] " + trueLabel)
	}
	return styleDim.Render("[ ] " + falseLabel)
}

func renderCommandPreviewBox(width int, cmdLine string) string {
	boxW := maxInt(44, width-6)
	content := styleDim.Render("CLI: ") + styleCyan.Render(cmdLine)
	return styleCmdBox.Width(boxW).Render(content)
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

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
