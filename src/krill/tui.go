package krill

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"penguins-eggs/src/detect"
	"penguins-eggs/src/sys"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-isatty"
)

const (
	DefaultKrillUser = "artisan"
	DefaultKrillPass = "evolution"
)

// KrillOptions configura l'esecuzione del motore installer Krill (sia TUI interattiva sia --unattended).
type KrillOptions struct {
	Unattended  bool
	NoCountdown bool
	NoPoweroff  bool
	Anonymous   bool
	DryRun      bool

	Device     string
	FsType     string
	Swap       string
	Hostname   string
	Login      string
	Fullname   string
	UserPass   string
	RootPass   string
	Autologin  bool
	SquashPath string
	AppVersion string
	RootDir    string
}

var (
	krillLanguages = []string{
		"en_US.UTF-8", "it_IT.UTF-8", "de_DE.UTF-8", "fr_FR.UTF-8", "es_ES.UTF-8",
		"pt_PT.UTF-8", "pt_BR.UTF-8", "nl_NL.UTF-8", "pl_PL.UTF-8", "ru_RU.UTF-8",
		"sv_SE.UTF-8", "nb_NO.UTF-8", "fi_FI.UTF-8", "da_DK.UTF-8", "cs_CZ.UTF-8",
		"sk_SK.UTF-8", "hu_HU.UTF-8", "ro_RO.UTF-8", "tr_TR.UTF-8", "el_GR.UTF-8",
		"uk_UA.UTF-8", "ja_JP.UTF-8", "zh_CN.UTF-8",
	}

	krillKbdLayouts = []string{
		"us", "it", "de", "fr", "es", "gb", "pt", "br", "latam", "ru",
		"pl", "nl", "be", "ch", "at", "se", "no", "fi", "dk", "cz",
		"sk", "hu", "ro", "tr", "gr", "ua", "jp",
	}

	krillTimezones = []struct {
		Region string
		Zones  []string
	}{
		{"Europe", []string{"Rome", "London", "Berlin", "Paris", "Madrid", "Lisbon", "Brussels", "Amsterdam", "Zurich", "Vienna", "Warsaw", "Prague", "Stockholm", "Athens", "Bucharest", "Kyiv"}},
		{"America", []string{"New_York", "Chicago", "Denver", "Los_Angeles", "Toronto", "Sao_Paulo", "Buenos_Aires", "Mexico_City", "Bogota", "Santiago"}},
		{"Asia", []string{"Tokyo", "Shanghai", "Singapore", "Seoul", "Kolkata", "Dubai", "Bangkok", "Jakarta"}},
		{"UTC", []string{"UTC"}},
	}

	krillSwapChoices = []string{"none", "small", "suspend", "file"}
)

// BuildUnattendedPlan costruisce e valida un piano di installazione non interattivo
// sul disco target (o sul primo disco installabile rilevato).
func BuildUnattendedPlan(opts KrillOptions) (*InstallPlan, SystemDefaults, error) {
	rootDir := opts.RootDir
	if rootDir == "" {
		rootDir = "/"
	}

	squashPath := strings.TrimSpace(opts.SquashPath)
	if squashPath == "" {
		found, err := FindSquashfsPathAt(rootDir)
		if err != nil {
			return nil, SystemDefaults{}, err
		}
		squashPath = found
	}

	meta := ReadLiveMetadata(rootDir, squashPath)
	defaults := DetectSystemDefaults(meta.LiveUser)

	targetDevice := strings.TrimSpace(opts.Device)
	disks, _, storageErr := DetectStorage()
	if targetDevice == "" {
		if storageErr != nil {
			return nil, defaults, fmt.Errorf("rilevamento dischi fallito: %w", storageErr)
		}
		if len(disks) == 0 {
			return nil, defaults, fmt.Errorf("nessun disco fisico disponibile per l'installazione")
		}
		targetDevice = disks[0].Path
	} else if len(disks) > 0 {
		found := false
		for _, d := range disks {
			if d.Path == targetDevice {
				found = true
				break
			}
		}
		if !found && !opts.DryRun {
			return nil, defaults, fmt.Errorf("il dispositivo %s non è tra i dischi installabili rilevati", targetDevice)
		}
	}

	fsType := strings.TrimSpace(opts.FsType)
	if fsType == "" {
		fsType = "ext4"
	}
	if !IsUEFI() && fsType != "ext4" {
		return nil, defaults, fmt.Errorf("su sistemi BIOS Legacy è supportato solo il filesystem ext4 (richiesto: %s)", fsType)
	}

	swapChoice := strings.TrimSpace(opts.Swap)
	if swapChoice == "" {
		swapChoice = "none"
	}

	login := strings.TrimSpace(opts.Login)
	if login == "" {
		login = DefaultKrillUser
	}
	fullname := strings.TrimSpace(opts.Fullname)
	if fullname == "" {
		fullname = login
	}
	userPass := opts.UserPass
	if userPass == "" {
		userPass = DefaultKrillPass
	}
	rootPass := opts.RootPass
	if rootPass == "" {
		rootPass = userPass
	}
	hostname := strings.TrimSpace(opts.Hostname)
	if hostname == "" {
		hostname = defaults.Hostname
	}

	var pkgMgrName, initDrvName string
	if prof, err := detect.DetectProfile(rootDir, detect.DefaultPackageManagers(), detect.DefaultInitramfsDrivers()); err == nil {
		pkgMgrName = prof.PkgManager.Name()
		initDrvName = prof.Initramfs.Name()
	}
	if (meta.InitramfsDriver == "dracut" || detect.IsDracutSystem(rootDir)) && !detect.PrefersInitramfsTools(rootDir) {
		initDrvName = "dracut"
	}

	plan := &InstallPlan{
		Mode:                "erase",
		Device:              targetDevice,
		TableType:           DefaultTableType(),
		FsType:              fsType,
		Swap:                swapChoice,
		UnpackSource:        squashPath,
		LiveMeta:            meta,
		Fullname:            fullname,
		Login:               login,
		UserPass:            userPass,
		RootPass:            rootPass,
		Hostname:            hostname,
		Autologin:           opts.Autologin,
		Groups:              defaults.UserGroups,
		Language:            defaults.Language,
		Region:              defaults.Region,
		Zone:                defaults.Zone,
		KbdModel:            defaults.KbdModel,
		KbdLayout:           defaults.KbdLayout,
		NetType:             "dhcp",
		NetIface:            defaults.NetIface,
		DistroID:            defaults.DistroID,
		PkgManagerName:      pkgMgrName,
		InitramfsDriverName: initDrvName,
		TargetRoot:          DefaultKrillTarget,
		LogPath:             DefaultKrillLog,
		AppVersion:          opts.AppVersion,
		Anonymous:           opts.Anonymous,
	}

	if err := ValidatePlan(plan); err != nil {
		return nil, defaults, err
	}
	return plan, defaults, nil
}

// RunKrillUnattended esegue l'installazione automatica non interattiva su disco.
func RunKrillUnattended(opts KrillOptions) error {
	plan, defaults, err := BuildUnattendedPlan(opts)
	if err != nil {
		return err
	}

	fmt.Println("=== Krill Unattended Installer (penguins-eggs) ===")
	fmt.Printf("Sistema:      %s (%s)\n", defaults.ProductName, runtime.GOARCH)
	fmt.Printf("Firmware:     %s (tabella: %s)\n", firmwareLabel(), plan.TableType)
	fmt.Printf("Sorgente:     %s (live mode: %s)\n", plan.UnpackSource, plan.LiveMeta.Mode)
	fmt.Printf("Destinazione: %s (TUTTI I DATI VERRANNO CANCELLATI)\n", plan.Device)
	fmt.Printf("Filesystem:   %s (swap: %s)\n", plan.FsType, plan.Swap)
	if plan.LiveMeta.Mode == sys.ModeStandard {
		fmt.Printf("Utente:       %s (hostname: %s)\n", plan.Login, plan.Hostname)
	} else {
		fmt.Printf("Utenti:       preservati da clone (hostname: %s)\n", plan.Hostname)
	}
	fmt.Println("==================================================")

	if opts.DryRun {
		fmt.Println("[dry-run] Piano Krill validato con successo. Nessuna modifica ai dischi.")
		return nil
	}

	if !opts.NoCountdown {
		fmt.Println("Avvio installazione tra 3 secondi (Ctrl+C per annullare)...")
		for i := 3; i > 0; i-- {
			time.Sleep(time.Second)
		}
	}

	if err := RunInstall(plan, printConsoleProgress); err != nil {
		return err
	}

	if opts.NoPoweroff {
		fmt.Println("==> [Krill] Installazione automatica completata con successo.")
		return nil
	}

	fmt.Println("==> [Krill] Installazione completata. Spegnimento del sistema...")
	if poweroffBin, pErr := lookupSystemBin("poweroff"); pErr == nil {
		return exec.Command(poweroffBin).Run()
	}
	return nil
}

// --- TUI INTERATTIVA BUBBLE TEA / LIPGLOSS / BUBBLES ---

func isBasicTTY() bool {
	term := os.Getenv("TERM")
	return term == "linux" || term == "dumb" || term == ""
}

type krillPage int

const (
	stateWelcome krillPage = iota
	stateLocation
	stateKeyboard
	stateNetwork
	stateDisk
	stateUsers
	stateSummary
	stateInstall
)

const (
	userFieldFullname = iota
	userFieldLogin
	userFieldUserPass
	userFieldRootPass
	userFieldHostname
	userFieldAutologin
	userFieldCount
)

var (
	krillTitleStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#C59B27")).Bold(true).MarginBottom(1)
	krillCyan       = lipgloss.NewStyle().Foreground(lipgloss.Color("#00FFFF"))
	krillGreen      = lipgloss.NewStyle().Foreground(lipgloss.Color("#00FF00"))
	krillOrangeWarn = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFA550")).Bold(true)
	krillRedBanner  = lipgloss.NewStyle().Background(lipgloss.Color("#FF0000")).Foreground(lipgloss.Color("#FFFFFF")).Bold(true)
	krillRedText    = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF5555")).Bold(true)
	krillDim        = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))

	krillMinWindowWidth = 76
)

type krillInstallProgressMsg ProgressEvent
type krillInstallDoneMsg struct{ err error }

type krillModel struct {
	opts       KrillOptions
	defaults   SystemDefaults
	meta       LiveMetadata
	squashPath string
	pkgMgr     string
	initDrv    string

	state      krillPage
	termWidth  int
	termHeight int
	errMsg     string
	cancelled  bool

	// Welcome
	langList []string
	langIdx  int

	// Location
	locFocus  int // 0=Region, 1=Zone
	regionIdx int
	zoneIdx   int

	// Keyboard
	kbdList []string
	kbdIdx  int

	// Network
	netStatic bool
	netFocus  int               // 0=type, 1..5=iface,addr,mask,gw,dns
	netInputs []textinput.Model // 0=iface, 1=addr, 2=mask, 3=gw, 4=dns

	// Disk
	diskFocus      int
	storageModes   []string
	storageModeIdx int
	disks          []DiskInfo
	diskIdx        int
	allParts       []PartitionInfo
	rootParts      []PartitionInfo
	rootPartIdx    int
	efiParts       []PartitionInfo
	efiPartIdx     int
	homeChoices    []string
	homeIdx        int
	fsList         []string
	fsIdx          int
	swapIdx        int

	// Users
	userFocus  int
	userInputs []textinput.Model // 0=fullname, 1=login, 2=userPass, 3=rootPass, 4=hostname
	autologin  bool

	// Summary
	confirmChoice int // 0=No, 1=Yes

	// Install
	installCh      chan tea.Msg
	installMsg     string
	installStep    int
	installTotal   int
	percent        float64
	installDone    bool
	installErr     error
	spinner        spinner.Model
	progress       progress.Model
	restartEnabled bool
	restartChecked bool
	restartNow     bool
}

// RunKrillTUI avvia l'interfaccia testuale interattiva di Krill basata su Bubble Tea e Lipgloss.
func RunKrillTUI(opts KrillOptions) error {
	if opts.Unattended {
		return RunKrillUnattended(opts)
	}

	m, err := newKrillModel(opts)
	if err != nil {
		return err
	}

	if opts.DryRun {
		plan, pErr := m.buildPlan()
		if pErr != nil {
			return pErr
		}
		fmt.Printf("[dry-run] TUI Krill pronta: target=%s fs=%s live_mode=%s squashfs=%s\n",
			plan.Device, plan.FsType, plan.LiveMeta.Mode, plan.UnpackSource)
		return nil
	}

	if !isatty.IsTerminal(os.Stdin.Fd()) && !isatty.IsCygwinTerminal(os.Stdin.Fd()) {
		return fmt.Errorf("krill TUI richiede un terminale interattivo (oppure usa --unattended)")
	}

	p := tea.NewProgram(m, tea.WithAltScreen())
	finalModel, err := p.Run()
	if err != nil {
		return fmt.Errorf("errore fatale TUI Krill: %w", err)
	}

	fm, ok := finalModel.(krillModel)
	if !ok || fm.cancelled {
		fmt.Println("Uscita da Krill senza modificare i dischi.")
		return nil
	}
	if fm.installErr != nil {
		return fm.installErr
	}
	if fm.installDone && fm.restartNow {
		if rebootBin, rErr := lookupSystemBin("reboot"); rErr == nil {
			return exec.Command(rebootBin).Run()
		}
	}
	return nil
}

func newKrillModel(opts KrillOptions) (krillModel, error) {
	rootDir := opts.RootDir
	if rootDir == "" {
		rootDir = "/"
	}

	squashPath := strings.TrimSpace(opts.SquashPath)
	if squashPath == "" {
		found, err := FindSquashfsPathAt(rootDir)
		if err != nil {
			return krillModel{}, err
		}
		squashPath = found
	}

	meta := ReadLiveMetadata(rootDir, squashPath)
	defaults := DetectSystemDefaults(meta.LiveUser)

	disks, allParts, _ := DetectStorage()
	rootParts := CandidateRootPartitions(allParts)
	efiParts := CandidateEFIPartitions(allParts)

	if len(disks) == 0 && len(rootParts) == 0 {
		return krillModel{}, fmt.Errorf("nessun disco o partizione disponibile per l'installazione")
	}

	var storageModes []string
	if len(disks) > 0 {
		storageModes = append(storageModes, "Erase disk")
	}
	if len(rootParts) > 0 && (!IsUEFI() || runtime.GOARCH == "riscv64" || len(efiParts) > 0) {
		storageModes = append(storageModes, "Replace partition (pre-partitioned)")
	}
	if len(storageModes) == 0 {
		return krillModel{}, fmt.Errorf("nessuna modalità di partizionamento valida disponibile (verifica dischi o partizione ESP)")
	}

	langList := ensureInSlice(krillLanguages, defaults.Language)
	kbdList := ensureInSlice(krillKbdLayouts, defaults.KbdLayout)

	regIdx, znIdx := 0, 0
	foundTZ := false
	for rI, rg := range krillTimezones {
		if rg.Region == defaults.Region {
			regIdx = rI
			for zI, zn := range rg.Zones {
				if zn == defaults.Zone {
					znIdx = zI
					foundTZ = true
					break
				}
			}
			if !foundTZ && defaults.Zone != "" {
				krillTimezones[rI].Zones = append([]string{defaults.Zone}, krillTimezones[rI].Zones...)
				znIdx = 0
			}
			foundTZ = true
			break
		}
	}
	if !foundTZ && defaults.Region != "" && defaults.Zone != "" {
		krillTimezones = append(krillTimezones, struct {
			Region string
			Zones  []string
		}{defaults.Region, []string{defaults.Zone}})
		regIdx = len(krillTimezones) - 1
		znIdx = 0
	}

	fsList := AvailableFilesystems()
	if opts.FsType != "" && IsUEFI() {
		fsList = ensureInSlice(fsList, opts.FsType)
	}
	fsIdx := indexOfStr(fsList, orStr(opts.FsType, "ext4"))

	diskIdx := 0
	if opts.Device != "" {
		for i, d := range disks {
			if d.Path == opts.Device {
				diskIdx = i
				break
			}
		}
	}

	var pkgMgrName, initDrvName string
	if prof, err := detect.DetectProfile(rootDir, detect.DefaultPackageManagers(), detect.DefaultInitramfsDrivers()); err == nil {
		pkgMgrName = prof.PkgManager.Name()
		initDrvName = prof.Initramfs.Name()
	}
	if (meta.InitramfsDriver == "dracut" || detect.IsDracutSystem(rootDir)) && !detect.PrefersInitramfsTools(rootDir) {
		initDrvName = "dracut"
	}

	login := orStr(opts.Login, DefaultKrillUser)
	fullname := orStr(opts.Fullname, login)
	userPass := orStr(opts.UserPass, DefaultKrillPass)
	hostname := orStr(opts.Hostname, defaults.Hostname)

	userInputs := make([]textinput.Model, 5)
	for i := range userInputs {
		userInputs[i] = textinput.New()
		userInputs[i].Prompt = ""
		userInputs[i].CharLimit = 64
		userInputs[i].Width = 32
	}
	userInputs[userFieldFullname].SetValue(fullname)
	userInputs[userFieldLogin].SetValue(login)
	userInputs[userFieldUserPass].EchoMode = textinput.EchoPassword
	userInputs[userFieldUserPass].EchoCharacter = '*'
	userInputs[userFieldUserPass].SetValue(userPass)
	userInputs[userFieldRootPass].EchoMode = textinput.EchoPassword
	userInputs[userFieldRootPass].EchoCharacter = '*'
	userInputs[userFieldRootPass].Placeholder = "empty = same as user"
	userInputs[userFieldRootPass].SetValue(opts.RootPass)
	userInputs[userFieldHostname].SetValue(hostname)

	netInputs := make([]textinput.Model, 5)
	for i := range netInputs {
		netInputs[i] = textinput.New()
		netInputs[i].Prompt = ""
		netInputs[i].CharLimit = 42
		netInputs[i].Width = 26
	}
	netInputs[0].SetValue(orStr(defaults.NetIface, "eth0"))
	netInputs[1].SetValue(defaults.NetAddress)
	netInputs[2].SetValue(orStr(defaults.NetNetmask, "255.255.255.0"))
	netInputs[3].SetValue(defaults.NetGateway)
	netInputs[4].SetValue(orStr(defaults.NetDNS, "1.1.1.1"))

	sp := spinner.New()
	if isBasicTTY() {
		sp.Spinner = spinner.Line
	} else {
		sp.Spinner = spinner.Dot
	}
	sp.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("205"))

	progOpts := []progress.Option{
		progress.WithSolidFill("#C59B27"),
		progress.WithWidth(56),
	}
	if isBasicTTY() {
		progOpts = append(progOpts, progress.WithFillCharacters('#', '-'))
	}
	prog := progress.New(progOpts...)

	m := krillModel{
		opts:           opts,
		defaults:       defaults,
		meta:           meta,
		squashPath:     squashPath,
		pkgMgr:         pkgMgrName,
		initDrv:        initDrvName,
		state:          stateWelcome,
		langList:       langList,
		langIdx:        indexOfStr(langList, defaults.Language),
		regionIdx:      regIdx,
		zoneIdx:        znIdx,
		kbdList:        kbdList,
		kbdIdx:         indexOfStr(kbdList, defaults.KbdLayout),
		netInputs:      netInputs,
		storageModes:   storageModes,
		storageModeIdx: 0,
		disks:          disks,
		diskIdx:        diskIdx,
		allParts:       allParts,
		rootParts:      rootParts,
		efiParts:       efiParts,
		fsList:         fsList,
		fsIdx:          fsIdx,
		swapIdx:        indexOfStr(krillSwapChoices, orStr(opts.Swap, "none")),
		userInputs:     userInputs,
		autologin:      true,
		installMsg:     "Preparing installation...",
		spinner:        sp,
		progress:       prog,
		restartEnabled: !opts.NoPoweroff,
		restartChecked: false,
	}
	m.refreshHomeChoices()
	return m, nil
}

func (m *krillModel) refreshHomeChoices() {
	choices := []string{"(none — inside root partition)"}
	if len(m.rootParts) > 0 && m.rootPartIdx < len(m.rootParts) {
		espPath := ""
		if len(m.efiParts) > 0 && m.efiPartIdx < len(m.efiParts) {
			espPath = m.efiParts[m.efiPartIdx].Path
		}
		for _, hp := range CandidateHomePartitions(m.allParts, m.rootParts[m.rootPartIdx].Path, espPath) {
			choices = append(choices, hp.Path)
		}
	}
	m.homeChoices = choices
	if m.homeIdx >= len(m.homeChoices) {
		m.homeIdx = 0
	}
}

func (m krillModel) isEraseMode() bool {
	return strings.HasPrefix(m.storageModes[m.storageModeIdx], "Erase")
}

func (m krillModel) Init() tea.Cmd {
	return textinput.Blink
}

func (m krillModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.termWidth = msg.Width
		m.termHeight = msg.Height
		pw := m.windowWidth() - 8
		if pw < 28 {
			pw = 28
		}
		if pw > 68 {
			pw = 68
		}
		m.progress.Width = pw
		return m, nil

	case spinner.TickMsg:
		if m.state == stateInstall && !m.installDone {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
		return m, nil

	case krillInstallProgressMsg:
		m.installStep = msg.Step
		m.installTotal = msg.Total
		m.installMsg = msg.Message
		if msg.Total > 0 {
			m.percent = float64(msg.Step) / float64(msg.Total)
			if m.percent > 1.0 {
				m.percent = 1.0
			}
		}
		return m, waitKrillInstall(m.installCh)

	case krillInstallDoneMsg:
		m.installDone = true
		m.installErr = msg.err
		if msg.err != nil {
			m.installMsg = msg.err.Error()
		} else {
			m.percent = 1.0
			m.installMsg = "Installation completed successfully!"
		}
		return m, nil

	case tea.KeyMsg:
		key := msg.String()
		if key == "ctrl+c" {
			if m.state == stateInstall && !m.installDone {
				// Evita interruzione accidentale a metà partizionamento/scrittura
				return m, nil
			}
			m.cancelled = !m.installDone
			return m, tea.Quit
		}

		m.errMsg = ""

		switch m.state {
		case stateWelcome:
			return m.updateWelcome(key)
		case stateLocation:
			return m.updateLocation(key)
		case stateKeyboard:
			return m.updateKeyboard(key)
		case stateNetwork:
			return m.updateNetwork(msg)
		case stateDisk:
			return m.updateDisk(key)
		case stateUsers:
			return m.updateUsers(msg)
		case stateSummary:
			return m.updateSummary(key)
		case stateInstall:
			return m.updateInstall(key)
		}
	}
	return m, nil
}

func (m krillModel) updateWelcome(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.cancelled = true
		return m, tea.Quit
	case "left", "h":
		m.langIdx = wrapIdx(m.langIdx-1, len(m.langList))
	case "right", "l":
		m.langIdx = wrapIdx(m.langIdx+1, len(m.langList))
	case "enter":
		m.state = stateLocation
		m.locFocus = 0
	}
	return m, nil
}

func (m krillModel) updateLocation(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.state = stateWelcome
	case "up", "shift+tab":
		m.locFocus = wrapIdx(m.locFocus-1, 2)
	case "down", "tab":
		m.locFocus = wrapIdx(m.locFocus+1, 2)
	case "left":
		if m.locFocus == 0 {
			m.regionIdx = wrapIdx(m.regionIdx-1, len(krillTimezones))
			m.zoneIdx = 0
		} else {
			m.zoneIdx = wrapIdx(m.zoneIdx-1, len(krillTimezones[m.regionIdx].Zones))
		}
	case "right":
		if m.locFocus == 0 {
			m.regionIdx = wrapIdx(m.regionIdx+1, len(krillTimezones))
			m.zoneIdx = 0
		} else {
			m.zoneIdx = wrapIdx(m.zoneIdx+1, len(krillTimezones[m.regionIdx].Zones))
		}
	case "enter":
		m.state = stateKeyboard
	}
	return m, nil
}

func (m krillModel) updateKeyboard(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.state = stateLocation
	case "left", "h":
		m.kbdIdx = wrapIdx(m.kbdIdx-1, len(m.kbdList))
	case "right", "l":
		m.kbdIdx = wrapIdx(m.kbdIdx+1, len(m.kbdList))
	case "enter":
		m.state = stateNetwork
		m.netFocus = 0
		m.blurNetInputs()
	}
	return m, nil
}

func (m *krillModel) blurNetInputs() {
	for i := range m.netInputs {
		m.netInputs[i].Blur()
	}
}

func (m *krillModel) focusNetField(idx int) tea.Cmd {
	maxFields := 1
	if m.netStatic {
		maxFields = 6
	}
	m.netFocus = wrapIdx(idx, maxFields)
	m.blurNetInputs()
	if m.netFocus >= 1 && m.netFocus-1 < len(m.netInputs) {
		return m.netInputs[m.netFocus-1].Focus()
	}
	return nil
}

func (m krillModel) updateNetwork(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "esc":
		m.blurNetInputs()
		m.state = stateKeyboard
		return m, nil
	case "up", "shift+tab":
		return m, m.focusNetField(m.netFocus - 1)
	case "down", "tab":
		return m, m.focusNetField(m.netFocus + 1)
	case "left", "right":
		if m.netFocus == 0 {
			m.netStatic = !m.netStatic
			return m, nil
		}
	case "enter":
		if m.netStatic && m.netFocus < 5 {
			return m, m.focusNetField(m.netFocus + 1)
		}
		m.blurNetInputs()
		m.state = stateDisk
		m.diskFocus = 0
		return m, nil
	}

	if m.netStatic && m.netFocus >= 1 && m.netFocus-1 < len(m.netInputs) {
		var cmd tea.Cmd
		m.netInputs[m.netFocus-1], cmd = m.netInputs[m.netFocus-1].Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m krillModel) diskFieldCount() int {
	if m.isEraseMode() {
		return 4 // Mode, Device, Filesystem, Swap
	}
	if IsUEFI() && runtime.GOARCH != "riscv64" {
		return 5 // Mode, RootPart, EFI, Home, Filesystem
	}
	return 4 // Mode, RootPart, Home, Filesystem
}

func (m krillModel) updateDisk(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.state = stateNetwork
		m.netFocus = 0
		return m, nil
	case "up", "shift+tab":
		m.diskFocus = wrapIdx(m.diskFocus-1, m.diskFieldCount())
	case "down", "tab":
		m.diskFocus = wrapIdx(m.diskFocus+1, m.diskFieldCount())
	case "left", "right":
		delta := 1
		if key == "left" {
			delta = -1
		}
		m.cycleDiskValue(delta)
	case "enter":
		m.state = stateUsers
		return m, m.enterUsersScreen()
	}
	return m, nil
}

func (m *krillModel) cycleDiskValue(delta int) {
	if m.diskFocus == 0 {
		m.storageModeIdx = wrapIdx(m.storageModeIdx+delta, len(m.storageModes))
		return
	}
	if m.isEraseMode() {
		switch m.diskFocus {
		case 1:
			m.diskIdx = wrapIdx(m.diskIdx+delta, len(m.disks))
		case 2:
			m.fsIdx = wrapIdx(m.fsIdx+delta, len(m.fsList))
		case 3:
			m.swapIdx = wrapIdx(m.swapIdx+delta, len(krillSwapChoices))
		}
		return
	}

	if IsUEFI() && runtime.GOARCH != "riscv64" {
		switch m.diskFocus {
		case 1:
			m.rootPartIdx = wrapIdx(m.rootPartIdx+delta, len(m.rootParts))
			m.refreshHomeChoices()
		case 2:
			m.efiPartIdx = wrapIdx(m.efiPartIdx+delta, len(m.efiParts))
			m.refreshHomeChoices()
		case 3:
			m.homeIdx = wrapIdx(m.homeIdx+delta, len(m.homeChoices))
		case 4:
			m.fsIdx = wrapIdx(m.fsIdx+delta, len(m.fsList))
		}
	} else {
		switch m.diskFocus {
		case 1:
			m.rootPartIdx = wrapIdx(m.rootPartIdx+delta, len(m.rootParts))
			m.refreshHomeChoices()
		case 2:
			m.homeIdx = wrapIdx(m.homeIdx+delta, len(m.homeChoices))
		case 3:
			m.fsIdx = wrapIdx(m.fsIdx+delta, len(m.fsList))
		}
	}
}

func (m *krillModel) enterUsersScreen() tea.Cmd {
	for i := range m.userInputs {
		m.userInputs[i].Blur()
	}
	if m.meta.Mode != sys.ModeStandard {
		m.userFocus = userFieldHostname
		return m.userInputs[userFieldHostname].Focus()
	}
	m.userFocus = userFieldFullname
	return m.userInputs[userFieldFullname].Focus()
}

func (m *krillModel) focusUserField(idx int) tea.Cmd {
	for i := range m.userInputs {
		m.userInputs[i].Blur()
	}
	if m.meta.Mode != sys.ModeStandard {
		m.userFocus = userFieldHostname
		return m.userInputs[userFieldHostname].Focus()
	}
	m.userFocus = wrapIdx(idx, userFieldCount)
	if m.userFocus < len(m.userInputs) {
		return m.userInputs[m.userFocus].Focus()
	}
	return nil
}

func (m krillModel) updateUsers(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "esc":
		for i := range m.userInputs {
			m.userInputs[i].Blur()
		}
		m.state = stateDisk
		return m, nil
	case "up", "shift+tab":
		return m, m.focusUserField(m.userFocus - 1)
	case "down", "tab":
		return m, m.focusUserField(m.userFocus + 1)
	case " ", "left", "right":
		if m.meta.Mode == sys.ModeStandard && m.userFocus == userFieldAutologin {
			m.autologin = !m.autologin
			return m, nil
		}
	case "enter":
		if m.meta.Mode == sys.ModeStandard && m.userFocus < userFieldAutologin {
			return m, m.focusUserField(m.userFocus + 1)
		}
		if _, err := m.buildPlan(); err != nil {
			m.errMsg = err.Error()
			return m, nil
		}
		for i := range m.userInputs {
			m.userInputs[i].Blur()
		}
		m.state = stateSummary
		m.confirmChoice = 0
		return m, nil
	}

	if m.userFocus < len(m.userInputs) {
		var cmd tea.Cmd
		m.userInputs[m.userFocus], cmd = m.userInputs[m.userFocus].Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m krillModel) updateSummary(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.state = stateUsers
		return m, m.enterUsersScreen()
	case "left", "right", "up", "down", "tab", "shift+tab":
		m.confirmChoice = 1 - m.confirmChoice
	case "enter":
		if m.confirmChoice == 0 {
			m.state = stateWelcome
			return m, nil
		}
		plan, err := m.buildPlan()
		if err != nil {
			m.errMsg = err.Error()
			return m, nil
		}
		m.state = stateInstall
		return m, tea.Batch(m.spinner.Tick, m.startInstall(plan))
	}
	return m, nil
}

func (m krillModel) updateInstall(key string) (tea.Model, tea.Cmd) {
	if !m.installDone {
		return m, nil
	}
	switch key {
	case " ", "left", "right":
		if m.installErr == nil && m.restartEnabled {
			m.restartChecked = !m.restartChecked
		}
	case "enter", "esc", "q":
		if m.installErr == nil && m.restartEnabled && m.restartChecked {
			m.restartNow = true
		}
		return m, tea.Quit
	}
	return m, nil
}

func (m *krillModel) startInstall(plan *InstallPlan) tea.Cmd {
	m.installCh = make(chan tea.Msg, 16)
	ch := m.installCh
	go func() {
		err := RunInstall(plan, func(ev ProgressEvent) {
			ch <- krillInstallProgressMsg(ev)
		})
		ch <- krillInstallDoneMsg{err: err}
		close(ch)
	}()
	return waitKrillInstall(ch)
}

func waitKrillInstall(ch chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		return msg
	}
}

func (m krillModel) buildPlan() (*InstallPlan, error) {
	netType := "dhcp"
	if m.netStatic {
		netType = "static"
	}

	plan := &InstallPlan{
		TableType:           DefaultTableType(),
		FsType:              m.fsList[m.fsIdx],
		Swap:                krillSwapChoices[m.swapIdx],
		UnpackSource:        m.squashPath,
		LiveMeta:            m.meta,
		Fullname:            strings.TrimSpace(m.userInputs[userFieldFullname].Value()),
		Login:               strings.TrimSpace(m.userInputs[userFieldLogin].Value()),
		UserPass:            m.userInputs[userFieldUserPass].Value(),
		RootPass:            m.userInputs[userFieldRootPass].Value(),
		Hostname:            strings.TrimSpace(m.userInputs[userFieldHostname].Value()),
		Autologin:           m.autologin,
		Groups:              m.defaults.UserGroups,
		Language:            m.langList[m.langIdx],
		Region:              krillTimezones[m.regionIdx].Region,
		Zone:                krillTimezones[m.regionIdx].Zones[m.zoneIdx],
		KbdModel:            m.defaults.KbdModel,
		KbdLayout:           m.kbdList[m.kbdIdx],
		NetType:             netType,
		NetIface:            strings.TrimSpace(m.netInputs[0].Value()),
		NetAddress:          strings.TrimSpace(m.netInputs[1].Value()),
		NetNetmask:          strings.TrimSpace(m.netInputs[2].Value()),
		NetGateway:          strings.TrimSpace(m.netInputs[3].Value()),
		NetDNS:              strings.TrimSpace(m.netInputs[4].Value()),
		DistroID:            m.defaults.DistroID,
		PkgManagerName:      m.pkgMgr,
		InitramfsDriverName: m.initDrv,
		TargetRoot:          DefaultKrillTarget,
		LogPath:             DefaultKrillLog,
		AppVersion:          m.opts.AppVersion,
		Anonymous:           m.opts.Anonymous,
	}
	if plan.RootPass == "" {
		plan.RootPass = plan.UserPass
	}

	if m.isEraseMode() {
		plan.Mode = "erase"
		plan.Device = m.disks[m.diskIdx].Path
	} else {
		plan.Mode = "replace"
		rp := m.rootParts[m.rootPartIdx]
		plan.TargetPartition = rp.Path
		plan.Device = rp.Disk
		if IsUEFI() && runtime.GOARCH != "riscv64" && len(m.efiParts) > 0 {
			plan.EspPartition = m.efiParts[m.efiPartIdx].Path
		}
		if m.homeIdx > 0 && m.homeIdx < len(m.homeChoices) {
			plan.HomePartition = m.homeChoices[m.homeIdx]
		}
	}

	if err := ValidatePlan(plan); err != nil {
		return nil, err
	}
	return plan, nil
}

// --- RENDERING LIPGLOSS (STILE CLASSICO KRILL CON CORNICE ARROTONDATA) ---

func (m krillModel) windowWidth() int {
	w := m.termWidth - 2
	if w < krillMinWindowWidth {
		w = krillMinWindowWidth
	}
	return w
}

func (m krillModel) View() string {
	title := krillTitleStyle.Render("KRILL TUI SYSTEM INSTALLER")

	var inside string
	switch m.state {
	case stateWelcome:
		inside = m.viewWelcome()
	case stateLocation:
		inside = m.viewLocation()
	case stateKeyboard:
		inside = m.viewKeyboard()
	case stateNetwork:
		inside = m.viewNetwork()
	case stateDisk:
		inside = m.viewDisk()
	case stateUsers:
		inside = m.viewUsers()
	case stateSummary:
		inside = m.viewSummary()
	case stateInstall:
		inside = m.viewInstall()
	}

	if m.errMsg != "" {
		inside = lipgloss.JoinVertical(lipgloss.Left, inside, "", krillRedText.Render("Error: "+m.errMsg))
	}

	border := lipgloss.RoundedBorder()
	if isBasicTTY() {
		border = lipgloss.ASCIIBorder()
	}
	winStyle := lipgloss.NewStyle().
		Border(border).
		Height(13).
		Padding(0, 1).
		Width(m.windowWidth())

	mainWindow := winStyle.Render(inside)
	finalView := lipgloss.JoinVertical(lipgloss.Center, title, mainWindow)

	var footer string
	switch {
	case m.state == stateSummary:
		footer = "←/→ select option | Enter: confirm | Esc: back | Ctrl+C: quit"
	case m.state != stateInstall:
		footer = "Enter: continue | Esc: back | Ctrl+C: quit"
	case !m.installDone:
		footer = "Installation in progress — please wait and do not power off."
	case m.installErr == nil && m.restartEnabled:
		footer = "Space: toggle restart now | Enter: finish"
	default:
		footer = "Press Enter to finish."
	}

	return "\n" + finalView + "\n\n" + krillDim.Render(footer) + "\n"
}

func (m krillModel) renderSteps(current int) string {
	steps := []string{"Welcome", "Location", "Keyboard", "Network", "Disk", "Users", "Summary", "Install"}
	var rendered []string
	for i, step := range steps {
		if i == current {
			rendered = append(rendered, krillCyan.Bold(true).Render(step))
		} else {
			rendered = append(rendered, krillDim.Render(step))
		}
	}
	tabs := strings.Join(rendered, "  ")
	ruleChar := "─"
	if isBasicTTY() {
		ruleChar = "-"
	}
	rule := krillDim.Render(strings.Repeat(ruleChar, lipgloss.Width(tabs)))
	return lipgloss.JoinVertical(lipgloss.Left, tabs, rule)
}

func (m krillModel) selectorRow(active bool, width int, label, value string) string {
	marker := "  "
	if active {
		if isBasicTTY() {
			marker = krillCyan.Render("> ")
		} else {
			marker = krillCyan.Render("→ ")
		}
	}
	lBrace, rBrace := "‹ ", " ›"
	if isBasicTTY() {
		lBrace, rBrace = "< ", " >"
	}
	return fmt.Sprintf("%s%-*s: %s", marker, width, label, krillCyan.Render(lBrace+value+rBrace))
}

func (m krillModel) viewWelcome() string {
	stepsView := m.renderSteps(0)
	ver := orStr(m.opts.AppVersion, "devel")

	welcomeText := "Welcome to krill system installer\n"
	installingText := fmt.Sprintf(
		"We are installing %s (%s mode)\n Penguins-eggs %s on %s — Firmware: %s (%s)\n",
		krillCyan.Render(m.defaults.ProductName),
		krillGreen.Render(string(m.meta.Mode)),
		krillCyan.Render(ver),
		krillCyan.Render(runtime.GOARCH),
		krillCyan.Render(firmwareLabel()),
		DefaultTableType(),
	)
	langRow := m.selectorRow(true, 10, "Language", m.langList[m.langIdx])
	help := krillDim.Render("\n←/→ change language")

	mainContent := lipgloss.JoinVertical(lipgloss.Left, welcomeText, installingText, langRow, help)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

func (m krillModel) viewLocation() string {
	stepsView := m.renderSteps(1)
	region := krillTimezones[m.regionIdx].Region
	zone := krillTimezones[m.regionIdx].Zones[m.zoneIdx]

	row1 := m.selectorRow(m.locFocus == 0, 10, "Region", region)
	row2 := m.selectorRow(m.locFocus == 1, 10, "Zone", zone)
	help := krillDim.Render("\n↑/↓ select field | ←/→ change value")

	mainContent := lipgloss.JoinVertical(lipgloss.Left, row1, row2, help)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

func (m krillModel) viewKeyboard() string {
	stepsView := m.renderSteps(2)
	modelTxt := fmt.Sprintf("  %-10s: %s", "Model", krillCyan.Render(orStr(m.defaults.KbdModel, "pc105")))
	layoutRow := m.selectorRow(true, 10, "Layout", m.kbdList[m.kbdIdx])
	help := krillDim.Render("\n←/→ change layout ('us' is the safe default)")

	mainContent := lipgloss.JoinVertical(lipgloss.Left, modelTxt, layoutRow, help)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

func (m krillModel) viewNetwork() string {
	stepsView := m.renderSteps(3)

	typeVal := "dhcp"
	if m.netStatic {
		typeVal = "static"
	}

	var rows []string
	rows = append(rows, m.selectorRow(m.netFocus == 0, 12, "IPv4 method", typeVal))

	if m.netStatic {
		labels := []string{"Interface", "IP address", "Netmask", "Gateway", "DNS"}
		for i, lbl := range labels {
			marker := "  "
			if m.netFocus == i+1 {
				if isBasicTTY() {
					marker = krillCyan.Render("> ")
				} else {
					marker = krillCyan.Render("→ ")
				}
			}
			rows = append(rows, fmt.Sprintf("%s%-12s: %s", marker, lbl, m.netInputs[i].View()))
		}
		rows = append(rows, krillDim.Render("\n↑/↓ move between fields | type to edit"))
	} else {
		rows = append(rows,
			fmt.Sprintf("  %-12s: %s", "Interface", krillGreen.Render(orStr(m.defaults.NetIface, "eth0"))),
			fmt.Sprintf("  %-12s: %s", "Live IP", krillGreen.Render(orStr(m.defaults.NetAddress, "dhcp (auto)"))),
			fmt.Sprintf("  %-12s: %s", "DNS", krillGreen.Render(orStr(m.defaults.NetDNS, "auto"))),
			krillDim.Render("\nDetected from the live system: the installed system will use DHCP."),
			krillDim.Render("←/→ on 'IPv4 method' to configure a static IPv4 address."),
		)
	}

	mainContent := lipgloss.JoinVertical(lipgloss.Left, rows...)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

func (m krillModel) viewDisk() string {
	stepsView := m.renderSteps(4)

	var rows []string
	rows = append(rows, fmt.Sprintf("  Firmware: %s (partition table: %s)", krillCyan.Render(firmwareLabel()), krillCyan.Render(DefaultTableType())), "")
	rows = append(rows, m.selectorRow(m.diskFocus == 0, 22, "Installation mode", m.storageModes[m.storageModeIdx]))

	if m.isEraseMode() {
		d := m.disks[m.diskIdx]
		rows = append(rows,
			m.selectorRow(m.diskFocus == 1, 22, "Installation device", d.Label()),
			m.selectorRow(m.diskFocus == 2, 22, "Filesystem", m.fsList[m.fsIdx]),
			m.selectorRow(m.diskFocus == 3, 22, "User swap choice", krillSwapChoices[m.swapIdx]),
			krillDim.Render("\n↑/↓ select field | ←/→ change value"),
			krillRedBanner.Render(fmt.Sprintf(" (*) WARNING: ALL DATA ON %s (%s) WILL BE ERASED! ", d.Path, d.Size)),
		)
	} else {
		rp := m.rootParts[m.rootPartIdx]
		rows = append(rows, m.selectorRow(m.diskFocus == 1, 22, "Target partition (/)", rp.DisplayString()))
		nextIdx := 2
		if IsUEFI() && runtime.GOARCH != "riscv64" {
			ep := m.efiParts[m.efiPartIdx]
			rows = append(rows, m.selectorRow(m.diskFocus == nextIdx, 22, "ESP (/boot/efi)", ep.DisplayString()))
			nextIdx++
		}
		rows = append(rows,
			m.selectorRow(m.diskFocus == nextIdx, 22, "Home partition (/home)", m.homeChoices[m.homeIdx]),
			m.selectorRow(m.diskFocus == nextIdx+1, 22, "Root filesystem", m.fsList[m.fsIdx]),
			krillDim.Render("\n↑/↓ select field | ←/→ change value"),
			krillOrangeWarn.Render(fmt.Sprintf("(*) Only Root partition %s will be FORMATTED (%s); other partitions are preserved.", rp.Path, m.fsList[m.fsIdx])),
		)
	}

	mainContent := lipgloss.JoinVertical(lipgloss.Left, rows...)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

func (m krillModel) viewUsers() string {
	stepsView := m.renderSteps(5)

	arrow := "→ "
	if isBasicTTY() {
		arrow = "> "
	}

	if m.meta.Mode != sys.ModeStandard {
		rows := []string{
			fmt.Sprintf("Live image in %s mode: existing user accounts and /home will be preserved.", krillGreen.Render(string(m.meta.Mode))),
			"",
			fmt.Sprintf("%s%-14s: %s", krillCyan.Render(arrow), "Hostname", m.userInputs[userFieldHostname].View()),
			krillDim.Render("\nType to edit hostname | Enter: continue to Summary"),
		}
		mainContent := lipgloss.JoinVertical(lipgloss.Left, rows...)
		return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
	}

	labels := []string{"Full name", "Login", "User password", "Root password", "Hostname"}
	var rows []string
	for i, label := range labels {
		marker := "  "
		if m.userFocus == i {
			marker = krillCyan.Render(arrow)
		}
		rows = append(rows, fmt.Sprintf("%s%-14s: %s", marker, label, m.userInputs[i].View()))
	}

	checkbox := "[ ]"
	if m.autologin {
		checkbox = "[x]"
	}
	autoMarker := "  "
	if m.userFocus == userFieldAutologin {
		autoMarker = krillCyan.Render(arrow)
	}
	rows = append(rows, fmt.Sprintf("%s%s autologin (space to toggle)", autoMarker, krillCyan.Render(checkbox)))
	rows = append(rows, krillDim.Render("\n↑/↓ move between fields | type to edit"))

	mainContent := lipgloss.JoinVertical(lipgloss.Left, rows...)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

func (m krillModel) viewSummary() string {
	stepsView := m.renderSteps(6)

	login := strings.TrimSpace(m.userInputs[userFieldLogin].Value())
	hostname := strings.TrimSpace(m.userInputs[userFieldHostname].Value())
	userMask := maskPassword(m.userInputs[userFieldUserPass].Value())
	rootVal := m.userInputs[userFieldRootPass].Value()
	if rootVal == "" {
		rootVal = m.userInputs[userFieldUserPass].Value()
	}
	rootMask := maskPassword(rootVal)

	row1 := fmt.Sprintf("Installing %s (%s)", krillGreen.Render(m.defaults.ProductName), krillCyan.Render(firmwareLabel()))
	row2 := fmt.Sprintf("Account: user %s (pwd %s) · root (pwd %s) · hostname %s",
		krillGreen.Render(login),
		krillGreen.Render(userMask),
		krillGreen.Render(rootMask),
		krillGreen.Render(hostname))
	if m.meta.Mode != sys.ModeStandard {
		row2 = fmt.Sprintf("Accounts: preserved from %s · hostname %s",
			krillGreen.Render(string(m.meta.Mode)),
			krillGreen.Render(hostname))
	}
	row3 := fmt.Sprintf("Locale:  %s · timezone %s/%s · keyboard %s",
		krillGreen.Render(m.langList[m.langIdx]),
		krillGreen.Render(krillTimezones[m.regionIdx].Region),
		krillGreen.Render(krillTimezones[m.regionIdx].Zones[m.zoneIdx]),
		krillGreen.Render(m.kbdList[m.kbdIdx]))

	netDesc := "dhcp"
	if m.netStatic {
		netDesc = "static " + strings.TrimSpace(m.netInputs[1].Value())
	}
	row4 := fmt.Sprintf("Storage: %s · fs %s · swap %s · network %s",
		krillGreen.Render(m.storageModes[m.storageModeIdx]),
		krillGreen.Render(m.fsList[m.fsIdx]),
		krillGreen.Render(krillSwapChoices[m.swapIdx]),
		krillGreen.Render(netDesc))

	var warnBox string
	yesText := "[ YES, erase disk and install ]"
	if m.isEraseMode() {
		d := m.disks[m.diskIdx]
		warnBox = krillRedBanner.Render(fmt.Sprintf(" WARNING: ALL DATA ON %s (%s) WILL BE PERMANENTLY ERASED! ", d.Path, d.Size))
	} else {
		rp := m.rootParts[m.rootPartIdx]
		yesText = "[ YES, format root partition and install ]"
		homeNote := ""
		if m.homeIdx > 0 && m.homeIdx < len(m.homeChoices) {
			homeNote = fmt.Sprintf(" (/home on %s preserved)", m.homeChoices[m.homeIdx])
		}
		warnBox = krillRedBanner.Render(fmt.Sprintf(" WARNING: PARTITION %s WILL BE FORMATTED (%s)!%s ", rp.Path, m.fsList[m.fsIdx], homeNote))
	}

	arrow := "→ "
	if isBasicTTY() {
		arrow = "> "
	}

	var noOpt, yesOpt string
	if m.confirmChoice == 0 {
		noOpt = krillCyan.Bold(true).Render(arrow + "[ No, cancel and go back ]")
		yesOpt = krillDim.Render("  " + yesText)
	} else {
		noOpt = krillDim.Render("  [ No, cancel and go back ]")
		yesOpt = krillRedBanner.Render(" " + arrow + yesText + " ")
	}
	optsRow := fmt.Sprintf("%s    %s", noOpt, yesOpt)

	mainContent := lipgloss.JoinVertical(lipgloss.Left, row1, row2, row3, row4, "", warnBox, "", optsRow)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

func (m krillModel) viewInstall() string {
	stepsView := m.renderSteps(7)
	header := fmt.Sprintf("Installing: %s\n", krillCyan.Render(m.defaults.ProductName))

	spin := m.spinner.View()
	stepMsg := krillCyan.Render(m.installMsg)
	if m.installTotal > 0 && !m.installDone {
		stepMsg = krillCyan.Render(fmt.Sprintf("[%d/%d] %s", m.installStep, m.installTotal, m.installMsg))
	}

	if m.installDone {
		if m.installErr != nil {
			if isBasicTTY() {
				spin = "X"
			} else {
				spin = "✗"
			}
			stepMsg = krillRedBanner.Render(" " + m.installMsg + " ")
		} else {
			if isBasicTTY() {
				spin = "*"
			} else {
				spin = "✓"
			}
			stepMsg = krillGreen.Bold(true).Render(m.installMsg)
		}
	}

	stepInfo := fmt.Sprintf("Step: %s %s\n", stepMsg, spin)
	progBar := m.progress.ViewAs(m.percent)

	extra := ""
	if m.installDone && m.installErr != nil {
		extra = "\n" + krillDim.Render(fmt.Sprintf("See %s for full installation logs.", DefaultKrillLog))
	} else if m.installDone && m.installErr == nil {
		note := krillDim.Render(fmt.Sprintf("Remove the live medium before rebooting (log saved to %s).", DefaultKrillLog))
		if m.restartEnabled {
			checkbox := "[ ]"
			if m.restartChecked {
				checkbox = "[x]"
			}
			extra = fmt.Sprintf("\n%s\n\n%s Restart system now", note, krillCyan.Render(checkbox))
		} else {
			extra = "\n" + note
		}
	}

	mainContent := lipgloss.JoinVertical(lipgloss.Left, header, stepInfo, progBar, extra)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

// --- PROGRESS CONSOLE (--unattended) & HELPERS ---

func printConsoleProgress(ev ProgressEvent) {
	fmt.Printf("[Krill %2d/%2d] %s\n", ev.Step, ev.Total, ev.Message)
}

func firmwareLabel() string {
	if IsUEFI() {
		return "UEFI"
	}
	return "BIOS Legacy"
}

func maskPassword(s string) string {
	n := utf8.RuneCountInString(s)
	if n == 0 {
		return "(empty)"
	}
	return strings.Repeat("*", n)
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

func ensureInSlice(list []string, val string) []string {
	val = strings.TrimSpace(val)
	if val == "" {
		return append([]string(nil), list...)
	}
	for _, item := range list {
		if item == val {
			return append([]string(nil), list...)
		}
	}
	return append([]string{val}, list...)
}

func indexOfStr(list []string, target string) int {
	for i, item := range list {
		if item == target {
			return i
		}
	}
	return 0
}

func orStr(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}
