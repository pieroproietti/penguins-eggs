package sys

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// OSRelease holds normalized metadata read from /etc/os-release
// (automatically falling back to /usr/lib/os-release per the freedesktop.org specification).
type OSRelease struct {
	Raw             map[string]string
	ID              string   // Lowercase, trimmed ID (e.g., "debian", "opensuse-slowroll")
	IDLike          []string // Lowercase tokens extracted from ID_LIKE (or LIKE_ID fallback)
	Name            string   // NAME
	PrettyName      string   // PRETTY_NAME
	VersionID       string   // VERSION_ID
	VersionCodename string   // VERSION_CODENAME
	HomeURL         string   // HOME_URL
	SupportURL      string   // SUPPORT_URL
	BugReportURL    string   // BUG_REPORT_URL
}

var osReleaseUnescaper = strings.NewReplacer(
	`\"`, `"`,
	`\'`, `'`,
	`\\`, `\`,
	`\$`, `$`,
	"\\`", "`",
)

// ReadOSRelease reads <rootDir>/etc/os-release, falling back to <rootDir>/usr/lib/os-release
// if the former is missing or empty. Uses "/" when rootDir is empty.
func ReadOSRelease(rootDir string) OSRelease {
	if rootDir == "" {
		rootDir = "/"
	}
	rel := ReadOSReleaseFile(filepath.Join(rootDir, "etc", "os-release"))
	if rel.Empty() {
		rel = ReadOSReleaseFile(filepath.Join(rootDir, "usr", "lib", "os-release"))
	}
	return rel
}

// ReadOSReleaseFile reads and parses a single os-release file.
func ReadOSReleaseFile(path string) OSRelease {
	f, err := os.Open(path)
	if err != nil {
		return OSReleaseFromMap(nil)
	}
	defer f.Close()
	return ParseOSRelease(f)
}

// ParseOSRelease parses key=value content conforming to os-release(5).
func ParseOSRelease(r io.Reader) OSRelease {
	raw := make(map[string]string)
	if r == nil {
		return OSReleaseFromMap(raw)
	}

	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		raw[key] = unquoteOSReleaseValue(strings.TrimSpace(v))
	}
	return OSReleaseFromMap(raw)
}

// OSReleaseFromMap builds a normalized OSRelease from a key/value map.
func OSReleaseFromMap(m map[string]string) OSRelease {
	raw := make(map[string]string, len(m))
	for k, v := range m {
		raw[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}

	rawLike := strings.ToLower(raw["ID_LIKE"])
	if rawLike == "" {
		rawLike = strings.ToLower(raw["LIKE_ID"])
	}

	return OSRelease{
		Raw:             raw,
		ID:              strings.ToLower(raw["ID"]),
		IDLike:          strings.Fields(rawLike),
		Name:            raw["NAME"],
		PrettyName:      raw["PRETTY_NAME"],
		VersionID:       raw["VERSION_ID"],
		VersionCodename: raw["VERSION_CODENAME"],
		HomeURL:         raw["HOME_URL"],
		SupportURL:      raw["SUPPORT_URL"],
		BugReportURL:    raw["BUG_REPORT_URL"],
	}
}

func unquoteOSReleaseValue(v string) string {
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
			return osReleaseUnescaper.Replace(v[1 : len(v)-1])
		}
	}
	return strings.Trim(v, `"'`)
}

// Empty reports true if no valid keys were read.
func (o OSRelease) Empty() bool {
	return len(o.Raw) == 0
}

// Get returns the raw value associated with key.
func (o OSRelease) Get(key string) string {
	return o.Raw[key]
}

// HasID reports true if at least ID or ID_LIKE is populated.
func (o OSRelease) HasID() bool {
	return o.ID != "" || len(o.IDLike) > 0
}

// DisplayName returns PRETTY_NAME if present, otherwise NAME, otherwise fallback.
func (o OSRelease) DisplayName(fallback string) string {
	if o.PrettyName != "" {
		return o.PrettyName
	}
	if o.Name != "" {
		return o.Name
	}
	return fallback
}

// CodenameOrVersion returns VERSION_CODENAME if present, otherwise VERSION_ID.
func (o OSRelease) CodenameOrVersion() string {
	if o.VersionCodename != "" {
		return o.VersionCodename
	}
	return o.VersionID
}

// HasToken checks (case-insensitively) whether ID or any token in ID_LIKE matches any of the requested tokens.
func (o OSRelease) HasToken(tokens ...string) bool {
	if !o.HasID() {
		return false
	}
	for _, want := range tokens {
		tok := strings.ToLower(strings.TrimSpace(want))
		if tok == "" {
			continue
		}
		if o.ID == tok {
			return true
		}
		for _, like := range o.IDLike {
			if like == tok {
				return true
			}
		}
	}
	return false
}

// DistroFamily classifies the distribution into a granular canonical family:
// "debian", "alpine", "manjaro", "arch", "fedora", "opensuse", or "" if unrecognized.
func (o OSRelease) DistroFamily() string {
	candidates := make([]string, 0, 1+len(o.IDLike))
	if o.ID != "" {
		candidates = append(candidates, o.ID)
	}
	candidates = append(candidates, o.IDLike...)

	for _, c := range candidates {
		switch c {
		case "debian", "ubuntu", "devuan", "kali", "linuxmint", "openkylin", "pop", "quirinux", "abellha", "raspbian":
			return "debian"
		case "alpine":
			return "alpine"
		case "manjaro", "biglinux", "bigcommunity":
			return "manjaro"
		case "arch", "archlinux", "garuda", "endeavouros", "cachyos", "archcraft", "rebornos":
			return "arch"
		case "fedora", "rhel", "nobara", "rocky", "almalinux", "centos":
			return "fedora"
		case "opensuse", "suse", "opensuse-slowroll", "opensuse-tumbleweed", "opensuse-leap":
			return "opensuse"
		}
	}
	return ""
}
