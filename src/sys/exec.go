package sys

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const SafeSystemPath = "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// SystemBinSearchDirs lists the canonical Linux executable directories in priority order,
// ensuring sbin tools are always found even in minimal `su` sessions lacking /usr/sbin or /sbin in PATH.
var SystemBinSearchDirs = []string{
	"/usr/local/sbin",
	"/usr/local/bin",
	"/usr/sbin",
	"/usr/bin",
	"/sbin",
	"/bin",
}

// ResolveSystemBin locates an executable by checking PATH first and then scanning
// SystemBinSearchDirs (/usr/local/sbin .. /bin) so commands never fail when /usr/sbin or /sbin
// is absent from the parent process's PATH.
func ResolveSystemBin(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", fmt.Errorf("empty binary name")
	}
	if strings.ContainsRune(trimmed, '/') {
		if st, err := os.Stat(trimmed); err == nil && !st.IsDir() {
			return trimmed, nil
		}
		return "", fmt.Errorf("binary %s not found", trimmed)
	}
	if p, err := exec.LookPath(trimmed); err == nil {
		return p, nil
	}
	for _, dir := range SystemBinSearchDirs {
		cand := filepath.Join(dir, trimmed)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() && st.Mode()&0111 != 0 {
			return cand, nil
		}
	}
	return "", fmt.Errorf("binary %s not found", trimmed)
}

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
// resolving system sbin/bin paths before exec.Command construction so minimal `su`
// sessions without /usr/sbin:/sbin in PATH work reliably.
func BuildCmd(rootDir string, name string, args ...string) *exec.Cmd {
	var cmd *exec.Cmd
	if rootDir == "" || rootDir == "/" {
		bin := name
		if resolved, err := ResolveSystemBin(name); err == nil {
			bin = resolved
		}
		cmd = exec.Command(bin, args...)
	} else {
		chrootBin := "chroot"
		if resolved, err := ResolveSystemBin("chroot"); err == nil {
			chrootBin = resolved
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

// NormalizeArch maps Linux/uname/dpkg architecture identifiers (such as x86_64,
// aarch64, loongarch64, i686) to canonical Go GOARCH names (amd64, arm64, loong64, 386).
func NormalizeArch(arch string) string {
	trimmed := strings.ToLower(strings.TrimSpace(arch))
	switch trimmed {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	case "riscv64":
		return "riscv64"
	case "loongarch64", "loong64":
		return "loong64"
	case "i386", "i486", "i586", "i686", "386":
		return "386"
	default:
		return trimmed
	}
}

// IsLoong64 returns true when arch identifies 64-bit LoongArch (loong64 or loongarch64).
func IsLoong64(arch string) bool {
	return NormalizeArch(arch) == "loong64"
}

// LinuxUnameArch converts a Go architecture (GOARCH) into the `uname -m` name
// expected by archiso and miso runtime hooks (e.g., /arch/x86_64/airootfs.sfs).
func LinuxUnameArch(goarch string) string {
	switch NormalizeArch(goarch) {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "loong64":
		return "loongarch64"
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
