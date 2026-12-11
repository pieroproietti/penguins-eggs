package ovary

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"penguins-eggs/src/sys"
)

// HostIdentity raccoglie gli identificativi host (distro, codename/release, hostname, architettura)
// utilizzati per generare il nome canonico della ISO e il pattern di ricerca/pulizia export.
type HostIdentity struct {
	Distro   string
	Codename string
	Hostname string
	Arch     string
}

// DetectHostIdentity rileva ID distribuzione, codename (o VERSION_ID di fallback), hostname e architettura.
func DetectHostIdentity(rootDir string) HostIdentity {
	if rootDir == "" {
		rootDir = "/"
	}

	osInfo := parseOSReleaseFile(filepath.Join(rootDir, "etc/os-release"))
	if len(osInfo) == 0 {
		osInfo = parseOSReleaseFile(filepath.Join(rootDir, "usr/lib/os-release"))
	}

	distro := sanitizeNamePart(osInfo["ID"])
	if distro == "" {
		distro = "linux"
	}

	codename := sanitizeNamePart(osInfo["VERSION_CODENAME"])
	if codename == "" {
		codename = sanitizeNamePart(osInfo["VERSION_ID"])
	}

	host := detectHostName(rootDir)

	return HostIdentity{
		Distro:   distro,
		Codename: codename,
		Hostname: host,
		Arch:     runtime.GOARCH,
	}
}

func (id HostIdentity) normalized() HostIdentity {
	out := id
	out.Distro = sanitizeNamePart(out.Distro)
	if out.Distro == "" {
		out.Distro = "linux"
	}
	out.Codename = sanitizeNamePart(out.Codename)
	out.Hostname = sanitizeNamePart(out.Hostname)
	if out.Hostname == "" {
		out.Hostname = "unknown"
	}
	out.Arch = sanitizeNamePart(out.Arch)
	if out.Arch == "" {
		out.Arch = runtime.GOARCH
	}
	return out
}

func (id HostIdentity) imageExt() string {
	arch := id.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}
	if arch == "riscv64" {
		return ".img"
	}
	return ".iso"
}

// FormatISOPrefix restituisce il prefisso completo del file ISO (incluso il trattino finale prima del timestamp).
// Se customPrefix è vuoto, genera la forma canonica storica:
//
//	egg-of-<distro>-<codename>-<host>[-<mode>]-<arch>-
//
// (oppure egg-of-<distro>-<host>[-<mode>]-<arch>- quando codename/version_id non sono presenti).
func FormatISOPrefix(id HostIdentity, customPrefix string, mode sys.RemasterMode) string {
	norm := id.normalized()

	variantSuffix := ""
	if mode != "" && mode != sys.ModeStandard {
		if v := sanitizeNamePart(string(mode)); v != "" {
			variantSuffix = "-" + v
		}
	}

	if cp := sanitizeNamePart(customPrefix); cp != "" {
		return cp + variantSuffix + "-"
	}

	if norm.Codename == "" {
		return fmt.Sprintf("egg-of-%s-%s%s-%s-", norm.Distro, norm.Hostname, variantSuffix, norm.Arch)
	}
	return fmt.Sprintf("egg-of-%s-%s-%s%s-%s-", norm.Distro, norm.Codename, norm.Hostname, variantSuffix, norm.Arch)
}

// FormatISOName genera il nome completo del file ISO con timestamp YYYY-MM-DD_HHMM.
func FormatISOName(id HostIdentity, customPrefix string, mode sys.RemasterMode, now time.Time) string {
	norm := id.normalized()
	stamp := now.Format("2006-01-02_1504")
	return FormatISOPrefix(norm, customPrefix, mode) + stamp + norm.imageExt()
}

// FormatISOSearchPattern genera il pattern glob per individuare l'ultima ISO locale
// e rimuovere con `eggs export iso --clean` esclusivamente le ISO precedenti della stessa
// combinazione distro/codename/host/arch (incluse eventuali varianti -clone o -crypted).
func FormatISOSearchPattern(id HostIdentity, customPrefix string) string {
	norm := id.normalized()
	ext := norm.imageExt()

	if cp := sanitizeNamePart(customPrefix); cp != "" {
		return fmt.Sprintf("%s-*%s", cp, ext)
	}

	if norm.Codename == "" {
		return fmt.Sprintf("egg-of-%s-%s*-%s-*%s", norm.Distro, norm.Hostname, norm.Arch, ext)
	}
	return fmt.Sprintf("egg-of-%s-%s-%s*-%s-*%s", norm.Distro, norm.Codename, norm.Hostname, norm.Arch, ext)
}

func parseOSReleaseFile(path string) map[string]string {
	info := make(map[string]string)
	f, err := os.Open(path)
	if err != nil {
		return info
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			info[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return info
}

func detectHostName(rootDir string) string {
	if rootDir == "" || rootDir == "/" {
		if h, err := os.Hostname(); err == nil {
			if clean := sanitizeNamePart(h); clean != "" {
				return clean
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(rootDir, "etc/hostname")); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			ln = strings.TrimSpace(ln)
			if ln == "" || strings.HasPrefix(ln, "#") {
				continue
			}
			if clean := sanitizeNamePart(ln); clean != "" {
				return clean
			}
		}
	}
	return "unknown"
}

func sanitizeNamePart(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_':
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == ' ' || r == '\t' || r == '/':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.TrimRight(b.String(), "-")
}
