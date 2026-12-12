package sys

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// OSRelease contiene i metadati normalizzati letti da /etc/os-release
// (con fallback automatico a /usr/lib/os-release secondo la specifica freedesktop.org).
type OSRelease struct {
	Raw             map[string]string
	ID              string   // ID minuscolo e trimmed (es. "debian", "opensuse-slowroll")
	IDLike          []string // Token minuscoli estratti da ID_LIKE (o fallback LIKE_ID)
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

// ReadOSRelease legge <rootDir>/etc/os-release ripiegando su <rootDir>/usr/lib/os-release
// se il primo è assente o vuoto. Se rootDir è vuoto usa "/".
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

// ReadOSReleaseFile legge e parsa un singolo file in formato os-release.
func ReadOSReleaseFile(path string) OSRelease {
	f, err := os.Open(path)
	if err != nil {
		return OSReleaseFromMap(nil)
	}
	defer f.Close()
	return ParseOSRelease(f)
}

// ParseOSRelease parsa un contenuto key=value conforme a os-release(5).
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

// OSReleaseFromMap costruisce un OSRelease normalizzato a partire da una mappa key/value.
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

// Empty riporta true se non è stata letta alcuna chiave valida.
func (o OSRelease) Empty() bool {
	return len(o.Raw) == 0
}

// Get restituisce il valore grezzo associato a key.
func (o OSRelease) Get(key string) string {
	return o.Raw[key]
}

// HasID riporta true se almeno ID o ID_LIKE sono valorizzati.
func (o OSRelease) HasID() bool {
	return o.ID != "" || len(o.IDLike) > 0
}

// DisplayName restituisce PRETTY_NAME se presente, altrimenti NAME, altrimenti fallback.
func (o OSRelease) DisplayName(fallback string) string {
	if o.PrettyName != "" {
		return o.PrettyName
	}
	if o.Name != "" {
		return o.Name
	}
	return fallback
}

// CodenameOrVersion restituisce VERSION_CODENAME se presente, altrimenti VERSION_ID.
func (o OSRelease) CodenameOrVersion() string {
	if o.VersionCodename != "" {
		return o.VersionCodename
	}
	return o.VersionID
}

// HasToken verifica (case-insensitive) se ID o uno dei token di ID_LIKE coincide con uno dei token richiesti.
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

// DistroFamily classifica la distribuzione nella famiglia canonica granulare:
// "debian", "alpine", "manjaro", "arch", "fedora", "opensuse" oppure "" se non riconosciuta.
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
