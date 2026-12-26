package sys

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// KernelInfo describes the kernel detected in the target filesystem.
type KernelInfo struct {
	Version           string // e.g., "6.12.57+deb13-amd64"
	VmlinuzPath       string // Full path to the kernel image (vmlinuz)
	SquashfsZstd      bool   // True if the kernel supports SquashFS zstd decompression (defaults to true when undetermined)
	SquashfsZstdKnown bool   // True if SquashFS zstd support was explicitly verified from kernel config, module, or kallsyms
}

// RecommendedCompression returns "zstd" when the kernel supports SquashFS zstd decompression,
// or "xz" when zstd is not supported by the kernel's SquashFS driver.
func (k *KernelInfo) RecommendedCompression() string {
	if k != nil && !k.SquashfsZstd {
		return "xz"
	}
	return "zstd"
}

// RecommendedSquashfsCompression inspects the target root's active/latest kernel and returns
// "zstd" if SquashFS zstd is supported (or undetermined), falling back to "xz" otherwise.
func RecommendedSquashfsCompression(rootDir string) string {
	k, err := DetectKernel(rootDir)
	if err != nil {
		return "zstd"
	}
	return k.RecommendedCompression()
}

// DetectKernel locates the kernel version and its corresponding vmlinuz file inside rootDir.
// It prefers the currently running kernel (uname -r) if its modules exist in rootDir;
// otherwise it selects the newest version installed under lib/modules.
func DetectKernel(rootDir string) (*KernelInfo, error) {
	if rootDir == "" {
		rootDir = "/"
	}

	running := unameRelease()
	var kver string

	if running != "" && hasKernelModules(rootDir, running) {
		kver = running
	} else {
		versions := listInstalledModuleVersions(rootDir)
		if len(versions) == 0 {
			return nil, fmt.Errorf("kernel: no module directories found in %s/lib/modules", rootDir)
		}
		kver = versions[len(versions)-1]
	}

	vmlinuz, err := findVmlinuzForVersion(rootDir, kver)
	if err != nil {
		return nil, err
	}

	zstdSupported, zstdKnown := DetectKernelSquashfsZstd(rootDir, kver)

	return &KernelInfo{
		Version:           kver,
		VmlinuzPath:       vmlinuz,
		SquashfsZstd:      zstdSupported,
		SquashfsZstdKnown: zstdKnown,
	}, nil
}

// DetectKernelSquashfsZstd determines whether kernel version kver in rootDir has
// CONFIG_SQUASHFS_ZSTD enabled. It checks kernel config files (/boot/config-*,
// /usr/lib/modules/<kver>/config, /proc/config.gz), the squashfs.ko* module ELF symbols,
// and /proc/kallsyms for built-in SquashFS. When undetermined (e.g., synthetic test roots
// without kernel config or module binaries), it returns (true, false).
func DetectKernelSquashfsZstd(rootDir, kver string) (supported bool, known bool) {
	if rootDir == "" {
		rootDir = "/"
	}
	cleanRoot := filepath.Clean(rootDir)
	isRunningHostKernel := cleanRoot == "/" && kver != "" && kver == unameRelease()

	// 1. Check kernel configuration files on disk (and /proc/config.gz for the active host kernel)
	configCandidates := []string{
		filepath.Join(rootDir, "boot", "config-"+kver),
		filepath.Join(rootDir, "boot", "config-"+kver+".gz"),
		filepath.Join(rootDir, "usr/lib/modules", kver, "config"),
		filepath.Join(rootDir, "lib/modules", kver, "config"),
		filepath.Join(rootDir, "usr/lib/modules", kver, "build", ".config"),
		filepath.Join(rootDir, "lib/modules", kver, "build", ".config"),
	}
	if dash := strings.LastIndexByte(kver, '-'); dash > 0 && dash+1 < len(kver) {
		flavor := kver[dash+1:]
		configCandidates = append(configCandidates,
			filepath.Join(rootDir, "boot", "config-"+flavor),
			filepath.Join(rootDir, "boot", "config-"+flavor+".gz"),
		)
	}
	if isRunningHostKernel {
		configCandidates = append(configCandidates, "/proc/config.gz")
	}

	for _, cfgPath := range configCandidates {
		if sup, ok := readKernelConfigSquashfsZstd(cfgPath); ok {
			return sup, true
		}
	}

	// 2. Inspect squashfs.ko* module binary symbols (covers distros like Arch without /boot/config-*)
	for _, base := range []string{"usr/lib/modules", "lib/modules"} {
		sqDir := filepath.Join(rootDir, base, kver, "kernel", "fs", "squashfs")
		for _, modName := range []string{"squashfs.ko", "squashfs.ko.gz", "squashfs.ko.xz", "squashfs.ko.zst"} {
			if sup, ok := inspectSquashfsModuleZstd(filepath.Join(sqDir, modName)); ok {
				return sup, true
			}
		}
	}

	// 3. Fallback to /proc/kallsyms when inspecting the running host kernel with built-in SquashFS
	if isRunningHostKernel {
		if sup, ok := readKallsymsSquashfsZstd("/proc/kallsyms"); ok {
			return sup, true
		}
	}

	return true, false
}

func readKernelConfigSquashfsZstd(path string) (supported bool, known bool) {
	f, err := os.Open(path)
	if err != nil {
		return false, false
	}
	defer f.Close()

	if st, sErr := f.Stat(); sErr != nil || st.IsDir() {
		return false, false
	}

	var r io.Reader = f
	if strings.HasSuffix(path, ".gz") {
		gz, gzErr := gzip.NewReader(f)
		if gzErr != nil {
			return false, false
		}
		defer gz.Close()
		r = gz
	}

	return parseKernelConfigSquashfsZstd(r)
}

func parseKernelConfigSquashfsZstd(r io.Reader) (supported bool, known bool) {
	scanner := bufio.NewScanner(r)
	hasConfigMarkers := false
	configLines := 0

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch line {
		case "CONFIG_SQUASHFS_ZSTD=y", "CONFIG_SQUASHFS_ZSTD=m":
			return true, true
		case "# CONFIG_SQUASHFS_ZSTD is not set", "CONFIG_SQUASHFS_ZSTD=n":
			return false, true
		}
		if strings.HasPrefix(line, "CONFIG_SQUASHFS=") || line == "# CONFIG_SQUASHFS is not set" {
			hasConfigMarkers = true
		}
		if strings.HasPrefix(line, "CONFIG_") || strings.HasPrefix(line, "# CONFIG_") {
			configLines++
			if configLines >= 10 {
				hasConfigMarkers = true
			}
		}
	}

	if scanner.Err() == nil && hasConfigMarkers {
		return false, true
	}
	return false, false
}

func inspectSquashfsModuleZstd(modPath string) (supported bool, known bool) {
	if !RegularFileExists(modPath) {
		return false, false
	}

	var (
		raw []byte
		err error
	)
	switch {
	case strings.HasSuffix(modPath, ".ko"):
		raw, err = os.ReadFile(modPath)
	case strings.HasSuffix(modPath, ".ko.gz"):
		var f *os.File
		f, err = os.Open(modPath)
		if err != nil {
			return false, false
		}
		defer f.Close()
		gz, gzErr := gzip.NewReader(f)
		if gzErr != nil {
			return false, false
		}
		defer gz.Close()
		raw, err = io.ReadAll(gz)
	case strings.HasSuffix(modPath, ".ko.xz"):
		xzBin, lookErr := ResolveSystemBin("xz")
		if lookErr != nil {
			return false, false
		}
		raw, err = exec.Command(xzBin, "-dc", modPath).Output()
	case strings.HasSuffix(modPath, ".ko.zst"):
		if zstdBin, lookErr := ResolveSystemBin("zstd"); lookErr == nil {
			raw, err = exec.Command(zstdBin, "-dc", modPath).Output()
		} else if unzstdBin, lookErr2 := ResolveSystemBin("unzstd"); lookErr2 == nil {
			raw, err = exec.Command(unzstdBin, "-c", modPath).Output()
		} else {
			return false, false
		}
	default:
		return false, false
	}

	if err != nil || len(raw) < 4 || !bytes.HasPrefix(raw, []byte("\x7fELF")) || !bytes.Contains(raw, []byte("squashfs")) {
		return false, false
	}
	if bytes.Contains(raw, []byte("zstd_init_dstream")) || bytes.Contains(raw, []byte("squashfs_zstd")) {
		return true, true
	}
	return false, true
}

func readKallsymsSquashfsZstd(path string) (supported bool, known bool) {
	f, err := os.Open(path)
	if err != nil {
		return false, false
	}
	defer f.Close()

	hasSquashfs := false
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 3 {
			continue
		}
		sym := fields[2]
		if sym == "squashfs_zstd_comp_ops" {
			return true, true
		}
		if len(fields) >= 4 && fields[3] == "[squashfs]" && strings.Contains(sym, "zstd") {
			return true, true
		}
		if sym == "init_squashfs_fs" || sym == "squashfs_fill_super" {
			hasSquashfs = true
		}
	}
	if scanner.Err() == nil && hasSquashfs {
		return false, true
	}
	return false, false
}

func unameRelease() string {
	var uts syscall.Utsname
	if err := syscall.Uname(&uts); err != nil {
		return ""
	}
	buf := make([]byte, 0, len(uts.Release))
	for _, c := range uts.Release {
		if c == 0 {
			break
		}
		buf = append(buf, byte(c))
	}
	return strings.TrimSpace(string(buf))
}

func hasKernelModules(rootDir, kver string) bool {
	for _, rel := range []string{
		filepath.Join("lib/modules", kver),
		filepath.Join("usr/lib/modules", kver),
	} {
		if st, err := os.Stat(filepath.Join(rootDir, rel)); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

func listInstalledModuleVersions(rootDir string) []string {
	seen := make(map[string]bool)
	var list []string

	for _, base := range []string{"lib/modules", "usr/lib/modules"} {
		entries, err := os.ReadDir(filepath.Join(rootDir, base))
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || len(name) == 0 || name[0] < '0' || name[0] > '9' {
				continue
			}
			if !seen[name] {
				seen[name] = true
				list = append(list, name)
			}
		}
	}

	sort.Slice(list, func(i, j int) bool {
		return CompareKernelVersions(list[i], list[j]) < 0
	})
	return list
}

// CompareKernelVersions compares two Linux kernel version strings using natural
// numeric-run ordering (strverscmp/dpkg style), ensuring e.g. 6.9.12 < 6.12.57,
// 5.15.0-9-generic < 5.15.0-101-generic, and 6.12.0-rc7 < 6.12.0.
func CompareKernelVersions(a, b string) int {
	if a == b {
		return 0
	}
	ia, ib := 0, 0
	for ia < len(a) || ib < len(b) {
		// Handle pre-release markers (~ or -rcN / _rcN / .rcN) sorting before final release
		preA := isKernelPreReleaseSuffix(a[ia:])
		preB := isKernelPreReleaseSuffix(b[ib:])
		if preA != preB {
			if preA {
				return -1
			}
			return 1
		}
		if ia >= len(a) {
			return -1
		}
		if ib >= len(b) {
			return 1
		}

		ca, cb := a[ia], b[ib]
		digA := ca >= '0' && ca <= '9'
		digB := cb >= '0' && cb <= '9'

		if digA && digB {
			startA := ia
			for ia < len(a) && a[ia] >= '0' && a[ia] <= '9' {
				ia++
			}
			startB := ib
			for ib < len(b) && b[ib] >= '0' && b[ib] <= '9' {
				ib++
			}

			numA := strings.TrimLeft(a[startA:ia], "0")
			numB := strings.TrimLeft(b[startB:ib], "0")
			if len(numA) != len(numB) {
				if len(numA) < len(numB) {
					return -1
				}
				return 1
			}
			if numA != numB {
				if numA < numB {
					return -1
				}
				return 1
			}
			continue
		}

		if ca != cb {
			// A numeric dot-component (e.g. ".1" in "6.12.1-amd64") sorts after a hyphen/suffix ("-amd64" in "6.12-amd64")
			if digA != digB {
				if digA {
					return 1
				}
				return -1
			}
			if ca < cb {
				return -1
			}
			return 1
		}
		ia++
		ib++
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

func isKernelPreReleaseSuffix(rem string) bool {
	if len(rem) == 0 {
		return false
	}
	if rem[0] == '~' {
		return true
	}
	if (rem[0] == '-' || rem[0] == '_' || rem[0] == '.') && len(rem) >= 4 {
		if (rem[1] == 'r' || rem[1] == 'R') && (rem[2] == 'c' || rem[2] == 'C') && rem[3] >= '0' && rem[3] <= '9' {
			return true
		}
	}
	return false
}

func findVmlinuzForVersion(rootDir, kver string) (string, error) {
	candidates := []string{
		filepath.Join(rootDir, "boot", "vmlinuz-"+kver),
		filepath.Join(rootDir, "usr/lib/modules", kver, "vmlinuz"),
		filepath.Join(rootDir, "lib/modules", kver, "vmlinuz"),
	}
	// On Alpine Linux, modules live in /lib/modules/<ver>-<rel>-<flavor> (e.g., 6.12.13-0-lts)
	// while the kernel in /boot is named by flavor (/boot/vmlinuz-lts, /boot/vmlinuz-virt).
	if dash := strings.LastIndexByte(kver, '-'); dash > 0 && dash+1 < len(kver) {
		flavor := kver[dash+1:]
		candidates = append(candidates, filepath.Join(rootDir, "boot", "vmlinuz-"+flavor))
	}
	candidates = append(candidates,
		filepath.Join(rootDir, "boot", "vmlinuz-linux"),
		filepath.Join(rootDir, "boot", "vmlinuz"),
		filepath.Join(rootDir, "vmlinuz"),
		filepath.Join(rootDir, "boot", "vmlinuz.efi-"+kver),
		filepath.Join(rootDir, "boot", "vmlinux.efi-"+kver),
		filepath.Join(rootDir, "boot", "vmlinux-"+kver),
		filepath.Join(rootDir, "boot", "vmlinuz.efi"),
	)

	for _, c := range candidates {
		if RegularFileExists(c) {
			return c, nil
		}
	}

	// Fallback: any vmlinuz-* in /boot
	matches, _ := filepath.Glob(filepath.Join(rootDir, "boot", "vmlinuz-*"))
	sort.Slice(matches, func(i, j int) bool {
		return CompareKernelVersions(filepath.Base(matches[i]), filepath.Base(matches[j])) < 0
	})
	for i := len(matches) - 1; i >= 0; i-- {
		if RegularFileExists(matches[i]) {
			return matches[i], nil
		}
	}

	return "", fmt.Errorf("kernel: vmlinuz image not found in %s for version %s", rootDir, kver)
}
