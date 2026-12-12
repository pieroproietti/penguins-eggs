package detect

import "fmt"

// BootParams contiene le stringhe e i percorsi necessari al bootloader (GRUB/Syslinux)
// per avviare l'immagine live, generati dal driver initramfs attivo.
type BootParams struct {
	LiveDir       string // Es. "live", "casper", "arch", "manjaro", "LiveOS"
	KernelArgs    string // Es. "boot=live components quiet splash"
	SquashFSName  string // Es. "filesystem.squashfs" o "airootfs.sfs"
	InitramfsName string // Es. "initrd.img" o "initramfs-linux.img"
}

// PackageManager astrae le operazioni sui gestori pacchetti supportati:
// apt (Debian/Ubuntu/Devuan/openKylin), pacman (Arch/Manjaro/Garuda), dnf (Fedora/RHEL) e zypper (openSUSE).
type PackageManager interface {
	// Name restituisce l'identificativo del gestore ("apt", "pacman", "dnf", "zypper").
	Name() string

	// Detect verifica se questo package manager è presente nel filesystem target.
	Detect(rootDir string) bool

	// CleanCache rimuove i pacchetti scaricati e i metadati temporanei prima dello squashfs.
	CleanCache(rootDir string) error

	// IsInstalled controlla se un pacchetto specifico è installato nel sistema.
	IsInstalled(rootDir string, pkgName string) bool

	// Install installa una lista di pacchetti (es. dipendenze live) all'interno del chroot.
	Install(rootDir string, pkgs ...string) error

	// Remove rimuove pacchetti non desiderati nella live (es. installer o tool di build).
	Remove(rootDir string, pkgs ...string) error
}

// InitramfsDriver astrae la creazione dell'immagine di early boot e la configurazione live,
// operando in modo indipendente dal package manager sottostante.
type InitramfsDriver interface {
	// Name restituisce l'identificativo del driver ("live-boot", "casper", "archiso", "miso", "dracut", "openkylin").
	Name() string

	// Detect verifica la presenza degli hook o degli script di questo framework nel filesystem.
	Detect(rootDir string) bool

	// Build genera l'immagine initramfs per la versione del kernel specificata nel percorso di destinazione.
	Build(rootDir string, kernelVersion string, outputPath string) error

	// BootConfig restituisce i percorsi e i parametri del kernel richiesti per il bootloader.
	BootConfig(volumeLabel string) BootParams
}

// SystemProfile aggrega i driver rilevati e lo stato LSM/SELinux del sistema corrente.
type SystemProfile struct {
	PkgManager PackageManager
	Initramfs  InitramfsDriver
	SELinux    SELinuxStatus
}

// BootConfig restituisce i parametri di boot live completi per il profilo rilevato,
// includendo automaticamente `selinux=0` sulla ISO live quando SELinux è attivo.
func (p *SystemProfile) BootConfig(volumeLabel string) BootParams {
	boot := p.Initramfs.BootConfig(volumeLabel)
	return ApplySELinuxBootParams(boot, p.SELinux)
}

// DefaultPackageManagers restituisce i gestori pacchetti supportati nell'ordine canonico.
func DefaultPackageManagers() []PackageManager {
	return []PackageManager{
		&AptManager{},
		&PacmanManager{},
		&DnfManager{},
		&ZypperManager{},
		&ApkManager{},
	}
}

// DefaultInitramfsDrivers restituisce i driver initramfs nell'ordine di priorità:
// le varianti derivate vanno valutate prima dei driver generici della stessa famiglia.
func DefaultInitramfsDrivers() []InitramfsDriver {
	return []InitramfsDriver{
		&OpenKylinDriver{},
		&CasperDriver{},
		&LiveBootDriver{},
		&MisoDriver{},
		&ArchisoDriver{},
		&AlpineDriver{},
		&DracutDriver{},
	}
}

// DetectPackageManager individua il solo gestore pacchetti nel filesystem target
// (utile anche su sistemi vergini dove gli hook initramfs live non sono ancora installati).
func DetectPackageManager(rootDir string, pkgDrivers []PackageManager) (PackageManager, error) {
	for _, p := range pkgDrivers {
		if p.Detect(rootDir) {
			return p, nil
		}
	}
	return nil, fmt.Errorf("nessun package manager supportato rilevato in %s", rootDir)
}

// DetectInitramfsDriver individua il driver initramfs live in ordine di priorità.
func DetectInitramfsDriver(rootDir string, initDrivers []InitramfsDriver) (InitramfsDriver, error) {
	for _, i := range initDrivers {
		if i.Detect(rootDir) {
			return i, nil
		}
	}
	return nil, fmt.Errorf("nessun driver initramfs supportato rilevato in %s", rootDir)
}

// DetectProfile interroga il filesystem in ordine di priorità e associa i driver compatibili.
func DetectProfile(rootDir string, pkgDrivers []PackageManager, initDrivers []InitramfsDriver) (*SystemProfile, error) {
	selectedPkg, err := DetectPackageManager(rootDir, pkgDrivers)
	if err != nil {
		return nil, err
	}

	selectedInit, err := DetectInitramfsDriver(rootDir, initDrivers)
	if err != nil {
		return nil, err
	}

	return &SystemProfile{
		PkgManager: selectedPkg,
		Initramfs:  selectedInit,
		SELinux:    DetectSELinux(rootDir),
	}, nil
}
