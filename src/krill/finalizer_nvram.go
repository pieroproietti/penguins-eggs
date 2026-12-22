package krill

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"penguins-eggs/src/sys"
)

var (
	efiMountedDeviceAt  = mountedDeviceAt
	efiResolvePartUUID  = resolveDevicePartUUID
	efiCollectPartUUIDs = collectActiveSystemPartUUIDs
	efiBootMgrQuery     = queryUEFIBootEntries
	efiBootMgrDelete    = deleteUEFIBootEntry
)

func pruneStaleUEFIBootEntries(prof *TargetProfile, out io.Writer) {
	if prof == nil || prof.TargetRoot == "" || prof.DistroID == "" {
		return
	}
	espDev := efiMountedDeviceAt(filepath.Join(prof.TargetRoot, "boot/efi"))
	if espDev == "" {
		return
	}
	newESPPartUUID := strings.ToLower(strings.TrimSpace(efiResolvePartUUID(espDev)))
	if !isCanonicalUUID(newESPPartUUID) {
		return
	}

	activePartUUIDs := efiCollectPartUUIDs()
	if activePartUUIDs == nil {
		activePartUUIDs = make(map[string]bool)
	}
	activePartUUIDs[newESPPartUUID] = true

	nvramOut, err := efiBootMgrQuery(prof.TargetRoot)
	if err != nil || strings.TrimSpace(nvramOut) == "" {
		return
	}

	staleNums := findStaleUEFIBootNums(nvramOut, prof.DistroID, newESPPartUUID, activePartUUIDs)
	for _, bootNum := range staleNums {
		if out != nil {
			fmt.Fprintf(out, "   [UEFI] Removing stale NVRAM Boot%s entry for %q (obsolete PARTUUID != %s)...\n",
				bootNum, prof.DistroID, newESPPartUUID)
		}
		_ = efiBootMgrDelete(prof.TargetRoot, out, bootNum)
	}
}

func mountedDeviceAt(mountPoint string) string {
	return sys.MountedDeviceAt(mountPoint)
}

func resolveDevicePartUUID(device string) string {
	device = strings.TrimSpace(device)
	if device == "" {
		return ""
	}
	if blkidBin, err := lookupSystemBin("blkid"); err == nil {
		if out, bErr := exec.Command(blkidBin, "-s", "PARTUUID", "-o", "value", device).Output(); bErr == nil {
			if v := strings.TrimSpace(string(out)); isCanonicalUUID(v) {
				return strings.ToLower(v)
			}
		}
		if rawOut, bErr := exec.Command(blkidBin, device).Output(); bErr == nil {
			if v := parseBusyboxBlkidTag(string(rawOut), "PARTUUID"); isCanonicalUUID(v) {
				return strings.ToLower(v)
			}
		}
	}
	realDev, err := filepath.EvalSymlinks(device)
	if err != nil {
		realDev = device
	}
	entries, err := os.ReadDir("/dev/disk/by-partuuid")
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !isCanonicalUUID(e.Name()) {
			continue
		}
		if target, lErr := filepath.EvalSymlinks(filepath.Join("/dev/disk/by-partuuid", e.Name())); lErr == nil && target == realDev {
			return strings.ToLower(e.Name())
		}
	}
	return ""
}

func collectActiveSystemPartUUIDs() map[string]bool {
	active := make(map[string]bool)
	if entries, err := os.ReadDir("/dev/disk/by-partuuid"); err == nil {
		for _, e := range entries {
			name := strings.ToLower(strings.TrimSpace(e.Name()))
			if !isCanonicalUUID(name) {
				continue
			}
			if target, lErr := filepath.EvalSymlinks(filepath.Join("/dev/disk/by-partuuid", e.Name())); lErr == nil && pathExists(target) {
				active[name] = true
			}
		}
	}
	if blkidBin, err := lookupSystemBin("blkid"); err == nil {
		if rawOut, bErr := exec.Command(blkidBin).Output(); bErr == nil {
			for _, ln := range strings.Split(string(rawOut), "\n") {
				if v := strings.ToLower(parseBusyboxBlkidTag(ln, "PARTUUID")); isCanonicalUUID(v) {
					active[v] = true
				}
			}
		}
	}
	return active
}

func queryUEFIBootEntries(targetRoot string) (string, error) {
	if bin, err := lookupSystemBin("efibootmgr"); err == nil {
		cmd := exec.Command(bin, "-v")
		cmd.Env = append(os.Environ(), sys.SafeSystemPath)
		out, runErr := cmd.Output()
		if runErr == nil {
			return string(out), nil
		}
	}
	if hasTargetBin(targetRoot, "efibootmgr") {
		var sb strings.Builder
		if err := chrootRun(targetRoot, &sb, "efibootmgr", "-v"); err == nil {
			return sb.String(), nil
		}
	}
	return "", fmt.Errorf("efibootmgr unavailable")
}

func deleteUEFIBootEntry(targetRoot string, out io.Writer, bootNum string) error {
	if bin, err := lookupSystemBin("efibootmgr"); err == nil {
		return hostRun(out, bin, "-q", "-b", bootNum, "-B")
	}
	if hasTargetBin(targetRoot, "efibootmgr") {
		return chrootRun(targetRoot, out, "efibootmgr", "-q", "-b", bootNum, "-B")
	}
	return fmt.Errorf("efibootmgr unavailable")
}

// findStaleUEFIBootNums parses `efibootmgr -v` output and returns the 4-hex-digit boot numbers
// (e.g. "0004") whose label matches bootloaderID and whose GPT partition GUID does NOT match
// newESPPartUUID AND does NOT belong to any other active partition in activePartUUIDs.
// Valid entries for the current ESP or for other disks/OSes in dual-boot setups are never touched.
func findStaleUEFIBootNums(efibootmgrOut, bootloaderID, newESPPartUUID string, activePartUUIDs map[string]bool) []string {
	bootloaderID = strings.TrimSpace(bootloaderID)
	newESPPartUUID = strings.ToLower(strings.TrimSpace(newESPPartUUID))
	if bootloaderID == "" || !isCanonicalUUID(newESPPartUUID) {
		return nil
	}

	var stale []string
	seen := make(map[string]bool)

	for _, ln := range strings.Split(efibootmgrOut, "\n") {
		trimmed := strings.TrimRight(ln, "\r")
		if !strings.HasPrefix(trimmed, "Boot") || len(trimmed) < 9 {
			continue
		}
		bootNum := trimmed[4:8]
		if !isHex4(bootNum) {
			continue
		}
		nextCh := trimmed[8]
		if nextCh != '*' && nextCh != ' ' && nextCh != '\t' {
			continue
		}
		rest := trimmed[8:]
		if strings.HasPrefix(rest, "*") {
			rest = rest[1:]
		}
		rest = strings.TrimLeft(rest, " ")

		var label, detail string
		if tabIdx := strings.IndexByte(rest, '\t'); tabIdx >= 0 {
			label = strings.TrimSpace(rest[:tabIdx])
			detail = strings.TrimSpace(rest[tabIdx+1:])
		} else if hdIdx := indexCaseInsensitive(rest, "HD("); hdIdx > 0 {
			label = strings.TrimSpace(rest[:hdIdx])
			detail = strings.TrimSpace(rest[hdIdx:])
		} else {
			continue
		}

		if !strings.EqualFold(label, bootloaderID) {
			continue
		}

		entryPartUUID := extractEFIDevicePathGPTUUID(detail)
		if !isCanonicalUUID(entryPartUUID) {
			continue
		}
		if strings.EqualFold(entryPartUUID, newESPPartUUID) {
			continue
		}
		if activePartUUIDs[strings.ToLower(entryPartUUID)] {
			continue
		}
		if !seen[bootNum] {
			seen[bootNum] = true
			stale = append(stale, bootNum)
		}
	}
	return stale
}

func extractEFIDevicePathGPTUUID(detail string) string {
	idx := indexCaseInsensitive(detail, "HD(")
	if idx < 0 {
		return ""
	}
	after := detail[idx+3:]
	closeIdx := strings.IndexByte(after, ')')
	if closeIdx < 0 {
		return ""
	}
	fields := strings.Split(after[:closeIdx], ",")
	if len(fields) < 3 {
		return ""
	}
	if !strings.EqualFold(strings.TrimSpace(fields[1]), "GPT") {
		return ""
	}
	cand := strings.ToLower(strings.TrimSpace(fields[2]))
	if !isCanonicalUUID(cand) {
		return ""
	}
	return cand
}

func indexCaseInsensitive(s, sub string) int {
	return strings.Index(strings.ToLower(s), strings.ToLower(sub))
}

func isHex4(s string) bool {
	if len(s) != 4 {
		return false
	}
	for i := 0; i < 4; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func isCanonicalUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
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
