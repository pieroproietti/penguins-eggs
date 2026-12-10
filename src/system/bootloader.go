package system

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const safeBootPath = "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// BootMenuParams raccoglie i parametri necessari per generare menu GRUB/ISOLINUX ed efi.img.
type BootMenuParams struct {
	IsoDir        string // Directory staging ISO (es. "/home/eggs/isodir")
	RootDir       string // Root del sistema (per leggere /etc/os-release e fallback bootloader)
	VolumeLabel   string // Label ISO9660 (es. "EGGS_LIVE")
	LiveDir       string // Es. "live", "casper", "LiveOS", "arch", "manjaro"
	InitramfsName string // Es. "initrd.img", "initramfs-linux.img"
	KernelArgs    string // Parametri kernel specifici del driver initramfs
	EnableRamMode bool   // Aggiunge voce menu "toram"
}

// StagedBootloaders riporta i percorsi relativi/assoluti effettivamente predisposti per xorriso.
type StagedBootloaders struct {
	HasBIOS     bool
	HasUEFI     bool
	IsolinuxBin string // Relativo a IsoDir ("isolinux/isolinux.bin")
	IsolinuxCat string // Relativo a IsoDir ("isolinux/boot.cat")
	Isohdpfx    string // Percorso assoluto host a isohdpfx.bin
	EfiImg      string // Relativo a IsoDir ("EFI/BOOT/efi.img")
}

// ResolveBootloadersDir cerca una directory penguins-bootloaders installata o in cache, se presente.
func ResolveBootloadersDir() string {
	candidates := []string{
		"/usr/share/penguins-eggs/bootloaders",
		"/var/cache/penguins-eggs/bootloaders",
	}
	if xdg := os.Getenv("XDG_CACHE_HOME"); xdg != "" {
		candidates = append(candidates, filepath.Join(xdg, "penguins-eggs/bootloaders"))
	}
	if home := os.Getenv("HOME"); home != "" {
		candidates = append(candidates, filepath.Join(home, ".cache/penguins-eggs/bootloaders"))
	}
	for _, dir := range candidates {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return dir
		}
	}
	return ""
}

// StageBootloaders prepara nella directory IsoDir i binari BIOS (ISOLINUX) e UEFI (GRUB),
// genera grub.cfg / isolinux.cfg / trampolino EFI e costruisce l'immagine FAT EFI/BOOT/efi.img.
// Supporta sia /usr/share/penguins-eggs/bootloaders sia i pacchetti nativi dell'host (Debian/distro).
func StageBootloaders(p BootMenuParams) (*StagedBootloaders, error) {
	if p.RootDir == "" {
		p.RootDir = "/"
	}
	if p.VolumeLabel == "" {
		p.VolumeLabel = "EGGS_LIVE"
	}

	for _, d := range []string{
		filepath.Join(p.IsoDir, p.LiveDir),
		filepath.Join(p.IsoDir, "isolinux"),
		filepath.Join(p.IsoDir, "boot/grub"),
		filepath.Join(p.IsoDir, "EFI/BOOT"),
		filepath.Join(p.IsoDir, ".disk"),
	} {
		if err := os.MkdirAll(d, 0755); err != nil {
			return nil, err
		}
	}

	bootDir := ResolveBootloadersDir()
	res := &StagedBootloaders{}

	// 1. BIOS / ISOLINUX (x86)
	isolinuxBinSrc := firstExistingFile(
		filepath.Join(bootDir, "ISOLINUX/isolinux.bin"),
		"/usr/lib/ISOLINUX/isolinux.bin",
		"/usr/lib/syslinux/bios/isolinux.bin",
		"/usr/share/syslinux/isolinux.bin",
	)
	isohdpfxSrc := firstExistingFile(
		filepath.Join(bootDir, "ISOLINUX/isohdpfx.bin"),
		"/usr/lib/ISOLINUX/isohdpfx.bin",
		"/usr/lib/syslinux/bios/isohdpfx.bin",
		"/usr/share/syslinux/isohdpfx.bin",
	)
	if isolinuxBinSrc != "" && isohdpfxSrc != "" {
		dstBin := filepath.Join(p.IsoDir, "isolinux/isolinux.bin")
		if err := CopyFileStreaming(isolinuxBinSrc, dstBin); err != nil {
			return nil, fmt.Errorf("copia isolinux.bin: %w", err)
		}
		// Copia i moduli BIOS *.c32 (ldlinux.c32, vesamenu.c32, libcom32.c32, libutil.c32, ecc.)
		c32Dir := firstExistingDir(
			filepath.Join(bootDir, "syslinux/modules/bios"),
			"/usr/lib/syslinux/modules/bios",
			"/usr/lib/syslinux/bios",
			"/usr/share/syslinux",
		)
		if c32Dir != "" {
			matches, _ := filepath.Glob(filepath.Join(c32Dir, "*.c32"))
			for _, m := range matches {
				_ = CopyFileStreaming(m, filepath.Join(p.IsoDir, "isolinux", filepath.Base(m)))
			}
		}
		res.HasBIOS = true
		res.IsolinuxBin = "isolinux/isolinux.bin"
		res.IsolinuxCat = "isolinux/boot.cat"
		res.Isohdpfx = isohdpfxSrc
	}

	// 2. UEFI (x86_64, arm64, riscv64)
	// Ordine di priorità per evitare blocchi in 'grub>' sulle derivate (es. openKylin/Ubuntu):
	//   a) binario monolitico da penguins-bootloaders (se presente);
	//   b) generazione deterministica via grub-mkstandalone dai moduli host (/usr/lib/grub/<arch>-efi),
	//      con tutti i moduli in (memdisk) e ricerca label + file fallback;
	//   c) immagini monolitiche/CD di pacchetto (gcd*.efi / monolithic / signed), MAI i binari
	//      host-specifici in /boot/efi/EFI/* (che sono shim o core.efi legati all'UUID dell'host).
	efiMap := []struct {
		destName          string
		bundledCandidate  string
		fallbackMonoliths []string
		grubFormat        string
	}{
		{
			destName:         "BOOTX64.EFI",
			bundledCandidate: joinIfBase(bootDir, "grub/x86_64-efi/monolithic/grubx64.efi"),
			fallbackMonoliths: []string{
				"/usr/lib/grub/x86_64-efi/monolithic/gcdx64.efi",
				"/usr/lib/grub/x86_64-efi-signed/gcdx64.efi.signed",
				"/usr/lib/grub/x86_64-efi/monolithic/grubx64.efi",
				"/usr/lib/grub/x86_64-efi-signed/grubx64.efi.signed",
			},
			grubFormat: "x86_64-efi",
		},
		{
			destName:         "BOOTAA64.EFI",
			bundledCandidate: joinIfBase(bootDir, "grub/arm64-efi/monolithic/grubaa64.efi"),
			fallbackMonoliths: []string{
				"/usr/lib/grub/arm64-efi/monolithic/gcdaa64.efi",
				"/usr/lib/grub/arm64-efi-signed/gcdaa64.efi.signed",
				"/usr/lib/grub/arm64-efi/monolithic/grubaa64.efi",
				"/usr/lib/grub/arm64-efi-signed/grubaa64.efi.signed",
			},
			grubFormat: "arm64-efi",
		},
		{
			destName:         "BOOTRISCV64.EFI",
			bundledCandidate: joinIfBase(bootDir, "grub/riscv64-efi/monolithic/grubriscv64.efi"),
			fallbackMonoliths: []string{
				"/usr/lib/grub/riscv64-efi/monolithic/gcdriscv64.efi",
				"/usr/lib/grub/riscv64-efi/monolithic/grubriscv64.efi",
			},
			grubFormat: "riscv64-efi",
		},
	}

	var stagedEfiFiles []string
	vendorSet := make(map[string]bool)
	for _, target := range efiMap {
		dst := filepath.Join(p.IsoDir, "EFI/BOOT", target.destName)
		staged := false

		if target.bundledCandidate != "" && regularFileExists(target.bundledCandidate) {
			if err := CopyFileStreaming(target.bundledCandidate, dst); err != nil {
				return nil, fmt.Errorf("copia %s: %w", target.destName, err)
			}
			staged = true
		}

		if !staged && hasGrubModulesDir(target.grubFormat) && hasGrubMkstandalone() {
			if err := buildStandaloneGrubEFI(target.grubFormat, dst, p.VolumeLabel, p.LiveDir); err == nil {
				staged = true
			}
		}

		if !staged {
			if src := firstExistingFile(target.fallbackMonoliths...); src != "" {
				if err := CopyFileStreaming(src, dst); err != nil {
					return nil, fmt.Errorf("copia fallback %s: %w", target.destName, err)
				}
				staged = true
			}
		}

		if staged {
			stagedEfiFiles = append(stagedEfiFiles, dst)
			if vendor := DetectEmbeddedEFIVendorFile(dst); vendor != "" {
				vendorSet[vendor] = true
			}
		}
	}

	// Font GRUB opzionale
	if fontSrc := firstExistingFile("/usr/share/grub/unicode.pf2", "/boot/grub/fonts/unicode.pf2"); fontSrc != "" {
		_ = CopyFileStreaming(fontSrc, filepath.Join(p.IsoDir, "boot/grub/font.pf2"))
	}

	// 3. Generazione menu di boot (GRUB, ISOLINUX, trampolino EFI e .disk/info)
	prettyName := readPrettyName(p.RootDir)
	if err := os.WriteFile(filepath.Join(p.IsoDir, ".disk/info"), []byte(prettyName+" (penguins-eggs live)\n"), 0644); err != nil {
		return nil, err
	}

	if err := writeBootMenus(p, prettyName); err != nil {
		return nil, err
	}

	// Replica il trampolino grub.cfg anche negli eventuali percorsi /EFI/<vendor>/grub.cfg
	// incorporati nei binari monolitici firmati (es. /EFI/openkylin, /EFI/kylin, /EFI/ubuntu, /EFI/debian).
	efiGrubCfg := filepath.Join(p.IsoDir, "EFI/BOOT/grub.cfg")
	var extraVendors []string
	if trampRaw, rErr := os.ReadFile(efiGrubCfg); rErr == nil {
		for vendor := range vendorSet {
			vendorDir := filepath.Join(p.IsoDir, "EFI", vendor)
			if err := os.MkdirAll(vendorDir, 0755); err == nil {
				_ = os.WriteFile(filepath.Join(vendorDir, "grub.cfg"), trampRaw, 0644)
				extraVendors = append(extraVendors, vendor)
			}
		}
	}

	// 4. Costruzione immagine FAT EFI/BOOT/efi.img (12 MiB) con mtools
	if len(stagedEfiFiles) > 0 {
		efiImgAbs := filepath.Join(p.IsoDir, "EFI/BOOT/efi.img")
		if err := buildFatEfiImage(efiImgAbs, stagedEfiFiles, efiGrubCfg, extraVendors); err != nil {
			return nil, fmt.Errorf("costruzione efi.img: %w", err)
		}
		res.HasUEFI = true
		res.EfiImg = "EFI/BOOT/efi.img"
	}

	if !res.HasBIOS && !res.HasUEFI {
		return nil, fmt.Errorf("nessun bootloader BIOS (isolinux) o UEFI (grub) trovato sul sistema")
	}

	return res, nil
}

func writeBootMenus(p BootMenuParams, prettyName string) error {
	vmlinuzRel := fmt.Sprintf("/%s/vmlinuz", p.LiveDir)
	initrdRel := fmt.Sprintf("/%s/%s", p.LiveDir, p.InitramfsName)
	commonArgs := "audit=0 loglevel=3 systemd.show_status=auto udev.log_priority=3"
	fullArgs := strings.TrimSpace(p.KernelArgs + " " + commonArgs)

	grubRam := ""
	isolinuxRam := ""
	if p.EnableRamMode {
		grubRam = fmt.Sprintf(`
menuentry "%s (RAM mode)" {
    linux %s %s toram
    initrd %s
}
`, prettyName, vmlinuzRel, fullArgs, initrdRel)

		isolinuxRam = fmt.Sprintf(`
LABEL ram
    MENU LABEL %s (RAM mode)
    LINUX %s
    APPEND %s toram
    INITRD %s
`, prettyName, vmlinuzRel, fullArgs, initrdRel)
	}

	grubCfg := fmt.Sprintf(`set timeout=5
set default=0

insmod efi_gop
insmod efi_uga
insmod all_video
insmod gfxterm
insmod part_gpt
insmod part_msdos
insmod fat
insmod iso9660
insmod search
insmod search_label
insmod search_fs_file

if ! search --no-floppy --set=root --label %s; then
    search --no-floppy --set=root --file %s
fi

if loadfont /boot/grub/font.pf2; then
    set gfxmode=auto
    terminal_output gfxterm
fi

set menu_color_normal=white/black
set menu_color_highlight=white/blue
set color_normal=white/black
set color_highlight=white/blue

menuentry "%s (Live)" {
    linux %s %s
    initrd %s
}
%s`, p.VolumeLabel, vmlinuzRel, prettyName, vmlinuzRel, fullArgs, initrdRel, grubRam)

	if err := os.WriteFile(filepath.Join(p.IsoDir, "boot/grub/grub.cfg"), []byte(grubCfg), 0644); err != nil {
		return err
	}

	// Menu ISOLINUX (usa vesamenu.c32 se copiato, altrimenti prompt testuale compatibile)
	uiLine := ""
	if regularFileExists(filepath.Join(p.IsoDir, "isolinux/vesamenu.c32")) {
		uiLine = "UI vesamenu.c32\nMENU TITLE penguins-eggs Live\n"
	}
	isolinuxCfg := fmt.Sprintf(`%sTIMEOUT 50
PROMPT 1
DEFAULT live

LABEL live
    MENU LABEL %s (Live)
    LINUX %s
    APPEND %s
    INITRD %s
%s`, uiLine, prettyName, vmlinuzRel, fullArgs, initrdRel, isolinuxRam)

	if err := os.WriteFile(filepath.Join(p.IsoDir, "isolinux/isolinux.cfg"), []byte(isolinuxCfg), 0644); err != nil {
		return err
	}

	// Trampolino EFI: cerca la partizione ISO tramite label (con fallback sul file kernel)
	// e carica /boot/grub/grub.cfg senza sovrascrivere $prefix se proviene da (memdisk).
	trampoline := buildGrubTrampolineConfig(p.VolumeLabel, p.LiveDir)

	return os.WriteFile(filepath.Join(p.IsoDir, "EFI/BOOT/grub.cfg"), []byte(trampoline), 0644)
}

func buildGrubTrampolineConfig(volumeLabel, liveDir string) string {
	if liveDir == "" {
		liveDir = "live"
	}
	vmlinuzRel := fmt.Sprintf("/%s/vmlinuz", strings.Trim(liveDir, "/"))
	return fmt.Sprintf(`insmod part_gpt
insmod part_msdos
insmod fat
insmod iso9660
insmod search
insmod search_label
insmod search_fs_file

if ! search --no-floppy --set=root --label %s; then
    search --no-floppy --set=root --file %s
fi
export root
configfile ($root)/boot/grub/grub.cfg
`, volumeLabel, vmlinuzRel)
}

func buildFatEfiImage(efiImgPath string, efiBinaries []string, grubCfgPath string, extraVendors []string) error {
	_ = os.Remove(efiImgPath)

	// Calcola dimensione FAT (minimo 12 MiB, o somma binari + 4 MiB di margine)
	var totalBytes int64
	for _, f := range efiBinaries {
		if st, err := os.Stat(f); err == nil {
			totalBytes += st.Size()
		}
	}
	imgSize := totalBytes + 4*1024*1024
	if imgSize < 12*1024*1024 {
		imgSize = 12 * 1024 * 1024
	}

	f, err := os.Create(efiImgPath)
	if err != nil {
		return err
	}
	if err := f.Truncate(imgSize); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	if err := runHostBootTool("mkfs.vfat", efiImgPath); err != nil {
		return fmt.Errorf("mkfs.vfat: %w", err)
	}
	if err := runHostBootTool("mmd", "-i", efiImgPath, "::/EFI"); err != nil {
		return fmt.Errorf("mmd ::/EFI: %w", err)
	}
	if err := runHostBootTool("mmd", "-i", efiImgPath, "::/EFI/BOOT"); err != nil {
		return fmt.Errorf("mmd ::/EFI/BOOT: %w", err)
	}

	for _, binPath := range efiBinaries {
		dest := "::/EFI/BOOT/" + filepath.Base(binPath)
		if err := runHostBootTool("mcopy", "-i", efiImgPath, "-o", binPath, dest); err != nil {
			return fmt.Errorf("mcopy %s: %w", filepath.Base(binPath), err)
		}
	}

	if regularFileExists(grubCfgPath) {
		if err := runHostBootTool("mcopy", "-i", efiImgPath, "-o", grubCfgPath, "::/EFI/BOOT/grub.cfg"); err != nil {
			return fmt.Errorf("mcopy grub.cfg: %w", err)
		}
		for _, vendor := range extraVendors {
			if vendor == "" || strings.EqualFold(vendor, "BOOT") {
				continue
			}
			_ = runHostBootTool("mmd", "-i", efiImgPath, "::/EFI/"+vendor)
			if err := runHostBootTool("mcopy", "-i", efiImgPath, "-o", grubCfgPath, "::/EFI/"+vendor+"/grub.cfg"); err != nil {
				return fmt.Errorf("mcopy EFI/%s/grub.cfg: %w", vendor, err)
			}
		}
	}

	return nil
}

func hasGrubModulesDir(format string) bool {
	for _, base := range []string{"/usr/lib/grub", "/usr/share/grub2"} {
		if st, err := os.Stat(filepath.Join(base, format)); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

func hasGrubMkstandalone() bool {
	return firstExistingFile(
		"/usr/bin/grub-mkstandalone",
		"/usr/sbin/grub-mkstandalone",
		"/usr/bin/grub2-mkstandalone",
		"/usr/sbin/grub2-mkstandalone",
	) != ""
}

func buildStandaloneGrubEFI(format, outFile, volumeLabel, liveDir string) error {
	tmpCfg := outFile + ".embed.cfg"
	// IMPORTANTE: in grub-mkstandalone tutti i moduli *.mod risiedono in (memdisk)/boot/grub/<format>.
	// Non dobbiamo sovrascrivere $prefix con ($root)/boot/grub (dove i *.mod non sono copiati),
	// altrimenti GRUB non riesce a caricare linux.mod / gfxterm.mod e si blocca al prompt grub>.
	embed := buildGrubTrampolineConfig(volumeLabel, liveDir)
	if err := os.WriteFile(tmpCfg, []byte(embed), 0644); err != nil {
		return err
	}
	defer os.Remove(tmpCfg)

	mkstandalone := "grub-mkstandalone"
	if firstExistingFile("/usr/bin/grub2-mkstandalone", "/usr/sbin/grub2-mkstandalone") != "" {
		mkstandalone = "grub2-mkstandalone"
	}

	return runHostBootTool(
		mkstandalone,
		"-O", format,
		"-o", outFile,
		"--locales=",
		"--fonts=",
		"--modules=part_gpt part_msdos fat iso9660 search search_label search_fs_file configfile normal linux loopback",
		"boot/grub/grub.cfg="+tmpCfg,
	)
}

func joinIfBase(base, rel string) string {
	if base == "" {
		return ""
	}
	return filepath.Join(base, rel)
}

// DetectEmbeddedEFIVendorFile ispeziona un binario GRUB EFI firmato/monolitico alla ricerca
// del prefisso hardcoded "/EFI/<vendor>" (es. "debian", "ubuntu", "openkylin", "kylin").
// Restituisce "" se non trova alcun prefisso vendor specifico o se è "BOOT".
func DetectEmbeddedEFIVendorFile(efiPath string) string {
	raw, err := os.ReadFile(efiPath)
	if err != nil {
		return ""
	}
	return DetectEmbeddedEFIVendor(raw)
}

// DetectEmbeddedEFIVendor estrae il nome della directory vendor da stringhe C-terminata "/EFI/<vendor>\x00".
func DetectEmbeddedEFIVendor(raw []byte) string {
	const needle = "/EFI/"
	data := string(raw)
	offset := 0
	for offset < len(data) {
		idx := strings.Index(data[offset:], needle)
		if idx < 0 {
			break
		}
		start := offset + idx + len(needle)
		end := start
		for end < len(data) && (end-start) <= 32 {
			ch := data[end]
			if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '.' {
				end++
				continue
			}
			break
		}
		vendor := data[start:end]
		if len(vendor) > 0 && end < len(data) && (data[end] == 0 || strings.HasPrefix(data[end:], "/grub.cfg\x00")) {
			if !strings.EqualFold(vendor, "BOOT") {
				return vendor
			}
		}
		offset = start
	}
	return ""
}

func runHostBootTool(name string, args ...string) error {
	// Risolve anche binari in /usr/sbin o /sbin quando invocati con PATH utente ridotto
	bin := name
	if !strings.ContainsRune(name, '/') {
		for _, dir := range []string{"/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin"} {
			cand := filepath.Join(dir, name)
			if regularFileExists(cand) {
				bin = cand
				break
			}
		}
	}
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), safeBootPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %v: %w (%s)", name, args, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func readPrettyName(rootDir string) string {
	raw, err := os.ReadFile(filepath.Join(rootDir, "etc/os-release"))
	if err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "PRETTY_NAME=") {
				val := strings.TrimPrefix(line, "PRETTY_NAME=")
				val = strings.Trim(val, "\"'")
				if val != "" {
					return val
				}
			}
		}
	}
	return "Linux Live"
}

func firstExistingFile(paths ...string) string {
	for _, p := range paths {
		if p != "" && regularFileExists(p) {
			return p
		}
	}
	return ""
}

func firstExistingDir(paths ...string) string {
	for _, p := range paths {
		if p == "" {
			continue
		}
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			return p
		}
	}
	return ""
}
