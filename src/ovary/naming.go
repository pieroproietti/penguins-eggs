package ovary

import (
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"penguins-eggs/src/sys"
)

// MaxVolIDLen is the maximum length allowed by the ISO9660 standard for the Volume Identifier (xorriso -V).
const MaxVolIDLen = 32

// HostIdentity holds host identifiers (distro, codename/release, hostname, architecture)
// used to generate the canonical ISO name and the export search/cleanup pattern.
type HostIdentity struct {
	Distro   string
	Codename string
	Hostname string
	Arch     string
}

// DetectHostIdentity detects distro ID, codename (or fallback VERSION_ID), hostname, and architecture.
func DetectHostIdentity(rootDir string) HostIdentity {
	if rootDir == "" {
		rootDir = "/"
	}

	rel := sys.ReadOSRelease(rootDir)

	distro := sanitizeNamePart(rel.ID)
	if distro == "" {
		distro = "linux"
	}

	codename := sanitizeNamePart(rel.CodenameOrVersion())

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

// FormatISOPrefix returns the full ISO file prefix (including the trailing hyphen before the timestamp).
// If customPrefix is empty, it generates the canonical historical form:
//
//	egg-of-<distro>-<codename>-<host>[-<mode>]-<arch>-
//
// (or egg-of-<distro>-<host>[-<mode>]-<arch>- when codename/version_id are absent).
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

// FormatISOName generates the complete ISO filename with a YYYY-MM-DD_HHMM timestamp.
func FormatISOName(id HostIdentity, customPrefix string, mode sys.RemasterMode, now time.Time) string {
	norm := id.normalized()
	stamp := now.Format("2006-01-02_1504")
	return FormatISOPrefix(norm, customPrefix, mode) + stamp + norm.imageExt()
}

// FormatISOSearchPattern generates the glob pattern to locate the latest local ISO
// and remove via `eggs export iso --clean` only previous ISOs matching the same
// distro/codename/host/arch combination (including -clone or -crypted variants).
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

// GenerateIsoUUID generates a unique RFC 4122 UUID v4 identifier for a single ISO build,
// used for the /.disk/id/<IsoUUID> marker file searched by UEFI GRUB.
func GenerateIsoUUID() (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40 // Version 4
	b[8] = (b[8] & 0x3f) | 0x80 // Variant RFC 4122
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// IsValidIsoUUID verifies that s is a canonical 36-character hex UUID (8-4-4-4-12).
func IsValidIsoUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}

// SanitizeVolID converts an arbitrary string into an ISO9660-compliant Volume Identifier
// (uppercase d-characters [A-Z0-9_] only, no spaces) truncated to at most 32 characters for xorriso -V.
func SanitizeVolID(raw string) string {
	clean := sanitizeVolIDUnbounded(raw)
	if len(clean) > MaxVolIDLen {
		clean = strings.TrimRight(clean[:MaxVolIDLen], "_")
	}
	if clean == "" {
		return "LINUX_LIVE"
	}
	return clean
}

func sanitizeVolIDUnbounded(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var b strings.Builder
	lastUnderscore := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r - ('a' - 'A'))
			lastUnderscore = false
		case (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastUnderscore = false
		case r == '_' || r == '-' || r == '.' || r == '/' || r == ' ' || r == '\t':
			if !lastUnderscore && b.Len() > 0 {
				b.WriteByte('_')
				lastUnderscore = true
			}
		}
	}
	return strings.TrimRight(b.String(), "_")
}

// FormatVolID dynamically derives the ISO9660 VolID (<= 32 characters) from the distro and hostname
// (or from an optional customPrefix), eliminating any reliance on static labels.
func FormatVolID(id HostIdentity, customPrefix string) string {
	if cp := strings.TrimSpace(customPrefix); cp != "" {
		return SanitizeVolID(cp)
	}
	norm := id.normalized()
	if norm.Hostname != "" && norm.Hostname != "unknown" {
		if norm.Codename != "" {
			withCode := sanitizeVolIDUnbounded(norm.Distro + "_" + norm.Codename + "_" + norm.Hostname)
			if len(withCode) > 0 && len(withCode) <= MaxVolIDLen {
				return withCode
			}
		}
		return SanitizeVolID(norm.Distro + "_" + norm.Hostname)
	}
	if norm.Codename != "" {
		return SanitizeVolID(norm.Distro + "_" + norm.Codename)
	}
	return SanitizeVolID(norm.Distro + "_LIVE")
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
