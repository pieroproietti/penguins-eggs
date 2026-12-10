package sysinstall

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"penguins-eggs/src/drivers"
	"penguins-eggs/src/system"
)

// FinalizeOptions configura la finalizzazione Go-nativa (Detect-first) di un sistema
// appena estratto su disco, sia da Krill (chiamata diretta) sia da Calamares (`eggs sysinstall --finalize`).
type FinalizeOptions struct {
	TargetRoot   string    // Mount point del sistema installato (se vuoto o "@@ROOT@@", auto-rilevato)
	TargetDevice string    // Disco fisico opzionale (es. /dev/vda o $KRILL_TARGET_DEVICE)
	DistroID     string    // Bootloader ID opzionale (se vuoto, letto da <TargetRoot>/etc/os-release)
	DryRun       bool      // Esegue solo la risoluzione e il Detect-first senza modificare il chroot
	Output       io.Writer // Destinazione log (default: os.Stdout)
}

// TargetProfile descrive il profilo rilevato (Detect-first) sul filesystem installato.
type TargetProfile struct {
	TargetRoot          string
	TargetDisk          string
	DistroID            string
	PrettyName          string
	PkgManagerName      string
	InitramfsDriverName string
	SELinux             drivers.SELinuxStatus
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
	cleanRoot, err := ResolveTargetRoot(targetRoot)
	if err != nil {
		return nil, err
	}

	var pkgName, initName string
	if pm, pmErr := drivers.DetectPackageManager(cleanRoot, drivers.DefaultPackageManagers()); pmErr == nil {
		pkgName = pm.Name()
	}
	if idrv, iErr := drivers.DetectInitramfsDriver(cleanRoot, drivers.DefaultInitramfsDrivers()); iErr == nil {
		initName = idrv.Name()
	}

	// Fallback basato sui binari effettivamente presenti nel target se gli hook live sono già stati rimossi
	if initName == "" {
		switch {
		case hasTargetBin(cleanRoot, "dracut") && !hasTargetBin(cleanRoot, "mkinitcpio") && !hasTargetBin(cleanRoot, "update-initramfs"):
			initName = "dracut"
		case hasTargetBin(cleanRoot, "mkinitcpio"):
			initName = "archiso"
		case hasTargetBin(cleanRoot, "update-initramfs") || hasTargetBin(cleanRoot, "mkinitramfs"):
			initName = "live-boot"
		}
	}

	osInfo := readOSRelease(cleanRoot)
	distroID := sanitizeBootloaderID(explicitDistroID)
	if explicitDistroID == "" {
		distroID = sanitizeBootloaderID(osInfo["ID"])
	}
	if distroID == "" || distroID == "boot" {
		distroID = "linux"
	}

	pretty := osInfo["PRETTY_NAME"]
	if pretty == "" {
		pretty = osInfo["NAME"]
	}
	if pretty == "" {
		pretty = "Linux"
	}

	rootSpec, rootFs, swapUUID := parseTargetFstab(filepath.Join(cleanRoot, "etc/fstab"))
	uefi := IsUEFI() && isMountedPoint(filepath.Join(cleanRoot, "boot/efi"))
	targetDisk := detectInstalledTargetDisk(cleanRoot, explicitDevice, rootSpec)
	selinux := drivers.DetectSELinux(cleanRoot)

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

	prof, err := DetectInstalledTarget(opts.TargetRoot, opts.TargetDevice, opts.DistroID)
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

	return nil
}

func stripInittabAutologin(content string) string {
	var lines []string
	for _, ln := range strings.Split(content, "\n") {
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

	switch prof.PkgManagerName {
	case "apt":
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

		if pathExists(filepath.Join(root, "usr/sbin/update-initramfs.orig.initramfs-tools")) {
			return chrootRun(root, out, "/usr/sbin/update-initramfs.orig.initramfs-tools", "-u", "-k", "all")
		}
		if hasTargetBin(root, "mkinitramfs") {
			kvers := listTargetKernelModules(root)
			if len(kvers) > 0 {
				for _, kver := range kvers {
					if err := chrootRun(root, out, "mkinitramfs", "-o", "/boot/initrd.img-"+kver, kver); err != nil {
						return err
					}
				}
				return nil
			}
		}
		if hasTargetBin(root, "update-initramfs") {
			marker := filepath.Join(root, ".live-build")
			_ = os.WriteFile(marker, []byte{}, 0644)
			defer os.Remove(marker)
			return chrootRun(root, out, "update-initramfs", "-u", "-k", "all")
		}

	case "dnf":
		mid := filepath.Join(root, "etc/machine-id")
		if st, err := os.Stat(mid); (err != nil || st.Size() == 0) && hasTargetBin(root, "systemd-machine-id-setup") {
			_ = chrootRun(root, out, "systemd-machine-id-setup")
		}
		return chrootRun(root, out, "dracut", "-f", "--regenerate-all")

	case "zypper":
		return chrootRun(root, out, "dracut", "-f", "--regenerate-all")

	case "pacman":
		if prof.InitramfsDriverName == "dracut" || (!hasTargetBin(root, "mkinitcpio") && hasTargetBin(root, "dracut")) {
			return regeneratePacmanDracut(root, out)
		}
		if prof.RootFsType == "btrfs" {
			ensureMkinitcpioBtrfsHook(filepath.Join(root, "etc/mkinitcpio.conf"))
		}
		return chrootRun(root, out, "mkinitcpio", "-P")
	}

	// Fallback puramente guidato dai binari rilevati nel target
	switch {
	case hasTargetBin(root, "update-initramfs"):
		return chrootRun(root, out, "update-initramfs", "-u", "-k", "all")
	case hasTargetBin(root, "dracut"):
		return chrootRun(root, out, "dracut", "-f", "--regenerate-all")
	case hasTargetBin(root, "mkinitcpio"):
		return chrootRun(root, out, "mkinitcpio", "-P")
	default:
		return fmt.Errorf("nessun generatore initramfs supportato rilevato in %s", root)
	}
}

func regeneratePacmanDracut(targetRoot string, out io.Writer) error {
	kvers := listTargetKernelModules(targetRoot)
	if len(kvers) == 0 {
		return fmt.Errorf("nessuna directory moduli kernel trovata in %s/lib/modules", targetRoot)
	}
	kver := kvers[0]
	targetRel := fmt.Sprintf("initramfs-%s.img", kver)
	bootDir := filepath.Join(targetRoot, "boot")

	if entries, err := os.ReadDir(bootDir); err == nil {
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, "initramfs-") && strings.HasSuffix(name, ".img") &&
				!strings.Contains(name, "fallback") && name != targetRel {
				_ = os.Remove(filepath.Join(bootDir, name))
			}
		}
	}

	if err := chrootRun(targetRoot, out, "dracut", "-N", "-f", "--add", "btrfs", "--kver", kver, "/boot/"+targetRel); err != nil {
		return err
	}

	for _, relPkgBase := range []string{
		filepath.Join("lib/modules", kver, "pkgbase"),
		filepath.Join("usr/lib/modules", kver, "pkgbase"),
	} {
		if raw, err := os.ReadFile(filepath.Join(targetRoot, relPkgBase)); err == nil {
			pkgName := strings.TrimSpace(string(raw))
			if pkgName != "" {
				linkPath := filepath.Join(bootDir, fmt.Sprintf("initramfs-%s.img", pkgName))
				_ = os.Remove(linkPath)
				_ = os.Symlink(targetRel, linkPath)
				break
			}
		}
	}

	if entries, err := os.ReadDir(bootDir); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "vmlinuz-") {
				suffix := strings.TrimPrefix(e.Name(), "vmlinuz-")
				linkPath := filepath.Join(bootDir, fmt.Sprintf("initramfs-%s.img", suffix))
				if suffix != "" && !pathExists(linkPath) {
					_ = os.Symlink(targetRel, linkPath)
				}
			}
		}
	}
	return nil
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

func installTargetBootloader(prof *TargetProfile, out io.Writer) error {
	root := prof.TargetRoot

	// Disabilita BLS su sistemi DNF o con relabel SELinux, così grub2-mkconfig
	// applica sempre i parametri di /etc/default/grub (incluso Kamikaze enforcing=0).
	disableBLS := prof.PkgManagerName == "dnf" || prof.SELinux.NeedsTargetRelabel()
	enableGrubOSProber(filepath.Join(root, "etc/default/grub"), disableBLS)

	switch prof.PkgManagerName {
	case "zypper":
		ensureBtrfsRootBootSymlink(prof, out)
	case "pacman":
		ensureBtrfsRootBootSymlink(prof, out)
		ensurePacmanBootVmlinuz(root)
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

	if err := chrootRun(root, out, grubInstall, installArgs...); err != nil {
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
		return chrootRun(root, out, "update-grub")
	}
	if err := chrootRun(root, out, grubMkconfig, "-o", grubCfgDest); err != nil {
		return err
	}
	if prof.PkgManagerName == "dnf" || prof.PkgManagerName == "zypper" {
		_ = os.MkdirAll(espIDDir, 0755)
		_ = chrootRun(root, out, grubMkconfig, "-o", fmt.Sprintf("/boot/efi/EFI/%s/grub.cfg", prof.DistroID))
		if pathExists(filepath.Join(espIDDir, "grub.cfg")) && pathExists(espBootDir) {
			_ = system.CopyFileStreaming(filepath.Join(espIDDir, "grub.cfg"), filepath.Join(espBootDir, "grub.cfg"))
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
		_ = system.CopyFileStreaming(filepath.Join(espIDDir, arch.ShimBin), filepath.Join(espBootDir, arch.BootBin))
		for _, extra := range []string{arch.GrubBin, mmBin, fbBin} {
			if pathExists(filepath.Join(espIDDir, extra)) {
				_ = system.CopyFileStreaming(filepath.Join(espIDDir, extra), filepath.Join(espBootDir, extra))
			}
		}
	case pathExists(filepath.Join(espIDDir, "shim.efi")):
		_ = system.CopyFileStreaming(filepath.Join(espIDDir, "shim.efi"), filepath.Join(espBootDir, arch.BootBin))
		for _, extra := range []string{arch.GrubBin, "grub.efi"} {
			if pathExists(filepath.Join(espIDDir, extra)) {
				_ = system.CopyFileStreaming(filepath.Join(espIDDir, extra), filepath.Join(espBootDir, arch.GrubBin))
				break
			}
		}
	case pathExists(filepath.Join(espIDDir, arch.GrubBin)):
		_ = system.CopyFileStreaming(filepath.Join(espIDDir, arch.GrubBin), filepath.Join(espBootDir, arch.BootBin))
	case pathExists(filepath.Join(espIDDir, "grub.efi")):
		_ = system.CopyFileStreaming(filepath.Join(espIDDir, "grub.efi"), filepath.Join(espBootDir, arch.BootBin))
	}

	if pathExists(filepath.Join(espIDDir, "grub.cfg")) {
		_ = system.CopyFileStreaming(filepath.Join(espIDDir, "grub.cfg"), filepath.Join(espBootDir, "grub.cfg"))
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
		vendor := system.DetectEmbeddedEFIVendorFile(cand)
		if vendor == "" || strings.EqualFold(vendor, distroID) || strings.EqualFold(vendor, "BOOT") {
			continue
		}
		vendorDir := filepath.Join(targetRoot, "boot/efi/EFI", vendor)
		vendorCfg := filepath.Join(vendorDir, "grub.cfg")
		if !pathExists(vendorCfg) {
			if err := os.MkdirAll(vendorDir, 0755); err == nil {
				_ = system.CopyFileStreaming(stubCfg, vendorCfg)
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
			_ = system.CopyFileStreaming(src, filepath.Join(root, "boot/efi", uc))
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

		_ = system.CopyFileStreaming(filepath.Join(root, "boot", kf), filepath.Join(root, "boot/efi", kf))
		if pathExists(filepath.Join(root, "boot", initName)) {
			_ = system.CopyFileStreaming(filepath.Join(root, "boot", initName), filepath.Join(root, "boot/efi", initName))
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

	if err := chrootRun(root, out, grubInstall, "--target=i386-pc", "--recheck", disk); err != nil {
		return err
	}
	if prof.PkgManagerName == "apt" && hasTargetBin(root, "update-grub") {
		return chrootRun(root, out, "update-grub")
	}
	return chrootRun(root, out, grubMkconfig, "-o", grubCfgDest)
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

	if err := hostRun(out, "mount", rootDev, tmpMnt); err == nil {
		_ = os.Symlink("@/boot", filepath.Join(tmpMnt, "boot"))
		_ = hostRun(out, "umount", tmpMnt)
	}
}

func ensurePacmanBootVmlinuz(targetRoot string) {
	bootDir := filepath.Join(targetRoot, "boot")
	if entries, err := os.ReadDir(bootDir); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "vmlinuz-") {
				return
			}
		}
	}
	for _, kver := range listTargetKernelModules(targetRoot) {
		cand := filepath.Join(targetRoot, "usr/lib/modules", kver, "vmlinuz")
		if pathExists(cand) {
			_ = os.MkdirAll(bootDir, 0755)
			_ = system.CopyFileStreaming(cand, filepath.Join(bootDir, "vmlinuz-"+kver))
			return
		}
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
					return "/dev/" + pk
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
	var vers []string
	for _, rel := range []string{"lib/modules", "usr/lib/modules"} {
		entries, err := os.ReadDir(filepath.Join(targetRoot, rel))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || strings.Contains(e.Name(), "extramodules") {
				continue
			}
			if !seen[e.Name()] {
				seen[e.Name()] = true
				vers = append(vers, e.Name())
			}
		}
	}
	sort.Strings(vers)
	return vers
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
