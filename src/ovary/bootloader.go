package ovary

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"penguins-eggs/src/sys"
)

// BootMenuParams holds the parameters required to generate GRUB/ISOLINUX menus and efi.img.
type BootMenuParams struct {
	IsoDir        string // ISO staging directory (e.g., "/home/eggs/isodir")
	RootDir       string // System root (to read /etc/os-release and fallback bootloaders)
	VolumeLabel   string // Dynamic ISO9660 VolID (max 32 characters)
	IsoUUID       string // Unique build UUID v4 for /.disk/id/<IsoUUID>
	LiveDir       string // e.g., "live", "casper"
	InitramfsName string // e.g., "initrd.img", "initramfs-linux.img"
	KernelArgs    string // Initramfs driver-specific kernel parameters
	RamKernelArg  string // RAM mode kernel flag ("toram" default, "rd.live.ram=1", "copytoram")
	EnableRamMode bool   // Adds "(RAM mode)" menu entry
}

// StagedBootloaders reports the relative/absolute paths staged for xorriso.
type StagedBootloaders struct {
	HasBIOS     bool
	HasUEFI     bool
	IsolinuxBin string // Relative to IsoDir ("isolinux/isolinux.bin")
	IsolinuxCat string // Relative to IsoDir ("isolinux/boot.cat")
	Isohdpfx    string // Absolute host path to isohdpfx.bin
	EfiImg      string // Relative to IsoDir ("EFI/BOOT/efi.img")
}

// ResolveBootloadersDir searches for an installed or cached penguins-bootloaders directory, if present.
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

// WriteIsoDiskMarkers creates the empty marker file /.disk/id/<IsoUUID>,
// /.disk/live-uuid-generic (for Debian/live-boot media disambiguation),
// /.disk/casper-uuid-generic (for Ubuntu/casper media disambiguation),
// and the descriptive /.disk/info file in the isodir staging directory.
func WriteIsoDiskMarkers(isoDir, isoUUID, prettyName string) error {
	isoUUID = strings.ToLower(strings.TrimSpace(isoUUID))
	if !IsValidIsoUUID(isoUUID) {
		return fmt.Errorf("invalid IsoUUID: %q", isoUUID)
	}
	if strings.TrimSpace(prettyName) == "" {
		prettyName = "Linux Live"
	}
	idDir := filepath.Join(isoDir, ".disk", "id")
	if err := os.MkdirAll(idDir, 0755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(idDir, isoUUID), []byte{}, 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(isoDir, ".disk", "live-uuid-generic"), []byte(isoUUID+"\n"), 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(isoDir, ".disk", "casper-uuid-generic"), []byte(isoUUID+"\n"), 0644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(isoDir, ".disk", "info"), []byte(prettyName+" (penguins-eggs live)\n"), 0644)
}

// StageBootloaders stages BIOS (ISOLINUX) and UEFI (GRUB) binaries in IsoDir,
// generates grub.cfg / isolinux.cfg / EFI trampoline, and builds the EFI/BOOT/efi.img FAT image.
// Supports both /usr/share/penguins-eggs/bootloaders and native host packages (Debian/distro).
func StageBootloaders(p BootMenuParams) (*StagedBootloaders, error) {
	if p.RootDir == "" {
		p.RootDir = "/"
	}
	if strings.TrimSpace(p.VolumeLabel) == "" {
		p.VolumeLabel = FormatVolID(DetectHostIdentity(p.RootDir), "")
	} else {
		p.VolumeLabel = SanitizeVolID(p.VolumeLabel)
	}
	if !IsValidIsoUUID(strings.TrimSpace(p.IsoUUID)) {
		generated, err := GenerateIsoUUID()
		if err != nil {
			return nil, fmt.Errorf("generate IsoUUID: %w", err)
		}
		p.IsoUUID = generated
	} else {
		p.IsoUUID = strings.ToLower(strings.TrimSpace(p.IsoUUID))
	}

	for _, d := range []string{
		filepath.Join(p.IsoDir, p.LiveDir),
		filepath.Join(p.IsoDir, "isolinux"),
		filepath.Join(p.IsoDir, "boot/grub"),
		filepath.Join(p.IsoDir, "EFI/BOOT"),
		filepath.Join(p.IsoDir, ".disk/id"),
	} {
		if err := os.MkdirAll(d, 0755); err != nil {
			return nil, err
		}
	}

	prettyName := readPrettyName(p.RootDir)
	if err := WriteIsoDiskMarkers(p.IsoDir, p.IsoUUID, prettyName); err != nil {
		return nil, err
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
		if err := sys.CopyFileStreaming(isolinuxBinSrc, dstBin); err != nil {
			return nil, fmt.Errorf("copy isolinux.bin: %w", err)
		}
		// Copy BIOS *.c32 modules (ldlinux.c32, vesamenu.c32, libcom32.c32, libutil.c32, etc.)
		c32Dir := firstExistingDir(
			filepath.Join(bootDir, "syslinux/modules/bios"),
			"/usr/lib/syslinux/modules/bios",
			"/usr/lib/syslinux/bios",
			"/usr/share/syslinux",
		)
		if c32Dir != "" {
			matches, _ := filepath.Glob(filepath.Join(c32Dir, "*.c32"))
			for _, m := range matches {
				_ = sys.CopyFileStreaming(m, filepath.Join(p.IsoDir, "isolinux", filepath.Base(m)))
			}
		}
		res.HasBIOS = true
		res.IsolinuxBin = "isolinux/isolinux.bin"
		res.IsolinuxCat = "isolinux/boot.cat"
		res.Isohdpfx = isohdpfxSrc
	}

	// 2. UEFI (x86_64, arm64, riscv64, loongarch64)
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
				"/usr/lib/grub/riscv64-efi-signed/gcdriscv64.efi.signed",
				"/usr/lib/grub/riscv64-efi/monolithic/grubriscv64.efi",
				"/usr/lib/grub/riscv64-efi-signed/grubriscv64.efi.signed",
			},
			grubFormat: "riscv64-efi",
		},
		{
			destName:         "BOOTLOONGARCH64.EFI",
			bundledCandidate: joinIfBase(bootDir, "grub/loongarch64-efi/monolithic/grubloongarch64.efi"),
			fallbackMonoliths: []string{
				"/usr/lib/grub/loongarch64-efi/monolithic/gcdloongarch64.efi",
				"/usr/lib/grub/loongarch64-efi-signed/gcdloongarch64.efi.signed",
				"/usr/lib/grub/loongarch64-efi/monolithic/grubloongarch64.efi",
				"/usr/lib/grub/loongarch64-efi-signed/grubloongarch64.efi.signed",
			},
			grubFormat: "loongarch64-efi",
		},
	}

	var stagedEfiFiles []string
	vendorSet := make(map[string]bool)
	for _, target := range efiMap {
		dst := filepath.Join(p.IsoDir, "EFI/BOOT", target.destName)
		staged := false

		if target.bundledCandidate != "" && sys.RegularFileExists(target.bundledCandidate) {
			if err := sys.CopyFileStreaming(target.bundledCandidate, dst); err != nil {
				return nil, fmt.Errorf("copy %s: %w", target.destName, err)
			}
			staged = true
		}

		if !staged && hasGrubModulesDir(target.grubFormat) && hasGrubMkstandalone() {
			if err := buildStandaloneGrubEFI(target.grubFormat, dst, p.IsoUUID); err == nil {
				staged = true
			}
		}

		if !staged {
			if src := firstExistingFile(target.fallbackMonoliths...); src != "" {
				if err := sys.CopyFileStreaming(src, dst); err != nil {
					return nil, fmt.Errorf("copy fallback %s: %w", target.destName, err)
				}
				staged = true
			}
		}

		if staged {
			stagedEfiFiles = append(stagedEfiFiles, dst)
			if vendor := sys.DetectEmbeddedEFIVendorFile(dst); vendor != "" {
				vendorSet[vendor] = true
			}
		}
	}

	// Optional GRUB font
	if fontSrc := firstExistingFile("/usr/share/grub/unicode.pf2", "/boot/grub/fonts/unicode.pf2"); fontSrc != "" {
		_ = sys.CopyFileStreaming(fontSrc, filepath.Join(p.IsoDir, "boot/grub/font.pf2"))
	}

	// 3. Boot menu generation (GRUB, ISOLINUX, EFI trampoline)
	if err := writeBootMenus(p, prettyName); err != nil {
		return nil, err
	}

	// Replicate the trampoline grub.cfg into any /EFI/<vendor>/grub.cfg paths
	// embedded in signed monolithic binaries (e.g., /EFI/openkylin, /EFI/kylin, /EFI/ubuntu, /EFI/debian).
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

	// 4. Build FAT image EFI/BOOT/efi.img (12 MiB) using mtools
	if len(stagedEfiFiles) > 0 {
		efiImgAbs := filepath.Join(p.IsoDir, "EFI/BOOT/efi.img")
		if err := buildFatEfiImage(efiImgAbs, stagedEfiFiles, efiGrubCfg, extraVendors); err != nil {
			return nil, fmt.Errorf("build efi.img: %w", err)
		}
		res.HasUEFI = true
		res.EfiImg = "EFI/BOOT/efi.img"
	}

	if !res.HasBIOS && !res.HasUEFI {
		return nil, fmt.Errorf("no BIOS (isolinux) or UEFI (grub) bootloader found on system")
	}

	return res, nil
}

// BootPromptPrefix is the mandatory prefix displayed in UEFI (GRUB) and BIOS (ISOLINUX) ISO boot prompts.
const BootPromptPrefix = "chick of "

// FormatBootPrompt prepends the canonical "chick of " prefix to prettyName
// (falling back to "Linux Live" when empty) without duplicating it if already present.
func FormatBootPrompt(prettyName string) string {
	name := strings.TrimSpace(prettyName)
	if name == "" {
		name = "Linux Live"
	}
	if strings.HasPrefix(strings.ToLower(name), BootPromptPrefix) {
		rest := strings.TrimSpace(name[len(BootPromptPrefix):])
		if rest == "" {
			rest = "Linux Live"
		}
		return BootPromptPrefix + rest
	}
	return BootPromptPrefix + name
}

func writeBootMenus(p BootMenuParams, prettyName string) error {
	if !IsValidIsoUUID(strings.TrimSpace(p.IsoUUID)) {
		generated, err := GenerateIsoUUID()
		if err != nil {
			return err
		}
		p.IsoUUID = generated
	} else {
		p.IsoUUID = strings.ToLower(strings.TrimSpace(p.IsoUUID))
	}
	if err := WriteIsoDiskMarkers(p.IsoDir, p.IsoUUID, prettyName); err != nil {
		return err
	}

	bootPrompt := FormatBootPrompt(prettyName)
	vmlinuzRel := fmt.Sprintf("/%s/vmlinuz", p.LiveDir)
	initrdRel := fmt.Sprintf("/%s/%s", p.LiveDir, p.InitramfsName)
	commonArgs := "audit=0 loglevel=3 systemd.show_status=auto udev.log_priority=3"
	fullArgs := strings.TrimSpace(p.KernelArgs + " " + commonArgs)

	grubRam := ""
	isolinuxRam := ""
	if p.EnableRamMode {
		ramArg := strings.TrimSpace(p.RamKernelArg)
		if ramArg == "" {
			ramArg = "toram"
		}
		grubRam = fmt.Sprintf(`
menuentry "%s (RAM mode)" {
    linux %s %s %s
    initrd %s
}
`, bootPrompt, vmlinuzRel, fullArgs, ramArg, initrdRel)

		isolinuxRam = fmt.Sprintf(`
LABEL ram
    MENU LABEL %s (RAM mode)
    LINUX %s
    APPEND %s %s
    INITRD %s
`, bootPrompt, vmlinuzRel, fullArgs, ramArg, initrdRel)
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
insmod search_fs_file

search --no-floppy --file --set=root /.disk/id/%s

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
%s`, p.IsoUUID, bootPrompt, vmlinuzRel, fullArgs, initrdRel, grubRam)

	for _, d := range []string{
		filepath.Join(p.IsoDir, "boot/grub"),
		filepath.Join(p.IsoDir, "isolinux"),
		filepath.Join(p.IsoDir, "EFI/BOOT"),
	} {
		if err := os.MkdirAll(d, 0755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(p.IsoDir, "boot/grub/grub.cfg"), []byte(grubCfg), 0644); err != nil {
		return err
	}

	// ISOLINUX menu (uses vesamenu.c32/menu.c32 if copied, otherwise falls back to a text SAY prompt)
	uiLine := fmt.Sprintf("SAY %s\n", bootPrompt)
	if sys.RegularFileExists(filepath.Join(p.IsoDir, "isolinux/vesamenu.c32")) {
		uiLine = fmt.Sprintf("UI vesamenu.c32\nMENU TITLE %s\n", bootPrompt)
	} else if sys.RegularFileExists(filepath.Join(p.IsoDir, "isolinux/menu.c32")) {
		uiLine = fmt.Sprintf("UI menu.c32\nMENU TITLE %s\n", bootPrompt)
	}
	isolinuxCfg := fmt.Sprintf(`%sTIMEOUT 50
PROMPT 1
DEFAULT live

LABEL live
    MENU LABEL %s (Live)
    LINUX %s
    APPEND %s
    INITRD %s
%s`, uiLine, bootPrompt, vmlinuzRel, fullArgs, initrdRel, isolinuxRam)

	if err := os.WriteFile(filepath.Join(p.IsoDir, "isolinux/isolinux.cfg"), []byte(isolinuxCfg), 0644); err != nil {
		return err
	}

	// EFI trampoline: locates the ISO partition via the unique /.disk/id/<IsoUUID> marker
	// and loads /boot/grub/grub.cfg while leaving $prefix on (memdisk) intact.
	trampoline := buildGrubTrampolineConfig(p.IsoUUID)

	return os.WriteFile(filepath.Join(p.IsoDir, "EFI/BOOT/grub.cfg"), []byte(trampoline), 0644)
}

func buildGrubTrampolineConfig(isoUUID string) string {
	return fmt.Sprintf(`insmod part_gpt
insmod part_msdos
insmod fat
insmod iso9660
insmod search
insmod search_fs_file

search --no-floppy --file --set=root /.disk/id/%s
export root
configfile ($root)/boot/grub/grub.cfg
`, isoUUID)
}

func buildFatEfiImage(efiImgPath string, efiBinaries []string, grubCfgPath string, extraVendors []string) error {
	_ = os.Remove(efiImgPath)

	// Calculate FAT size (minimum 12 MiB, or sum of binaries + 4 MiB headroom)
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

	if sys.RegularFileExists(grubCfgPath) {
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

func buildStandaloneGrubEFI(format, outFile, isoUUID string) error {
	tmpCfg := outFile + ".embed.cfg"
	embed := buildGrubTrampolineConfig(isoUUID)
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
		"--modules=part_gpt part_msdos fat iso9660 search search_fs_file configfile normal linux loopback",
		"boot/grub/grub.cfg="+tmpCfg,
	)
}

func joinIfBase(base, rel string) string {
	if base == "" {
		return ""
	}
	return filepath.Join(base, rel)
}

func runHostBootTool(name string, args ...string) error {
	bin := name
	if !strings.ContainsRune(name, '/') {
		for _, dir := range []string{"/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin"} {
			cand := filepath.Join(dir, name)
			if sys.RegularFileExists(cand) {
				bin = cand
				break
			}
		}
	}
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), sys.SafeSystemPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %v: %w (%s)", name, args, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func readPrettyName(rootDir string) string {
	return sys.ReadOSRelease(rootDir).DisplayName("Linux Live")
}

func firstExistingFile(paths ...string) string {
	for _, p := range paths {
		if p != "" && sys.RegularFileExists(p) {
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
