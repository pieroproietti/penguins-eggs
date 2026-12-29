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

// KrillOptions configures execution of the Krill installer engine (both interactive TUI and --unattended).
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

	krillKbdModels = []string{
		"pc105", "pc104", "pc101", "pc102", "pc86",
		"apple", "apple_laptop", "chromebook", "thinkpad",
	}

	krillKbdLayouts = []string{
		"us", "it", "de", "fr", "es", "gb", "pt", "br", "latam", "ru",
		"pl", "nl", "be", "ch", "at", "se", "no", "fi", "dk", "cz",
		"sk", "hu", "ro", "tr", "gr", "ua", "jp",
	}
)

type krillTimezoneGroup struct {
	Region string
	Zones  []string
}

var (
	krillKbdVariants = []string{
		"default", "nodeadkeys", "dvorak", "colemak",
		"intl", "altgr-intl", "mac", "winkeys",
	}

	krillTimezones = []krillTimezoneGroup{
		{"Europe", []string{"Rome", "London", "Berlin", "Paris", "Madrid", "Lisbon", "Brussels", "Amsterdam", "Zurich", "Vienna", "Warsaw", "Prague", "Stockholm", "Athens", "Bucharest", "Kyiv"}},
		{"America", []string{"New_York", "Chicago", "Denver", "Los_Angeles", "Toronto", "Sao_Paulo", "Buenos_Aires", "Mexico_City", "Bogota", "Santiago"}},
		{"Asia", []string{"Tokyo", "Shanghai", "Singapore", "Seoul", "Kolkata", "Dubai", "Bangkok", "Jakarta"}},
		{"UTC", []string{"UTC"}},
	}

	krillSwapChoices        = []string{"none", "small", "suspend", "file"}
	krillReplaceSwapChoices = []string{"none", "file"}
)

func cloneKrillTimezones() []krillTimezoneGroup {
	out := make([]krillTimezoneGroup, len(krillTimezones))
	for i, g := range krillTimezones {
		zones := make([]string, len(g.Zones))
		copy(zones, g.Zones)
		out[i] = krillTimezoneGroup{Region: g.Region, Zones: zones}
	}
	return out
}

// BuildUnattendedPlan builds and validates a non-interactive installation plan
// on the target disk (or on the first detected installable disk).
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
			return nil, defaults, fmt.Errorf("disk detection failed: %w", storageErr)
		}
		if len(disks) == 0 {
			return nil, defaults, fmt.Errorf("no physical disk available for installation")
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
			return nil, defaults, fmt.Errorf("device %s is not among the detected installable disks", targetDevice)
		}
	}

	fsType := strings.TrimSpace(opts.FsType)
	if fsType == "" {
		fsType = "ext4"
	}
	if !IsUEFI() && fsType == "f2fs" {
		return nil, defaults, fmt.Errorf("f2fs filesystem is not supported on Legacy BIOS systems (use ext4, btrfs, or xfs; requested: %s)", fsType)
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
		KbdVariant:          defaults.KbdVariant,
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

// RunKrillUnattended executes an automated non-interactive disk installation.
func RunKrillUnattended(opts KrillOptions) error {
	plan, defaults, err := BuildUnattendedPlan(opts)
	if err != nil {
		return err
	}

	archLabel := SystemArchLabelFor(runtime.GOARCH, opts.RootDir)
	fmt.Println("=== Krill Unattended Installer (penguins-eggs) ===")
	fmt.Printf("System:       %s\n", defaults.ProductName)
	fmt.Printf("Architecture: %s\n", archLabel)
	fmt.Printf("Firmware:     %s (table: %s)\n", firmwareLabel(), plan.TableType)
	fmt.Printf("Source:       %s (live mode: %s)\n", plan.UnpackSource, plan.LiveMeta.Mode)
	fmt.Printf("Destination:  %s (ALL DATA WILL BE ERASED)\n", plan.Device)
	fmt.Printf("Filesystem:   %s (swap: %s)\n", plan.FsType, plan.Swap)
	hostSummary := orStr(plan.Hostname, "(unchanged)")
	if plan.LiveMeta.Mode == sys.ModeStandard {
		fmt.Printf("User:         %s (hostname: %s)\n", plan.Login, hostSummary)
	} else {
		fmt.Printf("Users:        preserved from clone (hostname: %s)\n", hostSummary)
	}
	fmt.Println("==================================================")

	if opts.DryRun {
		if fwErr := ValidateFirmwareForArch(runtime.GOARCH, IsUEFI()); fwErr != nil {
			fmt.Printf("[dry-run] Firmware warning: %v\n", fwErr)
		}
		fmt.Println("[dry-run] Krill plan validated successfully. No changes made to disks.")
		return nil
	}

	if err := ValidateFirmwareForArch(runtime.GOARCH, IsUEFI()); err != nil {
		return err
	}

	if !opts.NoCountdown {
		fmt.Println("Starting installation in 3 seconds (Ctrl+C to cancel)...")
		for i := 3; i > 0; i-- {
			time.Sleep(time.Second)
		}
	}

	if err := RunInstall(plan, printConsoleProgress); err != nil {
		return err
	}

	if opts.NoPoweroff {
		fmt.Println("==> [Krill] Unattended installation completed successfully.")
		return nil
	}

	fmt.Println("==> [Krill] Installation completed. Powering off the system...")
	if poweroffBin, pErr := lookupSystemBin("poweroff"); pErr == nil {
		return exec.Command(poweroffBin).Run()
	}
	return nil
}

// --- INTERACTIVE BUBBLE TEA / LIPGLOSS / BUBBLES TUI ---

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
	arch       string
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
	timezones []krillTimezoneGroup
	locFocus  int // 0=Region, 1=Zone
	regionIdx int
	zoneIdx   int

	// Keyboard
	kbdFocus       int // 0=Model, 1=Layout, 2=Variant
	kbdModelList   []string
	kbdModelIdx    int
	kbdList        []string
	kbdIdx         int
	kbdVariantList []string
	kbdVariantIdx  int

	// Network
	netStatic bool
	netFocus  int               // 0=method, 1=iface, 2..5=addr,mask,gw,dns
	ifaceList []string          // selectable network interfaces
	ifaceIdx  int               // index in ifaceList
	netInputs []textinput.Model // 0=addr, 1=mask, 2=gw, 3=dns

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
	replaceSwapIdx int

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

// RunKrillTUI launches the interactive Krill terminal UI built on Bubble Tea and Lipgloss.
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
		if fwErr := ValidateFirmwareForArch(runtime.GOARCH, IsUEFI()); fwErr != nil {
			fmt.Printf("[dry-run] Firmware warning: %v\n", fwErr)
		}
		fmt.Printf("[dry-run] Krill TUI ready: arch=%s target=%s fs=%s live_mode=%s squashfs=%s\n",
			m.archLabel(), plan.Device, plan.FsType, plan.LiveMeta.Mode, plan.UnpackSource)
		return nil
	}

	if err := ValidateFirmwareForArch(runtime.GOARCH, IsUEFI()); err != nil {
		return err
	}

	if !isatty.IsTerminal(os.Stdin.Fd()) && !isatty.IsCygwinTerminal(os.Stdin.Fd()) {
		return fmt.Errorf("krill TUI requires an interactive terminal (or use --unattended)")
	}

	p := tea.NewProgram(m, tea.WithAltScreen())
	finalModel, err := p.Run()
	if err != nil {
		return fmt.Errorf("Krill TUI fatal error: %w", err)
	}

	fm, ok := finalModel.(krillModel)
	if !ok || fm.cancelled {
		fmt.Println("Exited Krill without modifying disks.")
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

var detectStorageFn = DetectStorage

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

	disks, allParts, storageErr := detectStorageFn()
	rootParts := CandidateRootPartitions(allParts)
	efiParts := CandidateEFIPartitions(allParts)

	if len(disks) == 0 && len(rootParts) == 0 {
		if storageErr != nil {
			return krillModel{}, fmt.Errorf("no disk or partition available for installation (%v)", storageErr)
		}
		return krillModel{}, fmt.Errorf("no disk or partition available for installation")
	}

	var storageModes []string
	if len(disks) > 0 {
		storageModes = append(storageModes, "Erase disk")
	}
	if len(rootParts) > 0 && (!IsUEFI() || len(efiParts) > 0) {
		storageModes = append(storageModes, "Replace partition (pre-partitioned)")
	}
	if len(storageModes) == 0 {
		return krillModel{}, fmt.Errorf("no valid partitioning mode available (check disks or ESP partition)")
	}

	langList := ensureInSlice(krillLanguages, defaults.Language)
	kbdModelVal := orStr(defaults.KbdModel, "pc105")
	kbdModelList := ensureInSlice(krillKbdModels, kbdModelVal)
	kbdList := ensureInSlice(krillKbdLayouts, defaults.KbdLayout)
	kbdVarVal := normalizeKbdVariantLabel(defaults.KbdVariant)
	kbdVariantList := ensureInSlice(krillKbdVariants, kbdVarVal)

	baseIfaces := defaults.NetIfaces
	ifaceDefault := strings.TrimSpace(defaults.NetIface)
	if ifaceDefault == "" && len(baseIfaces) > 0 {
		ifaceDefault = baseIfaces[0]
	}
	if ifaceDefault == "" {
		ifaceDefault = "auto"
	}
	if len(baseIfaces) == 0 {
		baseIfaces = []string{ifaceDefault}
	}
	ifaceList := ensureInSlice(baseIfaces, ifaceDefault)

	timezones := cloneKrillTimezones()
	regIdx, znIdx := 0, 0
	foundTZ := false
	for rI, rg := range timezones {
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
				timezones[rI].Zones = append([]string{defaults.Zone}, timezones[rI].Zones...)
				znIdx = 0
			}
			foundTZ = true
			break
		}
	}
	if !foundTZ && defaults.Region != "" && defaults.Zone != "" {
		timezones = append(timezones, krillTimezoneGroup{
			Region: defaults.Region,
			Zones:  []string{defaults.Zone},
		})
		regIdx = len(timezones) - 1
		znIdx = 0
	}

	fsList := AvailableFilesystems()
	if opts.FsType != "" && (IsUEFI() || opts.FsType != "f2fs") {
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
	hostname := strings.TrimSpace(opts.Hostname)

	userInputs := make([]textinput.Model, 5)
	for i := range userInputs {
		userInputs[i] = newKrillTextInput(64, 28)
	}
	userInputs[userFieldFullname].Placeholder = "user full name"
	userInputs[userFieldFullname].SetValue(fullname)
	userInputs[userFieldLogin].Placeholder = "login username"
	userInputs[userFieldLogin].SetValue(login)
	userInputs[userFieldUserPass].EchoMode = textinput.EchoPassword
	userInputs[userFieldUserPass].EchoCharacter = '*'
	userInputs[userFieldUserPass].Placeholder = "required"
	userInputs[userFieldUserPass].SetValue(userPass)
	userInputs[userFieldRootPass].EchoMode = textinput.EchoPassword
	userInputs[userFieldRootPass].EchoCharacter = '*'
	userInputs[userFieldRootPass].Placeholder = "empty = same as user"
	userInputs[userFieldRootPass].SetValue(opts.RootPass)
	userInputs[userFieldHostname].Placeholder = "empty = unchanged"
	userInputs[userFieldHostname].SetValue(hostname)

	netInputs := make([]textinput.Model, 4)
	for i := range netInputs {
		netInputs[i] = newKrillTextInput(42, 26)
	}
	netInputs[0].Placeholder = "e.g. 192.168.1.50"
	netInputs[0].SetValue(defaults.NetAddress)
	netInputs[1].Placeholder = "255.255.255.0 or /24"
	netInputs[1].SetValue(orStr(defaults.NetNetmask, "255.255.255.0"))
	netInputs[2].Placeholder = "e.g. 192.168.1.1"
	netInputs[2].SetValue(defaults.NetGateway)
	netInputs[3].Placeholder = "e.g. 1.1.1.1"
	netInputs[3].SetValue(orStr(defaults.NetDNS, "1.1.1.1"))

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
		arch:           SystemArchLabelFor(runtime.GOARCH, rootDir),
		pkgMgr:         pkgMgrName,
		initDrv:        initDrvName,
		state:          stateWelcome,
		langList:       langList,
		langIdx:        indexOfStr(langList, defaults.Language),
		timezones:      timezones,
		regionIdx:      regIdx,
		zoneIdx:        znIdx,
		kbdFocus:       1,
		kbdModelList:   kbdModelList,
		kbdModelIdx:    indexOfStr(kbdModelList, kbdModelVal),
		kbdList:        kbdList,
		kbdIdx:         indexOfStr(kbdList, defaults.KbdLayout),
		kbdVariantList: kbdVariantList,
		kbdVariantIdx:  indexOfStr(kbdVariantList, kbdVarVal),
		ifaceList:      ifaceList,
		ifaceIdx:       indexOfStr(ifaceList, ifaceDefault),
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
		replaceSwapIdx: indexOfStr(krillReplaceSwapChoices, orStr(opts.Swap, "none")),
		userInputs:     userInputs,
		autologin:      opts.Autologin,
		installMsg:     "Preparing installation...",
		spinner:        sp,
		progress:       prog,
		restartEnabled: !opts.NoPoweroff,
		restartChecked: !opts.NoPoweroff,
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
				// Prevent accidental interruption mid-partitioning/writing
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
	case "right", "l", " ":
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
	case "up", "shift+tab", "k":
		m.locFocus = wrapIdx(m.locFocus-1, 2)
	case "down", "tab", "j":
		m.locFocus = wrapIdx(m.locFocus+1, 2)
	case "left", "h":
		if m.locFocus == 0 {
			m.regionIdx = wrapIdx(m.regionIdx-1, len(m.timezones))
			m.zoneIdx = 0
		} else {
			m.zoneIdx = wrapIdx(m.zoneIdx-1, len(m.timezones[m.regionIdx].Zones))
		}
	case "right", "l", " ":
		if m.locFocus == 0 {
			m.regionIdx = wrapIdx(m.regionIdx+1, len(m.timezones))
			m.zoneIdx = 0
		} else {
			m.zoneIdx = wrapIdx(m.zoneIdx+1, len(m.timezones[m.regionIdx].Zones))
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
	case "up", "shift+tab", "k":
		m.kbdFocus = wrapIdx(m.kbdFocus-1, 3)
	case "down", "tab", "j":
		m.kbdFocus = wrapIdx(m.kbdFocus+1, 3)
	case "left", "h":
		m.cycleKeyboardValue(-1)
	case "right", "l", " ":
		m.cycleKeyboardValue(1)
	case "enter":
		m.state = stateNetwork
		m.netFocus = 0
		m.blurNetInputs()
	}
	return m, nil
}

func (m *krillModel) cycleKeyboardValue(delta int) {
	switch m.kbdFocus {
	case 0:
		m.kbdModelIdx = wrapIdx(m.kbdModelIdx+delta, len(m.kbdModelList))
	case 1:
		m.kbdIdx = wrapIdx(m.kbdIdx+delta, len(m.kbdList))
	case 2:
		m.kbdVariantIdx = wrapIdx(m.kbdVariantIdx+delta, len(m.kbdVariantList))
	}
}

func (m *krillModel) blurNetInputs() {
	for i := range m.netInputs {
		m.netInputs[i].Blur()
	}
}

func (m krillModel) netFieldCount() int {
	if m.netStatic {
		return 2 + len(m.netInputs) // 0=method, 1=iface, 2..5=addr,mask,gw,dns
	}
	return 2 // 0=method, 1=iface
}

func (m *krillModel) focusNetField(idx int) tea.Cmd {
	m.netFocus = wrapIdx(idx, m.netFieldCount())
	m.blurNetInputs()
	if m.netStatic && m.netFocus >= 2 && m.netFocus-2 < len(m.netInputs) {
		m.netInputs[m.netFocus-2].CursorEnd()
		return m.netInputs[m.netFocus-2].Focus()
	}
	return nil
}

func (m krillModel) networkPlanPreview() *InstallPlan {
	netType := "dhcp"
	if m.netStatic {
		netType = "static"
	}
	return &InstallPlan{
		NetType:    netType,
		NetIface:   m.ifaceList[m.ifaceIdx],
		NetAddress: strings.TrimSpace(m.netInputs[0].Value()),
		NetNetmask: strings.TrimSpace(m.netInputs[1].Value()),
		NetGateway: strings.TrimSpace(m.netInputs[2].Value()),
		NetDNS:     strings.TrimSpace(m.netInputs[3].Value()),
	}
}

func (m krillModel) updateNetwork(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	isText := m.netStatic && m.netFocus >= 2

	switch key {
	case "esc":
		m.blurNetInputs()
		m.state = stateKeyboard
		return m, nil
	case "up", "shift+tab":
		return m, m.focusNetField(m.netFocus - 1)
	case "down", "tab":
		return m, m.focusNetField(m.netFocus + 1)
	case "enter":
		if err := ValidateNetworkPlan(m.networkPlanPreview()); err != nil {
			m.errMsg = err.Error()
			if m.netStatic && strings.TrimSpace(m.netInputs[0].Value()) == "" {
				return m, m.focusNetField(2)
			}
			return m, nil
		}
		m.blurNetInputs()
		m.state = stateDisk
		m.diskFocus = 0
		return m, nil
	}

	if !isText {
		switch key {
		case "k":
			return m, m.focusNetField(m.netFocus - 1)
		case "j":
			return m, m.focusNetField(m.netFocus + 1)
		case "left", "h":
			if m.netFocus == 0 {
				m.netStatic = !m.netStatic
			} else if m.netFocus == 1 {
				m.ifaceIdx = wrapIdx(m.ifaceIdx-1, len(m.ifaceList))
			}
			return m, nil
		case "right", "l", " ":
			if m.netFocus == 0 {
				m.netStatic = !m.netStatic
			} else if m.netFocus == 1 {
				m.ifaceIdx = wrapIdx(m.ifaceIdx+1, len(m.ifaceList))
			}
			return m, nil
		}
		return m, nil
	}

	if m.netFocus-2 < len(m.netInputs) {
		var cmd tea.Cmd
		m.netInputs[m.netFocus-2], cmd = m.netInputs[m.netFocus-2].Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m krillModel) diskFieldCount() int {
	if m.isEraseMode() {
		return 4 // Mode, Device, Filesystem, Swap
	}
	if IsUEFI() {
		return 6 // Mode, RootPart, EFI, Home, Filesystem, Swap
	}
	return 5 // Mode, RootPart, Home, Filesystem, Swap
}

func (m krillModel) updateDisk(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.state = stateNetwork
		m.netFocus = 0
		m.blurNetInputs()
		return m, nil
	case "up", "shift+tab", "k":
		m.diskFocus = wrapIdx(m.diskFocus-1, m.diskFieldCount())
	case "down", "tab", "j":
		m.diskFocus = wrapIdx(m.diskFocus+1, m.diskFieldCount())
	case "left", "h":
		m.cycleDiskValue(-1)
	case "right", "l", " ":
		m.cycleDiskValue(1)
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

	if IsUEFI() {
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
		case 5:
			m.replaceSwapIdx = wrapIdx(m.replaceSwapIdx+delta, len(krillReplaceSwapChoices))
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
		case 4:
			m.replaceSwapIdx = wrapIdx(m.replaceSwapIdx+delta, len(krillReplaceSwapChoices))
		}
	}
}

func (m *krillModel) enterUsersScreen() tea.Cmd {
	for i := range m.userInputs {
		m.userInputs[i].Blur()
	}
	if m.meta.Mode != sys.ModeStandard {
		m.userFocus = userFieldHostname
		m.userInputs[userFieldHostname].CursorEnd()
		return m.userInputs[userFieldHostname].Focus()
	}
	m.userFocus = userFieldFullname
	m.userInputs[userFieldFullname].CursorEnd()
	return m.userInputs[userFieldFullname].Focus()
}

func (m *krillModel) focusUserField(idx int) tea.Cmd {
	for i := range m.userInputs {
		m.userInputs[i].Blur()
	}
	if m.meta.Mode != sys.ModeStandard {
		m.userFocus = userFieldHostname
		m.userInputs[userFieldHostname].CursorEnd()
		return m.userInputs[userFieldHostname].Focus()
	}
	m.userFocus = wrapIdx(idx, userFieldCount)
	if m.userFocus < len(m.userInputs) {
		m.userInputs[m.userFocus].CursorEnd()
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
	case "enter":
		if m.installErr == nil && m.restartEnabled && m.restartChecked {
			m.restartNow = true
		}
		return m, tea.Quit
	case "esc", "q":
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

func (m krillModel) selectedSwapChoice() string {
	if m.isEraseMode() {
		return krillSwapChoices[m.swapIdx]
	}
	return krillReplaceSwapChoices[m.replaceSwapIdx]
}

func (m krillModel) buildPlan() (*InstallPlan, error) {
	netType := "dhcp"
	if m.netStatic {
		netType = "static"
	}

	selectedIface := m.ifaceList[m.ifaceIdx]
	if !m.netStatic && selectedIface == "auto" {
		selectedIface = ""
	}

	plan := &InstallPlan{
		TableType:           DefaultTableType(),
		FsType:              m.fsList[m.fsIdx],
		Swap:                m.selectedSwapChoice(),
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
		Region:              m.timezones[m.regionIdx].Region,
		Zone:                m.timezones[m.regionIdx].Zones[m.zoneIdx],
		KbdModel:            m.kbdModelList[m.kbdModelIdx],
		KbdLayout:           m.kbdList[m.kbdIdx],
		KbdVariant:          planKbdVariantValue(m.kbdVariantList[m.kbdVariantIdx]),
		NetType:             netType,
		NetIface:            selectedIface,
		NetAddress:          strings.TrimSpace(m.netInputs[0].Value()),
		NetNetmask:          strings.TrimSpace(m.netInputs[1].Value()),
		NetGateway:          strings.TrimSpace(m.netInputs[2].Value()),
		NetDNS:              strings.TrimSpace(m.netInputs[3].Value()),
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
		if IsUEFI() && len(m.efiParts) > 0 {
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

// --- LIPGLOSS RENDERING (CLASSIC KRILL STYLE WITH ROUNDED BORDER) ---

func (m krillModel) archLabel() string {
	if strings.TrimSpace(m.arch) != "" {
		return m.arch
	}
	return SystemArchLabelFor(runtime.GOARCH, m.opts.RootDir)
}

func (m krillModel) windowWidth() int {
	w := m.termWidth - 2
	if w < krillMinWindowWidth {
		w = krillMinWindowWidth
	}
	return w
}

func (m krillModel) View() string {
	title := krillTitleStyle.Render(fmt.Sprintf("KRILL TUI SYSTEM INSTALLER (%s)", m.archLabel()))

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
		Height(14).
		Padding(0, 1).
		Width(m.windowWidth())

	mainWindow := winStyle.Render(inside)
	finalView := lipgloss.JoinVertical(lipgloss.Center, title, mainWindow)

	footer := m.renderFooter()
	return "\n" + finalView + "\n\n" + krillDim.Render(footer) + "\n"
}

func (m krillModel) renderFooter() string {
	switch m.state {
	case stateWelcome:
		return "←/→/Space: language | Enter: next step | Esc/Ctrl+C: quit"
	case stateLocation, stateKeyboard, stateDisk:
		return "↑/↓/Tab: select field | ←/→/Space: change value | Enter: next step | Esc: back"
	case stateNetwork:
		if m.netStatic && m.netFocus >= 2 {
			return "↑/↓/Tab: select field | type/Backspace: edit | Enter: next step | Esc: back"
		}
		return "↑/↓/Tab: select field | ←/→/Space: change value | Enter: next step | Esc: back"
	case stateUsers:
		if m.meta.Mode == sys.ModeStandard && m.userFocus == userFieldAutologin {
			return "↑/↓/Tab: select field | Space: toggle autologin | Enter: next step | Esc: back"
		}
		return "↑/↓/Tab: select field | type/Backspace: edit | Enter: next step | Esc: back"
	case stateSummary:
		return "←/→/Tab: select No/YES | Enter: confirm | Esc: back | Ctrl+C: quit"
	default:
		if !m.installDone {
			return "Installation in progress — please wait and do not power off."
		}
		if m.installErr == nil && m.restartEnabled {
			return "Space: toggle restart now | Enter: finish | Esc/q: exit without reboot"
		}
		return "Press Enter to finish."
	}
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

func krillArrow() string {
	if isBasicTTY() {
		return "> "
	}
	return "→ "
}

func (m krillModel) selectorRow(active bool, optionCount int, width int, label, value string) string {
	marker := "  "
	if active {
		marker = krillCyan.Render(krillArrow())
	}
	if optionCount <= 1 {
		valRendered := krillCyan.Render(value)
		if active {
			valRendered = krillCyan.Bold(true).Render(value)
		}
		return fmt.Sprintf("%s%-*s: %s %s", marker, width, label, valRendered, krillDim.Render("(only option)"))
	}
	lBrace, rBrace := "‹ ", " ›"
	if isBasicTTY() {
		lBrace, rBrace = "< ", " >"
	}
	if active {
		return fmt.Sprintf("%s%-*s: %s", marker, width, label, krillCyan.Bold(true).Render(lBrace+value+rBrace))
	}
	return fmt.Sprintf("%s%-*s: %s%s%s", marker, width, label, krillDim.Render(lBrace), krillCyan.Render(value), krillDim.Render(rBrace))
}

func (m krillModel) inputRow(active bool, labelWidth, boxWidth int, label string, ti textinput.Model) string {
	marker := "  "
	if active {
		marker = krillCyan.Render(krillArrow())
		rendered := ti.View()
		pad := boxWidth - lipgloss.Width(rendered)
		if pad < 0 {
			pad = 0
		}
		return fmt.Sprintf("%s%-*s: %s%s%s%s",
			marker, labelWidth, label,
			krillCyan.Bold(true).Render("[ "),
			rendered,
			strings.Repeat(" ", pad),
			krillCyan.Bold(true).Render(" ]"),
		)
	}

	var inner string
	rawVal := ti.Value()
	switch {
	case rawVal == "":
		inner = krillDim.Render(truncateRunes(ti.Placeholder, boxWidth))
	case ti.EchoMode == textinput.EchoPassword:
		masked := strings.Repeat(string(ti.EchoCharacter), utf8.RuneCountInString(rawVal))
		inner = krillCyan.Render(truncateRunes(masked, boxWidth))
	default:
		inner = krillCyan.Render(truncateRunes(rawVal, boxWidth))
	}
	pad := boxWidth - lipgloss.Width(inner)
	if pad < 0 {
		pad = 0
	}
	return fmt.Sprintf("%s%-*s: %s%s%s%s",
		marker, labelWidth, label,
		krillDim.Render("[ "),
		inner,
		strings.Repeat(" ", pad),
		krillDim.Render(" ]"),
	)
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
		krillCyan.Render(m.archLabel()),
		krillCyan.Render(firmwareLabel()),
		DefaultTableType(),
	)
	langRow := m.selectorRow(true, len(m.langList), 10, "Language", m.langList[m.langIdx])
	help := krillDim.Render("\n←/→ change language | Enter: continue with selected language")

	mainContent := lipgloss.JoinVertical(lipgloss.Left, welcomeText, installingText, langRow, help)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

func (m krillModel) viewLocation() string {
	stepsView := m.renderSteps(1)
	region := m.timezones[m.regionIdx].Region
	zones := m.timezones[m.regionIdx].Zones
	zone := zones[m.zoneIdx]

	row1 := m.selectorRow(m.locFocus == 0, len(m.timezones), 10, "Region", region)
	row2 := m.selectorRow(m.locFocus == 1, len(zones), 10, "Zone", zone)
	help := krillDim.Render("\n↑/↓/Tab select field | ←/→ change value | Enter: next step")

	mainContent := lipgloss.JoinVertical(lipgloss.Left, row1, row2, help)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

func (m krillModel) viewKeyboard() string {
	stepsView := m.renderSteps(2)
	rowModel := m.selectorRow(m.kbdFocus == 0, len(m.kbdModelList), 10, "Model", m.kbdModelList[m.kbdModelIdx])
	rowLayout := m.selectorRow(m.kbdFocus == 1, len(m.kbdList), 10, "Layout", m.kbdList[m.kbdIdx])
	rowVariant := m.selectorRow(m.kbdFocus == 2, len(m.kbdVariantList), 10, "Variant", m.kbdVariantList[m.kbdVariantIdx])
	help := krillDim.Render("\n↑/↓/Tab select field | ←/→ change value | Enter: next step")

	mainContent := lipgloss.JoinVertical(lipgloss.Left, rowModel, rowLayout, rowVariant, help)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

func (m krillModel) viewNetwork() string {
	stepsView := m.renderSteps(3)

	typeVal := "dhcp"
	if m.netStatic {
		typeVal = "static"
	}

	var rows []string
	rows = append(rows,
		m.selectorRow(m.netFocus == 0, 2, 12, "IPv4 method", typeVal),
		m.selectorRow(m.netFocus == 1, len(m.ifaceList), 12, "Interface", m.ifaceList[m.ifaceIdx]),
	)

	if m.netStatic {
		labels := []string{"IP address", "Netmask", "Gateway", "DNS"}
		for i, lbl := range labels {
			rows = append(rows, m.inputRow(m.netFocus == i+2, 12, 26, lbl, m.netInputs[i]))
		}
		rows = append(rows, krillDim.Render("\n↑/↓/Tab move between fields | type to edit | Enter: next step"))
	} else {
		rows = append(rows,
			"",
			fmt.Sprintf("  %-12s: %s", "Live IPv4", krillGreen.Render(orStr(m.defaults.NetAddress, "dhcp (auto)"))),
			fmt.Sprintf("  %-12s: %s", "Live DNS", krillGreen.Render(orStr(m.defaults.NetDNS, "auto"))),
			krillDim.Render("\nInstalled system will use automatic DHCP. Switch 'IPv4 method' with ←/→ for static IP."),
		)
	}

	mainContent := lipgloss.JoinVertical(lipgloss.Left, rows...)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

func (m krillModel) viewDisk() string {
	stepsView := m.renderSteps(4)

	var rows []string
	rows = append(rows, fmt.Sprintf("  Architecture: %s · Firmware: %s (partition table: %s)",
		krillCyan.Render(m.archLabel()),
		krillCyan.Render(firmwareLabel()),
		krillCyan.Render(DefaultTableType())))
	rows = append(rows, m.selectorRow(m.diskFocus == 0, len(m.storageModes), 22, "Installation mode", m.storageModes[m.storageModeIdx]))

	if m.isEraseMode() {
		d := m.disks[m.diskIdx]
		rows = append(rows,
			m.selectorRow(m.diskFocus == 1, len(m.disks), 22, "Installation device", d.Label()),
			m.selectorRow(m.diskFocus == 2, len(m.fsList), 22, "Filesystem", m.fsList[m.fsIdx]),
			m.selectorRow(m.diskFocus == 3, len(krillSwapChoices), 22, "User swap choice", krillSwapChoices[m.swapIdx]),
			krillDim.Render("\n↑/↓/Tab select field | ←/→ change value | Enter: next step"),
			krillRedBanner.Render(fmt.Sprintf(" (*) WARNING: ALL DATA ON %s (%s) WILL BE ERASED! ", d.Path, d.Size)),
		)
	} else {
		rp := m.rootParts[m.rootPartIdx]
		rows = append(rows, m.selectorRow(m.diskFocus == 1, len(m.rootParts), 22, "Target partition (/)", rp.DisplayString()))
		nextIdx := 2
		if IsUEFI() {
			ep := m.efiParts[m.efiPartIdx]
			rows = append(rows, m.selectorRow(m.diskFocus == nextIdx, len(m.efiParts), 22, "ESP (/boot/efi)", ep.DisplayString()))
			nextIdx++
		}
		rows = append(rows,
			m.selectorRow(m.diskFocus == nextIdx, len(m.homeChoices), 22, "Home partition (/home)", m.homeChoices[m.homeIdx]),
			m.selectorRow(m.diskFocus == nextIdx+1, len(m.fsList), 22, "Root filesystem", m.fsList[m.fsIdx]),
			m.selectorRow(m.diskFocus == nextIdx+2, len(krillReplaceSwapChoices), 22, "User swap choice", krillReplaceSwapChoices[m.replaceSwapIdx]),
			krillDim.Render("\n↑/↓/Tab select field | ←/→ change value | Enter: next step"),
			krillOrangeWarn.Render(fmt.Sprintf("(*) Only Root partition %s will be FORMATTED (%s); other partitions are preserved.", rp.Path, m.fsList[m.fsIdx])),
		)
	}

	mainContent := lipgloss.JoinVertical(lipgloss.Left, rows...)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

func (m krillModel) viewUsers() string {
	stepsView := m.renderSteps(5)
	arrow := krillArrow()

	if m.meta.Mode != sys.ModeStandard {
		rows := []string{
			fmt.Sprintf("Live image in %s mode: existing user accounts and /home will be preserved.", krillGreen.Render(string(m.meta.Mode))),
			"",
			m.inputRow(true, 14, 28, "Hostname", m.userInputs[userFieldHostname]),
			krillDim.Render("\nType to edit hostname | Enter: next step"),
		}
		mainContent := lipgloss.JoinVertical(lipgloss.Left, rows...)
		return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
	}

	labels := []string{"Full name", "Login", "User password", "Root password", "Hostname"}
	var rows []string
	for i, label := range labels {
		rows = append(rows, m.inputRow(m.userFocus == i, 14, 28, label, m.userInputs[i]))
	}

	checkbox := "[ ]"
	if m.autologin {
		checkbox = "[x]"
	}
	autoMarker := "  "
	boxRendered := krillCyan.Render(checkbox)
	if m.userFocus == userFieldAutologin {
		autoMarker = krillCyan.Render(arrow)
		boxRendered = krillCyan.Bold(true).Render(checkbox)
	}
	rows = append(rows, fmt.Sprintf("%s%-14s: %s %s", autoMarker, "Autologin", boxRendered, krillDim.Render("(Space to toggle)")))
	rows = append(rows, krillDim.Render("\n↑/↓/Tab select field | type/Backspace to edit | Enter: next step"))

	mainContent := lipgloss.JoinVertical(lipgloss.Left, rows...)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

func (m krillModel) viewSummary() string {
	stepsView := m.renderSteps(6)

	login := strings.TrimSpace(m.userInputs[userFieldLogin].Value())
	hostname := orStr(strings.TrimSpace(m.userInputs[userFieldHostname].Value()), "(unchanged)")
	userMask := maskPassword(m.userInputs[userFieldUserPass].Value())
	rootVal := m.userInputs[userFieldRootPass].Value()
	if rootVal == "" {
		rootVal = m.userInputs[userFieldUserPass].Value()
	}
	rootMask := maskPassword(rootVal)

	row1 := fmt.Sprintf("Installing %s · %s (%s)",
		krillGreen.Render(m.defaults.ProductName),
		krillCyan.Render(m.archLabel()),
		krillCyan.Render(firmwareLabel()))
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

	kbdDesc := m.kbdList[m.kbdIdx]
	if v := planKbdVariantValue(m.kbdVariantList[m.kbdVariantIdx]); v != "" {
		kbdDesc += "/" + v
	}
	if mdl := m.kbdModelList[m.kbdModelIdx]; mdl != "" && mdl != "pc105" {
		kbdDesc += " (" + mdl + ")"
	}
	row3 := fmt.Sprintf("Locale:  %s · timezone %s/%s · keyboard %s",
		krillGreen.Render(m.langList[m.langIdx]),
		krillGreen.Render(m.timezones[m.regionIdx].Region),
		krillGreen.Render(m.timezones[m.regionIdx].Zones[m.zoneIdx]),
		krillGreen.Render(kbdDesc))

	netDesc := "dhcp (" + m.ifaceList[m.ifaceIdx] + ")"
	if m.netStatic {
		netDesc = "static " + strings.TrimSpace(m.netInputs[0].Value()) + " (" + m.ifaceList[m.ifaceIdx] + ")"
	}
	row4 := fmt.Sprintf("Storage: %s · fs %s · swap %s · network %s",
		krillGreen.Render(m.storageModes[m.storageModeIdx]),
		krillGreen.Render(m.fsList[m.fsIdx]),
		krillGreen.Render(m.selectedSwapChoice()),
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

	arrow := krillArrow()

	var noOpt, yesOpt string
	if m.confirmChoice == 0 {
		noOpt = krillCyan.Bold(true).Render(arrow + "[ No, review settings ]")
		yesOpt = krillDim.Render("  " + yesText)
	} else {
		noOpt = krillDim.Render("  [ No, review settings ]")
		yesOpt = krillRedBanner.Render(" " + arrow + yesText + " ")
	}
	optsRow := fmt.Sprintf("%s    %s", noOpt, yesOpt)

	mainContent := lipgloss.JoinVertical(lipgloss.Left, row1, row2, row3, row4, "", warnBox, "", optsRow)
	return lipgloss.JoinVertical(lipgloss.Left, stepsView, "", mainContent)
}

func (m krillModel) viewInstall() string {
	stepsView := m.renderSteps(7)
	header := fmt.Sprintf(
		"Installing:   %s\nArchitecture: %s · Firmware: %s (%s)\n",
		krillCyan.Render(m.defaults.ProductName),
		krillCyan.Render(m.archLabel()),
		krillCyan.Render(firmwareLabel()),
		krillCyan.Render(DefaultTableType()),
	)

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
			extra = fmt.Sprintf("\n%s\n\n%s%s Restart system now %s",
				note,
				krillCyan.Render(krillArrow()),
				krillCyan.Bold(true).Render(checkbox),
				krillDim.Render("(Space to toggle)"))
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
	return FirmwareLabel()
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

func newKrillTextInput(charLimit, width int) textinput.Model {
	ti := textinput.New()
	ti.Prompt = ""
	ti.CharLimit = charLimit
	ti.Width = width
	ti.PlaceholderStyle = krillDim
	ti.TextStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFFFFF")).Bold(true)
	ti.Cursor.Style = lipgloss.NewStyle().Reverse(true).Bold(true)
	return ti
}

func normalizeKbdVariantLabel(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || v == "(default)" {
		return "default"
	}
	return v
}

func planKbdVariantValue(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || v == "default" || v == "(default)" {
		return ""
	}
	return v
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

func orStr(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}
