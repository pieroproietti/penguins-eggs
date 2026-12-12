package krill

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const espGPTGuid = "c12a7328-f81f-11d2-ba4b-00a0c93ec93b"

// DiskInfo descrive un disco fisico candidato all'installazione.
type DiskInfo struct {
	Path      string // es. /dev/sda, /dev/vda, /dev/nvme0n1
	Name      string // es. sda
	Model     string // Modello hardware (se riportato da lsblk)
	Size      string // Dimensione leggibile, es. "32.0G"
	SizeBytes int64
	IsLive    bool // true se ospita il supporto live corrente
}

func (d DiskInfo) Label() string {
	if d.Model != "" {
		return fmt.Sprintf("%s (%s - %s)", d.Path, d.Size, d.Model)
	}
	return fmt.Sprintf("%s (%s)", d.Path, d.Size)
}

// PartitionInfo descrive una partizione rilevata sui dischi del sistema.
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

// SystemDefaults raccoglie i valori predefiniti rilevati dall'ambiente live corrente.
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

// IsUEFI restituisce true quando il sistema è avviato in modalità UEFI.
func IsUEFI() bool {
	st, err := os.Stat("/sys/firmware/efi")
	return err == nil && st.IsDir()
}

// DefaultTableType restituisce "gpt" su UEFI e "msdos" su BIOS Legacy.
func DefaultTableType() string {
	if IsUEFI() {
		return "gpt"
	}
	return "msdos"
}

// AvailableFilesystems restituisce i filesystem formattabili sul sistema corrente.
// Su BIOS Legacy (msdos) abilita ext4, btrfs e xfs (supportati da GRUB i386-pc), escludendo f2fs.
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

// DetectStorage interroga lsblk in JSON e restituisce i dischi fisici installabili
// (escludendo loop, zram, cdrom, dischi < 1 GB e dischi con il supporto live montato)
// insieme all'inventario completo delle partizioni.
func DetectStorage() ([]DiskInfo, []PartitionInfo, error) {
	lsblkBin, err := lookupSystemBin("lsblk")
	if err != nil {
		return nil, nil, fmt.Errorf("lsblk non disponibile: %w", err)
	}
	out, err := exec.Command(lsblkBin, "-J", "-b", "-o", "PATH,NAME,MODEL,SIZE,TYPE,FSTYPE,LABEL,PARTLABEL,PARTTYPE,MOUNTPOINTS,RO").Output()
	if err != nil {
		return nil, nil, fmt.Errorf("esecuzione lsblk fallita: %w", err)
	}
	return ParseLsblkStorage(out)
}

// ParseLsblkStorage analizza l'output JSON di lsblk (esposto anche per i test unitari).
func ParseLsblkStorage(rawJSON []byte) ([]DiskInfo, []PartitionInfo, error) {
	var tree lsblkJSON
	if err := json.Unmarshal(rawJSON, &tree); err != nil {
		return nil, nil, fmt.Errorf("parsing JSON lsblk: %w", err)
	}

	var disks []DiskInfo
	var parts []PartitionInfo

	for _, dev := range tree.BlockDevices {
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

		// Dischi candidati a "Erase Disk": escludiamo dischi read-only o che ospitano il media live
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

	return disks, parts, nil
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

// IsLiveMountPoint riconosce i punti di mount del media ISO/USB live.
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

// IsWindowsPartition protegge NTFS, BitLocker, MSR e Windows Recovery dalla sovrascrittura accidentale.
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

// CandidateRootPartitions filtra le partizioni idonee alla modalità "Replace Partition" (>= 4 GiB, non EFI/Windows/swap/occupate).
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

// CandidateEFIPartitions estrae le partizioni ESP utilizzabili su sistemi UEFI pre-partizionati.
func CandidateEFIPartitions(all []PartitionInfo) []PartitionInfo {
	var out []PartitionInfo
	for _, p := range all {
		if p.IsEfi && !p.ReadOnly {
			out = append(out, p)
		}
	}
	return out
}

// CandidateHomePartitions filtra eventuali partizioni Linux esistenti utilizzabili come /home preservata senza formattazione.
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

// DetectSystemDefaults rileva nome distribuzione, lingua, fuso orario, tastiera, gruppi e rete dal sistema live.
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

	// 1. /etc/os-release
	osInfo := readOSRelease("/")
	if v := osInfo["PRETTY_NAME"]; v != "" {
		d.ProductName = v
	} else if v := osInfo["NAME"]; v != "" {
		d.ProductName = v
	}
	if v := osInfo["ID"]; v != "" {
		d.DistroID = sanitizeBootloaderID(v)
	}

	// 2. Hostname
	if raw, err := os.ReadFile("/etc/hostname"); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			h := strings.TrimSpace(ln)
			if h != "" && !strings.HasPrefix(h, "#") && h != "localhost" && h != "live" && h != "live-system" {
				d.Hostname = h
				break
			}
		}
	}
	if d.Hostname == "linux" && d.DistroID != "" {
		d.Hostname = d.DistroID
	}

	// 3. Lingua
	if lang := strings.TrimSpace(os.Getenv("LANG")); lang != "" && lang != "C" && lang != "POSIX" {
		d.Language = lang
	}

	// 4. Timezone
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if idx := strings.Index(target, "zoneinfo/"); idx >= 0 {
			tz := target[idx+len("zoneinfo/"):]
			if parts := strings.SplitN(tz, "/", 2); len(parts) == 2 {
				d.Region, d.Zone = parts[0], parts[1]
			}
		}
	} else if raw, err := os.ReadFile("/etc/timezone"); err == nil {
		if parts := strings.SplitN(strings.TrimSpace(string(raw)), "/", 2); len(parts) == 2 {
			d.Region, d.Zone = parts[0], parts[1]
		}
	}

	// 5. Tastiera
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
	}

	// 6. Gruppi utente e gruppo amministratore (sudo vs wheel)
	d.UserGroups, d.AdminGroup = detectUserGroups(liveUser)

	// 7. Rete attuale
	d.NetIface, d.NetAddress, d.NetNetmask, d.NetGateway, d.NetDNS = detectLiveNetwork()
	d.NetIfaces = DetectNetworkInterfaces(d.NetIface)

	return d
}

// DetectNetworkInterfaces elenca le interfacce di rete non-loopback presenti sul sistema,
// posizionando per prima l'interfaccia predefinita (se rilevata).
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
			// Ignora bridge/veth effimeri virtuali se non sono l'interfaccia preferita
			if strings.HasPrefix(ifc.Name, "veth") || strings.HasPrefix(ifc.Name, "virbr") || strings.HasPrefix(ifc.Name, "docker") {
				continue
			}
			add(ifc.Name)
		}
	}
	if len(list) == 0 {
		list = []string{"eth0"}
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

func readOSRelease(rootDir string) map[string]string {
	res := make(map[string]string)
	f, err := os.Open(filepath.Join(rootDir, "etc/os-release"))
	if err != nil {
		return res
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if k, v, ok := strings.Cut(line, "="); ok {
			res[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return res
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
