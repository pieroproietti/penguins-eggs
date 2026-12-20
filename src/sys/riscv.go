package sys

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// RISC-V application profile identifiers reported by DetectRISCVPlatform.
const (
	RISCVProfileRVA23U64 = "RVA23U64"
	RISCVProfileRVA22U64 = "RVA22U64"
	RISCVProfileRVA20U64 = "RVA20U64"
	RISCVProfileUnknown  = "unknown"
)

var (
	riscvRVA20Required = []string{
		"i", "m", "a", "f", "d", "c",
	}

	riscvRVA22Required = []string{
		"i", "m", "a", "f", "d", "c",
		"zba", "zbb", "zbs",
		"zicbom", "zicboz", "zihintpause",
		"zfhmin",
	}

	// riscvRVA23Required lists the mandatory RVA23U64 user-level ISA extensions
	// reliably exposed by Linux 6.11+/6.12+ in /proc/cpuinfo (and emitted by -march=rva23u64).
	riscvRVA23Required = []string{
		"i", "m", "a", "f", "d", "c", "v",
		"zba", "zbb", "zbs",
		"zicbom", "zicboz", "zihintpause", "zihintntl",
		"zfhmin", "zfa",
		"zcb",
		"zicond",
		"zimop", "zcmop",
		"zawrs",
		"zvfhmin", "zvbb", "zvkt",
	}
)

// RISCVPlatformInfo summarizes the RISC-V CPU ISA profile (RVA23U64/RVA22U64/RVA20U64)
// and Boot & Runtime Services (BRS / UEFI) firmware capabilities detected on rootDir.
type RISCVPlatformInfo struct {
	RawISA       string   `json:"raw_isa,omitempty"`
	MMU          string   `json:"mmu,omitempty"`
	Uarch        string   `json:"uarch,omitempty"`
	ISAProfile   string   `json:"isa_profile"`
	RVA23Ready   bool     `json:"rva23_ready"`
	MissingRVA23 []string `json:"missing_rva23,omitempty"`
	UEFI         bool     `json:"uefi"`
	EFIVars      bool     `json:"efivars"`
	HWDesc       string   `json:"hw_description,omitempty"` // "acpi" or "devicetree"
	BRSReady     bool     `json:"brs_ready"`
}

// DetectRISCVPlatform inspects /proc/cpuinfo and /sys/firmware under rootDir
// to determine the RISC-V ISA profile (RVA23U64/RVA22U64/RVA20U64) and UEFI/BRS readiness.
func DetectRISCVPlatform(rootDir string) RISCVPlatformInfo {
	if strings.TrimSpace(rootDir) == "" {
		rootDir = "/"
	}

	var info RISCVPlatformInfo
	info.ISAProfile = RISCVProfileUnknown

	if raw, err := os.ReadFile(filepath.Join(rootDir, "proc", "cpuinfo")); err == nil {
		info = ParseRISCVCPUInfo(string(raw))
	}

	info.UEFI = isDir(filepath.Join(rootDir, "sys", "firmware", "efi"))
	info.EFIVars = isDir(filepath.Join(rootDir, "sys", "firmware", "efi", "efivars"))
	switch {
	case isDir(filepath.Join(rootDir, "sys", "firmware", "acpi", "tables")):
		info.HWDesc = "acpi"
	case isDir(filepath.Join(rootDir, "sys", "firmware", "devicetree", "base")) ||
		isDir(filepath.Join(rootDir, "proc", "device-tree")):
		info.HWDesc = "devicetree"
	}
	info.BRSReady = info.UEFI

	return info
}

// ParseRISCVCPUInfo parses the contents of a Linux /proc/cpuinfo file on riscv64
// and classifies the common ISA across all online harts against RVA23U64, RVA22U64, and RVA20U64.
func ParseRISCVCPUInfo(raw string) RISCVPlatformInfo {
	info := RISCVPlatformInfo{
		ISAProfile: RISCVProfileUnknown,
	}

	var isaLines []string
	var hartIsaLines []string

	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colon]))
		val := strings.TrimSpace(line[colon+1:])
		if val == "" {
			continue
		}
		switch key {
		case "isa":
			isaLines = append(isaLines, val)
		case "hart isa":
			hartIsaLines = append(hartIsaLines, val)
		case "mmu":
			if info.MMU == "" {
				info.MMU = strings.ToLower(val)
			}
		case "uarch":
			if info.Uarch == "" {
				info.Uarch = val
			}
		}
	}

	lines := isaLines
	if len(lines) == 0 {
		lines = hartIsaLines
	}
	if len(lines) == 0 {
		return info
	}

	info.RawISA = lines[0]

	var commonExts map[string]bool
	for _, isaStr := range lines {
		exts, ok := ParseRISCVISAExtensions(isaStr)
		if !ok {
			return info
		}
		if commonExts == nil {
			commonExts = exts
		} else {
			for k := range commonExts {
				if !exts[k] {
					delete(commonExts, k)
				}
			}
		}
	}

	if len(commonExts) == 0 {
		return info
	}

	missing23 := missingExtensions(commonExts, riscvRVA23Required)
	if len(missing23) == 0 {
		info.ISAProfile = RISCVProfileRVA23U64
		info.RVA23Ready = true
		return info
	}

	info.MissingRVA23 = missing23
	if len(missingExtensions(commonExts, riscvRVA22Required)) == 0 {
		info.ISAProfile = RISCVProfileRVA22U64
	} else if len(missingExtensions(commonExts, riscvRVA20Required)) == 0 {
		info.ISAProfile = RISCVProfileRVA20U64
	}

	return info
}

// ParseRISCVISAExtensions parses a Linux RISC-V ISA string (e.g. "rv64imafdcv_zicbom_...")
// into a normalized extension set, expanding implied supersets (g, b, c, v, zfh, zvfh).
// It returns ok=false when the string does not describe an rv64 ISA.
func ParseRISCVISAExtensions(isa string) (map[string]bool, bool) {
	s := strings.ToLower(strings.TrimSpace(isa))
	if !strings.HasPrefix(s, "rv64") {
		return nil, false
	}

	exts := make(map[string]bool)
	rest := strings.TrimPrefix(s, "rv64")
	parts := strings.Split(rest, "_")

	if len(parts) > 0 && parts[0] != "" {
		parseSingleLetterISAPrefix(parts[0], exts)
	}
	for _, tok := range parts[1:] {
		tok = stripISAVersionSuffix(strings.TrimSpace(tok))
		if tok != "" {
			exts[tok] = true
		}
	}

	// Expand architectural superset implications so differing kernel formats normalize identically.
	if exts["g"] {
		for _, imp := range []string{"i", "m", "a", "f", "d", "zicsr", "zifencei"} {
			exts[imp] = true
		}
	}
	if exts["b"] {
		for _, imp := range []string{"zba", "zbb", "zbs"} {
			exts[imp] = true
		}
	}
	if exts["c"] {
		exts["zca"] = true
		if exts["d"] {
			exts["zcd"] = true
		}
	}
	if exts["v"] {
		for _, imp := range []string{"zve32x", "zve32f", "zve64x", "zve64f", "zve64d", "zvl32b", "zvl64b", "zvl128b"} {
			exts[imp] = true
		}
	}
	if exts["zfh"] {
		exts["zfhmin"] = true
	}
	if exts["zvfh"] {
		exts["zvfhmin"] = true
	}

	if len(exts) == 0 {
		return nil, false
	}
	return exts, true
}

func parseSingleLetterISAPrefix(seg string, exts map[string]bool) {
	// If the first underscore-delimited segment starts with a multi-letter prefix (z, s, x),
	// treat it as a single multi-letter token (e.g. "rv64_i_zicsr" vs malformed "rv64zicsr").
	if strings.HasPrefix(seg, "z") || strings.HasPrefix(seg, "s") || strings.HasPrefix(seg, "x") {
		if tok := stripISAVersionSuffix(seg); tok != "" {
			exts[tok] = true
		}
		return
	}

	for i := 0; i < len(seg); {
		ch := seg[i]
		if ch >= 'a' && ch <= 'z' {
			exts[string(ch)] = true
			i++
			// Skip optional <digits>p<digits> version tag (e.g. "i2p1m2p0").
			j := i
			for j < len(seg) && seg[j] >= '0' && seg[j] <= '9' {
				j++
			}
			if j > i && j < len(seg) && seg[j] == 'p' {
				k := j + 1
				for k < len(seg) && seg[k] >= '0' && seg[k] <= '9' {
					k++
				}
				if k > j+1 {
					i = k
					continue
				}
			}
			continue
		}
		i++
	}
}

// stripISAVersionSuffix removes a trailing "<digits>p<digits>" version tag (e.g. "zicsr2p0" -> "zicsr")
// without altering extension names that naturally end in digits or letters (e.g. "zve64d", "zic64b", "sv39").
func stripISAVersionSuffix(tok string) string {
	n := len(tok)
	i := n
	for i > 0 && tok[i-1] >= '0' && tok[i-1] <= '9' {
		i--
	}
	if i == n || i == 0 || tok[i-1] != 'p' {
		return tok
	}
	pPos := i - 1
	j := pPos
	for j > 0 && tok[j-1] >= '0' && tok[j-1] <= '9' {
		j--
	}
	if j == pPos || j == 0 {
		return tok
	}
	return tok[:j]
}

func missingExtensions(have map[string]bool, required []string) []string {
	var missing []string
	for _, req := range required {
		if !have[req] {
			missing = append(missing, req)
		}
	}
	sort.Strings(missing)
	return missing
}

// ISASummary formats a concise human-readable description of the detected RISC-V ISA profile.
func (r RISCVPlatformInfo) ISASummary() string {
	if r.ISAProfile == "" || r.ISAProfile == RISCVProfileUnknown {
		if r.RawISA != "" {
			return fmt.Sprintf("unknown (isa: %s)", r.RawISA)
		}
		return "unknown (/proc/cpuinfo unavailable)"
	}

	var meta []string
	if r.Uarch != "" {
		meta = append(meta, "uarch: "+r.Uarch)
	}
	if r.MMU != "" {
		meta = append(meta, "mmu: "+r.MMU)
	}

	base := r.ISAProfile
	if len(meta) > 0 {
		base += " (" + strings.Join(meta, ", ") + ")"
	}
	if r.RVA23Ready {
		return base + " [RVA23: ready]"
	}
	if len(r.MissingRVA23) > 0 {
		return fmt.Sprintf("%s [RVA23: no — missing %s]", base, strings.Join(r.MissingRVA23, ", "))
	}
	return base
}

// FirmwareSummary formats a concise human-readable description of UEFI / BRS status on riscv64.
func (r RISCVPlatformInfo) FirmwareSummary() string {
	var details []string
	if r.HWDesc != "" {
		if r.HWDesc == "acpi" {
			details = append(details, "ACPI")
		} else if r.HWDesc == "devicetree" {
			details = append(details, "DeviceTree")
		} else {
			details = append(details, r.HWDesc)
		}
	}

	if r.UEFI {
		if r.EFIVars {
			details = append(details, "efivars")
		} else {
			details = append(details, "no-efivars")
		}
		return fmt.Sprintf("UEFI / BRS [%s]", strings.Join(details, ", "))
	}

	if len(details) > 0 {
		return fmt.Sprintf("Non-UEFI [%s] (BRS/UEFI absent)", strings.Join(details, ", "))
	}
	return "Non-UEFI (BRS/UEFI absent)"
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}
