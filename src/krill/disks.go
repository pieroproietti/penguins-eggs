package krill

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"penguins-eggs/src/sys"
)

const espGPTGuid = "c12a7328-f81f-11d2-ba4b-00a0c93ec93b"

// DiskInfo describes a physical disk candidate for installation.
type DiskInfo struct {
	Path      string // e.g. /dev/sda, /dev/vda, /dev/nvme0n1
	Name      string // e.g. sda
	Model     string // Hardware model (if reported by lsblk)
	Size      string // Human-readable size, e.g. "32.0G"
	SizeBytes int64
	IsLive    bool // true if hosting the active live medium
}

func (d DiskInfo) Label() string {
	if d.Model != "" {
		return fmt.Sprintf("%s (%s - %s)", d.Path, d.Size, d.Model)
	}
	return fmt.Sprintf("%s (%s)", d.Path, d.Size)
}

// PartitionInfo describes a partition detected on system disks.
type PartitionInfo struct {
	Disk       string
	Path       string
	Name       string
	Size       string
	SizeBytes  int64
	FsType     string
	Label      string
	PartLabel  string
	PartType   string
	MountPoint string
	ReadOnly   bool
	InUse      bool
	IsEfi      bool
}

func (p PartitionInfo) DisplayString() string {
	var parts []string
	if p.Size != "" {
		parts = append(parts, p.Size)
	}
	if p.FsType != "" {
		parts = append(parts, p.FsType)
	} else {
		parts = append(parts, "raw")
	}
	if p.Label != "" {
		parts = append(parts, fmt.Sprintf("%q", p.Label))
	} else if p.PartLabel != "" {
		parts = append(parts, fmt.Sprintf("%q", p.PartLabel))
	}
	return fmt.Sprintf("%s (%s)", p.Path, strings.Join(parts, " - "))
}

// SystemDefaults collects default values detected from the running live environment.
type SystemDefaults struct {
	ProductName string
	DistroID    string
	Hostname    string
	Language    string
	Region      string
	Zone        string
	KbdModel    string
	KbdLayout   string
	KbdVariant  string
	UserGroups  []string
	AdminGroup  string
	NetIfaces   []string
	NetIface    string
	NetAddress  string
	NetNetmask  string
	NetGateway  string
	NetDNS      string
}

// IsUEFI returns true when the system is booted in UEFI mode.
func IsUEFI() bool {
	st, err := os.Stat("/sys/firmware/efi")
	return err == nil && st.IsDir()
}

// RequiresUEFIArch returns true on non-x86 architectures (such as arm64, riscv64, and loong64)
// where Legacy x86 BIOS does not exist and UEFI boot with an ESP is mandatory.
func RequiresUEFIArch(goarch string) bool {
	norm := sys.NormalizeArch(goarch)
	return norm != "amd64" && norm != "386"
}

// SystemArchLabel returns the human-readable system architecture label for the current host
// (e.g. "amd64", "arm64", "loong64", or "riscv64/RVA23U64" when a RISC-V ISA profile is detected).
func SystemArchLabel() string {
	return SystemArchLabelFor(runtime.GOARCH, "/")
}

// SystemArchLabelFor formats the architecture label for goarch, enriching riscv64 with the
// detected ISA application profile (RVA23U64/RVA22U64/RVA20U64) when available under rootDir.
func SystemArchLabelFor(goarch, rootDir string) string {
	goarch = sys.NormalizeArch(goarch)
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	if goarch == "riscv64" {
		info := sys.DetectRISCVPlatform(rootDir)
		if info.ISAProfile != "" && info.ISAProfile != sys.RISCVProfileUnknown {
			return goarch + "/" + info.ISAProfile
		}
	}
	return goarch
}

// FirmwareLabel returns the human-readable firmware mode for the current host ("UEFI", "Non-UEFI", or "BIOS Legacy").
func FirmwareLabel() string {
	return FirmwareLabelForArch(runtime.GOARCH, IsUEFI())
}

// FirmwareLabelForArch returns "UEFI" when isUEFI is true, "Non-UEFI" on non-x86 architectures
// lacking /sys/firmware/efi, and "BIOS Legacy" on x86 Legacy BIOS hosts.
func FirmwareLabelForArch(goarch string, isUEFI bool) string {
	if isUEFI {
		return "UEFI"
	}
	if RequiresUEFIArch(goarch) {
		return "Non-UEFI"
	}
	return "BIOS Legacy"
}

// ValidateFirmwareForArch checks that UEFI firmware (/sys/firmware/efi) is active on
// architectures that cannot boot via x86 BIOS (e.g. riscv64 BRS, arm64, loong64).
func ValidateFirmwareForArch(goarch string, isUEFI bool) error {
	norm := sys.NormalizeArch(goarch)
	if isUEFI || !RequiresUEFIArch(norm) {
		return nil
	}
	if norm == "riscv64" {
		return fmt.Errorf("UEFI/BRS firmware (/sys/firmware/efi) is required to install and boot on riscv64")
	}
	return fmt.Errorf("UEFI firmware (/sys/firmware/efi) is required to install and boot on %s", norm)
}

// DefaultTableType returns "gpt" on UEFI (and non-x86 architectures such as arm64/riscv64/loong64)
// and "msdos" on x86 Legacy BIOS.
func DefaultTableType() string {
	if IsUEFI() || RequiresUEFIArch(runtime.GOARCH) {
		return "gpt"
	}
	return "msdos"
}

// AvailableFilesystems returns the filesystems that can be formatted on the current system.
// On Legacy BIOS (msdos) it enables ext4, btrfs, and xfs (supported by GRUB i386-pc), excluding f2fs.
func AvailableFilesystems() []string {
	candidates := []string{"ext4", "btrfs", "xfs"}
	if IsUEFI() {
		candidates = append(candidates, "f2fs")
	}
	var avail []string
	for _, fs := range candidates {
		if _, err := lookupSystemBin("mkfs." + fs); err == nil {
			avail = append(avail, fs)
		}
	}
	if len(avail) == 0 {
		avail = []string{"ext4"}
	}
	return avail
}

type lsblkJSON struct {
	BlockDevices []lsblkDevice `json:"blockdevices"`
}

type lsblkDevice struct {
	Path        string          `json:"path"`
	Name        string          `json:"name"`
	Model       *string         `json:"model"`
	Size        json.RawMessage `json:"size"`
	Type        string          `json:"type"`
	FsType      *string         `json:"fstype"`
	Label       *string         `json:"label"`
	PartLabel   *string         `json:"partlabel"`
	PartType    *string         `json:"parttype"`
	ReadOnly    bool            `json:"ro"`
	MountPoints []string        `json:"mountpoints"`
	Children    []lsblkDevice   `json:"children"`
}

// DetectStorage queries lsblk in JSON (with a native Go fallback on /sys/block + /proc/mounts
// when lsblk is missing or is the minimal BusyBox applet lacking -J/-o) and returns installable
// physical disks (excluding loop, zram, cdrom, disks < 1 GB, and disks hosting the live medium)
// along with the full partition inventory.
func DetectStorage() ([]DiskInfo, []PartitionInfo, error) {
	var lsblkErr error
	if lsblkBin, err := lookupSystemBin("lsblk"); err == nil {
		out, runErr := exec.Command(lsblkBin, "-J", "-b", "-o", "PATH,NAME,MODEL,SIZE,TYPE,FSTYPE,LABEL,PARTLABEL,PARTTYPE,MOUNTPOINTS,RO").Output()
		if runErr == nil {
			disks, parts, parseErr := ParseLsblkStorage(out)
			if parseErr == nil {
				return disks, parts, nil
			}
			lsblkErr = parseErr
		} else {
			lsblkErr = fmt.Errorf("lsblk execution failed: %w", runErr)
		}
	} else {
		lsblkErr = fmt.Errorf("lsblk unavailable: %w", err)
	}

	disks, parts, sysErr := DetectStorageFromSysfs("/sys/block", "/proc/mounts")
	if sysErr == nil {
		return disks, parts, nil
	}
	return nil, nil, fmt.Errorf("%v; sysfs fallback: %w", lsblkErr, sysErr)
}

// ParseLsblkStorage parses lsblk JSON output (also exported for unit testing).
func ParseLsblkStorage(rawJSON []byte) ([]DiskInfo, []PartitionInfo, error) {
	var tree lsblkJSON
	if err := json.Unmarshal(rawJSON, &tree); err != nil {
		return nil, nil, fmt.Errorf("parsing lsblk JSON: %w", err)
	}
	disks, parts := buildStorageFromDevices(tree.BlockDevices)
	return disks, parts, nil
}

func buildStorageFromDevices(devices []lsblkDevice) ([]DiskInfo, []PartitionInfo) {
	var disks []DiskInfo
	var parts []PartitionInfo

	for _, dev := range devices {
		if dev.Type != "disk" {
			continue
		}
		if isIgnoredDiskName(dev.Name) {
			continue
		}
		sizeBytes, humanSize := parseLsblkBytes(dev.Size)
		if sizeBytes > 0 && sizeBytes < 1_000_000_000 {
			continue
		}

		diskPath := dev.Path
		if diskPath == "" && dev.Name != "" {
			diskPath = "/dev/" + dev.Name
		}
		isLive := deviceTreeHasLiveMount(dev) || deviceTreeHasActiveMount(dev)

		model := ""
		if dev.Model != nil {
			model = strings.TrimSpace(*dev.Model)
		}

		// Candidate disks for "Erase Disk": exclude read-only disks or disks hosting the live medium
		if !dev.ReadOnly && !deviceTreeHasLiveMount(dev) {
			disks = append(disks, DiskInfo{
				Path:      diskPath,
				Name:      dev.Name,
				Model:     model,
				Size:      humanSize,
				SizeBytes: sizeBytes,
				IsLive:    isLive,
			})
		}

		parts = append(parts, collectChildPartitions(dev.Children, diskPath, dev.ReadOnly, deviceTreeHasLiveMount(dev))...)
	}

	return disks, parts
}

// DetectStorageFromSysfs scans /sys/block and /proc/mounts in pure Go (enriching partitions
// with blkid when available on the live system), keeping Krill functional on Alpine /
// BusyBox when util-linux lsblk is not installed.
func DetectStorageFromSysfs(sysBlockDir, procMountsPath string) ([]DiskInfo, []PartitionInfo, error) {
	entries, err := os.ReadDir(sysBlockDir)
	if err != nil {
		return nil, nil, fmt.Errorf("reading %s: %w", sysBlockDir, err)
	}

	mountsByDev, fsByDev := readProcMountsMap(procMountsPath)
	useRealBlkid := filepath.Clean(sysBlockDir) == "/sys/block"

	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)

	var devices []lsblkDevice
	for _, name := range names {
		if isIgnoredDiskName(name) || strings.HasPrefix(name, "dm-") || strings.HasPrefix(name, "md") {
			continue
		}
		diskSysDir := filepath.Join(sysBlockDir, name)
		st, stErr := os.Stat(diskSysDir)
		if stErr != nil || !st.IsDir() {
			continue
		}
		// Exclude virtual device-mapper / mdraid volumes even if renamed
		if pathExists(filepath.Join(diskSysDir, "dm")) || pathExists(filepath.Join(diskSysDir, "md")) {
			continue
		}

		sizeBytes := readSysfsBlockBytes(filepath.Join(diskSysDir, "size"))
		if sizeBytes <= 0 {
			continue
		}
		ro := readSysfsBool(filepath.Join(diskSysDir, "ro"))
		diskPath := "/dev/" + name

		var modelPtr *string
		if m := strings.TrimSpace(readSysfsFirstLine(filepath.Join(diskSysDir, "device", "model"))); m != "" {
			modelPtr = &m
		}

		dev := lsblkDevice{
			Path:        diskPath,
			Name:        name,
			Model:       modelPtr,
			Size:        json.RawMessage(strconv.FormatInt(sizeBytes, 10)),
			Type:        "disk",
			ReadOnly:    ro,
			MountPoints: mountsByDev[diskPath],
		}

		subEntries, _ := os.ReadDir(diskSysDir)
		var partNames []string
		for _, sub := range subEntries {
			subName := sub.Name()
			if !strings.HasPrefix(subName, name) {
				continue
			}
			partSysDir := filepath.Join(diskSysDir, subName)
			if pathExists(filepath.Join(partSysDir, "partition")) {
				partNames = append(partNames, subName)
			}
		}
		sort.Strings(partNames)

		for _, pName := range partNames {
			partSysDir := filepath.Join(diskSysDir, pName)
			pBytes := readSysfsBlockBytes(filepath.Join(partSysDir, "size"))
			if pBytes <= 0 {
				continue
			}
			pRO := ro || readSysfsBool(filepath.Join(partSysDir, "ro"))
			pPath := "/dev/" + pName

			fsType := fsByDev[pPath]
			var label, partLabel, partType string
			if useRealBlkid && pathExists(pPath) {
				bFs, bLabel, bPartLabel, bPartType := probeSysfsBlkid(pPath)
				if bFs != "" {
					fsType = bFs
				}
				label = bLabel
				partLabel = bPartLabel
				partType = bPartType
			}

			child := lsblkDevice{
				Path:        pPath,
				Name:        pName,
				Size:        json.RawMessage(strconv.FormatInt(pBytes, 10)),
				Type:        "part",
				ReadOnly:    pRO,
				MountPoints: mountsByDev[pPath],
			}
			if fsType != "" {
				v := fsType
				child.FsType = &v
			}
			if label != "" {
				v := label
				child.Label = &v
			}
			if partLabel != "" {
				v := partLabel
				child.PartLabel = &v
			}
			if partType != "" {
				v := partType
				child.PartType = &v
			}
			dev.Children = append(dev.Children, child)
		}

		devices = append(devices, dev)
	}

	disks, parts := buildStorageFromDevices(devices)
	return disks, parts, nil
}

func readSysfsFirstLine(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	s := string(raw)
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

func readSysfsBlockBytes(sizeFile string) int64 {
	s := readSysfsFirstLine(sizeFile)
	if s == "" {
		return 0
	}
	sectors, err := strconv.ParseInt(s, 10, 64)
	if err != nil || sectors <= 0 {
		return 0
	}
	return sectors * 512
}

func readSysfsBool(path string) bool {
	return readSysfsFirstLine(path) == "1"
}

func readProcMountsMap(procMountsPath string) (map[string][]string, map[string]string) {
	mounts := make(map[string][]string)
	fstypes := make(map[string]string)
	if procMountsPath == "" {
		return mounts, fstypes
	}
	entries, err := sys.ReadProcMounts(procMountsPath)
	if err != nil {
		return mounts, fstypes
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Source, "/dev/") {
			continue
		}
		dev := e.Source
		if resolved, rErr := filepath.EvalSymlinks(dev); rErr == nil && strings.HasPrefix(resolved, "/dev/") {
			dev = resolved
		}
		mounts[dev] = append(mounts[dev], e.MountPoint)
		if fstypes[dev] == "" && e.FsType != "auto" {
			fstypes[dev] = e.FsType
		}
	}
	return mounts, fstypes
}

func probeSysfsBlkid(devPath string) (fsType, label, partLabel, partType string) {
	blkidBin, err := lookupSystemBin("blkid")
	if err != nil {
		return "", "", "", ""
	}
	if out, runErr := exec.Command(blkidBin, "-o", "export", devPath).Output(); runErr == nil {
		for _, ln := range strings.Split(string(out), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(ln), "=")
			if !ok {
				continue
			}
			switch k {
			case "TYPE":
				fsType = v
			case "LABEL":
				label = v
			case "PARTLABEL":
				partLabel = v
			case "PART_ENTRY_TYPE":
				partType = v
			}
		}
		return fsType, label, partLabel, partType
	}
	if out, runErr := exec.Command(blkidBin, devPath).Output(); runErr == nil {
		s := string(out)
		return parseBusyboxBlkidTag(s, "TYPE"), parseBusyboxBlkidTag(s, "LABEL"), "", ""
	}
	return "", "", "", ""
}

func isIgnoredDiskName(name string) bool {
	for _, prefix := range []string{"loop", "zram", "ram", "sr", "fd", "mtdblock"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func parseLsblkBytes(raw json.RawMessage) (int64, string) {
	if len(raw) == 0 {
		return 0, "?"
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil && n > 0 {
		return n, fmt.Sprintf("%.1fG", float64(n)/(1024*1024*1024))
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil && s != "" {
		if parsed, pErr := strconv.ParseInt(strings.TrimSpace(s), 10, 64); pErr == nil && parsed > 0 {
			return parsed, fmt.Sprintf("%.1fG", float64(parsed)/(1024*1024*1024))
		}
		return 0, s
	}
	return 0, "?"
}

// IsLiveMountPoint identifies live ISO/USB medium mount points.
func IsLiveMountPoint(mp string) bool {
	if mp == "/" {
		return true
	}
	for _, prefix := range []string{"/run/live", "/lib/live/mount", "/run/archiso", "/run/miso", "/run/initramfs/live", "/cdrom", "/rofs"} {
		if mp == prefix || strings.HasPrefix(mp, prefix+"/") {
			return true
		}
	}
	return false
}

func deviceTreeHasLiveMount(d lsblkDevice) bool {
	for _, mp := range d.MountPoints {
		if mp != "" && IsLiveMountPoint(mp) {
			return true
		}
	}
	for _, c := range d.Children {
		if deviceTreeHasLiveMount(c) {
			return true
		}
	}
	return false
}

func deviceTreeHasActiveMount(d lsblkDevice) bool {
	for _, mp := range d.MountPoints {
		if mp != "" {
			return true
		}
	}
	for _, c := range d.Children {
		if deviceTreeHasActiveMount(c) {
			return true
		}
	}
	return false
}

func collectChildPartitions(items []lsblkDevice, parentDisk string, parentRO bool, onLiveDisk bool) []PartitionInfo {
	var out []PartitionInfo
	for _, item := range items {
		ro := parentRO || item.ReadOnly
		if item.Type == "part" {
			sizeBytes, humanSize := parseLsblkBytes(item.Size)
			fs := derefStr(item.FsType)
			label := derefStr(item.Label)
			partLabel := derefStr(item.PartLabel)
			partType := derefStr(item.PartType)
			mp := firstNonEmpty(item.MountPoints)
			pPath := item.Path
			if pPath == "" && item.Name != "" {
				pPath = "/dev/" + item.Name
			}

			out = append(out, PartitionInfo{
				Disk:       parentDisk,
				Path:       pPath,
				Name:       item.Name,
				Size:       humanSize,
				SizeBytes:  sizeBytes,
				FsType:     fs,
				Label:      label,
				PartLabel:  partLabel,
				PartType:   partType,
				MountPoint: mp,
				ReadOnly:   ro,
				InUse:      onLiveDisk || mp != "" || len(item.Children) > 0,
				IsEfi:      isEFIPartition(fs, label, partLabel, partType, item.MountPoints),
			})
		}
		if len(item.Children) > 0 {
			out = append(out, collectChildPartitions(item.Children, parentDisk, ro, onLiveDisk)...)
		}
	}
	return out
}

func isEFIPartition(fsType, label, partLabel, partType string, mounts []string) bool {
	if strings.EqualFold(partType, espGPTGuid) || strings.EqualFold(partType, "0xef") || strings.EqualFold(partType, "ef") {
		return true
	}
	for _, mp := range mounts {
		if mp == "/boot/efi" || mp == "/efi" {
			return true
		}
	}
	fsLower := strings.ToLower(fsType)
	lLower := strings.ToLower(label)
	plLower := strings.ToLower(partLabel)
	if (fsLower == "vfat" || fsLower == "fat32" || fsLower == "fat16" || fsLower == "fat") &&
		(strings.Contains(lLower, "efi") || strings.Contains(lLower, "esp") ||
			strings.Contains(plLower, "efi") || strings.Contains(plLower, "esp")) {
		return true
	}
	return false
}

// IsWindowsPartition protects NTFS, BitLocker, MSR, and Windows Recovery partitions from accidental overwrite.
func IsWindowsPartition(fs, partType, label, partLabel string) bool {
	fsLower := strings.ToLower(fs)
	if fsLower == "ntfs" || fsLower == "bitlocker" {
		return true
	}
	if strings.EqualFold(partType, "ebd0a0a2-b9e5-4433-87c0-68b6b72699c7") && (fsLower == "ntfs" || fsLower == "") {
		return true
	}
	if strings.EqualFold(partType, "e3c9e310-0b45-43e6-a825-4d0fe732e14a") || // MSR
		strings.EqualFold(partType, "de94bba4-06d1-4d40-a16a-bfd50179d6ac") { // Windows Recovery
		return true
	}
	lLower := strings.ToLower(label)
	plLower := strings.ToLower(partLabel)
	for _, kw := range []string{"recovery", "msr", "microsoft reserved"} {
		if strings.Contains(lLower, kw) || strings.Contains(plLower, kw) {
			return true
		}
	}
	return false
}

// CandidateRootPartitions filters partitions eligible for "Replace Partition" mode (>= 4 GiB, non-EFI/Windows/swap/busy).
func CandidateRootPartitions(all []PartitionInfo) []PartitionInfo {
	var out []PartitionInfo
	for _, p := range all {
		if p.IsEfi || p.ReadOnly || p.InUse || p.MountPoint != "" || strings.EqualFold(p.FsType, "swap") {
			continue
		}
		if IsWindowsPartition(p.FsType, p.PartType, p.Label, p.PartLabel) {
			continue
		}
		if p.SizeBytes > 0 && p.SizeBytes < 4*1024*1024*1024 {
			continue
		}
		out = append(out, p)
	}
	return out
}

// CandidateEFIPartitions extracts usable ESP partitions on pre-partitioned UEFI systems.
func CandidateEFIPartitions(all []PartitionInfo) []PartitionInfo {
	var out []PartitionInfo
	for _, p := range all {
		if p.IsEfi && !p.ReadOnly {
			out = append(out, p)
		}
	}
	return out
}

// CandidateHomePartitions filters existing Linux partitions usable as a preserved unformatted /home.
func CandidateHomePartitions(all []PartitionInfo, rootPartPath, espPartPath string) []PartitionInfo {
	var out []PartitionInfo
	for _, p := range all {
		if p.Path == rootPartPath || p.Path == espPartPath || p.IsEfi || p.ReadOnly || p.InUse || p.MountPoint != "" {
			continue
		}
		if IsWindowsPartition(p.FsType, p.PartType, p.Label, p.PartLabel) {
			continue
		}
		switch strings.ToLower(p.FsType) {
		case "ext4", "ext3", "ext2", "btrfs", "xfs", "f2fs":
			out = append(out, p)
		}
	}
	return out
}

// DetectLiveSystemDefaults returns system defaults for an installation from a live ISO,
// preferring the authentic hostname captured in LiveMetadata (or inside filesystem.squashfs)
// over any transient hostname injected at boot by live initramfs hooks (such as Ubuntu casper's "ubuntu").
func DetectLiveSystemDefaults(meta LiveMetadata) SystemDefaults {
	d := DetectSystemDefaults(meta.LiveUser)
	if h := cleanDetectedHostname(meta.Hostname); h != "" {
		d.Hostname = h
	}
	return d
}

// DetectSystemDefaults detects distro name, locale, timezone, keyboard, groups, and network from the live system.
func DetectSystemDefaults(liveUser string) SystemDefaults {
	d := SystemDefaults{
		ProductName: "Linux",
		DistroID:    "linux",
		Hostname:    "linux",
		Language:    "en_US.UTF-8",
		Region:      "Europe",
		Zone:        "Rome",
		KbdModel:    "pc105",
		KbdLayout:   "us",
		AdminGroup:  "wheel",
	}

	// 1. /etc/os-release (with /usr/lib/os-release fallback)
	osRel := sys.ReadOSRelease("/")
	if v := osRel.DisplayName(""); v != "" {
		d.ProductName = v
	}
	if osRel.ID != "" {
		d.DistroID = sanitizeBootloaderID(osRel.ID)
	}

	// 2. Hostname: default to the running system's hostname (never fall back to distro ID)
	kernelHost, _ := os.Hostname()
	hostnameRaw, _ := os.ReadFile("/etc/hostname")
	d.Hostname = detectDefaultHostname(kernelHost, hostnameRaw)

	// 3. Language
	if lang := strings.TrimSpace(os.Getenv("LANG")); lang != "" && lang != "C" && lang != "POSIX" {
		d.Language = lang
	}

	// 4. Timezone
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if idx := strings.Index(target, "zoneinfo/"); idx >= 0 {
			tz := target[idx+len("zoneinfo/"):]
			if reg, zn := parseTimezoneSpec(tz); reg != "" && zn != "" {
				d.Region, d.Zone = reg, zn
			}
		}
	} else if raw, err := os.ReadFile("/etc/timezone"); err == nil {
		if reg, zn := parseTimezoneSpec(strings.TrimSpace(string(raw))); reg != "" && zn != "" {
			d.Region, d.Zone = reg, zn
		}
	}

	// 5. Keyboard
	if raw, err := os.ReadFile("/etc/default/keyboard"); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(ln), "=")
			if !ok {
				continue
			}
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			if v == "" {
				continue
			}
			switch k {
			case "XKBMODEL":
				d.KbdModel = v
			case "XKBLAYOUT":
				if comma := strings.IndexByte(v, ','); comma > 0 {
					v = v[:comma]
				}
				d.KbdLayout = v
			case "XKBVARIANT":
				if comma := strings.IndexByte(v, ','); comma > 0 {
					v = v[:comma]
				}
				d.KbdVariant = v
			}
		}
	} else if raw, err := os.ReadFile("/etc/vconsole.conf"); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(ln), "=")
			if ok && k == "KEYMAP" {
				v = strings.Trim(strings.TrimSpace(v), `"'`)
				if v != "" {
					d.KbdLayout = v
				}
			}
		}
	} else if raw, err := os.ReadFile("/etc/conf.d/loadkmap"); err == nil {
		if layout, variant := parseAlpineLoadkmapConfig(string(raw)); layout != "" {
			d.KbdLayout = layout
			if variant != "" {
				d.KbdVariant = variant
			}
		}
	}

	// 6. User groups and admin group (sudo vs wheel)
	d.UserGroups, d.AdminGroup = detectUserGroups(liveUser)

	// 7. Current network
	d.NetIface, d.NetAddress, d.NetNetmask, d.NetGateway, d.NetDNS = detectLiveNetwork()
	d.NetIfaces = DetectNetworkInterfaces(d.NetIface)

	return d
}

func parseTimezoneSpec(tz string) (region, zone string) {
	trimmed := strings.Trim(strings.TrimSpace(tz), "/")
	if trimmed == "" {
		return "", ""
	}
	switch strings.ToUpper(trimmed) {
	case "UTC", "ETC/UTC", "UCT", "ETC/UCT", "UNIVERSAL", "GMT", "ETC/GMT":
		return "UTC", "UTC"
	}
	if parts := strings.SplitN(trimmed, "/", 2); len(parts) == 2 && parts[0] != "" && parts[1] != "" {
		return parts[0], parts[1]
	}
	return "", ""
}

// DetectNetworkInterfaces lists non-loopback network interfaces present on the system,
// placing the preferred default interface first (when detected).
func DetectNetworkInterfaces(preferred string) []string {
	var list []string
	seen := make(map[string]bool)
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || name == "lo" || seen[name] {
			return
		}
		seen[name] = true
		list = append(list, name)
	}
	add(preferred)
	if ifaces, err := net.Interfaces(); err == nil {
		for _, ifc := range ifaces {
			if ifc.Flags&net.FlagLoopback != 0 {
				continue
			}
			// Ignore ephemeral virtual bridges/veths unless explicitly preferred
			if strings.HasPrefix(ifc.Name, "veth") || strings.HasPrefix(ifc.Name, "virbr") || strings.HasPrefix(ifc.Name, "docker") {
				continue
			}
			add(ifc.Name)
		}
	}
	return list
}

func detectUserGroups(liveUser string) ([]string, string) {
	adminGroup := "wheel"
	var groups []string

	if liveUser != "" {
		if out, err := exec.Command("id", "-Gn", liveUser).Output(); err == nil {
			for _, g := range strings.Fields(string(out)) {
				if g != liveUser {
					groups = append(groups, g)
				}
				if g == "sudo" {
					adminGroup = "sudo"
				}
			}
		}
	}

	if len(groups) == 0 {
		wishlist := []string{"users", "wheel", "sudo", "adm", "dialout", "cdrom", "audio", "video", "plugdev", "netdev", "storage", "network", "lp", "lpadmin", "scanner"}
		if raw, err := os.ReadFile("/etc/group"); err == nil {
			content := string(raw)
			for _, g := range wishlist {
				if strings.HasPrefix(content, g+":") || strings.Contains(content, "\n"+g+":") {
					groups = append(groups, g)
					if g == "sudo" {
						adminGroup = "sudo"
					}
				}
			}
		}
	}
	return groups, adminGroup
}

func detectLiveNetwork() (iface, addr, mask, gw, dns string) {
	if ipBin, err := lookupSystemBin("ip"); err == nil {
		if out, err := exec.Command(ipBin, "route", "show", "default").Output(); err == nil {
			fields := strings.Fields(string(out))
			for i, f := range fields {
				if f == "via" && i+1 < len(fields) {
					gw = fields[i+1]
				}
				if f == "dev" && i+1 < len(fields) {
					iface = fields[i+1]
				}
			}
		}
		if iface == "" {
			if ifaces, err := net.Interfaces(); err == nil {
				for _, ifc := range ifaces {
					if ifc.Flags&net.FlagLoopback == 0 && ifc.Flags&net.FlagUp != 0 {
						iface = ifc.Name
						break
					}
				}
			}
		}
		if iface != "" {
			if out, err := exec.Command(ipBin, "-4", "-o", "addr", "show", "dev", iface).Output(); err == nil {
				fields := strings.Fields(string(out))
				for i, f := range fields {
					if f == "inet" && i+1 < len(fields) {
						if ip, ipnet, pErr := net.ParseCIDR(fields[i+1]); pErr == nil && ip.To4() != nil {
							addr = ip.String()
							mask = net.IP(ipnet.Mask).String()
						}
					}
				}
			}
		}
	}

	if f, err := os.Open("/etc/resolv.conf"); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) >= 2 && fields[0] == "nameserver" {
				dns = fields[1]
				break
			}
		}
	}
	return
}

func sanitizeBootloaderID(id string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(id)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "linux"
	}
	return b.String()
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func firstNonEmpty(list []string) string {
	for _, s := range list {
		if s != "" {
			return s
		}
	}
	return ""
}

func parseAlpineLoadkmapConfig(content string) (layout, variant string) {
	for _, ln := range strings.Split(content, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		k, v, ok := strings.Cut(t, "=")
		if !ok || strings.TrimSpace(k) != "KEYMAP" {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if v == "" {
			continue
		}
		base := filepath.Base(v)
		base = strings.TrimSuffix(base, ".gz")
		base = strings.TrimSuffix(base, ".bmap")
		base = strings.TrimSuffix(base, ".map")
		if base == "" {
			continue
		}
		if dash := strings.IndexByte(base, '-'); dash > 0 {
			return base[:dash], base[dash+1:]
		}
		return base, ""
	}
	return "", ""
}

// detectDefaultHostname preserves the live system's current hostname (matching `hostname` / os.Hostname(),
// with /etc/hostname as fallback) instead of replacing values like "live" or "linux" with the distro name.
func detectDefaultHostname(kernelHost string, hostnameFileRaw []byte) string {
	if h := cleanDetectedHostname(kernelHost); h != "" {
		return h
	}
	if h := parseHostnameContent(hostnameFileRaw); h != "" {
		return h
	}
	return "linux"
}

func parseHostnameContent(hostnameFileRaw []byte) string {
	for _, ln := range strings.Split(string(hostnameFileRaw), "\n") {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if h := cleanDetectedHostname(trimmed); h != "" {
			return h
		}
	}
	return ""
}

func cleanDetectedHostname(raw string) string {
	h := strings.TrimSpace(raw)
	if h == "" || h == "(none)" {
		return ""
	}
	return h
}
