package krill

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"penguins-eggs/src/detect"
	"penguins-eggs/src/sys"
)

// FinalizeOptions configura la finalizzazione Go-nativa (Detect-first) di un sistema
// appena estratto su disco, sia da Krill (chiamata diretta) sia da Calamares (`eggs sysinstall --finalize`).
type FinalizeOptions struct {
	TargetRoot      string    // Mount point del sistema installato (se vuoto o "@@ROOT@@", auto-rilevato)
	TargetDevice    string    // Disco fisico opzionale (es. /dev/vda o $KRILL_TARGET_DEVICE)
	DistroID        string    // Bootloader ID opzionale (se vuoto, letto da <TargetRoot>/etc/os-release)
	InitramfsDriver string    // Driver initramfs esplicito opzionale (es. "dracut")
	DryRun          bool      // Esegue solo la risoluzione e il Detect-first senza modificare il chroot
	Output          io.Writer // Destinazione log (default: os.Stdout)
}

var chrootExec = chrootRun

// TargetProfile descrive il profilo rilevato (Detect-first) sul filesystem installato.
type TargetProfile struct {
	TargetRoot          string
	TargetDisk          string
	DistroID            string
	PrettyName          string
	PkgManagerName      string
	InitramfsDriverName string
	SELinux             detect.SELinuxStatus
	IsUEFI              bool
	RootDeviceSpec      string
	RootFsType          string
	SwapUUID            string
}

type efiArchSpec struct {
	GrubTarget string
	GrubBin    string
	BootBin    string
	ShimBin    string
}

// ResolveTargetRoot individua il mount point del sistema installato:
//  1. percorso esplicito (ignorando vuoto o placeholder Calamares "@@ROOT@@");
//  2. variabile d'ambiente $ROOT impostata da Calamares;
//  3. scansione di /proc/mounts per mount virtuali /tmp/calamares-root-*/proc;
//  4. directory /tmp/calamares-root-* presente su disco.
func ResolveTargetRoot(explicit string) (string, error) {
	cand := strings.TrimSpace(explicit)
	if cand == "@@ROOT@@" {
		cand = ""
	}
	if cand == "" {
		cand = strings.TrimSpace(os.Getenv("ROOT"))
		if cand == "@@ROOT@@" {
			cand = ""
		}
	}
	if cand == "" {
		if raw, err := os.ReadFile("/proc/mounts"); err == nil {
			for _, ln := range strings.Split(string(raw), "\n") {
				fields := strings.Fields(ln)
				if len(fields) >= 3 && fields[2] == "proc" &&
					strings.HasPrefix(fields[1], "/tmp/calamares-root-") &&
					strings.HasSuffix(fields[1], "/proc") {
					cand = strings.TrimSuffix(fields[1], "/proc")
					break
				}
			}
		}
	}
	if cand == "" {
		matches, _ := filepath.Glob("/tmp/calamares-root-*")
		sort.Strings(matches)
		for _, m := range matches {
			if st, err := os.Stat(m); err == nil && st.IsDir() {
				cand = m
				break
			}
		}
	}

	if cand == "" {
		return "", fmt.Errorf("target root non trovata (specifica --target-root oppure imposta ROOT)")
	}
	clean := filepath.Clean(cand)
	if clean == "/" {
		return "", fmt.Errorf("rifiutato --finalize su '/' per sicurezza del sistema host")
	}
	st, err := os.Stat(clean)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("target root non valida o inesistente: %s", clean)
	}
	return clean, nil
}

// DetectInstalledTarget ispeziona il filesystem target appena estratto applicando
// l'approccio Detect-first sui due assi PackageManager e InitramfsDriver.
func DetectInstalledTarget(targetRoot string, explicitDevice string, explicitDistroID string) (*TargetProfile, error) {
	return detectInstalledTarget(targetRoot, explicitDevice, explicitDistroID, "")
}

func detectInstalledTarget(targetRoot string, explicitDevice string, explicitDistroID string, explicitInitramfs string) (*TargetProfile, error) {
	cleanRoot, err := ResolveTargetRoot(targetRoot)
	if err != nil {
		return nil, err
	}

	var pkgName, initName string
	if pm, pmErr := detect.DetectPackageManager(cleanRoot, detect.DefaultPackageManagers()); pmErr == nil {
		pkgName = pm.Name()
	}

	prefersInitramfsTools := (pkgName == "apt" || detect.IsDebianFamily(cleanRoot)) &&
		(hasTargetInitramfsToolsBin(cleanRoot) || detect.HasInitramfsTools(cleanRoot))

	initName = strings.ToLower(strings.TrimSpace(explicitInitramfs))
	if prefersInitramfsTools && initName == "dracut" {
		initName = ""
	}
	if initName == "" {
		// Prima che CleanLiveArtifacts rimuova live.conf, leggiamo eventuale initramfs salvato da `eggs produce`
		if liveMeta := ReadLiveMetadata(cleanRoot, ""); liveMeta.InitramfsDriver != "" {
			cand := strings.ToLower(strings.TrimSpace(liveMeta.InitramfsDriver))
			if !(prefersInitramfsTools && cand == "dracut") {
				initName = cand
			}
		}
	}
	if initName == "" && !prefersInitramfsTools && detect.IsDracutSystem(cleanRoot) {
		initName = "dracut"
	}
	if initName == "" {
		if idrv, iErr := detect.DetectInitramfsDriver(cleanRoot, detect.DefaultInitramfsDrivers()); iErr == nil {
			if !(prefersInitramfsTools && idrv.Name() == "dracut") {
				initName = idrv.Name()
			}
		}
	}

	// Fallback basato sui binari effettivamente presenti nel target se gli hook live sono già stati rimossi
	if initName == "" {
		switch {
		case prefersInitramfsTools || hasTargetInitramfsToolsBin(cleanRoot):
			initName = "initramfs-tools"
		case hasTargetBin(cleanRoot, "mkinitfs") && !detect.IsDracutSystem(cleanRoot):
			initName = "alpine"
		case detect.IsDracutSystem(cleanRoot) || (hasTargetBin(cleanRoot, "dracut") && !hasTargetBin(cleanRoot, "mkinitcpio")):
			initName = "dracut"
		case hasTargetBin(cleanRoot, "mkinitcpio"):
			initName = "archiso"
		case hasTargetBin(cleanRoot, "dracut"):
			initName = "dracut"
		}
	}

	osRel := sys.ReadOSRelease(cleanRoot)
	distroID := sanitizeBootloaderID(explicitDistroID)
	if explicitDistroID == "" {
		distroID = sanitizeBootloaderID(osRel.ID)
	}
	if distroID == "" || distroID == "boot" {
		distroID = "linux"
	}

	pretty := osRel.DisplayName("Linux")

	rootSpec, rootFs, swapUUID := parseTargetFstab(filepath.Join(cleanRoot, "etc/fstab"))
	uefi := IsUEFI() && isMountedPoint(filepath.Join(cleanRoot, "boot/efi"))
	targetDisk := detectInstalledTargetDisk(cleanRoot, explicitDevice, rootSpec)
	selinux := detect.DetectSELinux(cleanRoot)

	return &TargetProfile{
		TargetRoot:          cleanRoot,
		TargetDisk:          targetDisk,
		DistroID:            distroID,
		PrettyName:          pretty,
		PkgManagerName:      pkgName,
		InitramfsDriverName: initName,
		SELinux:             selinux,
		IsUEFI:              uefi,
		RootDeviceSpec:      rootSpec,
		RootFsType:          rootFs,
		SwapUUID:            swapUUID,
	}, nil
}

// FinalizeInstalledSystem esegue in Go puro (Detect-first, senza script bash esterni)
// i 4 passi finali condivisi da Krill e Calamares:
//  1. pulizia artefatti live e ripristino eventuali diversioni OEM;
//  2. generazione chiavi SSH host e abilitazione servizi di rete;
//  3. rigenerazione initramfs nativa della distribuzione rilevata sul target;
//  4. installazione e configurazione del bootloader (GRUB UEFI/BIOS, systemd-boot o U-Boot RISC-V).
func FinalizeInstalledSystem(opts FinalizeOptions) error {
	out := opts.Output
	if out == nil {
		out = os.Stdout
	}

	prof, err := detectInstalledTarget(opts.TargetRoot, opts.TargetDevice, opts.DistroID, opts.InitramfsDriver)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "==> [penguins-eggs] Finalizzazione Detect-first in %s (distro=%s, pkg=%s, initramfs=%s, selinux=%s, uefi=%v, disk=%s)\n",
		prof.TargetRoot, prof.DistroID, orUnknown(prof.PkgManagerName), orUnknown(prof.InitramfsDriverName), prof.SELinux.Summary(), prof.IsUEFI, orUnknown(prof.TargetDisk))

	if opts.DryRun {
		fmt.Fprintln(out, "[dry-run] Profilo target rilevato con successo. Nessuna modifica eseguita nel chroot.")
		return nil
	}

	if err := ensureTargetVirtualMounts(prof.TargetRoot, out); err != nil {
		return fmt.Errorf("preparazione mount virtuali chroot: %w", err)
	}

	fmt.Fprintln(out, "-> [1/4] Pulizia artefatti sessione live...")
	if err := CleanLiveArtifacts(prof.TargetRoot, out); err != nil {
		return fmt.Errorf("pulizia artefatti live: %w", err)
	}

	fmt.Fprintln(out, "-> [2/4] Generazione chiavi SSH host e attivazione rete...")
	configureTargetSSHAndNetwork(prof.TargetRoot, out)

	fmt.Fprintln(out, "-> [3/4] Rigenerazione initramfs del sistema installato...")
	if err := regenerateTargetInitramfs(prof, out); err != nil {
		return fmt.Errorf("rigenerazione initramfs: %w", err)
	}

	fmt.Fprintln(out, "-> [4/4] Installazione e configurazione bootloader...")
	if err := installTargetBootloader(prof, out); err != nil {
		return fmt.Errorf("installazione bootloader: %w", err)
	}

	fmt.Fprintln(out, "==> [penguins-eggs] Finalizzazione completata con successo.")
	return nil
}

// CleanLiveArtifacts rimuove dal filesystem installato tutti i file temporanei della sessione live.
func CleanLiveArtifacts(targetRoot string, out io.Writer) error {
	tpath := func(rel string) string { return filepath.Join(targetRoot, rel) }

	removeFiles := []string{
		"etc/penguins-eggs.d/live.conf",
		"etc/penguins-eggs.d/sibling.yaml",
		"etc/sudoers.d/99-live",
		"etc/sudoers.d/00-live",
		"etc/doas.d/99-live.conf",
		"usr/local/sbin/eggs-autologin",
		"etc/mkinitfs/eggs-live.conf",
		"etc/mkinitfs/features.d/oalive.modules",
		"etc/systemd/system/getty@tty1.service.d/autologin.conf",
		"etc/lightdm/lightdm.conf.d/99-eggs-autologin.conf",
		"etc/sddm.conf.d/99-eggs-autologin.conf",
		"usr/local/bin/trust-desktop",
		"etc/xdg/autostart/trust-installer.desktop",
		"usr/share/applications/install-system.desktop",
		"etc/grub.d/42_openkylin_multiboot",
		"etc/initramfs-tools/scripts/live-premount/boot-encrypted-root.sh",
		"etc/initramfs-tools/hooks/eggs-bell-luks",
		"usr/local/bin/krill-selinux-cleanup.sh",
		"etc/systemd/system/krill-selinux-cleanup.service",
		"etc/systemd/system/multi-user.target.wants/krill-selinux-cleanup.service",
	}
	for _, rel := range removeFiles {
		_ = os.Remove(tpath(rel))
	}

	for _, relDir := range []string{
		"etc/penguins-eggs.d/installer.d",
		"etc/openkylin-installer",
	} {
		_ = os.RemoveAll(tpath(relDir))
	}
	_ = os.Remove(tpath("etc/systemd/system/getty@tty1.service.d")) // Rimuove solo se vuota

	// Rimuove eventuale --autologin da /etc/inittab (SysVinit / Devuan)
	inittabPath := tpath("etc/inittab")
	if raw, err := os.ReadFile(inittabPath); err == nil {
		cleaned := stripInittabAutologin(string(raw))
		if cleaned != string(raw) {
			_ = os.WriteFile(inittabPath, []byte(cleaned), 0644)
		}
	}

	// Rimuove eventuali copie di install-system.desktop dai desktop utente e skel
	for _, base := range []string{"home", "root", "etc/skel"} {
		rootBase := tpath(base)
		if !pathExists(rootBase) {
			continue
		}
		_ = filepath.WalkDir(rootBase, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel, rErr := filepath.Rel(rootBase, p)
			if rErr == nil && strings.Count(rel, string(os.PathSeparator)) > 3 && d.IsDir() {
				return filepath.SkipDir
			}
			if !d.IsDir() && d.Name() == "install-system.desktop" {
				_ = os.Remove(p)
			}
			return nil
		})
	}

	// Ripristina eventuale diversione OEM (es. wrapper Python di openKylin con blocco UUID ESP 2C9D-17A5) su grub-install.
	// Nota: NON passare --local a dpkg-divert --remove, altrimenti fallisce con "mismatch on package"
	// quando la diversione è registrata da un pacchetto .deb OEM.
	for _, divertedRel := range []string{
		"usr/sbin/grub-install.openkylin-original",
		"usr/sbin/grub-install.distrib",
		"usr/sbin/grub-install.orig",
		"usr/sbin/grub-install.real",
	} {
		origGrub := tpath(divertedRel)
		if !pathExists(origGrub) {
			continue
		}
		_ = os.Remove(tpath("usr/sbin/grub-install"))
		_ = chrootRun(targetRoot, out, "dpkg-divert", "--rename", "--remove", "/usr/sbin/grub-install")
		if pathExists(origGrub) {
			_ = os.Rename(origGrub, tpath("usr/sbin/grub-install"))
		}
		break
	}

	// Rimuove eventuale drop-in LUKS stantio di Calamares/Garuda dell'host originale
	// quando il nuovo target non utilizza /crypto_keyfile.bin o non ha volumi LUKS attivi.
	calLuksDropin := tpath("etc/dracut.conf.d/calamares-luks.conf")
	if raw, err := os.ReadFile(calLuksDropin); err == nil {
		if !hasActiveTargetCrypttab(targetRoot) ||
			(strings.Contains(string(raw), "/crypto_keyfile.bin") && !pathExists(tpath("crypto_keyfile.bin"))) {
			_ = os.Remove(calLuksDropin)
		}
	}

	// Garantisce che il gruppo amministratore del target (es. %wheel su Alpine/Arch dove il pacchetto
	// sudo lascia la regola commentata di default) resti abilitato dopo la rimozione di 99-live.
	ensureTargetAdminPrivileges(targetRoot)

	return nil
}

func ensureTargetAdminPrivileges(targetRoot string) {
	groupPath := filepath.Join(targetRoot, "etc/group")
	rawGroup, err := os.ReadFile(groupPath)
	if err != nil {
		return
	}

	var hasSudoGrp, sudoHasNonRoot, hasWheelGrp, wheelHasNonRoot bool
	for _, ln := range strings.Split(string(rawGroup), "\n") {
		fields := strings.Split(strings.TrimSpace(ln), ":")
		if len(fields) < 4 {
			continue
		}
		nonRoot := false
		for _, m := range strings.Split(fields[3], ",") {
			m = strings.TrimSpace(m)
			if m != "" && m != "root" {
				nonRoot = true
				break
			}
		}
		switch fields[0] {
		case "sudo":
			hasSudoGrp = true
			sudoHasNonRoot = nonRoot
		case "wheel":
			hasWheelGrp = true
			wheelHasNonRoot = nonRoot
		}
	}

	adminGroup := ""
	switch {
	case hasSudoGrp && (!hasWheelGrp || sudoHasNonRoot || !wheelHasNonRoot):
		adminGroup = "sudo"
	case hasWheelGrp:
		adminGroup = "wheel"
	default:
		return
	}

	hasSudo := hasTargetBin(targetRoot, "sudo") || pathExists(filepath.Join(targetRoot, "etc/sudoers"))
	if hasSudo && !hasActiveSudoersGroupRule(targetRoot, adminGroup) {
		sudoersDir := filepath.Join(targetRoot, "etc/sudoers.d")
		if mkErr := os.MkdirAll(sudoersDir, 0755); mkErr == nil {
			rule := fmt.Sprintf("%%%s ALL=(ALL:ALL) ALL\n", adminGroup)
			_ = os.WriteFile(filepath.Join(sudoersDir, "10-installer"), []byte(rule), 0440)
		}
	}

	if adminGroup == "wheel" {
		hasDoas := hasTargetBin(targetRoot, "doas") ||
			pathExists(filepath.Join(targetRoot, "etc/doas.conf")) ||
			pathExists(filepath.Join(targetRoot, "etc/doas.d"))
		if hasDoas && !hasActiveDoasWheelRule(targetRoot) {
			doasDir := filepath.Join(targetRoot, "etc/doas.d")
			if mkErr := os.MkdirAll(doasDir, 0755); mkErr == nil {
				_ = os.WriteFile(filepath.Join(doasDir, "wheel.conf"), []byte("permit persist :wheel\n"), 0600)
			}
		}
	}
}

func hasActiveSudoersGroupRule(targetRoot, groupName string) bool {
	prefixSpace := "%" + groupName + " "
	prefixTab := "%" + groupName + "\t"
	checkFile := func(p string) bool {
		raw, err := os.ReadFile(p)
		if err != nil {
			return false
		}
		for _, ln := range strings.Split(string(raw), "\n") {
			t := strings.TrimSpace(ln)
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			if strings.HasPrefix(t, prefixSpace) || strings.HasPrefix(t, prefixTab) {
				return true
			}
		}
		return false
	}

	if checkFile(filepath.Join(targetRoot, "etc/sudoers")) {
		return true
	}
	entries, err := os.ReadDir(filepath.Join(targetRoot, "etc/sudoers.d"))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") || e.Name() == "README" {
			continue
		}
		if checkFile(filepath.Join(targetRoot, "etc/sudoers.d", e.Name())) {
			return true
		}
	}
	return false
}

func hasActiveDoasWheelRule(targetRoot string) bool {
	checkFile := func(p string) bool {
		raw, err := os.ReadFile(p)
		if err != nil {
			return false
		}
		for _, ln := range strings.Split(string(raw), "\n") {
			t := strings.TrimSpace(ln)
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			if strings.HasPrefix(t, "permit ") && strings.Contains(t, ":wheel") {
				return true
			}
		}
		return false
	}

	if checkFile(filepath.Join(targetRoot, "etc/doas.conf")) {
		return true
	}
	entries, err := os.ReadDir(filepath.Join(targetRoot, "etc/doas.d"))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".conf") {
			if checkFile(filepath.Join(targetRoot, "etc/doas.d", e.Name())) {
				return true
			}
		}
	}
	return false
}

func stripInittabAutologin(content string) string {
	var lines []string
	for _, ln := range strings.Split(content, "\n") {
		if strings.Contains(ln, "/usr/local/sbin/eggs-autologin") {
			ln = strings.ReplaceAll(ln, " -n -l /usr/local/sbin/eggs-autologin", "")
			ln = strings.ReplaceAll(ln, "-n -l /usr/local/sbin/eggs-autologin ", "")
		}
		for {
			idx := strings.Index(ln, "--autologin ")
			if idx < 0 {
				break
			}
			rest := ln[idx+len("--autologin "):]
			sp := strings.IndexByte(rest, ' ')
			if sp < 0 {
				ln = strings.TrimRight(ln[:idx], " ")
				break
			}
			ln = ln[:idx] + rest[sp+1:]
		}
		lines = append(lines, ln)
	}
	return strings.Join(lines, "\n")
}

func configureTargetSSHAndNetwork(targetRoot string, out io.Writer) {
	if hasTargetBin(targetRoot, "ssh-keygen") {
		_ = chrootRun(targetRoot, out, "ssh-keygen", "-A")
	}
	if !hasTargetBin(targetRoot, "systemctl") {
		return
	}
	if hasAnyTargetFile(targetRoot,
		"usr/lib/systemd/system/NetworkManager.service",
		"lib/systemd/system/NetworkManager.service",
		"etc/systemd/system/NetworkManager.service",
	) {
		_ = chrootRun(targetRoot, out, "systemctl", "enable", "NetworkManager.service")
		_ = chrootRun(targetRoot, out, "systemctl", "disable", "NetworkManager-wait-online.service")
	}
	if hasAnyTargetFile(targetRoot,
		"usr/lib/systemd/system/systemd-resolved.service",
		"lib/systemd/system/systemd-resolved.service",
	) {
		_ = chrootRun(targetRoot, out, "systemctl", "enable", "systemd-resolved.service")
	}
	_ = chrootRun(targetRoot, out, "systemctl", "disable", "systemd-networkd-wait-online.service")
}

func regenerateTargetInitramfs(prof *TargetProfile, out io.Writer) error {
	root := prof.TargetRoot

	// Riallinea modules.dep per ogni kernel installato prima di invocare il generatore initramfs,
	// evitando falsi errori libkmod su moduli assenti o cambiati rispetto all'host sorgente.
	modKvers := listTargetKernelModules(root)
	runTargetDepmod(root, modKvers, out)

	// Sulle famiglie Debian/Ubuntu/Devuan, se update-initramfs (initramfs-tools) è installato nel target,
	// ha sempre la precedenza su dracut (che resta fallback solo quando initramfs-tools è assente).
	debianHasInitramfsTools := (prof.PkgManagerName == "apt" || detect.IsDebianFamily(root)) && hasTargetInitramfsToolsBin(root)
	if debianHasInitramfsTools {
		return regenerateDebianInitramfsTools(prof, modKvers, out)
	}

	usesDracut := prof.InitramfsDriverName == "dracut" ||
		detect.IsDracutSystem(root) ||
		(hasTargetBin(root, "dracut") && !hasTargetBin(root, "mkinitcpio") && !hasTargetInitramfsToolsBin(root))

	if usesDracut {
		if !hasTargetBin(root, "dracut") {
			return fmt.Errorf("sistema configurato per dracut ma eseguibile 'dracut' non trovato in %s", root)
		}
		if prof.PkgManagerName == "pacman" {
			ensureTargetMachineID(root, out)
			return regeneratePacmanDracut(prof, out)
		}
		return regenerateStandardDracut(prof, out)
	}

	switch prof.PkgManagerName {
	case "apt":
		if hasTargetInitramfsToolsBin(root) {
			return regenerateDebianInitramfsTools(prof, modKvers, out)
		}

	case "dnf":
		return regenerateStandardDracut(prof, out)

	case "zypper":
		return regenerateStandardDracut(prof, out)

	case "pacman":
		ensurePacmanBootVmlinuz(root)
		if prof.RootFsType == "btrfs" {
			ensureMkinitcpioBtrfsHook(filepath.Join(root, "etc/mkinitcpio.conf"))
		}
		return chrootExec(root, out, "mkinitcpio", "-P")

	case "apk":
		return regenerateAlpineMkinitfs(prof, modKvers, out)
	}

	// Fallback puramente guidato dai binari rilevati nel target
	switch {
	case hasTargetInitramfsToolsBin(root):
		return regenerateDebianInitramfsTools(prof, modKvers, out)
	case hasTargetBin(root, "mkinitfs") && !detect.IsDracutSystem(root):
		return regenerateAlpineMkinitfs(prof, modKvers, out)
	case hasTargetBin(root, "dracut"):
		return regenerateStandardDracut(prof, out)
	case hasTargetBin(root, "mkinitcpio"):
		return chrootExec(root, out, "mkinitcpio", "-P")
	default:
		return fmt.Errorf("nessun generatore initramfs supportato rilevato in %s", root)
	}
}

func hasTargetInitramfsToolsBin(targetRoot string) bool {
	return hasTargetBin(targetRoot, "update-initramfs") ||
		hasTargetBin(targetRoot, "mkinitramfs") ||
		pathExists(filepath.Join(targetRoot, "usr/sbin/update-initramfs.orig.initramfs-tools"))
}

func runTargetDepmod(targetRoot string, kvers []string, out io.Writer) {
	if !hasTargetBin(targetRoot, "depmod") {
		return
	}
	for _, kver := range kvers {
		if err := chrootExec(targetRoot, out, "depmod", "-a", kver); err != nil {
			fmt.Fprintf(out, "   [initramfs] avviso depmod -a %s: %v\n", kver, err)
		}
	}
}

func regenerateDebianInitramfsTools(prof *TargetProfile, kvers []string, out io.Writer) error {
	root := prof.TargetRoot
	confDir := filepath.Join(root, "etc/initramfs-tools/conf.d")
	if err := os.MkdirAll(confDir, 0755); err == nil {
		resumeVal := "RESUME=none\n"
		if prof.SwapUUID != "" {
			resumeVal = "RESUME=UUID=" + prof.SwapUUID + "\n"
		}
		_ = os.WriteFile(filepath.Join(confDir, "resume"), []byte(resumeVal), 0644)
	}
	initConf := filepath.Join(root, "etc/initramfs-tools/initramfs.conf")
	if raw, err := os.ReadFile(initConf); err == nil {
		var updated []string
		for _, ln := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(strings.TrimSpace(ln), "RESUME=") {
				updated = append(updated, "RESUME=none")
			} else {
				updated = append(updated, ln)
			}
		}
		_ = os.WriteFile(initConf, []byte(strings.Join(updated, "\n")), 0644)
	}

	_ = os.MkdirAll(filepath.Join(root, "boot"), 0755)

	var updateBin string
	switch {
	case pathExists(filepath.Join(root, "usr/sbin/update-initramfs.orig.initramfs-tools")):
		updateBin = "/usr/sbin/update-initramfs.orig.initramfs-tools"
	case hasTargetBin(root, "update-initramfs"):
		updateBin = "update-initramfs"
	}

	if updateBin != "" {
		if updateBin == "update-initramfs" {
			marker := filepath.Join(root, ".live-build")
			_ = os.WriteFile(marker, []byte{}, 0644)
			defer os.Remove(marker)
		}
		if len(kvers) == 0 || allBootInitrdsExist(root, kvers) {
			return chrootExec(root, out, updateBin, "-u", "-k", "all")
		}
		for _, kver := range kvers {
			modeFlag := "-c"
			if pathOrLinkExists(filepath.Join(root, "boot", "initrd.img-"+kver)) {
				modeFlag = "-u"
			}
			if err := chrootExec(root, out, updateBin, modeFlag, "-k", kver); err != nil {
				return err
			}
		}
		return nil
	}

	if hasTargetBin(root, "mkinitramfs") {
		for _, kver := range kvers {
			if err := chrootExec(root, out, "mkinitramfs", "-o", "/boot/initrd.img-"+kver, kver); err != nil {
				return err
			}
		}
		return nil
	}

	return fmt.Errorf("nessun binario initramfs-tools trovato in %s", root)
}

func allBootInitrdsExist(targetRoot string, kvers []string) bool {
	for _, kver := range kvers {
		if !pathOrLinkExists(filepath.Join(targetRoot, "boot", "initrd.img-"+kver)) {
			return false
		}
	}
	return true
}

func pathOrLinkExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func isTargetEFIBLSLayout(targetRoot string) bool {
	st, err := os.Stat(filepath.Join(targetRoot, "boot/efi/loader/entries"))
	return err == nil && st.IsDir()
}

func listTargetKernelVersions(targetRoot string) []string {
	if kvers := listTargetKernelModules(targetRoot); len(kvers) > 0 {
		return kvers
	}
	entries, err := os.ReadDir(filepath.Join(targetRoot, "boot"))
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var vers []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "vmlinuz-") || strings.HasPrefix(name, "vmlinuz-0-rescue-") || strings.HasSuffix(name, ".old") {
			continue
		}
		kver := strings.TrimPrefix(name, "vmlinuz-")
		if kver != "" && !seen[kver] {
			seen[kver] = true
			vers = append(vers, kver)
		}
	}
	sort.Strings(vers)
	return vers
}

func resolveDracutBootImagePath(prof *TargetProfile, kver string) string {
	root := prof.TargetRoot
	bootDir := filepath.Join(root, "boot")

	// 1. Verifica file initrd/initramfs già presenti in /boot per questo kernel
	//    (nell'ordine di ricerca di /etc/grub.d/10_linux).
	for _, cand := range []string{
		"initrd.img-" + kver,
		"initramfs-" + kver + ".img",
		"initrd-" + kver + ".img",
		"initrd-" + kver,
	} {
		if pathOrLinkExists(filepath.Join(bootDir, cand)) {
			return "/boot/" + cand
		}
	}

	// 2. Verifica la convenzione di naming usata da eventuali altri kernel presenti in /boot.
	if entries, err := os.ReadDir(bootDir); err == nil {
		hasInitrdImg, hasInitramfsImg, hasInitrdPlain := false, false, false
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if strings.HasSuffix(name, ".old") || strings.HasSuffix(name, ".bak") || name == "eggs-initrd.img" {
				continue
			}
			switch {
			case strings.HasPrefix(name, "initrd.img-"):
				hasInitrdImg = true
			case strings.HasPrefix(name, "initramfs-") && strings.HasSuffix(name, ".img") && !strings.HasPrefix(name, "initramfs-0-rescue-"):
				hasInitramfsImg = true
			case strings.HasPrefix(name, "initrd-") && !strings.HasSuffix(name, ".img") && !strings.HasSuffix(name, ".gz"):
				hasInitrdPlain = true
			}
		}
		switch {
		case hasInitrdImg:
			return "/boot/initrd.img-" + kver
		case hasInitramfsImg:
			return "/boot/initramfs-" + kver + ".img"
		case hasInitrdPlain:
			return "/boot/initrd-" + kver
		}
	}

	// 3. Verifica eventuale configurazione GRUB preesistente (/boot/grub/grub.cfg o /boot/grub2/grub.cfg).
	for _, grubCfgRel := range []string{"boot/grub/grub.cfg", "boot/grub2/grub.cfg"} {
		raw, err := os.ReadFile(filepath.Join(root, grubCfgRel))
		if err != nil {
			continue
		}
		cfg := string(raw)
		switch {
		case strings.Contains(cfg, "initrd.img-"):
			return "/boot/initrd.img-" + kver
		case strings.Contains(cfg, "initramfs-"):
			return "/boot/initramfs-" + kver + ".img"
		case strings.Contains(cfg, "/initrd-") || strings.Contains(cfg, " initrd-") || strings.Contains(cfg, "\tinitrd-"):
			return "/boot/initrd-" + kver
		}
	}

	// 4. Default canonico per famiglia distribuzione:
	//    - Debian/Ubuntu/Devuan (apt): /boot/initrd.img-<kver>
	//    - Fedora/RHEL/openSUSE e altre: /boot/initramfs-<kver>.img
	if prof.PkgManagerName == "apt" || detect.IsDebianFamily(root) {
		return "/boot/initrd.img-" + kver
	}
	return "/boot/initramfs-" + kver + ".img"
}

func regenerateStandardDracut(prof *TargetProfile, out io.Writer) error {
	root := prof.TargetRoot
	machineID := ensureTargetMachineID(root, out)
	kvers := listTargetKernelVersions(root)

	// Se sul target esiste un layout BLS su ESP (/boot/efi/loader/entries), crea preventivamente
	// /boot/efi/<machine-id>/<kver> così dracut può scrivervi senza fallire su ESP appena formattata.
	if isTargetEFIBLSLayout(root) {
		if machineID != "" {
			if len(kvers) > 0 {
				for _, kver := range kvers {
					blsDir := filepath.Join(root, "boot/efi", machineID, kver)
					if err := os.MkdirAll(blsDir, 0755); err != nil {
						return fmt.Errorf("creazione directory BLS %s: %w", blsDir, err)
					}
				}
			} else {
				_ = os.MkdirAll(filepath.Join(root, "boot/efi", machineID), 0755)
			}
		}
		if len(kvers) == 0 {
			return chrootExec(root, out, "dracut", "-f", "--omit", "dmsquash-live", "--regenerate-all")
		}
		for _, kver := range kvers {
			if err := chrootExec(root, out, "dracut", "-f", "--omit", "dmsquash-live", "--kver", kver); err != nil {
				return err
			}
		}
		return nil
	}

	// Sistema con boot via GRUB (nessun layout BLS /boot/efi/loader/entries): passa esplicitamente
	// il percorso classico in /boot con --no-uefi evitando che dracut tenti /boot/efi/<machine-id>/<kver>.
	if err := os.MkdirAll(filepath.Join(root, "boot"), 0755); err != nil {
		return err
	}
	if len(kvers) == 0 {
		return chrootExec(root, out, "dracut", "-f", "--no-uefi", "--omit", "dmsquash-live", "--regenerate-all")
	}
	for _, kver := range kvers {
		outPath := resolveDracutBootImagePath(prof, kver)
		if err := chrootExec(root, out, "dracut", "-f", "--no-uefi", "--omit", "dmsquash-live", outPath, kver); err != nil {
			return err
		}
	}
	return nil
}

func ensureTargetMachineID(targetRoot string, out io.Writer) string {
	mid := filepath.Join(targetRoot, "etc/machine-id")
	if raw, err := os.ReadFile(mid); err == nil {
		if id := strings.TrimSpace(string(raw)); id != "" {
			return id
		}
	}
	if hasTargetBin(targetRoot, "systemd-machine-id-setup") {
		_ = chrootExec(targetRoot, out, "systemd-machine-id-setup")
		if raw, err := os.ReadFile(mid); err == nil {
			if id := strings.TrimSpace(string(raw)); id != "" {
				return id
			}
		}
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		id := hex.EncodeToString(b[:])
		if err := os.MkdirAll(filepath.Dir(mid), 0755); err == nil {
			_ = os.WriteFile(mid, []byte(id+"\n"), 0644)
			return id
		}
	}
	return ""
}

type pacmanKernelTarget struct {
	Kver    string
	PkgBase string
	Suffix  string
}

func resolvePacmanKernels(targetRoot string) ([]pacmanKernelTarget, error) {
	kvers := listTargetKernelModules(targetRoot)
	if len(kvers) == 0 {
		return nil, fmt.Errorf("nessuna directory moduli kernel trovata in %s/lib/modules", targetRoot)
	}

	var kernels []pacmanKernelTarget
	for _, kver := range kvers {
		pkgBase := readKernelPkgBase(targetRoot, kver)
		suffix := pkgBase
		if suffix == "" {
			suffix = kver
		}
		kernels = append(kernels, pacmanKernelTarget{
			Kver:    kver,
			PkgBase: pkgBase,
			Suffix:  suffix,
		})
	}
	return kernels, nil
}

func readKernelPkgBase(targetRoot, kver string) string {
	for _, relPkgBase := range []string{
		filepath.Join("usr/lib/modules", kver, "pkgbase"),
		filepath.Join("lib/modules", kver, "pkgbase"),
	} {
		if raw, err := os.ReadFile(filepath.Join(targetRoot, relPkgBase)); err == nil {
			if pkgName := strings.TrimSpace(string(raw)); pkgName != "" {
				return pkgName
			}
		}
	}
	return ""
}

func regeneratePacmanDracut(prof *TargetProfile, out io.Writer) error {
	targetRoot := prof.TargetRoot
	kernels, err := resolvePacmanKernels(targetRoot)
	if err != nil {
		return err
	}

	bootDir := filepath.Join(targetRoot, "boot")
	if err := os.MkdirAll(bootDir, 0755); err != nil {
		return err
	}

	// Assicura che /boot/vmlinuz-<pkgbase> (o vmlinuz-<kver>) sia presente per ogni kernel
	// prima della generazione initramfs e di grub-mkconfig / systemd-boot.
	ensurePacmanBootVmlinuz(targetRoot)

	// Rimuove eventuali vecchie immagini initramfs-* stantie dell'host/live prima di rigenerarle.
	if entries, err := os.ReadDir(bootDir); err == nil {
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, "initramfs-") && strings.HasSuffix(name, ".img") {
				_ = os.Remove(filepath.Join(bootDir, name))
			}
		}
	}

	hasModulesDir := pathExists(filepath.Join(targetRoot, "usr/lib/dracut/modules.d")) ||
		pathExists(filepath.Join(targetRoot, "lib/dracut/modules.d"))
	wantBtrfs := prof.RootFsType == "btrfs" &&
		(!hasModulesDir || (hasDracutModule(targetRoot, "btrfs") && hasTargetBin(targetRoot, "btrfs")))
	wantCrypt := hasActiveTargetCrypttab(targetRoot) &&
		(!hasModulesDir || hasDracutModule(targetRoot, "crypt"))

	for _, kt := range kernels {
		targetRel := fmt.Sprintf("initramfs-%s.img", kt.Suffix)
		args := []string{
			"-N",
			"--no-hostonly-cmdline",
			"-f",
			"--omit", "dmsquash-live",
		}
		if wantBtrfs {
			args = append(args, "--add", "btrfs")
		}
		if wantCrypt {
			args = append(args, "--add", "crypt", "-I", "/etc/crypttab")
		}
		args = append(args, "--kver", kt.Kver, "/boot/"+targetRel)

		if err := chrootExec(targetRoot, out, "dracut", args...); err != nil {
			return err
		}

		// Se in /boot esiste anche vmlinuz-<kver> distinto da vmlinuz-<pkgbase>, allinea
		// l'initramfs corrispondente allo stesso identico kernel (mai incrociando kernel diversi).
		if kt.PkgBase != "" && kt.PkgBase != kt.Kver && pathExists(filepath.Join(bootDir, "vmlinuz-"+kt.Kver)) {
			kverInitPath := filepath.Join(bootDir, fmt.Sprintf("initramfs-%s.img", kt.Kver))
			if !pathExists(kverInitPath) {
				if err := os.Symlink(targetRel, kverInitPath); err != nil {
					_ = sys.CopyFileStreaming(filepath.Join(bootDir, targetRel), kverInitPath)
				}
			}
		}
	}
	return nil
}

func hasDracutModule(targetRoot, modName string) bool {
	for _, base := range []string{"usr/lib/dracut/modules.d", "lib/dracut/modules.d"} {
		matches, err := filepath.Glob(filepath.Join(targetRoot, base, "[0-9][0-9]"+modName))
		if err == nil && len(matches) > 0 {
			return true
		}
	}
	return false
}

func hasActiveTargetCrypttab(targetRoot string) bool {
	raw, err := os.ReadFile(filepath.Join(targetRoot, "etc/crypttab"))
	if err != nil {
		return false
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(ln)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			return true
		}
	}
	return false
}

func ensureMkinitcpioBtrfsHook(confPath string) {
	raw, err := os.ReadFile(confPath)
	if err != nil {
		return
	}
	var lines []string
	changed := false
	for _, ln := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "HOOKS=") && !strings.Contains(trimmed, "btrfs") && strings.Contains(ln, "filesystems") {
			ln = strings.Replace(ln, "filesystems", "btrfs filesystems", 1)
			changed = true
		}
		lines = append(lines, ln)
	}
	if changed {
		_ = os.WriteFile(confPath, []byte(strings.Join(lines, "\n")), 0644)
	}
}

func regenerateAlpineMkinitfs(prof *TargetProfile, modKvers []string, out io.Writer) error {
	root := prof.TargetRoot
	mkinitfsConf := filepath.Join(root, "etc/mkinitfs/mkinitfs.conf")
	ensureAlpineMkinitfsConfig(root, mkinitfsConf, prof.RootFsType)

	if prof.RootFsType == "btrfs" && hasTargetBin(root, "rc-update") {
		if pathExists(filepath.Join(root, "etc/init.d/btrfs-scan")) {
			_ = chrootExec(root, out, "rc-update", "add", "btrfs-scan", "boot")
		}
	}

	kvers := modKvers
	if len(kvers) == 0 {
		if entries, err := os.ReadDir(filepath.Join(root, "boot")); err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasPrefix(e.Name(), "vmlinuz-") {
					kvers = append(kvers, strings.TrimPrefix(e.Name(), "vmlinuz-"))
				}
			}
		}
	}
	if len(kvers) == 0 {
		return fmt.Errorf("nessun kernel trovato in %s/lib/modules per mkinitfs", root)
	}

	built := 0
	for _, kver := range kvers {
		targets := alpineInitramfsTargetsForKernel(root, kver)
		for _, relOut := range targets {
			if err := chrootExec(root, out, "mkinitfs", "-o", relOut, kver); err != nil {
				return fmt.Errorf("mkinitfs (%s -> %s): %w", kver, relOut, err)
			}
			built++
		}
	}
	if built == 0 {
		return fmt.Errorf("nessuna immagine initramfs generata da mkinitfs in %s", root)
	}
	return nil
}

func alpineInitramfsTargetsForKernel(targetRoot, kver string) []string {
	var targets []string
	seen := make(map[string]bool)
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			targets = append(targets, p)
		}
	}

	if dash := strings.LastIndexByte(kver, '-'); dash > 0 && dash+1 < len(kver) {
		flavor := kver[dash+1:]
		if pathExists(filepath.Join(targetRoot, "boot", "vmlinuz-"+flavor)) ||
			!pathExists(filepath.Join(targetRoot, "boot", "vmlinuz-"+kver)) {
			add("/boot/initramfs-" + flavor)
		}
	}
	if pathExists(filepath.Join(targetRoot, "boot", "vmlinuz-"+kver)) || len(targets) == 0 {
		add("/boot/initramfs-" + kver)
	}
	return targets
}

// ensureAlpineMkinitfsConfig rimuove eventuali residui oalive da /etc/mkinitfs/mkinitfs.conf,
// assicura i controller storage standard presenti in features.d (virtio, scsi, ata, nvme, usb)
// e aggiunge dinamicamente la feature del filesystem root (es. btrfs, xfs, f2fs) se necessaria.
func ensureAlpineMkinitfsConfig(targetRoot, confPath, rootFsType string) {
	raw, err := os.ReadFile(confPath)
	if err != nil {
		return
	}
	var wantFeats []string
	for _, ctrl := range []string{"ata", "scsi", "virtio", "nvme", "usb"} {
		if targetHasMkinitfsFeature(targetRoot, ctrl) {
			wantFeats = append(wantFeats, ctrl)
		}
	}
	switch strings.ToLower(strings.TrimSpace(rootFsType)) {
	case "btrfs", "xfs", "f2fs", "ext4":
		wantFeats = append(wantFeats, strings.ToLower(strings.TrimSpace(rootFsType)))
	}

	lines := strings.Split(string(raw), "\n")
	changed := false
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if !strings.HasPrefix(trimmed, "features=") {
			continue
		}
		_, val, ok := strings.Cut(ln, "=")
		if !ok {
			continue
		}
		valTrim := strings.Trim(strings.TrimSpace(val), `"'`)
		fields := strings.Fields(valTrim)
		var kept []string
		seen := make(map[string]bool)
		for _, f := range fields {
			if f == "oalive" {
				changed = true
				continue
			}
			if !seen[f] {
				seen[f] = true
				kept = append(kept, f)
			}
		}
		for _, wf := range wantFeats {
			if wf != "" && !seen[wf] {
				seen[wf] = true
				kept = append(kept, wf)
				changed = true
			}
		}
		if changed {
			lines[i] = fmt.Sprintf("features=%q", strings.Join(kept, " "))
		}
	}
	if changed {
		_ = os.WriteFile(confPath, []byte(strings.Join(lines, "\n")), 0644)
	}
}

func targetHasMkinitfsFeature(targetRoot, feat string) bool {
	if targetRoot == "" {
		return false
	}
	for _, base := range []string{"etc/mkinitfs/features.d", "usr/share/mkinitfs/features.d"} {
		for _, ext := range []string{".modules", ".files"} {
			if pathExists(filepath.Join(targetRoot, base, feat+ext)) {
				return true
			}
		}
	}
	return false
}

func installTargetBootloader(prof *TargetProfile, out io.Writer) error {
	root := prof.TargetRoot

	// Disabilita BLS su sistemi DNF o con relabel SELinux, così grub2-mkconfig
	// applica sempre i parametri di /etc/default/grub (incluso Kamikaze enforcing=0).
	disableBLS := prof.PkgManagerName == "dnf" || prof.SELinux.NeedsTargetRelabel()
	grubDefaultPath := filepath.Join(root, "etc/default/grub")
	enableGrubOSProber(grubDefaultPath, disableBLS)
	sanitizeTargetGrubCmdline(grubDefaultPath, prof.SwapUUID, hasActiveTargetCrypttab(root))
	if prof.PkgManagerName == "apk" {
		alignAlpineGrubRootFs(grubDefaultPath, prof.RootFsType)
	}

	switch prof.PkgManagerName {
	case "zypper":
		ensureBtrfsRootBootSymlink(prof, out)
	case "pacman":
		ensureBtrfsRootBootSymlink(prof, out)
		ensurePacmanBootVmlinuz(root)
	case "apk":
		ensureBtrfsRootBootSymlink(prof, out)
	}

	// Su Alpine con filesystem root Btrfs (subvolume /@), un bind-mount di / su se stesso dentro il chroot
	// consente a grub-probe / grub-mkconfig di rilevare correttamente il layout Btrfs senza fallire.
	if prof.PkgManagerName == "apk" && prof.RootFsType == "btrfs" {
		if err := chrootExec(root, out, "mount", "--bind", "/", "/"); err == nil {
			defer func() {
				_ = chrootExec(root, out, "umount", "-l", "/")
			}()
		}
	}

	// Gestione universale SELinux post-installazione (indipendente dalla distro):
	//  - se il target supporta autorelabel systemd + GRUB, attiva /.autorelabel e il
	//    servizio Kamikaze (Fase 1: primo boot con enforcing=0 per completare il relabeling;
	//    Fase 2: krill-selinux-cleanup.service ripristina GRUB enforcing e riavvia);
	//  - altrimenti disabilita SELinux in fallback sicuro per evitare blocchi su file unlabeled_t.
	armKamikaze := false
	origGrubTimeout := "5"
	if prof.SELinux.NeedsTargetRelabel() {
		if canArmSELinuxKamikaze(prof) {
			fmt.Fprintln(out, "   [SELinux] Predisposizione /.autorelabel e iniezione Kamikaze (Fase 1: enforcing=0)...")
			if err := os.WriteFile(filepath.Join(root, ".autorelabel"), []byte("-F\n"), 0644); err != nil {
				return fmt.Errorf("scrittura /.autorelabel: %w", err)
			}
			origGrubTimeout = injectKamikazeGrubDefaults(filepath.Join(root, "etc/default/grub"))
			armKamikaze = true
		} else {
			fmt.Fprintln(out, "   [SELinux] Supporto selinux-autorelabel/GRUB assente: disabilitazione SELinux sul target...")
			disableTargetSELinuxFallback(root)
		}
	}

	var bootErr error
	if prof.IsUEFI {
		bootErr = installUEFIBootloader(prof, out)
	} else if runtime.GOARCH == "riscv64" {
		bootErr = installSpacemitRISCVBootloader(prof, out)
	} else {
		bootErr = installBIOSBootloader(prof, out)
	}
	if bootErr != nil {
		return bootErr
	}

	if armKamikaze {
		fmt.Fprintln(out, "   [SELinux] Attivazione servizio Kamikaze post-relabel (Fase 2: krill-selinux-cleanup.service)...")
		if err := installKamikazeSELinuxService(prof, origGrubTimeout, out); err != nil {
			return fmt.Errorf("installazione servizio Kamikaze SELinux: %w", err)
		}
	}
	return nil
}

func installUEFIBootloader(prof *TargetProfile, out io.Writer) error {
	root := prof.TargetRoot
	arch := currentEFIArchSpec()

	// Arch / Pacman con systemd-boot (quando loader.conf è presente o grub-install non è installato)
	useSystemdBoot := prof.PkgManagerName == "pacman" && (pathExists(filepath.Join(root, "boot/loader/loader.conf")) ||
		pathExists(filepath.Join(root, "boot/efi/loader/loader.conf")) ||
		(!hasTargetBin(root, "grub-install") && hasTargetBin(root, "bootctl")))
	if useSystemdBoot {
		return installSystemdBootUEFI(prof, out)
	}

	grubInstall := "grub-install"
	grubMkconfig := "grub-mkconfig"
	grubCfgDest := "/boot/grub/grub.cfg"
	if !hasTargetBin(root, "grub-install") && hasTargetBin(root, "grub2-install") {
		grubInstall = "grub2-install"
		grubMkconfig = "grub2-mkconfig"
		grubCfgDest = "/boot/grub2/grub.cfg"
	}

	espIDDir := filepath.Join(root, "boot/efi/EFI", prof.DistroID)
	espBootDir := filepath.Join(root, "boot/efi/EFI/BOOT")

	// Su Fedora/RHEL i pacchetti grub2-efi depositano shim/grub pre-firmati nella directory /boot/efi/EFI
	// del filesystem root prima che la ESP FAT venga montata sopra: se la ESP è vuota li recuperiamo.
	if prof.PkgManagerName == "dnf" &&
		!pathExists(filepath.Join(espIDDir, arch.ShimBin)) &&
		!pathExists(filepath.Join(espIDDir, arch.GrubBin)) {
		restoreShadowedDnfEFI(root, out)
	}

	installArgs := []string{
		"--target=" + arch.GrubTarget,
		"--efi-directory=/boot/efi",
		"--bootloader-id=" + prof.DistroID,
		"--recheck",
	}
	if prof.PkgManagerName == "dnf" || prof.PkgManagerName == "zypper" {
		installArgs = append(installArgs, "--force")
	}
	if prof.PkgManagerName == "apk" {
		installArgs = append(installArgs, "--no-nvram")
		if prof.RootFsType == "btrfs" {
			installArgs = append(installArgs, "--modules=btrfs zstd")
		}
	}

	if err := chrootExec(root, out, grubInstall, installArgs...); err != nil {
		// Tollera errori di scrittura NVRAM efibootmgr in VM/QEMU se il binario .efi è stato scritto sulla ESP
		hasEFI := pathExists(filepath.Join(espIDDir, arch.GrubBin)) ||
			pathExists(filepath.Join(espIDDir, arch.ShimBin)) ||
			pathExists(filepath.Join(espIDDir, "grub.efi"))
		if !hasEFI {
			return fmt.Errorf("%s UEFI fallito senza generare %s: %w", grubInstall, arch.GrubBin, err)
		}
	}

	// Popola sempre anche il percorso removibile standard /EFI/BOOT/BOOT<ARCH>.EFI
	if err := os.MkdirAll(espBootDir, 0755); err == nil {
		populateFallbackESPBoot(espIDDir, espBootDir, arch)
	}

	// Se il binario GRUB EFI firmato incorpora un prefisso vendor diverso da prof.DistroID
	// (es. /EFI/kylin o /EFI/ubuntu su openKylin), replica lo stub grub.cfg anche lì
	// per evitare che al riavvio si fermi sul prompt "grub>".
	mirrorVendorESPGrubCfg(root, espIDDir, prof.DistroID, arch)

	if prof.PkgManagerName == "apt" && hasTargetBin(root, "update-grub") {
		return chrootExec(root, out, "update-grub")
	}
	if err := chrootExec(root, out, grubMkconfig, "-o", grubCfgDest); err != nil {
		return err
	}
	if prof.PkgManagerName == "dnf" || prof.PkgManagerName == "zypper" {
		_ = os.MkdirAll(espIDDir, 0755)
		_ = chrootExec(root, out, grubMkconfig, "-o", fmt.Sprintf("/boot/efi/EFI/%s/grub.cfg", prof.DistroID))
		if pathExists(filepath.Join(espIDDir, "grub.cfg")) && pathExists(espBootDir) {
			_ = sys.CopyFileStreaming(filepath.Join(espIDDir, "grub.cfg"), filepath.Join(espBootDir, "grub.cfg"))
		}
		mirrorVendorESPGrubCfg(root, espIDDir, prof.DistroID, arch)
	}
	return nil
}

func populateFallbackESPBoot(espIDDir, espBootDir string, arch efiArchSpec) {
	grubSuffix := strings.TrimPrefix(arch.GrubBin, "grub")
	mmBin := "mm" + grubSuffix
	fbBin := "fb" + grubSuffix

	switch {
	case pathExists(filepath.Join(espIDDir, arch.ShimBin)):
		_ = sys.CopyFileStreaming(filepath.Join(espIDDir, arch.ShimBin), filepath.Join(espBootDir, arch.BootBin))
		for _, extra := range []string{arch.GrubBin, mmBin, fbBin} {
			if pathExists(filepath.Join(espIDDir, extra)) {
				_ = sys.CopyFileStreaming(filepath.Join(espIDDir, extra), filepath.Join(espBootDir, extra))
			}
		}
	case pathExists(filepath.Join(espIDDir, "shim.efi")):
		_ = sys.CopyFileStreaming(filepath.Join(espIDDir, "shim.efi"), filepath.Join(espBootDir, arch.BootBin))
		for _, extra := range []string{arch.GrubBin, "grub.efi"} {
			if pathExists(filepath.Join(espIDDir, extra)) {
				_ = sys.CopyFileStreaming(filepath.Join(espIDDir, extra), filepath.Join(espBootDir, arch.GrubBin))
				break
			}
		}
	case pathExists(filepath.Join(espIDDir, arch.GrubBin)):
		_ = sys.CopyFileStreaming(filepath.Join(espIDDir, arch.GrubBin), filepath.Join(espBootDir, arch.BootBin))
	case pathExists(filepath.Join(espIDDir, "grub.efi")):
		_ = sys.CopyFileStreaming(filepath.Join(espIDDir, "grub.efi"), filepath.Join(espBootDir, arch.BootBin))
	}

	if pathExists(filepath.Join(espIDDir, "grub.cfg")) {
		_ = sys.CopyFileStreaming(filepath.Join(espIDDir, "grub.cfg"), filepath.Join(espBootDir, "grub.cfg"))
	}
}

func mirrorVendorESPGrubCfg(targetRoot, espIDDir, distroID string, arch efiArchSpec) {
	stubCfg := filepath.Join(espIDDir, "grub.cfg")
	if !pathExists(stubCfg) {
		return
	}
	for _, cand := range []string{
		filepath.Join(espIDDir, arch.GrubBin),
		filepath.Join(espIDDir, "grub.efi"),
		filepath.Join(targetRoot, "boot/efi/EFI/BOOT", arch.GrubBin),
		filepath.Join(targetRoot, "boot/efi/EFI/BOOT", arch.BootBin),
	} {
		vendor := sys.DetectEmbeddedEFIVendorFile(cand)
		if vendor == "" || strings.EqualFold(vendor, distroID) || strings.EqualFold(vendor, "BOOT") {
			continue
		}
		vendorDir := filepath.Join(targetRoot, "boot/efi/EFI", vendor)
		vendorCfg := filepath.Join(vendorDir, "grub.cfg")
		if !pathExists(vendorCfg) {
			if err := os.MkdirAll(vendorDir, 0755); err == nil {
				_ = sys.CopyFileStreaming(stubCfg, vendorCfg)
			}
		}
	}
}

func installSystemdBootUEFI(prof *TargetProfile, out io.Writer) error {
	root := prof.TargetRoot
	if err := chrootRun(root, out, "bootctl", "install", "--esp-path=/boot/efi"); err != nil {
		return err
	}

	entriesDir := filepath.Join(root, "boot/efi/loader/entries")
	if err := os.MkdirAll(entriesDir, 0755); err != nil {
		return err
	}

	rootFlags := ""
	if prof.RootFsType == "btrfs" {
		rootFlags = " rootflags=subvol=@"
	}

	ucodeLine := ""
	for _, uc := range []string{"amd-ucode.img", "intel-ucode.img"} {
		src := filepath.Join(root, "boot", uc)
		if pathExists(src) {
			_ = sys.CopyFileStreaming(src, filepath.Join(root, "boot/efi", uc))
			ucodeLine = "initrd  /" + uc + "\n"
		}
	}

	bootEntries, _ := os.ReadDir(filepath.Join(root, "boot"))
	defaultEntry := ""
	for _, e := range bootEntries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "vmlinuz-") {
			continue
		}
		kf := e.Name()
		suffix := strings.TrimPrefix(kf, "vmlinuz-")
		initName := "initramfs-" + suffix + ".img"

		_ = sys.CopyFileStreaming(filepath.Join(root, "boot", kf), filepath.Join(root, "boot/efi", kf))
		if pathExists(filepath.Join(root, "boot", initName)) {
			_ = sys.CopyFileStreaming(filepath.Join(root, "boot", initName), filepath.Join(root, "boot/efi", initName))
		}

		entryFile := fmt.Sprintf("%s-%s.conf", prof.DistroID, suffix)
		if defaultEntry == "" {
			defaultEntry = entryFile
		}
		entryBody := fmt.Sprintf("title   %s (%s)\nlinux   /%s\n%sinitrd  /%s\noptions root=%s rw%s\n",
			prof.PrettyName, suffix, kf, ucodeLine, initName, prof.RootDeviceSpec, rootFlags)
		if err := os.WriteFile(filepath.Join(entriesDir, entryFile), []byte(entryBody), 0644); err != nil {
			return err
		}
	}

	loaderConf := filepath.Join(root, "boot/efi/loader/loader.conf")
	if defaultEntry != "" && !pathExists(loaderConf) {
		body := fmt.Sprintf("default %s\ntimeout 5\nconsole-mode max\neditor yes\n", defaultEntry)
		_ = os.WriteFile(loaderConf, []byte(body), 0644)
	}
	return nil
}

func installBIOSBootloader(prof *TargetProfile, out io.Writer) error {
	root := prof.TargetRoot
	disk := prof.TargetDisk
	if disk == "" {
		return fmt.Errorf("impossibile determinare il disco fisico di destinazione per grub-install BIOS")
	}

	grubInstall := "grub-install"
	grubMkconfig := "grub-mkconfig"
	grubCfgDest := "/boot/grub/grub.cfg"
	if !hasTargetBin(root, "grub-install") && hasTargetBin(root, "grub2-install") {
		grubInstall = "grub2-install"
		grubMkconfig = "grub2-mkconfig"
		grubCfgDest = "/boot/grub2/grub.cfg"
	}

	if err := chrootExec(root, out, grubInstall, "--target=i386-pc", "--recheck", disk); err != nil {
		return err
	}
	if prof.PkgManagerName == "apt" && hasTargetBin(root, "update-grub") {
		return chrootExec(root, out, "update-grub")
	}
	return chrootExec(root, out, grubMkconfig, "-o", grubCfgDest)
}

func installSpacemitRISCVBootloader(prof *TargetProfile, out io.Writer) error {
	if prof.TargetDisk == "" {
		return nil
	}
	assetsDir := filepath.Join(prof.TargetRoot, "usr/share/penguins-eggs/spacemit")
	if !pathExists(assetsDir) {
		assetsDir = filepath.Join(prof.TargetRoot, "etc/penguins-eggs.d/spacemit")
	}
	if !pathExists(assetsDir) {
		return nil
	}
	for _, item := range []struct {
		rel  string
		part int
	}{
		{"factory/FSBL.bin", 1},
		{"fw_dynamic.itb", 3},
		{"u-boot.itb", 4},
	} {
		src := filepath.Join(assetsDir, item.rel)
		if pathExists(src) {
			_ = hostRun(out, "dd", "if="+src, "of="+MakePartPath(prof.TargetDisk, item.part), "conv=fsync", "status=none")
		}
	}
	return nil
}

// --- HELPER CHROOT, MOUNT E RILEVAMENTO DISCO ---

func ensureTargetVirtualMounts(targetRoot string, out io.Writer) error {
	type vMount struct {
		args     []string
		dir      string
		optional bool
	}
	vms := []vMount{
		{[]string{"-t", "proc", "proc"}, filepath.Join(targetRoot, "proc"), false},
		{[]string{"-t", "sysfs", "sys"}, filepath.Join(targetRoot, "sys"), false},
		{[]string{"--bind", "/dev"}, filepath.Join(targetRoot, "dev"), false},
		{[]string{"-t", "devpts", "devpts"}, filepath.Join(targetRoot, "dev/pts"), false},
		{[]string{"-t", "tmpfs", "tmpfs"}, filepath.Join(targetRoot, "run"), false},
	}
	if pathExists("/run/udev") {
		vms = append(vms, vMount{[]string{"--bind", "/run/udev"}, filepath.Join(targetRoot, "run/udev"), true})
	}
	if pathExists("/sys/firmware/efi/efivars") {
		vms = append(vms, vMount{[]string{"-t", "efivarfs", "efivarfs"}, filepath.Join(targetRoot, "sys/firmware/efi/efivars"), true})
	}

	for _, vm := range vms {
		if isMountedPoint(vm.dir) {
			continue
		}
		if err := os.MkdirAll(vm.dir, 0755); err != nil {
			if vm.optional {
				continue
			}
			return err
		}
		if err := hostRun(out, "mount", append(vm.args, vm.dir)...); err != nil {
			if vm.optional {
				continue
			}
			return err
		}
	}
	return nil
}

func restoreShadowedDnfEFI(targetRoot string, out io.Writer) {
	espMount := filepath.Join(targetRoot, "boot/efi")
	var espDev string
	if raw, err := os.ReadFile("/proc/mounts"); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(ln)
			if len(fields) >= 2 && fields[1] == espMount {
				espDev = fields[0]
				break
			}
		}
	}
	if espDev == "" {
		return
	}

	backupDir, err := os.MkdirTemp("", "eggs-efi-shadow-")
	if err != nil {
		return
	}
	defer os.RemoveAll(backupDir)

	if err := hostRun(out, "umount", espMount); err != nil {
		return
	}
	shadowEFI := filepath.Join(espMount, "EFI")
	hasShadow := pathExists(shadowEFI)
	if hasShadow {
		_ = copyDirFlatOrRecursive(shadowEFI, backupDir)
	}
	if err := hostRun(out, "mount", "-t", "vfat", espDev, espMount); err == nil && hasShadow {
		_ = os.MkdirAll(shadowEFI, 0755)
		_ = copyDirFlatOrRecursive(backupDir, shadowEFI)
	}
}

func ensureBtrfsRootBootSymlink(prof *TargetProfile, out io.Writer) {
	if prof.RootFsType != "btrfs" || prof.RootDeviceSpec == "" {
		return
	}
	rootDev := resolveBlockSpec(prof.RootDeviceSpec)
	if rootDev == "" {
		return
	}
	tmpMnt, err := os.MkdirTemp("", "eggs-btrfs-raw-")
	if err != nil {
		return
	}
	defer os.RemoveAll(tmpMnt)

	if err := hostRun(out, "mount", "-o", "subvolid=5", rootDev, tmpMnt); err == nil {
		_ = os.Symlink("@/boot", filepath.Join(tmpMnt, "boot"))
		_ = hostRun(out, "umount", tmpMnt)
	} else if err := hostRun(out, "mount", rootDev, tmpMnt); err == nil {
		_ = os.Symlink("@/boot", filepath.Join(tmpMnt, "boot"))
		_ = hostRun(out, "umount", tmpMnt)
	}
}

func ensurePacmanBootVmlinuz(targetRoot string) {
	bootDir := filepath.Join(targetRoot, "boot")
	kernels, err := resolvePacmanKernels(targetRoot)
	if err != nil {
		return
	}
	for _, kt := range kernels {
		dest := filepath.Join(bootDir, "vmlinuz-"+kt.Suffix)
		if pathExists(dest) {
			continue
		}
		for _, candRel := range []string{
			filepath.Join("usr/lib/modules", kt.Kver, "vmlinuz"),
			filepath.Join("lib/modules", kt.Kver, "vmlinuz"),
		} {
			cand := filepath.Join(targetRoot, candRel)
			if pathExists(cand) {
				_ = os.MkdirAll(bootDir, 0755)
				_ = sys.CopyFileStreaming(cand, dest)
				break
			}
		}
	}
}

// sanitizeTargetGrubCmdline rimuove o aggiorna da /etc/default/grub eventuali UUID stantii
// dell'host originale (es. resume=UUID=..., rd.luks.uuid=..., cryptdevice=...) che su sistemi
// dracut/systemd bloccherebbero il boot del nuovo sistema in attesa di partizioni inesistenti.
func sanitizeTargetGrubCmdline(grubDefaultPath string, swapUUID string, hasActiveCrypt bool) {
	raw, err := os.ReadFile(grubDefaultPath)
	if err != nil {
		return
	}
	lines := strings.Split(string(raw), "\n")
	changed := false
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		var key string
		switch {
		case strings.HasPrefix(trimmed, "GRUB_CMDLINE_LINUX_DEFAULT="):
			key = "GRUB_CMDLINE_LINUX_DEFAULT"
		case strings.HasPrefix(trimmed, "GRUB_CMDLINE_LINUX="):
			key = "GRUB_CMDLINE_LINUX"
		default:
			continue
		}
		updated := rewriteStaleGrubLine(ln, key, swapUUID, hasActiveCrypt)
		if updated != ln {
			lines[i] = updated
			changed = true
		}
	}
	if changed {
		_ = os.WriteFile(grubDefaultPath, []byte(strings.Join(lines, "\n")), 0644)
	}
}

func rewriteStaleGrubLine(line, key, swapUUID string, hasActiveCrypt bool) string {
	_, rawVal, ok := strings.Cut(line, "=")
	if !ok {
		return line
	}
	trimmedVal := strings.TrimSpace(rawVal)
	quote := `"`
	if strings.HasPrefix(trimmedVal, `'`) && strings.HasSuffix(trimmedVal, `'`) && len(trimmedVal) >= 2 {
		quote = `'`
		trimmedVal = trimmedVal[1 : len(trimmedVal)-1]
	} else if strings.HasPrefix(trimmedVal, `"`) && strings.HasSuffix(trimmedVal, `"`) && len(trimmedVal) >= 2 {
		trimmedVal = trimmedVal[1 : len(trimmedVal)-1]
	}

	tokens := strings.Fields(trimmedVal)
	var out []string
	for _, tok := range tokens {
		switch {
		case strings.HasPrefix(tok, "resume="):
			if swapUUID != "" {
				out = append(out, "resume=UUID="+swapUUID)
			}
		case strings.HasPrefix(tok, "resumeflags="):
			if swapUUID != "" {
				out = append(out, tok)
			}
		case !hasActiveCrypt && (strings.HasPrefix(tok, "rd.luks.") ||
			strings.HasPrefix(tok, "cryptdevice=") ||
			strings.HasPrefix(tok, "cryptkey=")):
			continue
		default:
			out = append(out, tok)
		}
	}
	return fmt.Sprintf("%s=%s%s%s", key, quote, strings.Join(out, " "), quote)
}

// alignAlpineGrubRootFs allinea su Alpine Linux i parametri rootfstype= e modules=
// in /etc/default/grub (che upstream cabla a ext4) con il vero filesystem root scelto in Krill.
func alignAlpineGrubRootFs(grubDefaultPath, rootFsType string) {
	fsType := strings.ToLower(strings.TrimSpace(rootFsType))
	if fsType == "" {
		fsType = "ext4"
	}
	raw, err := os.ReadFile(grubDefaultPath)
	if err != nil {
		return
	}

	knownFs := map[string]bool{
		"ext4": true, "ext3": true, "ext2": true,
		"btrfs": true, "xfs": true, "f2fs": true, "zfs": true,
	}

	lines := strings.Split(string(raw), "\n")
	changed := false
	foundDefault := false

	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if !strings.HasPrefix(trimmed, "GRUB_CMDLINE_LINUX_DEFAULT=") {
			continue
		}
		foundDefault = true
		_, rawVal, ok := strings.Cut(ln, "=")
		if !ok {
			continue
		}
		trimmedVal := strings.TrimSpace(rawVal)
		quote := `"`
		if strings.HasPrefix(trimmedVal, `'`) && strings.HasSuffix(trimmedVal, `'`) && len(trimmedVal) >= 2 {
			quote = `'`
			trimmedVal = trimmedVal[1 : len(trimmedVal)-1]
		} else if strings.HasPrefix(trimmedVal, `"`) && strings.HasSuffix(trimmedVal, `"`) && len(trimmedVal) >= 2 {
			trimmedVal = trimmedVal[1 : len(trimmedVal)-1]
		}

		tokens := strings.Fields(trimmedVal)
		hasRootFsType := false
		hasModules := false
		for j, tok := range tokens {
			switch {
			case strings.HasPrefix(tok, "rootfstype="):
				tokens[j] = "rootfstype=" + fsType
				hasRootFsType = true
			case strings.HasPrefix(tok, "modules="):
				hasModules = true
				modsRaw := strings.TrimPrefix(tok, "modules=")
				var mods []string
				hasTargetMod := false
				replacedFsMod := false
				for _, m := range strings.Split(modsRaw, ",") {
					m = strings.TrimSpace(m)
					if m == "" {
						continue
					}
					if m == fsType {
						hasTargetMod = true
						mods = append(mods, m)
					} else if knownFs[m] && !replacedFsMod {
						mods = append(mods, fsType)
						hasTargetMod = true
						replacedFsMod = true
					} else {
						mods = append(mods, m)
					}
				}
				if !hasTargetMod {
					mods = append(mods, fsType)
				}
				tokens[j] = "modules=" + strings.Join(mods, ",")
			}
		}
		if !hasRootFsType {
			tokens = append(tokens, "rootfstype="+fsType)
		}
		if !hasModules {
			tokens = append(tokens, "modules=sd-mod,usb-storage,"+fsType)
		}

		updated := fmt.Sprintf("GRUB_CMDLINE_LINUX_DEFAULT=%s%s%s", quote, strings.Join(tokens, " "), quote)
		if updated != ln {
			lines[i] = updated
			changed = true
		}
	}

	if !foundDefault {
		lines = append(lines, fmt.Sprintf(`GRUB_CMDLINE_LINUX_DEFAULT="modules=sd-mod,usb-storage,%s rootfstype=%s quiet"`, fsType, fsType))
		changed = true
	}

	if changed {
		_ = os.WriteFile(grubDefaultPath, []byte(strings.Join(lines, "\n")), 0644)
	}
}

func enableGrubOSProber(grubDefaultPath string, disableBLS bool) {
	raw, err := os.ReadFile(grubDefaultPath)
	if err != nil {
		return
	}
	lines := strings.Split(string(raw), "\n")
	hasProber, hasRecordfail, hasBLS := false, false, false

	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(trimmed, "GRUB_DISABLE_OS_PROBER="):
			lines[i] = "GRUB_DISABLE_OS_PROBER=false"
			hasProber = true
		case strings.HasPrefix(trimmed, "GRUB_RECORDFAIL_TIMEOUT="):
			lines[i] = "GRUB_RECORDFAIL_TIMEOUT=0"
			hasRecordfail = true
		case disableBLS && strings.HasPrefix(trimmed, "GRUB_ENABLE_BLSCFG="):
			lines[i] = "GRUB_ENABLE_BLSCFG=false"
			hasBLS = true
		}
	}
	if !hasProber {
		lines = append(lines, "GRUB_DISABLE_OS_PROBER=false")
	}
	if !hasRecordfail {
		lines = append(lines, "GRUB_RECORDFAIL_TIMEOUT=0")
	}
	if disableBLS && !hasBLS {
		lines = append(lines, "GRUB_ENABLE_BLSCFG=false")
	}
	_ = os.WriteFile(grubDefaultPath, []byte(strings.Join(lines, "\n")), 0644)
}

func parseTargetFstab(fstabPath string) (rootSpec string, rootFs string, swapUUID string) {
	raw, err := os.ReadFile(fstabPath)
	if err != nil {
		return "", "", ""
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 3 {
			continue
		}
		if fields[1] == "/" && rootSpec == "" {
			rootSpec = fields[0]
			rootFs = fields[2]
		}
		if fields[2] == "swap" && strings.HasPrefix(fields[0], "UUID=") && swapUUID == "" {
			swapUUID = strings.TrimPrefix(fields[0], "UUID=")
		}
	}
	return rootSpec, rootFs, swapUUID
}

func detectInstalledTargetDisk(targetRoot string, explicitDevice string, fstabRootSpec string) string {
	for _, cand := range []string{explicitDevice, os.Getenv("KRILL_TARGET_DEVICE")} {
		cand = strings.TrimSpace(cand)
		if cand != "" {
			return parentDiskFromDevice(cand)
		}
	}

	var rootSrc string
	if raw, err := os.ReadFile("/proc/mounts"); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(ln)
			if len(fields) >= 2 && fields[1] == targetRoot {
				rootSrc = fields[0]
				break
			}
		}
	}
	if rootSrc == "" && fstabRootSpec != "" {
		rootSrc = resolveBlockSpec(fstabRootSpec)
	}
	if rootSrc == "" {
		return ""
	}

	if lsblkBin, err := lookupSystemBin("lsblk"); err == nil {
		if out, runErr := exec.Command(lsblkBin, "-ndo", "PKNAME", rootSrc).Output(); runErr == nil {
			for _, ln := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				pk := strings.TrimSpace(ln)
				if pk != "" {
					return parentDiskFromDevice("/dev/" + pk)
				}
			}
		}
	}
	return parentDiskFromDevice(rootSrc)
}

func parentDiskFromDevice(dev string) string {
	dev = strings.TrimSpace(dev)
	if idx := strings.IndexByte(dev, '['); idx > 0 {
		dev = dev[:idx]
	}
	base := filepath.Base(dev)
	hasPartP := strings.HasPrefix(base, "nvme") || strings.HasPrefix(base, "mmcblk") || strings.HasPrefix(base, "loop")
	if hasPartP {
		if pIdx := strings.LastIndexByte(dev, 'p'); pIdx > 0 && allDigits(dev[pIdx+1:]) {
			return dev[:pIdx]
		}
		return dev
	}
	end := len(dev)
	for end > 0 && dev[end-1] >= '0' && dev[end-1] <= '9' {
		end--
	}
	if end > 0 && end < len(dev) {
		return dev[:end]
	}
	return dev
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func resolveBlockSpec(spec string) string {
	spec = strings.TrimSpace(spec)
	if strings.HasPrefix(spec, "/dev/") {
		return spec
	}
	if strings.HasPrefix(spec, "UUID=") || strings.HasPrefix(spec, "LABEL=") {
		if findfsBin, err := lookupSystemBin("findfs"); err == nil {
			if out, runErr := exec.Command(findfsBin, spec).Output(); runErr == nil {
				return strings.TrimSpace(string(out))
			}
		}
	}
	return ""
}

func listTargetKernelModules(targetRoot string) []string {
	seen := make(map[string]bool)
	var validVers, allVers []string
	for _, rel := range []string{"lib/modules", "usr/lib/modules"} {
		baseDir := filepath.Join(targetRoot, rel)
		entries, err := os.ReadDir(baseDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || strings.Contains(name, "extramodules") || seen[name] {
				continue
			}
			seen[name] = true
			allVers = append(allVers, name)

			modDir := filepath.Join(baseDir, name)
			if hasAnyTargetFile(modDir, "vmlinuz", "pkgbase", "modules.dep", "modules.order", "modules.builtin") ||
				pathExists(filepath.Join(modDir, "kernel")) {
				validVers = append(validVers, name)
			}
		}
	}
	if len(validVers) > 0 {
		sort.Strings(validVers)
		return validVers
	}
	sort.Strings(allVers)
	return allVers
}

func currentEFIArchSpec() efiArchSpec {
	switch runtime.GOARCH {
	case "arm64":
		return efiArchSpec{"arm64-efi", "grubaa64.efi", "BOOTAA64.EFI", "shimaa64.efi"}
	case "riscv64":
		return efiArchSpec{"riscv64-efi", "grubriscv64.efi", "BOOTRISCV64.EFI", "shimriscv64.efi"}
	case "386":
		return efiArchSpec{"i386-efi", "grubia32.efi", "BOOTIA32.EFI", "shimia32.efi"}
	default:
		return efiArchSpec{"x86_64-efi", "grubx64.efi", "BOOTX64.EFI", "shimx64.efi"}
	}
}

func hasTargetBin(targetRoot, name string) bool {
	for _, dir := range []string{"usr/local/sbin", "usr/local/bin", "usr/sbin", "usr/bin", "sbin", "bin"} {
		cand := filepath.Join(targetRoot, dir, name)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

func hasAnyTargetFile(targetRoot string, rels ...string) bool {
	for _, rel := range rels {
		if pathExists(filepath.Join(targetRoot, rel)) {
			return true
		}
	}
	return false
}

func hostRun(out io.Writer, name string, args ...string) error {
	bin := name
	if resolved, err := lookupSystemBin(name); err == nil {
		bin = resolved
	}
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	cmd.Stdout = out
	cmd.Stderr = out
	return cmd.Run()
}

func chrootRun(targetRoot string, out io.Writer, name string, args ...string) error {
	chrootBin := "chroot"
	if resolved, err := lookupSystemBin("chroot"); err == nil {
		chrootBin = resolved
	}
	fullArgs := append([]string{
		targetRoot,
		"/usr/bin/env",
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		name,
	}, args...)
	cmd := exec.Command(chrootBin, fullArgs...)
	cmd.Env = append(os.Environ(), "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	cmd.Stdout = out
	cmd.Stderr = out
	return cmd.Run()
}

func orUnknown(s string) string {
	if s == "" {
		return "auto"
	}
	return s
}
