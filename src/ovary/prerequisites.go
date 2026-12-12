package ovary

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"penguins-eggs/src/detect"
	"penguins-eggs/src/sys"
)

// PrerequisitesPlan descrive il gestore pacchetti rilevato e gli eventuali pacchetti
// mancanti necessari per completare una rimasterizzazione ISO sul sistema target.
type PrerequisitesPlan struct {
	PkgManager      detect.PackageManager
	MissingPackages []string
}

// CheckPrerequisites ispeziona rootDir verificando l'effettiva presenza su disco
// dei binari di build (mksquashfs, xorriso, mkfs.vfat, mtools), degli hook initramfs live
// e dei bootloader BIOS/UEFI, traducendo solo ciò che manca nei nomi pacchetto nativi.
func CheckPrerequisites(rootDir string, goarch string) (*PrerequisitesPlan, error) {
	if rootDir == "" {
		rootDir = "/"
	}

	pkgMgr, err := detect.DetectPackageManager(rootDir, detect.DefaultPackageManagers())
	if err != nil {
		return nil, err
	}

	var missing []string
	addPkg := func(pkgs ...string) {
		for _, p := range pkgs {
			if p == "" {
				continue
			}
			dup := false
			for _, existing := range missing {
				if existing == p {
					dup = true
					break
				}
			}
			if !dup {
				missing = append(missing, p)
			}
		}
	}

	// 1. Binari universali di compressione e creazione ISO/FAT
	if !hasSystemBinary(rootDir, "mksquashfs") {
		if pkgMgr.Name() == "zypper" {
			addPkg("squashfs")
		} else {
			addPkg("squashfs-tools")
		}
	}

	if !hasSystemBinary(rootDir, "xorriso") {
		if pkgMgr.Name() == "pacman" {
			addPkg("libisoburn")
		} else {
			addPkg("xorriso")
		}
	}

	if !hasNonBusyboxBinary(rootDir, "mkfs.vfat") && !hasNonBusyboxBinary(rootDir, "mkfs.fat") {
		addPkg("dosfstools")
	}

	if !hasSystemBinary(rootDir, "mmd") || !hasSystemBinary(rootDir, "mcopy") {
		addPkg("mtools")
	}

	// 2. Hook / moduli Initramfs Live
	addPkg(missingInitramfsPackages(rootDir, pkgMgr.Name())...)

	// 3. Bootloader UEFI e BIOS (richiesti solo se non è già presente penguins-bootloaders né i file nativi host)
	if !hasBundledBootloaders(rootDir) {
		if !hasUsableUEFI(rootDir, goarch) {
			addPkg(missingUEFIPackages(pkgMgr.Name(), goarch)...)
		}
		if (goarch == "amd64" || goarch == "386") && !hasUsableBIOS(rootDir) {
			addPkg(missingBIOSPackages(pkgMgr.Name())...)
		}
	}

	// 4. Su Alpine Linux (apk / BusyBox) i tool di partizionamento, formattazione, gestione
	// utenti e moduli GRUB per la successiva installazione su disco (krill) non fanno parte
	// di busybox base: ne verifichiamo la presenza effettiva su disco.
	if pkgMgr.Name() == "apk" {
		if !hasNonBusyboxBinary(rootDir, "lsblk") {
			addPkg("lsblk")
		}
		if !hasNonBusyboxBinary(rootDir, "sfdisk") {
			addPkg("sfdisk")
		}
		if !hasNonBusyboxBinary(rootDir, "wipefs") {
			addPkg("wipefs")
		}
		if !hasNonBusyboxBinary(rootDir, "blkid") {
			addPkg("blkid")
		}
		if !hasNonBusyboxBinary(rootDir, "mkfs.ext4") {
			addPkg("e2fsprogs")
		}
		if !hasSystemBinary(rootDir, "useradd") {
			addPkg("shadow")
		}
		if !hasSystemBinary(rootDir, "sudo") {
			addPkg("sudo")
		}
		if !hasSystemBinary(rootDir, "efibootmgr") {
			addPkg("efibootmgr")
		}
		if !dirExists(filepath.Join(rootDir, "usr/share/bkeymaps")) {
			addPkg("kbd-bkeymaps")
		}
		if (goarch == "amd64" || goarch == "386") && !dirExists(filepath.Join(rootDir, "usr/lib/grub/i386-pc")) {
			addPkg("grub-bios")
		}
	}

	return &PrerequisitesPlan{
		PkgManager:      pkgMgr,
		MissingPackages: missing,
	}, nil
}

// CheckCryptedPrerequisites estende CheckPrerequisites aggiungendo i pacchetti richiesti
// dalla modalità --crypted (BELL / LUKS2 live container su Debian/Devuan: cryptsetup, cryptsetup-initramfs, e2fsprogs).
func CheckCryptedPrerequisites(rootDir string, goarch string) (*PrerequisitesPlan, error) {
	plan, err := CheckPrerequisites(rootDir, goarch)
	if err != nil {
		return nil, err
	}
	if rootDir == "" {
		rootDir = "/"
	}

	addMissing := func(pkg string) {
		for _, existing := range plan.MissingPackages {
			if existing == pkg {
				return
			}
		}
		plan.MissingPackages = append(plan.MissingPackages, pkg)
	}

	if !hasSystemBinary(rootDir, "cryptsetup") {
		addMissing("cryptsetup")
	}
	if plan.PkgManager.Name() == "apt" {
		if !fileExistsIn(filepath.Join(rootDir, "usr/share/initramfs-tools/hooks/cryptroot")) &&
			!fileExistsIn(filepath.Join(rootDir, "usr/share/initramfs-tools/hooks/cryptsetup")) {
			addMissing("cryptsetup-initramfs")
		}
	}
	if !hasSystemBinary(rootDir, "mkfs.ext4") {
		addMissing("e2fsprogs")
	}
	return plan, nil
}

// EnsurePrerequisitesForMode verifica (ed eventualmente installa) i prerequisiti per la modalità scelta.
func EnsurePrerequisitesForMode(goarch string, mode sys.RemasterMode, assumeYes bool, dryRun bool, in io.Reader, out io.Writer) error {
	var (
		plan *PrerequisitesPlan
		err  error
	)
	if mode == sys.ModeCrypted {
		plan, err = CheckCryptedPrerequisites("/", goarch)
	} else {
		plan, err = CheckPrerequisites("/", goarch)
	}
	if err != nil {
		return err
	}
	return runEnsurePlan(plan, assumeYes, dryRun, in, out)
}

// EnsurePrerequisites verifica i prerequisiti su "/" e, se manca qualcosa:
// - con dryRun=true: stampa l'elenco senza installare nulla;
// - con assumeYes=true: installa direttamente tramite il PackageManager rilevato;
// - altrimenti: mostra l'elenco e chiede conferma interattiva [S/n] su in/out.
func EnsurePrerequisites(goarch string, assumeYes bool, dryRun bool, in io.Reader, out io.Writer) error {
	plan, err := CheckPrerequisites("/", goarch)
	if err != nil {
		return err
	}
	return runEnsurePlan(plan, assumeYes, dryRun, in, out)
}

func runEnsurePlan(plan *PrerequisitesPlan, assumeYes bool, dryRun bool, in io.Reader, out io.Writer) error {
	if len(plan.MissingPackages) == 0 {
		return nil
	}

	pkgList := strings.Join(plan.MissingPackages, ", ")
	if dryRun {
		fmt.Fprintf(out, "[dry-run] Pacchetti mancanti (%s): %s\n", plan.PkgManager.Name(), pkgList)
		return nil
	}

	if os.Geteuid() != 0 {
		return fmt.Errorf("mancano i pacchetti [%s]: riesegui con sudo per installarli tramite %s", pkgList, plan.PkgManager.Name())
	}

	if !assumeYes {
		fmt.Fprintf(out, "Pacchetti mancanti rilevati (%s): %s\n", plan.PkgManager.Name(), pkgList)
		fmt.Fprintf(out, "Installarli ora automaticamente? [S/n]: ")

		reader := bufio.NewReader(in)
		line, readErr := reader.ReadString('\n')
		if readErr != nil && len(strings.TrimSpace(line)) == 0 {
			return fmt.Errorf("input non interattivo: passa il flag -y per autorizzare l'installazione automatica di [%s]", pkgList)
		}
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "" && ans != "s" && ans != "si" && ans != "sì" && ans != "y" && ans != "yes" {
			return fmt.Errorf("installazione prerequisiti annullata dall'utente")
		}
	} else {
		fmt.Fprintf(out, "==> Installazione automatica prerequisiti (%s): %s\n", plan.PkgManager.Name(), pkgList)
	}

	if err := plan.PkgManager.Install("/", plan.MissingPackages...); err != nil {
		return fmt.Errorf("installazione prerequisiti tramite %s fallita: %w", plan.PkgManager.Name(), err)
	}
	return nil
}

func missingInitramfsPackages(rootDir, pkgMgrName string) []string {
	osRel := sys.ReadOSRelease(rootDir)

	// Su Arch/Manjaro e derivate basate su mkinitcpio (escluse quelle basate su dracut come
	// Garuda, EndeavourOS o sistemi Arch con dracut-hook), verifichiamo esplicitamente la presenza
	// degli hook mkinitcpio live anche se sul sistema fosse presente 'dracut' come dipendenza collaterale.
	if pkgMgrName == "pacman" && hasSystemBinary(rootDir, "mkinitcpio") && !detect.IsDracutSystem(rootDir) && !osRel.HasToken("garuda", "endeavouros") {
		if osRel.HasToken("manjaro", "biglinux", "bigcommunity") {
			if !(&detect.MisoDriver{}).Detect(rootDir) {
				return []string{"manjaro-tools-iso"}
			}
			return nil
		}
		if !(&detect.ArchisoDriver{}).Detect(rootDir) {
			return []string{"archiso", "mkinitcpio-archiso", "mkinitcpio-nfs-utils"}
		}
		return nil
	}

	initDrv, err := detect.DetectInitramfsDriver(rootDir, detect.DefaultInitramfsDrivers())
	if err == nil {
		// Attenzione: su Fedora/openSUSE/Garuda il binario 'dracut' è sempre presente,
		// ma il modulo 'dmsquash-live' può risiedere nel pacchetto separato 'dracut-live'.
		if initDrv.Name() == "dracut" && !hasDracutLiveModule(rootDir) {
			if pkgMgrName == "dnf" {
				return []string{"dracut-live"}
			}
			return []string{"dracut"}
		}
		// Su openKylin Detect scatta via /etc/os-release: OpenKylinDriver usa boot=live (/live),
		// quindi servono esplicitamente live-boot + live-boot-initramfs-tools (non basta casper) e busybox-initramfs.
		// Attenzione: su openKylin/Ubuntu busybox-static fornisce /bin/busybox e "Provides: busybox"
		// ma NON include l'hook per initramfs-tools (senza busybox-initramfs mkinitramfs ripiega su klibc-utils
		// privo di tail/grep/sed/tr, facendo fallire live-boot con "Unable to find a medium containing a live file system").
		if initDrv.Name() == "openkylin" {
			var kylinMissing []string
			if !hasLiveBootScript(rootDir) {
				kylinMissing = append(kylinMissing, "live-boot", "live-boot-initramfs-tools")
			}
			if !hasInitramfsBusybox(rootDir) {
				kylinMissing = append(kylinMissing, "busybox-initramfs")
			}
			return kylinMissing
		}
		if initDrv.Name() == "live-boot" && osRel.HasToken("ubuntu") && !hasInitramfsBusybox(rootDir) {
			return []string{"busybox-initramfs"}
		}
		if initDrv.Name() == "alpine" && !fileExistsIn(filepath.Join(rootDir, "usr/share/mkinitfs/initramfs-init")) {
			return []string{"mkinitfs"}
		}
		return nil
	}

	// Nessun hook initramfs live ancora presente (macchina vergine):
	// consultiamo /etc/os-release per scegliere il pacchetto live nativo della distro.
	switch pkgMgrName {
	case "apt":
		if osRel.HasToken("ubuntu") {
			return []string{"casper"}
		}
		return []string{"live-boot", "live-boot-initramfs-tools"}

	case "pacman":
		switch {
		case osRel.HasToken("manjaro", "biglinux", "bigcommunity"):
			return []string{"manjaro-tools-iso"}
		case osRel.HasToken("garuda", "endeavouros"):
			return []string{"dracut"}
		default:
			return []string{"archiso", "mkinitcpio-archiso", "mkinitcpio-nfs-utils"}
		}

	case "dnf":
		return []string{"dracut-live"}

	case "zypper":
		return []string{"dracut"}

	case "apk":
		return []string{"mkinitfs"}
	}

	return nil
}

func missingUEFIPackages(pkgMgrName, goarch string) []string {
	switch pkgMgrName {
	case "apt":
		switch goarch {
		case "amd64", "386":
			return []string{"grub-efi-amd64-bin", "grub-common"}
		case "arm64":
			return []string{"grub-efi-arm64-bin", "grub-common"}
		case "riscv64":
			return []string{"grub-efi-riscv64-bin", "grub-common"}
		}
	case "pacman":
		return []string{"grub"}
	case "dnf":
		if goarch == "arm64" {
			return []string{"grub2-efi-aa64", "grub2-efi-aa64-modules", "grub2-tools-extra"}
		}
		return []string{"grub2-efi-x64", "grub2-efi-x64-modules", "grub2-tools-extra"}
	case "zypper":
		if goarch == "arm64" {
			return []string{"grub2-arm64-efi"}
		}
		return []string{"grub2-x86_64-efi"}
	case "apk":
		return []string{"grub", "grub-efi", "efibootmgr"}
	}
	return nil
}

func missingBIOSPackages(pkgMgrName string) []string {
	switch pkgMgrName {
	case "apt":
		return []string{"isolinux", "syslinux-common"}
	case "pacman":
		return []string{"syslinux"}
	case "zypper":
		return []string{"syslinux"}
	case "apk":
		return []string{"syslinux", "grub-bios"}
	}
	// Su Fedora recente isolinux non è sempre presente o si usa pure-UEFI
	return nil
}

func hasBundledBootloaders(rootDir string) bool {
	if rootDir == "/" && ResolveBootloadersDir() != "" {
		return true
	}
	return dirExists(filepath.Join(rootDir, "usr/share/penguins-eggs/bootloaders")) ||
		dirExists(filepath.Join(rootDir, "var/cache/penguins-eggs/bootloaders"))
}

func hasUsableBIOS(rootDir string) bool {
	hasBin := fileExistsIn(filepath.Join(rootDir, "usr/lib/ISOLINUX/isolinux.bin")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/lib/syslinux/bios/isolinux.bin")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/share/syslinux/isolinux.bin"))
	hasMbr := fileExistsIn(filepath.Join(rootDir, "usr/lib/ISOLINUX/isohdpfx.bin")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/lib/syslinux/bios/isohdpfx.bin")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/share/syslinux/isohdpfx.bin"))
	hasC32 := fileExistsIn(filepath.Join(rootDir, "usr/lib/syslinux/modules/bios/ldlinux.c32")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/lib/syslinux/bios/ldlinux.c32")) ||
		fileExistsIn(filepath.Join(rootDir, "usr/share/syslinux/ldlinux.c32"))
	return hasBin && hasMbr && hasC32
}

func hasUsableUEFI(rootDir, goarch string) bool {
	grubFormat := "x86_64-efi"
	switch goarch {
	case "arm64":
		grubFormat = "arm64-efi"
	case "riscv64":
		grubFormat = "riscv64-efi"
	}

	hasModules := dirExists(filepath.Join(rootDir, "usr/lib/grub", grubFormat)) ||
		dirExists(filepath.Join(rootDir, "usr/share/grub2", grubFormat))
	hasMkstandalone := hasSystemBinary(rootDir, "grub-mkstandalone") || hasSystemBinary(rootDir, "grub2-mkstandalone")
	if hasModules && hasMkstandalone {
		return true
	}

	monolithicCandidates := []string{
		filepath.Join(rootDir, "usr/lib/grub", grubFormat, "monolithic/gcdx64.efi"),
		filepath.Join(rootDir, "usr/lib/grub", grubFormat, "monolithic/grubx64.efi"),
		filepath.Join(rootDir, "usr/lib/grub", grubFormat, "monolithic/gcdaa64.efi"),
		filepath.Join(rootDir, "usr/lib/grub", grubFormat, "monolithic/grubaa64.efi"),
		filepath.Join(rootDir, "usr/lib/grub", grubFormat, "monolithic/gcdriscv64.efi"),
		filepath.Join(rootDir, "usr/lib/grub", grubFormat, "monolithic/grubriscv64.efi"),
	}
	for _, c := range monolithicCandidates {
		if fileExistsIn(c) {
			return true
		}
	}
	return false
}

func hasDracutLiveModule(rootDir string) bool {
	for _, base := range []string{"usr/lib/dracut/modules.d", "lib/dracut/modules.d"} {
		matches, _ := filepath.Glob(filepath.Join(rootDir, base, "*dmsquash-live*"))
		if len(matches) > 0 {
			return true
		}
	}
	return false
}

func hasLiveBootScript(rootDir string) bool {
	for _, rel := range []string{
		"usr/share/initramfs-tools/scripts/live",
		"usr/lib/initramfs-tools/scripts/live",
		"sbin/live-boot",
		"usr/sbin/live-boot",
	} {
		if fileExistsIn(filepath.Join(rootDir, rel)) {
			return true
		}
	}
	return false
}

// hasInitramfsBusybox verifica che busybox sia effettivamente agganciato a initramfs-tools
// (binario dedicato in lib/initramfs-tools o hook/conf-hook zz-busybox*).
// NON deve mai accettare il solo /bin/busybox o /usr/bin/busybox di sistema: su openKylin e Ubuntu
// il pacchetto preinstallato busybox-static fornisce /bin/busybox (e soddisfa "Provides: busybox"
// per live-boot-initramfs-tools) ma è privo degli hook initramfs-tools, lasciando l'initrd con il
// solo klibc-utils (senza tail, grep, sed, tr, awk) che impedisce a live-boot di trovare la ISO.
func hasInitramfsBusybox(rootDir string) bool {
	for _, rel := range []string{
		"usr/lib/initramfs-tools/bin/busybox",
		"lib/initramfs-tools/bin/busybox",
		"usr/share/initramfs-tools/hooks/zz-busybox",
		"usr/share/initramfs-tools/hooks/zz-busybox-initramfs",
		"usr/share/initramfs-tools/conf-hooks.d/busybox",
		"usr/share/initramfs-tools/conf-hooks.d/busybox-initramfs",
	} {
		if fileExistsIn(filepath.Join(rootDir, rel)) {
			return true
		}
	}
	return false
}

func hasSystemBinary(rootDir, name string) bool {
	for _, dir := range []string{"usr/local/sbin", "usr/local/bin", "usr/sbin", "usr/bin", "sbin", "bin"} {
		if fileExistsIn(filepath.Join(rootDir, dir, name)) {
			return true
		}
	}
	return false
}

// hasNonBusyboxBinary verifica che il comando esista come binario autonomo (es. pacchetti apk
// "lsblk", "blkid", "dosfstools" con supporto completo a -J / -s / FAT12-16) e non sia soltanto
// un applet minimale symlinkato a /bin/busybox.
func hasNonBusyboxBinary(rootDir, name string) bool {
	for _, dir := range []string{"usr/local/sbin", "usr/local/bin", "usr/sbin", "usr/bin", "sbin", "bin"} {
		cand := filepath.Join(rootDir, dir, name)
		st, err := os.Lstat(cand)
		if err != nil || st.IsDir() {
			continue
		}
		if st.Mode()&os.ModeSymlink != 0 {
			target, lErr := os.Readlink(cand)
			if lErr != nil || strings.Contains(strings.ToLower(filepath.Base(target)), "busybox") {
				continue
			}
			resolved := target
			if filepath.IsAbs(target) {
				resolved = filepath.Join(rootDir, strings.TrimPrefix(target, "/"))
			} else {
				resolved = filepath.Join(filepath.Dir(cand), target)
			}
			if !fileExistsIn(resolved) {
				continue
			}
		}
		return true
	}
	return false
}

func fileExistsIn(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func dirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}
