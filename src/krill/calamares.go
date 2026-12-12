package krill

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"penguins-eggs/src/census"
	"penguins-eggs/src/detect"
	"penguins-eggs/src/sys"
)

const (
	DefaultCalamaresConfigDir = "/etc/penguins-eggs.d/installer.d"
	DefaultCalamaresLog       = "/var/log/calamares-install.log"
)

// CalamaresOptions configura la generazione dell'ambiente Calamares e il suo avvio.
type CalamaresOptions struct {
	ConfigDir  string // Default: /etc/penguins-eggs.d/installer.d
	LogPath    string // Default: /var/log/calamares-install.log
	SquashPath string // Se vuoto, rilevato automaticamente tramite FindSquashfsPathAt
	EggsBinary string // Percorso eseguibile eggs per il modulo finalizer (default: auto / /usr/bin/eggs)
	AppVersion string // Versione di eggs mostrata nel branding
	Anonymous  bool   // Disattiva la telemetria anonima census (--anonymous)
	RootDir    string // Default: "/"
}

// SetupCalamaresConfig genera dinamicamente l'intera directory di configurazione
// /etc/penguins-eggs.d/installer.d compatibile con Calamares 3.2 e 3.3, adattandosi
// automaticamente a UEFI/BIOS, systemd/SysVinit e modalità standard/clone.
func SetupCalamaresConfig(opts CalamaresOptions) error {
	rootDir := opts.RootDir
	if rootDir == "" {
		rootDir = "/"
	}
	configDir := opts.ConfigDir
	if configDir == "" {
		configDir = DefaultCalamaresConfigDir
	}
	appVer := strings.TrimSpace(opts.AppVersion)
	if appVer == "" {
		appVer = "devel"
	}

	squashPath := strings.TrimSpace(opts.SquashPath)
	if squashPath == "" {
		found, err := FindSquashfsPathAt(rootDir)
		if err != nil {
			return err
		}
		squashPath = found
	}

	meta := ReadLiveMetadata(rootDir, squashPath)
	defaults := DetectSystemDefaults(meta.LiveUser)

	_ = os.RemoveAll(configDir)
	for _, sub := range []string{"modules", "branding/eggs", "qml"} {
		if err := os.MkdirAll(filepath.Join(configDir, sub), 0755); err != nil {
			return fmt.Errorf("creazione directory %s: %w", sub, err)
		}
	}

	// Link QML richiesto da Calamares 3.3 / Qt6 se presente sul sistema
	qmlSrc := filepath.Join(rootDir, "usr/share/calamares/qml/calamares")
	if st, err := os.Stat(qmlSrc); err == nil && st.IsDir() {
		_ = os.Symlink("/usr/share/calamares/qml/calamares", filepath.Join(configDir, "qml/calamares"))
	}

	// 1. Risolve l'eseguibile `eggs` che Calamares invocherà a fine installazione (`eggs sysinstall --finalize`)
	eggsBin := resolveEggsBinary(opts.EggsBinary)

	// 2. Branding (con overlay opzionale da /etc/penguins-eggs.d/branding e fallback PNG in pura stdlib)
	if err := writeCalamaresBranding(rootDir, filepath.Join(configDir, "branding/eggs"), defaults, appVer); err != nil {
		return err
	}

	// 3. Moduli Calamares
	modulesDir := filepath.Join(configDir, "modules")
	today := time.Now().Format("2006-01-02")
	tableType := DefaultTableType()
	availFS := AvailableFilesystems()

	if err := writeCalamaresModules(rootDir, modulesDir, eggsBin, squashPath, today, tableType, availFS, defaults, meta, opts.Anonymous); err != nil {
		return err
	}

	// 4. settings.conf (omette users/removeuser/displaymanager in modalità clone)
	settingsContent := buildCalamaresSettings(configDir, meta.Mode)
	if err := os.WriteFile(filepath.Join(configDir, "settings.conf"), []byte(settingsContent), 0644); err != nil {
		return fmt.Errorf("scrittura settings.conf: %w", err)
	}

	return nil
}

// RunCalamares prepara la configurazione in /etc/penguins-eggs.d/installer.d e avvia la GUI Calamares.
func RunCalamares(opts CalamaresOptions) error {
	if opts.ConfigDir == "" {
		opts.ConfigDir = DefaultCalamaresConfigDir
	}
	if opts.LogPath == "" {
		opts.LogPath = DefaultCalamaresLog
	}

	calamaresBin, err := lookupSystemBin("calamares")
	if err != nil {
		return fmt.Errorf("eseguibile calamares non trovato: %w", err)
	}

	if err := SetupCalamaresConfig(opts); err != nil {
		return fmt.Errorf("preparazione configurazione Calamares: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(opts.LogPath), 0755); err != nil {
		return err
	}
	logFile, err := os.Create(opts.LogPath)
	if err != nil {
		return fmt.Errorf("impossibile creare log %s: %w", opts.LogPath, err)
	}
	defer logFile.Close()

	_ = os.Remove(census.CalamaresCensusMarker)

	fmt.Printf("==> Avvio installer grafico Calamares (log: %s)...\n", opts.LogPath)
	cmd := exec.Command(calamaresBin, "-d", "-D", "8", "-c", opts.ConfigDir+"/")
	env := append(os.Environ(), "EGGS_VERSION="+strings.TrimSpace(opts.AppVersion))
	if opts.Anonymous {
		env = append(env, "EGGS_ANONYMOUS=1")
	}
	cmd.Env = env
	mw := io.MultiWriter(os.Stdout, logFile)
	cmd.Stdout = mw
	cmd.Stderr = mw

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("installazione Calamares interrotta: %w (dettagli in %s)", err, opts.LogPath)
	}

	if _, err := os.Stat(census.CalamaresCensusMarker); os.IsNotExist(err) {
		DispatchSysinstallCensus("", opts.SquashPath, opts.AppVersion, opts.Anonymous)
	}
	return nil
}

func writeCalamaresBranding(rootDir, brandingDir string, defaults SystemDefaults, appVer string) error {
	// Applica eventuali asset di branding preinstallati sul sistema o da una ricetta chef
	for _, cand := range []string{
		filepath.Join(rootDir, "etc/penguins-eggs.d/branding.default/calamares/branding"),
		filepath.Join(rootDir, "etc/penguins-eggs.d/branding/calamares/branding"),
		filepath.Join(rootDir, "etc/penguins-eggs.d/branding/calamares"),
		filepath.Join(rootDir, "usr/share/penguins-eggs/branding/calamares"),
	} {
		if st, err := os.Stat(cand); err == nil && st.IsDir() {
			_ = copyDirFlatOrRecursive(cand, brandingDir)
		}
	}

	// Assicura che logo.png e welcome.png esistano sempre (generati in Go puro se assenti)
	logoPath := filepath.Join(brandingDir, "logo.png")
	if !pathExists(logoPath) {
		if err := writeSolidPNG(logoPath, 64, 64, color.RGBA{R: 0xD3, G: 0x54, B: 0x00, A: 0xFF}); err != nil {
			return err
		}
	}
	welcomePath := filepath.Join(brandingDir, "welcome.png")
	if !pathExists(welcomePath) {
		if err := writeSolidPNG(welcomePath, 320, 160, color.RGBA{R: 0x29, G: 0x2F, B: 0x34, A: 0xFF}); err != nil {
			return err
		}
	}

	showQmlPath := filepath.Join(brandingDir, "show.qml")
	if !pathExists(showQmlPath) {
		qml := `import QtQuick 2.0;
import calamares.slideshow 1.0;

Presentation
{
    id: presentation

    Slide {
        Rectangle {
            anchors.fill: parent
            color: "#292F34"
            Text {
                anchors.centerIn: parent
                color: "#C59B27"
                font.pixelSize: 22
                font.bold: true
                horizontalAlignment: Text.Center
                text: "penguins-eggs\nInstallazione del sistema in corso..."
            }
        }
    }
}
`
		if err := os.WriteFile(showQmlPath, []byte(qml), 0644); err != nil {
			return err
		}
	}

	// Se un vendor ha depositato il proprio branding.desc già pronto, lo rispettiamo
	descPath := filepath.Join(brandingDir, "branding.desc")
	if pathExists(descPath) {
		return nil
	}

	osInfo := readOSRelease(rootDir)
	homeURL := osInfo["HOME_URL"]
	if homeURL == "" {
		homeURL = "https://penguins-eggs.net/"
	}
	supportURL := osInfo["SUPPORT_URL"]
	if supportURL == "" {
		supportURL = "https://github.com/pieroproietti/penguins-eggs/issues/"
	}
	bugURL := osInfo["BUG_REPORT_URL"]
	if bugURL == "" {
		bugURL = supportURL
	}
	bootEntry := osInfo["NAME"]
	if bootEntry == "" {
		bootEntry = defaults.ProductName
	}

	fullVer := "penguins-eggs " + appVer
	upperProd := strings.ToUpper(defaults.ProductName)
	lowerProd := strings.ToLower(defaults.ProductName)

	desc := fmt.Sprintf(`---
componentName: eggs

images:
  productIcon:    "logo.png"
  productLogo:    "logo.png"
  productWelcome: "welcome.png"

slideshow:       "show.qml"
slideshowAPI:    1

strings:
  productName:         %q
  shortProductName:    %q
  version:             %q
  shortVersion:        %q
  versionedName:       %q
  shortVersionedName:  %q
  bootloaderEntryName: %q
  productUrl:          %q
  supportUrl:          %q
  knownIssuesUrl:      %q
  releaseNotesUrl:     %q

style:
  SidebarBackground:        "#292F34"
  sidebarBackground:        "#292F34"
  SidebarBackgroundCurrent: "#D35400"
  sidebarBackgroundCurrent: "#D35400"
  SidebarText:              "#FFFFFF"
  sidebarText:              "#FFFFFF"
  SidebarTextCurrent:       "#292F34"
  sidebarTextCurrent:       "#292F34"

welcomeStyleCalamares: true
`,
		upperProd,
		lowerProd,
		fullVer,
		appVer,
		fmt.Sprintf("%s (%s)", lowerProd, fullVer),
		fmt.Sprintf("%s %s", upperProd, fullVer),
		bootEntry,
		homeURL,
		supportURL,
		bugURL,
		homeURL,
	)

	return os.WriteFile(descPath, []byte(desc), 0644)
}

func writeCalamaresModules(
	rootDir string,
	modulesDir string,
	eggsBin string,
	squashPath string,
	today string,
	tableType string,
	availFS []string,
	defaults SystemDefaults,
	meta LiveMetadata,
	anonymous bool,
) error {
	hasBtrfs := false
	var quotedFS []string
	for _, fs := range availFS {
		quotedFS = append(quotedFS, fmt.Sprintf("%q", fs))
		if fs == "btrfs" {
			hasBtrfs = true
		}
	}
	if len(quotedFS) == 0 {
		quotedFS = []string{`"ext4"`}
	}

	btrfsBlock := ""
	if hasBtrfs {
		btrfsBlock = `
btrfs:
  - mountPoint: /
    subvolume: /@
  - mountPoint: /home
    subvolume: /@home
  - mountPoint: /var/cache
    subvolume: /@cache
  - mountPoint: /var/log
    subvolume: /@log
`
	}

	partitionConf := fmt.Sprintf(`---
# partition.conf - generato da penguins-eggs (%s)
defaultPartitionTableType: %s
defaultFileSystemType: "ext4"
availableFileSystemTypes: [%s]

efi:
  mountPoint: "/boot/efi"
  recommendedSize: 512MiB
  minimumSize: 32MiB
  label: "efi"

userSwapChoices:
  - none
  - small
  - suspend
  - file

swapPartitionName: swap
luksGeneration: luks1
drawNestedPartitions: false
alwaysShowPartitionLabels: true
initialPartitioningChoice: none
initialSwapChoice: none

lvm:
  enable: false

partitionLayout:
  - name: "root"
    filesystem: unknown
    mountPoint: "/"
    size: 100%%
%s`, today, tableType, strings.Join(quotedFS, ", "), btrfsBlock)

	var mountConf string
	if detectCalamaresBranch() == "3.2" {
		mountConf = fmt.Sprintf(`---
# mount.conf (Calamares 3.2.x) - generato da penguins-eggs (%s)
extraMounts:
  - device: proc
    fs: proc
    mountPoint: /proc
  - device: sys
    fs: sysfs
    mountPoint: /sys
  - device: /dev
    mountPoint: /dev
    options: bind
  - device: tmpfs
    fs: tmpfs
    mountPoint: /run

extraMountsEfi:
  - device: efivarfs
    fs: efivarfs
    mountPoint: /sys/firmware/efi/efivars
`, today)
	} else {
		mountConf = fmt.Sprintf(`---
# mount.conf (Calamares 3.3.x) - generato da penguins-eggs (%s)
extraMounts:
  - device: proc
    fs: proc
    mountPoint: /proc
  - device: sys
    fs: sysfs
    mountPoint: /sys
  - device: /dev
    mountPoint: /dev
    options:
      - bind
  - device: tmpfs
    fs: tmpfs
    mountPoint: /run
  - device: /run/udev
    mountPoint: /run/udev
    options:
      - bind
  - device: efivarfs
    fs: efivarfs
    mountPoint: /sys/firmware/efi/efivars
    efi: true

btrfsSubvolumes:
  - mountPoint: /
    subvolume: /@
  - mountPoint: /home
    subvolume: /@home
  - mountPoint: /var/cache
    subvolume: /@cache
  - mountPoint: /var/log
    subvolume: /@log

btrfsSwapSubvol: /@swap

mountOptions:
  - filesystem: default
    options:
      - defaults
  - filesystem: efi
    options:
      - defaults
      - umask=0077
  - filesystem: btrfs
    options:
      - defaults
      - compress=zstd:1
    ssdOptions:
      - discard=async
    hddOptions:
      - autodefrag
  - filesystem: btrfs_swap
    options:
      - defaults
      - noatime
`, today)
	}

	var groupsYAML strings.Builder
	for _, g := range defaults.UserGroups {
		groupsYAML.WriteString("  - " + g + "\n")
	}
	if groupsYAML.Len() == 0 {
		groupsYAML.WriteString("  - users\n")
	}

	usersConf := fmt.Sprintf(`---
# users.conf - generato da penguins-eggs (%s)
defaultGroups:
%ssudoersGroup: %s
sudoersConfigureWithGroup: false

allowWeakPasswords: true
allowWeakPasswordsDefault: true

passwordRequirements:
  minLength: -1
  maxLength: -1
  libpwquality:
    - minlen=0
    - minclass=0
    - dictcheck=0
    - usercheck=0

user:
  shell: /bin/bash
  forbidden_names: [ root, nobody ]
  home_permissions: "0700"

hostname:
  location: EtcFile
  writeHostsFile: true
  template: %q
`, today, groupsYAML.String(), defaults.AdminGroup, defaults.Hostname)

	liveUser := meta.LiveUser
	if liveUser == "" {
		liveUser = "live"
	}
	removeuserConf := fmt.Sprintf("---\nusername: %s\n", liveUser)

	unpackfsConf := fmt.Sprintf(`---
unpack:
  - source: %q
    sourcefs: "squashfs"
    destination: ""
`, squashPath)

	useSystemd := pathExists(filepath.Join(rootDir, "run/systemd/private"))
	var machineIDConf string
	if useSystemd {
		machineIDConf = `---
systemd: true
dbus: true
symlink: true
entropy-copy: true
entropy-files:
  - /var/lib/urandom/random-seed
  - /var/lib/systemd/random-seed
`
	} else {
		machineIDConf = `---
systemd: false
dbus: true
symlink: false
entropy-copy: false
`
	}

	region := defaults.Region
	if region == "" {
		region = "Europe"
	}
	zone := defaults.Zone
	if zone == "" {
		zone = "Rome"
	}
	localeConf := fmt.Sprintf(`---
region: %s
zone: %s
geoip:
  style: json
  url: https://geoip.kde.org/v1/calamares
  selector: ''
`, region, zone)

	liveMedium := DetectLiveMediumAt(rootDir)
	usesDracut := !detect.PrefersInitramfsTools(rootDir) && (meta.InitramfsDriver == "dracut" ||
		detect.IsDracutSystem(rootDir) ||
		strings.HasSuffix(filepath.ToSlash(liveMedium), "/run/initramfs/live") ||
		strings.Contains(filepath.ToSlash(squashPath), "/run/initramfs/live/"))

	crypttabOpts := "luks,keyscript=/bin/cat"
	if usesDracut || (!hasTargetBin(rootDir, "update-initramfs") && !hasTargetBin(rootDir, "mkinitramfs")) {
		// Su dracut / systemd-cryptsetup (Garuda, Fedora, openSUSE, Arch) keyscript=/bin/cat
		// non è supportato (è specifico di Debian initramfs-tools).
		crypttabOpts = "luks"
	}

	finalizerCmd := fmt.Sprintf("%s sysinstall --finalize --target-root @@ROOT@@", eggsBin)
	if usesDracut {
		finalizerCmd = fmt.Sprintf("%s sysinstall --finalize --initramfs dracut --target-root @@ROOT@@", eggsBin)
	}
	if anonymous {
		finalizerCmd += " --anonymous"
	}

	files := map[string]string{
		"welcome.conf": `---
showSupportUrl: true
showKnownIssuesUrl: true
showReleaseNotesUrl: true
requirements:
  requiredStorage: 8
  requiredRam: 1
  check:
    - storage
    - ram
    - power
    - root
  required:
    - storage
    - ram
    - root
`,
		"locale.conf":     localeConf,
		"keyboard.conf":   "---\n",
		"partition.conf":  partitionConf,
		"mount.conf":      mountConf,
		"unpackfs.conf":   unpackfsConf,
		"machineid.conf":  machineIDConf,
		"users.conf":      usersConf,
		"removeuser.conf": removeuserConf,
		"fstab.conf": fmt.Sprintf(`---
mountOptions:
  default: defaults,noatime
  btrfs: defaults
ssdExtraMountOptions:
  ext4: discard
  jfs: discard
  xfs: discard
  swap: discard
  btrfs: discard,compress=lzo
crypttabOptions: %s
`, crypttabOpts),
		"displaymanager.conf": `---
displaymanagers:
  - gdm
  - greetd
  - lightdm
  - lxdm
  - mdm
  - plasmalogin
  - sddm
  - slim

basicSetup: false
`,
		"shellprocess_eggs-finalizer.conf": fmt.Sprintf(`---
i18n:
  name: "Finalizzazione sistema, initramfs e bootloader (penguins-eggs)..."

dontChroot: true
timeout: 600
script:
  - %q
`, finalizerCmd),
		"umount.conf": "---\n",
		"finished.conf": `---
restartNowEnabled: true
restartNowChecked: true
restartNowCommand: reboot
`,
	}

	for name, content := range files {
		if err := os.WriteFile(filepath.Join(modulesDir, name), []byte(content), 0644); err != nil {
			return fmt.Errorf("scrittura modulo %s: %w", name, err)
		}
	}
	return nil
}

func buildCalamaresSettings(configDir string, mode sys.RemasterMode) string {
	brandingSearch := filepath.Join(configDir, "branding")

	showUsers := "      - users\n"
	execRemoveUser := "      - removeuser\n"
	execUsersAndDM := "      - users\n      - displaymanager\n"
	if mode != "" && mode != sys.ModeStandard {
		// In modalità clone preserva utenti, password, /home e autologin clonati
		showUsers = ""
		execRemoveUser = ""
		execUsersAndDM = ""
	}

	return fmt.Sprintf(`---
modules-search: [ local ]

qml-modules-search:
  - /usr/share/calamares/qml
  - /usr/lib/x86_64-linux-gnu/qml
  - /usr/lib/aarch64-linux-gnu/qml
  - /usr/lib64/qt6/qml
  - /usr/lib/qt6/qml

branding-search: [ %q ]

sequence:
  - show:
      - welcome
      - locale
      - keyboard
      - partition
%s      - summary
  - exec:
      - partition
      - mount
      - unpackfs
%s      - machineid
      - fstab
      - locale
      - keyboard
      - localecfg
%s      - shellprocess@eggs-finalizer
      - umount
  - show:
      - finished

instances:
  - id: eggs-finalizer
    module: shellprocess
    config: shellprocess_eggs-finalizer.conf

branding: eggs

prompt-install: false
dont-chroot: false
oem-setup: false
disable-cancel: false
disable-cancel-during-exec: false
hide-back-and-next-during-exec: true
quit-at-end: false
`, brandingSearch, showUsers, execRemoveUser, execUsersAndDM)
}

func resolveEggsBinary(explicit string) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		return trimmed
	}
	if exe, err := os.Executable(); err == nil && !strings.HasSuffix(exe, ".test") {
		if realExe, rErr := filepath.EvalSymlinks(exe); rErr == nil {
			return realExe
		}
		return exe
	}
	if p, err := lookupSystemBin("eggs"); err == nil {
		return p
	}
	return "/usr/bin/eggs"
}

func detectCalamaresBranch() string {
	probes := [][]string{
		{"dpkg-query", "-W", "-f=${Version}", "calamares"},
		{"pacman", "-Q", "calamares"},
		{"rpm", "-q", "--qf", "%{VERSION}", "calamares"},
	}
	for _, args := range probes {
		if bin, err := lookupSystemBin(args[0]); err == nil {
			if out, runErr := exec.Command(bin, args[1:]...).Output(); runErr == nil {
				s := strings.TrimSpace(string(out))
				if strings.Contains(s, "3.2.") || strings.Contains(s, "3.2-") || strings.HasPrefix(s, "3.2") {
					return "3.2"
				}
				if s != "" {
					return "3.3"
				}
			}
		}
	}
	if bin, err := lookupSystemBin("calamares"); err == nil {
		cmd := exec.Command(bin, "--version")
		cmd.Env = append(os.Environ(), "QT_QPA_PLATFORM=offscreen")
		if out, _ := cmd.CombinedOutput(); len(out) > 0 {
			s := strings.TrimSpace(string(out))
			if strings.Contains(s, "3.2.") || strings.Contains(s, "3.2-") || strings.HasPrefix(s, "3.2") {
				return "3.2"
			}
		}
	}
	return "3.3"
}

func writeSolidPNG(dest string, width, height int, c color.RGBA) error {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func copyDirFlatOrRecursive(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if info.IsDir() && rel == "modules" {
			return filepath.SkipDir
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		if strings.HasSuffix(rel, ".tmpl") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode())
	})
}
