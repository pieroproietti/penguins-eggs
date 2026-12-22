package sys

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha512"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

const SafeSystemPath = "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// FileExists checks whether a non-directory file or executable exists relative to rootDir.
func FileExists(rootDir, relPath string) bool {
	fullPath := filepath.Join(rootDir, relPath)
	info, err := os.Stat(fullPath)
	return err == nil && !info.IsDir()
}

// RegularFileExists checks whether path exists and is a regular file.
func RegularFileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// BuildCmd prepares an exec.Cmd directly (when rootDir is "/") or via chroot,
// ensuring /usr/sbin and /sbin are always in PATH (essential on Debian).
func BuildCmd(rootDir string, name string, args ...string) *exec.Cmd {
	var cmd *exec.Cmd
	if rootDir == "" || rootDir == "/" {
		cmd = exec.Command(name, args...)
	} else {
		chrootBin := "chroot"
		if _, err := os.Stat("/usr/sbin/chroot"); err == nil {
			chrootBin = "/usr/sbin/chroot"
		}
		chrootArgs := append([]string{rootDir, name}, args...)
		cmd = exec.Command(chrootBin, chrootArgs...)
	}
	cmd.Env = append(os.Environ(), SafeSystemPath)
	return cmd
}

// RunCmd executes a command directly (when rootDir is "/") or via chroot,
// attaching diagnostic output (stdout/stderr) on error.
func RunCmd(rootDir string, name string, args ...string) error {
	out, err := BuildCmd(rootDir, name, args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// RunCmdOutput executes a command and returns its stdout.
func RunCmdOutput(rootDir string, name string, args ...string) ([]byte, error) {
	return BuildCmd(rootDir, name, args...).Output()
}

// LinuxUnameArch converts a Go architecture (GOARCH) into the `uname -m` name
// expected by archiso and miso runtime hooks (e.g., /arch/x86_64/airootfs.sfs).
func LinuxUnameArch(goarch string) string {
	switch goarch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "386":
		return "i686"
	default:
		return goarch
	}
}

// CopyFileStreaming streams src to dst via io.Copy, creating any intermediate directories.
func CopyFileStreaming(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}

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
		xzBin, lookErr := exec.LookPath("xz")
		if lookErr != nil {
			return false, false
		}
		raw, err = exec.Command(xzBin, "-dc", modPath).Output()
	case strings.HasSuffix(modPath, ".ko.zst"):
		if zstdBin, lookErr := exec.LookPath("zstd"); lookErr == nil {
			raw, err = exec.Command(zstdBin, "-dc", modPath).Output()
		} else if unzstdBin, lookErr2 := exec.LookPath("unzstd"); lookErr2 == nil {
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

// DetectEmbeddedEFIVendorFile inspects a signed/monolithic GRUB EFI binary for a
// hardcoded "/EFI/<vendor>" prefix (e.g., "debian", "ubuntu", "openkylin", "kylin").
// Returns "" if no specific vendor prefix is found or if it is "BOOT".
func DetectEmbeddedEFIVendorFile(efiPath string) string {
	raw, err := os.ReadFile(efiPath)
	if err != nil {
		return ""
	}
	return DetectEmbeddedEFIVendor(raw)
}

// DetectEmbeddedEFIVendor extracts the vendor directory name from null-terminated "/EFI/<vendor>\x00" strings.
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

const cryptAlphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

var reservedSystemUsernames = map[string]bool{
	"root":             true,
	"nobody":           true,
	"daemon":           true,
	"bin":              true,
	"sys":              true,
	"sync":             true,
	"games":            true,
	"man":              true,
	"lp":               true,
	"mail":             true,
	"news":             true,
	"uucp":             true,
	"proxy":            true,
	"www-data":         true,
	"backup":           true,
	"list":             true,
	"irc":              true,
	"gnats":            true,
	"sshd":             true,
	"messagebus":       true,
	"systemd-network":  true,
	"systemd-resolve":  true,
	"systemd-timesync": true,
	"polkitd":          true,
	"rtkit":            true,
	"colord":           true,
	"avahi":            true,
	"gdm":              true,
	"sddm":             true,
	"lightdm":          true,
}

// ValidatePosixUsername validates username against strict POSIX portable syntax
// (^[a-z_][a-z0-9_-]{0,31}$) and rejects reserved system accounts.
func ValidatePosixUsername(username string) error {
	if len(username) == 0 || len(username) > 32 {
		return fmt.Errorf("invalid username %q: must match ^[a-z_][a-z0-9_-]{0,31}$", username)
	}
	first := username[0]
	if !((first >= 'a' && first <= 'z') || first == '_') {
		return fmt.Errorf("invalid username %q: must start with lowercase letter or '_'", username)
	}
	for i := 1; i < len(username); i++ {
		c := username[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return fmt.Errorf("invalid username %q: must match ^[a-z_][a-z0-9_-]{0,31}$", username)
		}
	}
	if reservedSystemUsernames[username] {
		return fmt.Errorf("invalid username %q: reserved system account", username)
	}
	return nil
}

func isCryptBase64Run(s string, minLen, maxLen int) bool {
	if len(s) < minLen || (maxLen > 0 && len(s) > maxLen) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '/') {
			return false
		}
	}
	return true
}

// IsShadowPasswordHash reports whether s is a well-formed crypt(3) password hash
// ($1$ MD5, $2a$/$2b$/$2x$/$2y$ bcrypt, $5$ SHA-256, $6$ SHA-512, $y$/$gy$ yescrypt)
// safe for /etc/shadow, avoiding false positives on plaintext passwords starting with "$".
func IsShadowPasswordHash(s string) bool {
	if len(s) < 20 || s[0] != '$' || strings.ContainsAny(s, ":\r\n\x00 \t") {
		return false
	}
	parts := strings.Split(s[1:], "$")
	if len(parts) < 3 {
		return false
	}
	id := parts[0]
	switch id {
	case "1":
		// $1$<salt>$<22-char hash>
		return len(parts) == 3 && len(parts[1]) >= 1 && len(parts[1]) <= 16 && isCryptBase64Run(parts[2], 22, 22)

	case "2a", "2b", "2x", "2y":
		// $2b$<2-digit cost>$<22-char salt + 31-char hash = 53 chars>
		if len(parts) != 3 || len(parts[1]) != 2 {
			return false
		}
		if parts[1][0] < '0' || parts[1][0] > '9' || parts[1][1] < '0' || parts[1][1] > '9' {
			return false
		}
		return isCryptBase64Run(parts[2], 53, 53)

	case "5", "6":
		wantLen := 43
		if id == "6" {
			wantLen = 86
		}
		rest := parts[1:]
		if len(rest) == 3 {
			if !strings.HasPrefix(rest[0], "rounds=") || len(rest[0]) <= len("rounds=") {
				return false
			}
			for i := len("rounds="); i < len(rest[0]); i++ {
				if rest[0][i] < '0' || rest[0][i] > '9' {
					return false
				}
			}
			rest = rest[1:]
		}
		if len(rest) != 2 || len(rest[0]) < 1 || len(rest[0]) > 16 {
			return false
		}
		return isCryptBase64Run(rest[1], wantLen, wantLen)

	case "y", "gy":
		// $y$<params>$<salt>$<43-char hash>
		if len(parts) != 4 || len(parts[1]) == 0 || len(parts[2]) == 0 {
			return false
		}
		return isCryptBase64Run(parts[3], 43, 86)
	}
	return false
}

// HashShadowPassword generates an /etc/shadow-compatible hash ($6$ SHA-512 crypt)
// using only the Go standard library (zero CGO, zero external dependencies).
// If password is already a recognized crypt(3) hash ($6$, $5$, $y$, $2b$, $1$, ...),
// it is returned unchanged.
func HashShadowPassword(password string) (string, error) {
	if strings.ContainsAny(password, "\r\n\x00") {
		return "", fmt.Errorf("password contains invalid control characters")
	}
	if IsShadowPasswordHash(password) {
		return password, nil
	}
	salt, err := randomCryptSalt(16)
	if err != nil {
		return "", err
	}
	return CryptSHA512(password, salt), nil
}

func randomCryptSalt(length int) (string, error) {
	buf := make([]byte, length)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate random salt: %w", err)
	}
	out := make([]byte, length)
	for i, b := range buf {
		out[i] = cryptAlphabet[int(b)%len(cryptAlphabet)]
	}
	return string(out), nil
}

// CryptSHA512 implements the glibc "$6$" specification (Ulrich Drepper, 5000 rounds).
func CryptSHA512(password, salt string) string {
	salt = strings.TrimPrefix(salt, "$6$")
	if idx := strings.IndexByte(salt, '$'); idx >= 0 {
		salt = salt[:idx]
	}
	if len(salt) > 16 {
		salt = salt[:16]
	}

	keyBytes := []byte(password)
	saltBytes := []byte(salt)
	keyLen := len(keyBytes)
	saltLen := len(saltBytes)

	// Digest B = SHA512(key + salt + key)
	hB := sha512.New()
	hB.Write(keyBytes)
	hB.Write(saltBytes)
	hB.Write(keyBytes)
	sumB := hB.Sum(nil)

	// Digest A
	hA := sha512.New()
	hA.Write(keyBytes)
	hA.Write(saltBytes)
	for cnt := keyLen; cnt > 64; cnt -= 64 {
		hA.Write(sumB)
	}
	if rem := keyLen % 64; rem > 0 {
		hA.Write(sumB[:rem])
	} else if keyLen > 0 {
		hA.Write(sumB)
	}
	for cnt := keyLen; cnt > 0; cnt >>= 1 {
		if cnt&1 != 0 {
			hA.Write(sumB)
		} else {
			hA.Write(keyBytes)
		}
	}
	sumA := hA.Sum(nil)

	// Sequence P of length keyLen derived from DP = SHA512(key * keyLen)
	hDP := sha512.New()
	for i := 0; i < keyLen; i++ {
		hDP.Write(keyBytes)
	}
	sumDP := hDP.Sum(nil)
	seqP := make([]byte, 0, keyLen)
	for cnt := keyLen; cnt >= 64; cnt -= 64 {
		seqP = append(seqP, sumDP...)
	}
	if rem := keyLen % 64; rem > 0 {
		seqP = append(seqP, sumDP[:rem]...)
	}

	// Sequence S of length saltLen derived from DS = SHA512(salt * (16 + sumA[0]))
	hDS := sha512.New()
	roundsDS := 16 + int(sumA[0])
	for i := 0; i < roundsDS; i++ {
		hDS.Write(saltBytes)
	}
	sumDS := hDS.Sum(nil)
	seqS := make([]byte, 0, saltLen)
	for cnt := saltLen; cnt >= 64; cnt -= 64 {
		seqS = append(seqS, sumDS...)
	}
	if rem := saltLen % 64; rem > 0 {
		seqS = append(seqS, sumDS[:rem]...)
	}

	// 5000 stretching rounds
	cur := sumA
	for i := 0; i < 5000; i++ {
		hC := sha512.New()
		if i&1 != 0 {
			hC.Write(seqP)
		} else {
			hC.Write(cur)
		}
		if i%3 != 0 {
			hC.Write(seqS)
		}
		if i%7 != 0 {
			hC.Write(seqP)
		}
		if i&1 != 0 {
			hC.Write(cur)
		} else {
			hC.Write(seqP)
		}
		cur = hC.Sum(nil)
	}

	var out strings.Builder
	out.Grow(4 + saltLen + 86)
	out.WriteString("$6$")
	out.WriteString(salt)
	out.WriteByte('$')

	pairs := [][3]int{
		{0, 21, 42}, {22, 43, 1}, {44, 2, 23}, {3, 24, 45},
		{25, 46, 4}, {47, 5, 26}, {6, 27, 48}, {28, 49, 7},
		{50, 8, 29}, {9, 30, 51}, {31, 52, 10}, {53, 11, 32},
		{12, 33, 54}, {34, 55, 13}, {56, 14, 35}, {15, 36, 57},
		{37, 58, 16}, {59, 17, 38}, {18, 39, 60}, {40, 61, 19},
		{62, 20, 41},
	}
	for _, p := range pairs {
		b64From24Bit(&out, cur[p[0]], cur[p[1]], cur[p[2]], 4)
	}
	b64From24Bit(&out, 0, 0, cur[63], 2)

	return out.String()
}

func b64From24Bit(out *strings.Builder, b2, b1, b0 byte, n int) {
	w := uint32(b2)<<16 | uint32(b1)<<8 | uint32(b0)
	for i := 0; i < n; i++ {
		out.WriteByte(cryptAlphabet[w&0x3f])
		w >>= 6
	}
}
