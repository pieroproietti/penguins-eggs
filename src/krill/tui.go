package krill

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"

	"penguins-eggs/src/detect"
	"penguins-eggs/src/sys"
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
		"sv_SE.UTF-8", "cs_CZ.UTF-8", "ro_RO.UTF-8", "tr_TR.UTF-8", "uk_UA.UTF-8",
		"ja_JP.UTF-8", "zh_CN.UTF-8",
	}

	krillKbdLayouts = []string{
		"us", "it", "de", "fr", "es", "gb", "pt", "br", "latam", "ch",
		"be", "nl", "pl", "cz", "se", "no", "fi", "dk", "ru", "ua", "tr", "jp",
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
	if meta.InitramfsDriver == "dracut" || detect.IsDracutSystem(rootDir) {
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

// --- TUI INTERATTIVA ZERO-DIPENDENZE ---

type tuiKey int

const (
	keyUnknown tuiKey = iota
	keyUp
	keyDown
	keyLeft
	keyRight
	keyEnter
	keyEsc
	keyTab
	keyBackspace
	keySpace
	keyCtrlC
	keyRune
)

type keyEvent struct {
	kind tuiKey
	ch   rune
}

const (
	pageWelcome = iota
	pageLocation
	pageNetwork
	pageStorage
	pageUsers
	pageSummary
)

type krillTUIState struct {
	opts       KrillOptions
	defaults   SystemDefaults
	meta       LiveMetadata
	squashPath string
	pkgMgr     string
	initDrv    string

	page  int
	focus int
	err   string

	langList []string
	langIdx  int

	regionIdx int
	zoneIdx   int
	kbdList   []string
	kbdIdx    int

	netStatic  bool
	netIface   string
	netAddr    string
	netMask    string
	netGateway string
	netDNS     string

	storageModes   []string
	storageModeIdx int // 0 = erase, 1 = replace
	disks          []DiskInfo
	diskIdx        int
	rootParts      []PartitionInfo
	rootPartIdx    int
	efiParts       []PartitionInfo
	efiPartIdx     int
	homeChoices    []string // ["(nessuna)"] + paths
	homeIdx        int
	fsList         []string
	fsIdx          int
	swapIdx        int

	fullname  string
	login     string
	userPass  string
	rootPass  string
	hostname  string
	autologin bool

	confirmYes bool
}

// RunKrillTUI avvia l'interfaccia testuale interattiva di Krill nel terminale corrente.
func RunKrillTUI(opts KrillOptions) error {
	if opts.Unattended {
		return RunKrillUnattended(opts)
	}

	st, err := initKrillTUIState(opts)
	if err != nil {
		return err
	}

	if opts.DryRun {
		plan, pErr := st.buildPlan()
		if pErr != nil {
			return pErr
		}
		fmt.Printf("[dry-run] TUI Krill pronta: target=%s fs=%s live_mode=%s squashfs=%s\n",
			plan.Device, plan.FsType, plan.LiveMeta.Mode, plan.UnpackSource)
		return nil
	}

	fd := int(os.Stdin.Fd())
	origTermios, isTTY := enableRawMode(fd)
	if !isTTY {
		return fmt.Errorf("krill TUI richiede un terminale interattivo (oppure usa --unattended)")
	}
	restored := false
	restoreTTY := func() {
		if !restored {
			restoreRawMode(fd, origTermios)
			fmt.Print("\033[?25h") // Mostra cursore
			restored = true
		}
	}
	defer restoreTTY()

	fmt.Print("\033[?25l") // Nasconde cursore durante la navigazione TUI

	var finalPlan *InstallPlan
	for {
		st.render()
		ev, readErr := readKeyEvent(os.Stdin)
		if readErr != nil {
			restoreTTY()
			return readErr
		}
		if ev.kind == keyCtrlC {
			restoreTTY()
			fmt.Println("\nInstallazione annullata dall'utente.")
			return nil
		}

		done, cancelled, plan := st.handleKey(ev)
		if cancelled {
			restoreTTY()
			fmt.Println("\nUscita da Krill senza modificare i dischi.")
			return nil
		}
		if done && plan != nil {
			finalPlan = plan
			break
		}
	}

	// Ripristina il terminale canonico prima di eseguire l'installazione reale
	restoreTTY()
	fmt.Print("\033[2J\033[H")
	fmt.Printf("\033[1;33m==> Avvio installazione di %s tramite Krill...\033[0m\n\n", st.defaults.ProductName)

	if err := RunInstall(finalPlan, printTUIProgressBar); err != nil {
		fmt.Println()
		return err
	}

	fmt.Println("\n\033[1;32m==> Installazione completata con successo!\033[0m")
	fmt.Printf("    Rimuovi il supporto live prima del riavvio (log salvato in %s).\n", finalPlan.LogPath)

	if !opts.NoPoweroff {
		fmt.Print("\nRiavviare il sistema adesso? [s/N]: ")
		sc := bufio.NewScanner(os.Stdin)
		if sc.Scan() {
			ans := strings.ToLower(strings.TrimSpace(sc.Text()))
			if ans == "s" || ans == "si" || ans == "sì" || ans == "y" || ans == "yes" {
				if rebootBin, rErr := lookupSystemBin("reboot"); rErr == nil {
					return exec.Command(rebootBin).Run()
				}
			}
		}
	}
	return nil
}

func initKrillTUIState(opts KrillOptions) (*krillTUIState, error) {
	rootDir := opts.RootDir
	if rootDir == "" {
		rootDir = "/"
	}

	squashPath := strings.TrimSpace(opts.SquashPath)
	if squashPath == "" {
		found, err := FindSquashfsPathAt(rootDir)
		if err != nil {
			return nil, err
		}
		squashPath = found
	}

	meta := ReadLiveMetadata(rootDir, squashPath)
	defaults := DetectSystemDefaults(meta.LiveUser)

	disks, allParts, _ := DetectStorage()
	rootParts := CandidateRootPartitions(allParts)
	efiParts := CandidateEFIPartitions(allParts)

	if len(disks) == 0 && len(rootParts) == 0 {
		return nil, fmt.Errorf("nessun disco o partizione disponibile per l'installazione")
	}

	var storageModes []string
	if len(disks) > 0 {
		storageModes = append(storageModes, "Cancella intero disco (Erase Disk)")
	}
	if len(rootParts) > 0 && (!IsUEFI() || runtime.GOARCH == "riscv64" || len(efiParts) > 0) {
		storageModes = append(storageModes, "Sostituisci partizione (Replace Partition)")
	}
	if len(storageModes) == 0 {
		return nil, fmt.Errorf("nessuna modalità di partizionamento valida disponibile (verifica dischi o partizione ESP)")
	}

	langList := ensureInSlice(krillLanguages, defaults.Language)
	kbdList := ensureInSlice(krillKbdLayouts, defaults.KbdLayout)

	// Assicura che la regione/zona rilevata sia selezionata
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
			if !foundTZ {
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

	homeChoices := []string{"(nessuna)"}
	if len(rootParts) > 0 {
		espPath := ""
		if len(efiParts) > 0 {
			espPath = efiParts[0].Path
		}
		for _, hp := range CandidateHomePartitions(allParts, rootParts[0].Path, espPath) {
			homeChoices = append(homeChoices, hp.Path)
		}
	}

	var pkgMgrName, initDrvName string
	if prof, err := detect.DetectProfile(rootDir, detect.DefaultPackageManagers(), detect.DefaultInitramfsDrivers()); err == nil {
		pkgMgrName = prof.PkgManager.Name()
		initDrvName = prof.Initramfs.Name()
	}
	if meta.InitramfsDriver == "dracut" || detect.IsDracutSystem(rootDir) {
		initDrvName = "dracut"
	}

	login := orStr(opts.Login, DefaultKrillUser)
	fullname := orStr(opts.Fullname, login)
	userPass := orStr(opts.UserPass, DefaultKrillPass)
	hostname := orStr(opts.Hostname, defaults.Hostname)

	return &krillTUIState{
		opts:           opts,
		defaults:       defaults,
		meta:           meta,
		squashPath:     squashPath,
		pkgMgr:         pkgMgrName,
		initDrv:        initDrvName,
		page:           pageWelcome,
		langList:       langList,
		langIdx:        indexOfStr(langList, defaults.Language),
		regionIdx:      regIdx,
		zoneIdx:        znIdx,
		kbdList:        kbdList,
		kbdIdx:         indexOfStr(kbdList, defaults.KbdLayout),
		netIface:       orStr(defaults.NetIface, "eth0"),
		netAddr:        defaults.NetAddress,
		netMask:        orStr(defaults.NetNetmask, "255.255.255.0"),
		netGateway:     defaults.NetGateway,
		netDNS:         orStr(defaults.NetDNS, "1.1.1.1"),
		storageModes:   storageModes,
		storageModeIdx: 0,
		disks:          disks,
		diskIdx:        diskIdx,
		rootParts:      rootParts,
		efiParts:       efiParts,
		homeChoices:    homeChoices,
		fsList:         fsList,
		fsIdx:          fsIdx,
		swapIdx:        indexOfStr(krillSwapChoices, orStr(opts.Swap, "none")),
		fullname:       fullname,
		login:          login,
		userPass:       userPass,
		rootPass:       opts.RootPass,
		hostname:       hostname,
		autologin:      true,
	}, nil
}

func (s *krillTUIState) isEraseMode() bool {
	return strings.Contains(s.storageModes[s.storageModeIdx], "Erase")
}

func (s *krillTUIState) maxFocus() int {
	switch s.page {
	case pageWelcome:
		return 0
	case pageLocation:
		return 2 // Region, Zone, Tastiera
	case pageNetwork:
		if s.netStatic {
			return 5 // Metodo, Interfaccia, IP, Netmask, Gateway, DNS
		}
		return 0
	case pageStorage:
		if s.isEraseMode() {
			return 3 // Modalità, Disco, Filesystem, Swap
		}
		if IsUEFI() && runtime.GOARCH != "riscv64" {
			return 4 // Modalità, RootPart, EFI, Home, Filesystem
		}
		return 3 // Modalità, RootPart, Home, Filesystem
	case pageUsers:
		if s.meta.Mode != sys.ModeStandard {
			return 0 // Solo Hostname in modalità clone
		}
		return 5 // Fullname, Login, UserPass, RootPass, Hostname, Autologin
	case pageSummary:
		return 0
	}
	return 0
}

func (s *krillTUIState) handleKey(ev keyEvent) (done bool, cancelled bool, plan *InstallPlan) {
	s.err = ""

	switch ev.kind {
	case keyEsc:
		if s.page > pageWelcome {
			s.page--
			s.focus = 0
			s.confirmYes = false
			return false, false, nil
		}
		return false, true, nil

	case keyUp:
		if s.focus > 0 {
			s.focus--
		}
		return false, false, nil

	case keyDown, keyTab:
		if s.focus < s.maxFocus() {
			s.focus++
		} else if ev.kind == keyTab {
			s.focus = 0
		}
		return false, false, nil

	case keyLeft:
		s.cycleField(-1)
		return false, false, nil

	case keyRight:
		s.cycleField(+1)
		return false, false, nil

	case keySpace:
		if s.page == pageUsers && s.meta.Mode == sys.ModeStandard && s.focus == 5 {
			s.autologin = !s.autologin
			return false, false, nil
		}
		if s.page == pageSummary {
			s.confirmYes = !s.confirmYes
			return false, false, nil
		}
		s.editTextRune(' ')
		return false, false, nil

	case keyBackspace:
		s.editBackspace()
		return false, false, nil

	case keyRune:
		s.editTextRune(ev.ch)
		return false, false, nil

	case keyEnter:
		if s.page < pageSummary {
			if s.focus < s.maxFocus() {
				s.focus++
				return false, false, nil
			}
			if s.page == pageUsers {
				if p, err := s.buildPlan(); err != nil {
					s.err = err.Error()
					return false, false, nil
				} else {
					_ = p
				}
			}
			s.page++
			s.focus = 0
			s.confirmYes = false
			return false, false, nil
		}

		// Pagina Riepilogo
		if !s.confirmYes {
			return false, true, nil
		}
		p, err := s.buildPlan()
		if err != nil {
			s.err = err.Error()
			return false, false, nil
		}
		return true, false, p
	}

	return false, false, nil
}

func (s *krillTUIState) cycleField(delta int) {
	switch s.page {
	case pageWelcome:
		s.langIdx = wrapIdx(s.langIdx+delta, len(s.langList))

	case pageLocation:
		switch s.focus {
		case 0:
			s.regionIdx = wrapIdx(s.regionIdx+delta, len(krillTimezones))
			s.zoneIdx = 0
		case 1:
			s.zoneIdx = wrapIdx(s.zoneIdx+delta, len(krillTimezones[s.regionIdx].Zones))
		case 2:
			s.kbdIdx = wrapIdx(s.kbdIdx+delta, len(s.kbdList))
		}

	case pageNetwork:
		if s.focus == 0 {
			s.netStatic = !s.netStatic
		}

	case pageStorage:
		if s.focus == 0 {
			s.storageModeIdx = wrapIdx(s.storageModeIdx+delta, len(s.storageModes))
			return
		}
		if s.isEraseMode() {
			switch s.focus {
			case 1:
				s.diskIdx = wrapIdx(s.diskIdx+delta, len(s.disks))
			case 2:
				s.fsIdx = wrapIdx(s.fsIdx+delta, len(s.fsList))
			case 3:
				s.swapIdx = wrapIdx(s.swapIdx+delta, len(krillSwapChoices))
			}
		} else {
			if IsUEFI() && runtime.GOARCH != "riscv64" {
				switch s.focus {
				case 1:
					s.rootPartIdx = wrapIdx(s.rootPartIdx+delta, len(s.rootParts))
				case 2:
					s.efiPartIdx = wrapIdx(s.efiPartIdx+delta, len(s.efiParts))
				case 3:
					s.homeIdx = wrapIdx(s.homeIdx+delta, len(s.homeChoices))
				case 4:
					s.fsIdx = wrapIdx(s.fsIdx+delta, len(s.fsList))
				}
			} else {
				switch s.focus {
				case 1:
					s.rootPartIdx = wrapIdx(s.rootPartIdx+delta, len(s.rootParts))
				case 2:
					s.homeIdx = wrapIdx(s.homeIdx+delta, len(s.homeChoices))
				case 3:
					s.fsIdx = wrapIdx(s.fsIdx+delta, len(s.fsList))
				}
			}
		}

	case pageUsers:
		if s.meta.Mode == sys.ModeStandard && s.focus == 5 {
			s.autologin = !s.autologin
		}

	case pageSummary:
		s.confirmYes = !s.confirmYes
	}
}

func (s *krillTUIState) activeTextPtr() *string {
	switch s.page {
	case pageNetwork:
		if !s.netStatic {
			return nil
		}
		switch s.focus {
		case 1:
			return &s.netIface
		case 2:
			return &s.netAddr
		case 3:
			return &s.netMask
		case 4:
			return &s.netGateway
		case 5:
			return &s.netDNS
		}
	case pageUsers:
		if s.meta.Mode != sys.ModeStandard {
			return &s.hostname
		}
		switch s.focus {
		case 0:
			return &s.fullname
		case 1:
			return &s.login
		case 2:
			return &s.userPass
		case 3:
			return &s.rootPass
		case 4:
			return &s.hostname
		}
	}
	return nil
}

func (s *krillTUIState) editTextRune(ch rune) {
	ptr := s.activeTextPtr()
	if ptr == nil || ch < 32 {
		return
	}
	if len(*ptr) < 64 {
		*ptr += string(ch)
	}
}

func (s *krillTUIState) editBackspace() {
	ptr := s.activeTextPtr()
	if ptr == nil || len(*ptr) == 0 {
		return
	}
	_, sz := utf8.DecodeLastRuneInString(*ptr)
	*ptr = (*ptr)[:len(*ptr)-sz]
}

func (s *krillTUIState) buildPlan() (*InstallPlan, error) {
	netType := "dhcp"
	if s.netStatic {
		netType = "static"
	}

	plan := &InstallPlan{
		TableType:           DefaultTableType(),
		FsType:              s.fsList[s.fsIdx],
		Swap:                krillSwapChoices[s.swapIdx],
		UnpackSource:        s.squashPath,
		LiveMeta:            s.meta,
		Fullname:            strings.TrimSpace(s.fullname),
		Login:               strings.TrimSpace(s.login),
		UserPass:            s.userPass,
		RootPass:            s.rootPass,
		Hostname:            strings.TrimSpace(s.hostname),
		Autologin:           s.autologin,
		Groups:              s.defaults.UserGroups,
		Language:            s.langList[s.langIdx],
		Region:              krillTimezones[s.regionIdx].Region,
		Zone:                krillTimezones[s.regionIdx].Zones[s.zoneIdx],
		KbdModel:            s.defaults.KbdModel,
		KbdLayout:           s.kbdList[s.kbdIdx],
		NetType:             netType,
		NetIface:            strings.TrimSpace(s.netIface),
		NetAddress:          strings.TrimSpace(s.netAddr),
		NetNetmask:          strings.TrimSpace(s.netMask),
		NetGateway:          strings.TrimSpace(s.netGateway),
		NetDNS:              strings.TrimSpace(s.netDNS),
		DistroID:            s.defaults.DistroID,
		PkgManagerName:      s.pkgMgr,
		InitramfsDriverName: s.initDrv,
		TargetRoot:          DefaultKrillTarget,
		LogPath:             DefaultKrillLog,
	}

	if s.isEraseMode() {
		plan.Mode = "erase"
		plan.Device = s.disks[s.diskIdx].Path
	} else {
		plan.Mode = "replace"
		rp := s.rootParts[s.rootPartIdx]
		plan.TargetPartition = rp.Path
		plan.Device = rp.Disk
		if IsUEFI() && runtime.GOARCH != "riscv64" && len(s.efiParts) > 0 {
			plan.EspPartition = s.efiParts[s.efiPartIdx].Path
		}
		if s.homeIdx > 0 && s.homeIdx < len(s.homeChoices) {
			plan.HomePartition = s.homeChoices[s.homeIdx]
		}
	}

	if err := ValidatePlan(plan); err != nil {
		return nil, err
	}
	return plan, nil
}

func (s *krillTUIState) render() {
	var b strings.Builder
	b.WriteString("\033[2J\033[H")

	ver := s.opts.AppVersion
	if ver == "" {
		ver = "devel"
	}
	stepNames := []string{"1.Benvenuto", "2.Localizzazione", "3.Rete", "4.Disco", "5.Utente", "6.Riepilogo"}
	var nav []string
	for i, name := range stepNames {
		if i == s.page {
			nav = append(nav, "\033[1;33m["+name+"]\033[0m")
		} else {
			nav = append(nav, "\033[90m"+name+"\033[0m")
		}
	}

	b.WriteString(fmt.Sprintf("\033[1;36mpenguins-eggs %s — Krill System Installer\033[0m  (%s | %s)\r\n",
		ver, s.defaults.ProductName, firmwareLabel()))
	b.WriteString(strings.Join(nav, "  ") + "\r\n")
	b.WriteString(strings.Repeat("─", 76) + "\r\n\r\n")

	row := func(idx int, label, val string) {
		cursor := "  "
		styleOn, styleOff := "", ""
		if s.focus == idx {
			cursor = "\033[1;33m▶ \033[0m"
			styleOn = "\033[1;37m"
			styleOff = "\033[0m"
		}
		b.WriteString(fmt.Sprintf("%s%-24s %s%s%s\r\n", cursor, label+":", styleOn, val, styleOff))
	}

	switch s.page {
	case pageWelcome:
		b.WriteString("Benvenuto nell'installatore di sistema \033[1mKrill\033[0m.\r\n\r\n")
		b.WriteString(fmt.Sprintf("  Distribuzione:          %s (%s)\r\n", s.defaults.ProductName, runtime.GOARCH))
		b.WriteString(fmt.Sprintf("  Modalità immagine:      %s\r\n", s.meta.Mode))
		b.WriteString(fmt.Sprintf("  Immagine SquashFS:      %s\r\n", s.squashPath))
		b.WriteString(fmt.Sprintf("  Firmware rilevato:      %s (tabella %s)\r\n\r\n", firmwareLabel(), DefaultTableType()))
		row(0, "Lingua di sistema", "◀ "+s.langList[s.langIdx]+" ▶")

	case pageLocation:
		b.WriteString("Seleziona fuso orario e layout della tastiera:\r\n\r\n")
		row(0, "Regione", "◀ "+krillTimezones[s.regionIdx].Region+" ▶")
		row(1, "Fuso orario", "◀ "+krillTimezones[s.regionIdx].Zones[s.zoneIdx]+" ▶")
		row(2, "Layout tastiera", "◀ "+s.kbdList[s.kbdIdx]+" ▶")

	case pageNetwork:
		b.WriteString("Configurazione di rete del sistema installato:\r\n\r\n")
		netModeLabel := "DHCP (automatico)"
		if s.netStatic {
			netModeLabel = "IPv4 Statico"
		}
		row(0, "Metodo IPv4", "◀ "+netModeLabel+" ▶")
		if s.netStatic {
			row(1, "Interfaccia", "["+s.netIface+"]")
			row(2, "Indirizzo IP", "["+s.netAddr+"]")
			row(3, "Netmask", "["+s.netMask+"]")
			row(4, "Gateway", "["+s.netGateway+"]")
			row(5, "DNS", "["+s.netDNS+"]")
		}

	case pageStorage:
		b.WriteString("Seleziona destinazione e filesystem per l'installazione:\r\n\r\n")
		row(0, "Modalità disco", "◀ "+s.storageModes[s.storageModeIdx]+" ▶")
		if s.isEraseMode() {
			d := s.disks[s.diskIdx]
			row(1, "Disco di destinazione", "◀ "+d.Label()+" ▶")
			row(2, "Filesystem root", "◀ "+s.fsList[s.fsIdx]+" ▶")
			row(3, "Swap", "◀ "+krillSwapChoices[s.swapIdx]+" ▶")
			b.WriteString(fmt.Sprintf("\r\n  \033[1;31mATTENZIONE:\033[0m L'intero disco %s verrà riformattato (%s).\r\n", d.Path, DefaultTableType()))
		} else {
			rp := s.rootParts[s.rootPartIdx]
			row(1, "Partizione Root (/)", "◀ "+rp.DisplayString()+" ▶")
			nextIdx := 2
			if IsUEFI() && runtime.GOARCH != "riscv64" {
				ep := s.efiParts[s.efiPartIdx]
				row(nextIdx, "Partizione EFI (ESP)", "◀ "+ep.DisplayString()+" ▶")
				nextIdx++
			}
			row(nextIdx, "Partizione /home", "◀ "+s.homeChoices[s.homeIdx]+" ▶")
			row(nextIdx+1, "Filesystem Root", "◀ "+s.fsList[s.fsIdx]+" ▶")
		}

	case pageUsers:
		if s.meta.Mode != sys.ModeStandard {
			b.WriteString("Immagine in modalità \033[1mclone\033[0m: gli account utente e /home verranno preservati.\r\n\r\n")
			row(0, "Hostname", "["+s.hostname+"]")
		} else {
			b.WriteString("Configura l'account amministratore principale e il nome host:\r\n\r\n")
			autoBox := "[ ] No"
			if s.autologin {
				autoBox = "[x] Sì"
			}
			rootMask := maskPassword(s.rootPass)
			if s.rootPass == "" {
				rootMask = "(uguale alla password utente)"
			}
			row(0, "Nome completo", "["+s.fullname+"]")
			row(1, "Nome utente (login)", "["+s.login+"]")
			row(2, "Password utente", "["+maskPassword(s.userPass)+"]")
			row(3, "Password root", "["+rootMask+"]")
			row(4, "Hostname", "["+s.hostname+"]")
			row(5, "Login automatico", "◀ "+autoBox+" ▶")
		}

	case pageSummary:
		b.WriteString("\033[1mRiepilogo del piano di installazione:\033[0m\r\n\r\n")
		if s.isEraseMode() {
			d := s.disks[s.diskIdx]
			b.WriteString(fmt.Sprintf("  \033[41;97m CANCELLA DISCO: %s (%s) — TUTTI I DATI SARANNO ELIMINATI \033[0m\r\n", d.Path, d.Size))
			b.WriteString(fmt.Sprintf("  Layout:         %s | Filesystem: %s | Swap: %s\r\n",
				DefaultTableType(), s.fsList[s.fsIdx], krillSwapChoices[s.swapIdx]))
		} else {
			rp := s.rootParts[s.rootPartIdx]
			b.WriteString(fmt.Sprintf("  \033[41;97m FORMATTA PARTIZIONE ROOT: %s (%s) \033[0m\r\n", rp.Path, s.fsList[s.fsIdx]))
			if IsUEFI() && runtime.GOARCH != "riscv64" && len(s.efiParts) > 0 {
				b.WriteString(fmt.Sprintf("  ESP UEFI:       %s\r\n", s.efiParts[s.efiPartIdx].Path))
			}
		}
		b.WriteString(fmt.Sprintf("  Localizzazione: %s | %s/%s | tastiera %s\r\n",
			s.langList[s.langIdx],
			krillTimezones[s.regionIdx].Region,
			krillTimezones[s.regionIdx].Zones[s.zoneIdx],
			s.kbdList[s.kbdIdx]))
		if s.meta.Mode == sys.ModeStandard {
			b.WriteString(fmt.Sprintf("  Account:        %s (hostname: %s, autologin: %v)\r\n", s.login, s.hostname, s.autologin))
		} else {
			b.WriteString(fmt.Sprintf("  Account:        preservati da clone (hostname: %s)\r\n", s.hostname))
		}
		b.WriteString("\r\n")

		noBtn := "  [ Annulla ]  "
		yesBtn := "  [ CONFERMA E INSTALLA ]  "
		if !s.confirmYes {
			noBtn = "\033[7;1m" + noBtn + "\033[0m"
		} else {
			yesBtn = "\033[41;97;1m" + yesBtn + "\033[0m"
		}
		b.WriteString("  Procedere con l'installazione?   " + noBtn + "   " + yesBtn + "\r\n")
	}

	if s.err != "" {
		b.WriteString(fmt.Sprintf("\r\n\033[1;31mErrore: %s\033[0m\r\n", s.err))
	}

	b.WriteString("\r\n" + strings.Repeat("─", 76) + "\r\n")
	b.WriteString("\033[90m↑/↓: Campo | ←/→: Valore | Invio: Avanti | Esc: Indietro | Ctrl+C: Esci\033[0m")
	os.Stdout.WriteString(b.String())
}

// --- RAW TERMINAL IOCTL (PURA STDLIB LINUX, CGO_ENABLED=0) ---

func enableRawMode(fd int) (syscall.Termios, bool) {
	var orig syscall.Termios
	_, _, errno := syscall.Syscall6(
		syscall.SYS_IOCTL,
		uintptr(fd),
		uintptr(syscall.TCGETS),
		uintptr(unsafe.Pointer(&orig)),
		0, 0, 0,
	)
	if errno != 0 {
		return orig, false
	}

	raw := orig
	raw.Iflag &^= syscall.BRKINT | syscall.ICRNL | syscall.INPCK | syscall.ISTRIP | syscall.IXON
	raw.Oflag &^= syscall.OPOST
	raw.Cflag |= syscall.CS8
	raw.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.IEXTEN | syscall.ISIG
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0

	_, _, errno = syscall.Syscall6(
		syscall.SYS_IOCTL,
		uintptr(fd),
		uintptr(syscall.TCSETS),
		uintptr(unsafe.Pointer(&raw)),
		0, 0, 0,
	)
	return orig, errno == 0
}

func restoreRawMode(fd int, orig syscall.Termios) {
	_, _, _ = syscall.Syscall6(
		syscall.SYS_IOCTL,
		uintptr(fd),
		uintptr(syscall.TCSETS),
		uintptr(unsafe.Pointer(&orig)),
		0, 0, 0,
	)
}

func readKeyEvent(f *os.File) (keyEvent, error) {
	var buf [8]byte
	n, err := f.Read(buf[:])
	if err != nil {
		return keyEvent{}, err
	}
	if n == 0 {
		return keyEvent{kind: keyUnknown}, nil
	}

	switch buf[0] {
	case 3: // Ctrl+C
		return keyEvent{kind: keyCtrlC}, nil
	case '\r', '\n':
		return keyEvent{kind: keyEnter}, nil
	case '\t':
		return keyEvent{kind: keyTab}, nil
	case 127, 8:
		return keyEvent{kind: keyBackspace}, nil
	case ' ':
		return keyEvent{kind: keySpace, ch: ' '}, nil
	case 0x1b:
		if n == 1 {
			return keyEvent{kind: keyEsc}, nil
		}
		if n >= 3 && (buf[1] == '[' || buf[1] == 'O') {
			switch buf[2] {
			case 'A':
				return keyEvent{kind: keyUp}, nil
			case 'B':
				return keyEvent{kind: keyDown}, nil
			case 'C':
				return keyEvent{kind: keyRight}, nil
			case 'D':
				return keyEvent{kind: keyLeft}, nil
			case 'Z': // Shift+Tab
				return keyEvent{kind: keyUp}, nil
			}
		}
		return keyEvent{kind: keyEsc}, nil
	}

	r, _ := utf8.DecodeRune(buf[:n])
	if r != utf8.RuneError {
		return keyEvent{kind: keyRune, ch: r}, nil
	}
	return keyEvent{kind: keyUnknown}, nil
}

// --- PROGRESS & HELPERS ---

func printConsoleProgress(ev ProgressEvent) {
	fmt.Printf("[Krill %2d/%2d] %s\n", ev.Step, ev.Total, ev.Message)
}

func printTUIProgressBar(ev ProgressEvent) {
	const width = 28
	filled := 0
	if ev.Total > 0 {
		filled = (ev.Step * width) / ev.Total
	}
	if filled > width {
		filled = width
	}
	bar := strings.Repeat("#", filled) + strings.Repeat("-", width-filled)
	pct := 0
	if ev.Total > 0 {
		pct = (ev.Step * 100) / ev.Total
	}
	fmt.Printf("  [%s] %3d%% (%d/%d) %s\n", bar, pct, ev.Step, ev.Total, ev.Message)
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
		return ""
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
