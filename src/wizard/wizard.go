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

// ViewID identifica le schermate principali della TUI `wizard`.
type ViewID int

const (
	ViewProduce ViewID = iota
	ViewInstall
	ViewChef
	ViewConfig
	ViewLogs
	viewCount
)

// Options configura l'avvio dell'eseguibile autonomo `wizard`.
type Options struct {
	AppVersion     string
	EggsBin        string
	ChefBin        string
	DryRun         bool
	InitialView    ViewID
	AutoSelectLive bool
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

// EggsConfig rappresenta la configurazione letta tramite `eggs config --json` (o fallback `--show`).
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

// Palette colori identica a `src/krill/tui.go` (pure-Go, compatibile console Linux/SSH/terminali moderni).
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

// Model è il modello principale Bubble Tea di `wizard`, modellato su `krillModel` (`src/krill/tui.go`).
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

	initial := opts.InitialView
	if opts.AutoSelectLive && sys.IsLive {
		initial = ViewInstall
	}

	m := Model{
		opts:       opts,
		sys:        sys,
		cfg:        cfg,
		activeView: initial,
		termWidth:  90,
		termHeight: 26,
		runner:     newRunnerState(),
	}
	m.runner.syncViewportSize(m.innerWidth()-2, m.logViewportHeight())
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
		m.runner.syncViewportSize(m.innerWidth()-2, m.logViewportHeight())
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
			})
			return m, nil
		}
		return m, m.startStreamingProcess(msg.cmd)

	case interactiveExecDoneMsg:
		m.runner.stage = runnerFinished
		m.runner.duration = msg.duration
		m.runner.exitCode = extractExitCode(msg.err)
		m.runner.runErr = msg.err
		if msg.err == nil {
			m.runner.appendLog(LogEntry{Text: "==> Sessione interattiva completata con successo (exit 0)."})
			m.applyPostRunHook(msg.cmd.Spec.OnSuccess)
		} else {
			m.runner.appendLog(LogEntry{
				Text:     fmt.Sprintf("Sessione interattiva terminata con errore (exit %d): %v", m.runner.exitCode, msg.err),
				IsStderr: true,
			})
		}
		return m, nil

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
		if msg.exitCode == 0 && msg.err == nil {
			m.applyPostRunHook(m.runner.active.Spec.OnSuccess)
		}
		return m, nil

	case tea.KeyMsg:
		key := msg.String()
		if key == "ctrl+c" {
			if m.runner.stage == runnerRunning {
				m.runner.interruptProcess()
			}
			m.quitting = true
			return m, tea.Quit
		}

		// Schermata di conferma esecuzione comando
		if m.runner.stage == runnerConfirming {
			return m.updateConfirmModal(msg)
		}

		// Mentre un comando è in streaming, la vista Output gestisce scroll e SIGINT (Ctrl+X)
		if m.runner.stage == runnerRunning && m.activeView == ViewLogs {
			if key == "tab" {
				next := ViewID(wrapIdx(int(m.activeView)+1, int(viewCount)))
				return m.switchView(next)
			}
			if key == "shift+tab" {
				prev := ViewID(wrapIdx(int(m.activeView)-1, int(viewCount)))
				return m.switchView(prev)
			}
			return m.updateLogsView(msg)
		}

		// Navigazione globale tra le schermate (coerente con Krill / eggs config)
		switch key {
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
			next := ViewID(wrapIdx(int(m.activeView)+1, int(viewCount)))
			return m.switchView(next)
		case "shift+tab":
			prev := ViewID(wrapIdx(int(m.activeView)-1, int(viewCount)))
			return m.switchView(prev)
		case "esc":
			if m.activeView == ViewLogs {
				return m.updateLogsView(msg)
			}
			if m.runner.stage != runnerRunning {
				m.quitting = true
				return m, tea.Quit
			}
			return m, nil
		}

		// Scorciatoie numeriche e 'q' attive quando nessun textinput sta ricevendo testo
		if !m.isEditingTextInput() {
			switch key {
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
				return m, nil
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
	m.syncFocusForActiveView()
}

func (m *Model) reloadAllExternalState() {
	m.sys = ProbeSystemStatus(m.opts.EggsBin, m.opts.ChefBin)
	m.cfg = ProbeEggsConfig(m.sys)
	m.config = newConfigViewState(m.sys, m.cfg)
	m.produce.applyConfigDefaults(m.cfg)
	m.install = newInstallViewState(m.sys, m.cfg)
	m.chef.reload(m.sys)
	m.syncFocusForActiveView()
}

// --- RENDERING LIPGLOSS (STILE CLASSICO KRILL CON CORNICE ARROTONDATA) ---

func (m Model) windowWidth() int {
	w := m.termWidth - 4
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

	topBar := m.renderHeaderAndTabs()

	var body string
	if m.runner.stage == runnerConfirming {
		body = m.renderConfirmScreen()
	} else {
		switch m.activeView {
		case ViewProduce:
			body = m.renderProduceView()
		case ViewInstall:
			body = m.renderInstallView()
		case ViewChef:
			body = m.renderChefView()
		case ViewConfig:
			body = m.renderConfigView()
		case ViewLogs:
			body = m.renderLogsView()
		}
	}

	inside := lipgloss.JoinVertical(lipgloss.Left, topBar, "", body)
	if m.bannerErr != "" {
		inside = lipgloss.JoinVertical(lipgloss.Left, inside, "", wizRedText.Render("Error: "+m.bannerErr))
	} else if m.bannerInfo != "" {
		inside = lipgloss.JoinVertical(lipgloss.Left, inside, "", wizGreen.Render(m.bannerInfo))
	}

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
	return "\n" + finalView + "\n\n" + wizDim.Render(footer) + "\n"
}

func (m Model) renderHeaderAndTabs() string {
	okIcon, failIcon := "✓", "✗"
	ruleChar := "─"
	if isBasicTTY() {
		okIcon, failIcon = "*", "X"
		ruleChar = "-"
	}

	var envLabel string
	if m.sys.IsLive {
		mode := strings.TrimSpace(m.sys.LiveMode)
		if mode != "" {
			envLabel = wizGreen.Bold(true).Render("LIVE (" + mode + ")")
		} else {
			envLabel = wizGreen.Bold(true).Render("LIVE")
		}
	} else {
		envLabel = wizCyan.Render("Installed")
	}

	eggsInfo := wizGreen.Render("eggs:" + okIcon)
	if !m.sys.EggsFound {
		eggsInfo = wizRedText.Render("eggs:" + failIcon)
	}
	chefInfo := wizGreen.Render("chef:" + okIcon)
	if !m.sys.ChefFound {
		chefInfo = wizDim.Render("chef:n/a")
	}
	privInfo := wizCyan.Render("root")
	if m.sys.EUID != 0 {
		privInfo = wizDim.Render("priv:" + orFallback(m.sys.Elevator, "user"))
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

	sysHeader := fmt.Sprintf("%s (%s)%s%s · %s · %s · %s · %s",
		wizCyan.Render(m.sys.Distro),
		wizCyan.Render(m.sys.Arch),
		wizDim.Render(fwPart),
		wizDim.Render(drvPart),
		envLabel,
		eggsInfo,
		chefInfo,
		privInfo,
	)

	installLabel := "Install"
	if m.sys.IsLive {
		installLabel = "Install [LIVE]"
	}
	logsLabel := "Output"
	if m.runner.stage == runnerRunning {
		logsLabel = "Output *"
	}

	tabs := []struct {
		id    ViewID
		label string
	}{
		{ViewProduce, "Produce"},
		{ViewInstall, installLabel},
		{ViewChef, "Chef"},
		{ViewConfig, "Config"},
		{ViewLogs, logsLabel},
	}

	var rendered []string
	for _, t := range tabs {
		switch {
		case m.activeView == t.id:
			rendered = append(rendered, wizCyan.Bold(true).Render(t.label))
		case t.id == ViewInstall && m.sys.IsLive:
			rendered = append(rendered, wizGreen.Bold(true).Render(t.label))
		case t.id == ViewLogs && m.runner.stage == runnerRunning:
			rendered = append(rendered, wizOrangeWarn.Render(t.label))
		default:
			rendered = append(rendered, wizDim.Render(t.label))
		}
	}

	tabsLine := strings.Join(rendered, "   ")
	rule := wizDim.Render(strings.Repeat(ruleChar, m.innerWidth()))
	return lipgloss.JoinVertical(lipgloss.Left, sysHeader, tabsLine, rule)
}

func (m Model) renderFooterBar() string {
	switch {
	case m.runner.stage == runnerConfirming:
		return "←/→ select option | Enter: confirm | y: execute now | Esc/n: cancel | Ctrl+C: quit"
	case m.activeView == ViewLogs && m.runner.stage == runnerRunning:
		return "↑/↓/PgUp/PgDn: scroll output | Ctrl+X: interrupt process | Tab: switch screen | Ctrl+C: quit"
	case m.activeView == ViewLogs:
		return "↑/↓/PgUp/PgDn: scroll output | Enter/Esc: back | Tab: switch screen | q/Ctrl+C: quit"
	default:
		return "Tab: switch screen | ↑/↓: select field | ←/→/Space: change value | Enter: next/run | Ctrl+R: reload | Esc/q: quit"
	}
}

// --- COMPONENTI TUI IN STILE KRILL ---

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
	return fmt.Sprintf("  %s %s", wizDim.Render("CLI:"), wizCyan.Render("$ "+cmdLine))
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

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
