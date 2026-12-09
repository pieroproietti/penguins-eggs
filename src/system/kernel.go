package system

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// KernelInfo descrive il kernel individuato nel filesystem target.
type KernelInfo struct {
	Version     string // Es. "6.12.57+deb13-amd64"
	VmlinuzPath string // Percorso completo all'immagine kernel (vmlinuz)
}

// DetectKernel individua la versione del kernel e il relativo file vmlinuz dentro rootDir.
// Preferisce il kernel attualmente in esecuzione (uname -r) se i suoi moduli sono presenti
// in rootDir, altrimenti seleziona la versione più recente installata in lib/modules.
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
			return nil, fmt.Errorf("kernel: nessuna directory moduli trovata in %s/lib/modules", rootDir)
		}
		kver = versions[len(versions)-1]
	}

	vmlinuz, err := findVmlinuzForVersion(rootDir, kver)
	if err != nil {
		return nil, err
	}

	return &KernelInfo{
		Version:     kver,
		VmlinuzPath: vmlinuz,
	}, nil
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

	sort.Strings(list)
	return list
}

func findVmlinuzForVersion(rootDir, kver string) (string, error) {
	candidates := []string{
		filepath.Join(rootDir, "boot", "vmlinuz-"+kver),
		filepath.Join(rootDir, "usr/lib/modules", kver, "vmlinuz"),
		filepath.Join(rootDir, "lib/modules", kver, "vmlinuz"),
		filepath.Join(rootDir, "boot", "vmlinuz-linux"),
		filepath.Join(rootDir, "boot", "vmlinuz"),
		filepath.Join(rootDir, "vmlinuz"),
	}

	for _, c := range candidates {
		if regularFileExists(c) {
			return c, nil
		}
	}

	// Fallback: qualsiasi vmlinuz-* in /boot
	matches, _ := filepath.Glob(filepath.Join(rootDir, "boot", "vmlinuz-*"))
	sort.Strings(matches)
	for i := len(matches) - 1; i >= 0; i-- {
		if regularFileExists(matches[i]) {
			return matches[i], nil
		}
	}

	return "", fmt.Errorf("kernel: immagine vmlinuz non trovata in %s per versione %s", rootDir, kver)
}

// CopyFileStreaming copia src in dst in streaming tramite io.Copy creando le directory intermedie.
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
