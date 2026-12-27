package krill

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unicode"

	"penguins-eggs/src/census"
	"penguins-eggs/src/detect"
	"penguins-eggs/src/sys"
)

const (
	DefaultKrillTarget = "/tmp/calamares-root-krill"
	DefaultKrillLog    = "/var/log/krill.log"
)

// InstallPlan describes all installation settings for the Krill engine.
type InstallPlan struct {
	Mode            string // "erase" (whole disk) | "replace" (existing partition)
	Device          string // e.g. /dev/vda, /dev/sda, /dev/nvme0n1
	TargetPartition string // used in "replace" mode
	EspPartition    string // used in "replace" mode on UEFI
	HomePartition   string // optional /home partition preserved without formatting
	TableType       string // "gpt" | "msdos"
	FsType          string // "ext4" | "btrfs" | "xfs" | "f2fs"
	Swap            string // "none" | "small" | "suspend" | "file"

	UnpackSource string
	LiveMeta     LiveMetadata

	Fullname  string
	Login     string
	UserPass  string
	RootPass  string
	Hostname  string
	Autologin bool
	Groups    []string

	Language   string
	Region     string
	Zone       string
	KbdModel   string
	KbdLayout  string
	KbdVariant string

	NetType    string // "dhcp" | "static"
	NetIface   string
	NetAddress string
	NetNetmask string
	NetGateway string
	NetDNS     string

	DistroID            string
	PkgManagerName      string
	InitramfsDriverName string

	TargetRoot string
	LogPath    string
	AppVersion string
	Anonymous  bool
}

// ProgressEvent reports installation step progress to the TUI or console.
type ProgressEvent struct {
	Step    int
	Total   int
	Module  string
	Message string
}

type partitionLayout struct {
	Esp  string
	Swap string
	Root string
	Home string
}

type engineCtx struct {
	plan *InstallPlan
	log  *os.File
}

// ValidatePlan runs safety checks before modifying any disk.
func ValidatePlan(plan *InstallPlan) error {
	return ValidatePlanForArch(plan, runtime.GOARCH, IsUEFI())
}

// ValidatePlanForArch validates plan invariants for a given architecture and firmware state.
func ValidatePlanForArch(plan *InstallPlan, goarch string, isUEFI bool) error {
	if plan == nil {
		return fmt.Errorf("nil installation plan")
	}
	if plan.UnpackSource == "" {
		return fmt.Errorf("missing SquashFS image path")
	}
	if st, err := os.Stat(plan.UnpackSource); err != nil || st.IsDir() {
		return fmt.Errorf("SquashFS image not found: %s", plan.UnpackSource)
	}

	tableType := strings.TrimSpace(plan.TableType)
	if tableType != "" && tableType != "gpt" && tableType != "msdos" {
		return fmt.Errorf("invalid partition table type: %q (expected gpt or msdos)", plan.TableType)
	}

	fsType := strings.TrimSpace(plan.FsType)
	if fsType == "" {
		fsType = "ext4"
	}
	switch fsType {
	case "ext4", "btrfs", "xfs":
	case "f2fs":
		if !isUEFI && !RequiresUEFIArch(goarch) {
			return fmt.Errorf("f2fs filesystem is not supported on Legacy BIOS systems (use ext4, btrfs, or xfs)")
		}
	default:
		return fmt.Errorf("unsupported root filesystem: %q (allowed: ext4, btrfs, xfs, f2fs)", plan.FsType)
	}

	swapChoice := strings.TrimSpace(plan.Swap)
	if swapChoice == "" {
		swapChoice = "none"
	}

	switch plan.Mode {
	case "", "erase":
		if strings.TrimSpace(plan.Device) == "" {
			return fmt.Errorf("no target disk selected")
		}
		switch swapChoice {
		case "none", "small", "suspend", "file":
		default:
			return fmt.Errorf("invalid swap mode %q for erase mode (allowed: none, small, suspend, file)", plan.Swap)
		}
	case "replace":
		targetPart := strings.TrimSpace(plan.TargetPartition)
		espPart := strings.TrimSpace(plan.EspPartition)
		homePart := strings.TrimSpace(plan.HomePartition)
		if targetPart == "" {
			return fmt.Errorf("no root partition selected for replace mode")
		}
		if (isUEFI || RequiresUEFIArch(goarch)) && espPart == "" {
			return fmt.Errorf("no EFI (ESP) partition selected for UEFI boot")
		}
		if espPart != "" && filepath.Clean(espPart) == filepath.Clean(targetPart) {
			return fmt.Errorf("root partition and ESP partition must be distinct (%s)", targetPart)
		}
		if homePart != "" && filepath.Clean(homePart) == filepath.Clean(targetPart) {
			return fmt.Errorf("root partition and /home partition must be distinct (%s)", targetPart)
		}
		if espPart != "" && homePart != "" && filepath.Clean(espPart) == filepath.Clean(homePart) {
			return fmt.Errorf("ESP partition and /home partition must be distinct (%s)", espPart)
		}
		switch swapChoice {
		case "none", "file":
		default:
			return fmt.Errorf("invalid swap mode %q for replace mode (allowed: none, file)", plan.Swap)
		}
	default:
		return fmt.Errorf("invalid partitioning mode: %q", plan.Mode)
	}

	if plan.LiveMeta.Mode == sys.ModeStandard {
		login := strings.TrimSpace(plan.Login)
		if err := sys.ValidatePosixUsername(login); err != nil {
			return err
		}
		if strings.ContainsAny(plan.Fullname, ":\r\n\x00") {
			return fmt.Errorf("invalid full name %q: must not contain ':' or control characters", plan.Fullname)
		}
		if plan.UserPass == "" {
			return fmt.Errorf("user password cannot be empty")
		}
		if strings.ContainsAny(plan.UserPass, "\r\n\x00") || strings.ContainsAny(plan.RootPass, "\r\n\x00") {
			return fmt.Errorf("password must not contain newline or null characters")
		}
	}

	if err := ValidateNetworkPlan(plan); err != nil {
		return err
	}
	return nil
}

// ValidateNetworkPlan validates IPv4 parameters when static networking is configured.
func ValidateNetworkPlan(plan *InstallPlan) error {
	if plan == nil || plan.NetType != "static" {
		return nil
	}
	iface := strings.TrimSpace(plan.NetIface)
	if iface == "" || iface == "auto" {
		return fmt.Errorf("missing network interface for static configuration")
	}
	addr := strings.TrimSpace(plan.NetAddress)
	if ip := net.ParseIP(addr); ip == nil || ip.To4() == nil {
		return fmt.Errorf("invalid or missing static IPv4 address: %q", plan.NetAddress)
	}
	if mask := strings.TrimSpace(plan.NetNetmask); mask != "" {
		if _, ok := parseIPv4Prefix(mask); !ok {
			return fmt.Errorf("invalid IPv4 netmask: %q (e.g. 255.255.255.0 or /24)", plan.NetNetmask)
		}
	}
	if gw := strings.TrimSpace(plan.NetGateway); gw != "" {
		if ip := net.ParseIP(gw); ip == nil || ip.To4() == nil {
			return fmt.Errorf("invalid IPv4 gateway: %q", plan.NetGateway)
		}
	}
	for _, d := range strings.FieldsFunc(plan.NetDNS, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if ip := net.ParseIP(d); ip == nil {
			return fmt.Errorf("invalid DNS server: %q", d)
		}
	}
	return nil
}

// RunInstall executes the full disk installation pipeline under Eternit mount protection.
func RunInstall(plan *InstallPlan, onProgress func(ProgressEvent)) error {
	if plan.Mode == "" {
		plan.Mode = "erase"
	}
	if plan.TableType == "" {
		plan.TableType = DefaultTableType()
	}
	if plan.FsType == "" {
		plan.FsType = "ext4"
	}
	if plan.Swap == "" {
		plan.Swap = "none"
	}
	if plan.TargetRoot == "" {
		plan.TargetRoot = DefaultKrillTarget
	}
	if plan.LogPath == "" {
		plan.LogPath = DefaultKrillLog
	}
	if plan.PkgManagerName == "" || plan.InitramfsDriverName == "" {
		if prof, err := detect.DetectProfile("/", detect.DefaultPackageManagers(), detect.DefaultInitramfsDrivers()); err == nil {
			if plan.PkgManagerName == "" {
				plan.PkgManagerName = prof.PkgManager.Name()
			}
			if plan.InitramfsDriverName == "" {
				plan.InitramfsDriverName = prof.Initramfs.Name()
			}
		}
	}
	if (plan.LiveMeta.InitramfsDriver == "dracut" || detect.IsDracutSystem("/")) && !detect.PrefersInitramfsTools("/") {
		plan.InitramfsDriverName = "dracut"
	}
	if plan.DistroID == "" {
		plan.DistroID = DetectSystemDefaults("").DistroID
	}

	if err := ValidatePlan(plan); err != nil {
		return err
	}
	if err := ValidateFirmwareForArch(runtime.GOARCH, IsUEFI()); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(plan.LogPath), 0755); err != nil {
		return err
	}
	logFile, err := os.Create(plan.LogPath)
	if err != nil {
		return fmt.Errorf("cannot create log %s: %w", plan.LogPath, err)
	}
	defer logFile.Close()

	// Enable Eternit on the target mount point to guarantee safe unmounting on error or Ctrl+C
	guard, err := sys.StartEternitGuard(plan.TargetRoot)
	if err != nil {
		return err
	}
	defer guard.Close()

	_ = sys.EternitDecontaminate(plan.TargetRoot)

	c := &engineCtx{plan: plan, log: logFile}
	c.logf("=== Starting Krill installation: arch=%s firmware=%s mode=%s device=%s part=%s esp=%s fs=%s swap=%s live_mode=%s ===",
		SystemArchLabel(), FirmwareLabel(), plan.Mode, plan.Device, plan.TargetPartition, plan.EspPartition, plan.FsType, plan.Swap, plan.LiveMeta.Mode)

	type stepDef struct {
		name  string
		label string
		fn    func(*engineCtx) error
	}

	steps := []stepDef{
		{"partition", "Partitioning and formatting disk", stepPartition},
		{"mount", "Mounting target filesystems", stepMount},
		{"unpackfs", "Extracting SquashFS system (may take several minutes)", stepUnpackfs},
		{"machineid", "Generating new machine-id", stepMachineID},
		{"fstab", "Writing /etc/fstab", stepFstab},
		{"locale", "Configuring locale and timezone", stepLocale},
		{"keyboard", "Configuring keyboard", stepKeyboard},
		{"networkcfg", "Configuring network", stepNetwork},
	}

	if plan.LiveMeta.Mode == sys.ModeStandard {
		steps = append(steps,
			stepDef{"removeuser", "Removing temporary live user", stepRemoveLiveUser},
			stepDef{"users", "Creating user account and hostname", stepUsers},
			stepDef{"displaymanager", "Configuring Display Manager autologin", stepDisplayManager},
		)
	} else {
		steps = append(steps,
			stepDef{"hostname", "Aligning hostname (clone mode)", stepCloneHostname},
		)
	}

	steps = append(steps,
		stepDef{"finalizer", "Regenerating initramfs and installing bootloader", stepFinalizer},
		stepDef{"umount", "Syncing and safely unmounting (Eternit)", stepUmount},
	)

	total := len(steps)
	for i, s := range steps {
		if onProgress != nil {
			onProgress(ProgressEvent{Step: i + 1, Total: total, Module: s.name, Message: s.label})
		}
		c.logf("--- [%d/%d] %s: %s ---", i+1, total, s.name, s.label)
		if err := s.fn(c); err != nil {
			c.logf("ERROR in %s: %v", s.name, err)
			_ = sys.EternitDecontaminate(plan.TargetRoot)
			return fmt.Errorf("step %s failed: %w (details in %s)", s.name, err, plan.LogPath)
		}
	}

	if onProgress != nil {
		onProgress(ProgressEvent{Step: total, Total: total, Module: "done", Message: "Installation completed successfully"})
	}
	c.logf("=== Krill installation completed ===")
	return nil
}

func (c *engineCtx) logf(format string, a ...any) {
	fmt.Fprintf(c.log, format+"\n", a...)
}

func (c *engineCtx) tpath(parts ...string) string {
	return filepath.Join(append([]string{c.plan.TargetRoot}, parts...)...)
}

func (c *engineCtx) run(name string, args ...string) error {
	return c.runInput("", name, args...)
}

func (c *engineCtx) runInput(stdin string, name string, args ...string) error {
	c.logf("$ %s %s", name, strings.Join(args, " "))
	bin := name
	if resolved, err := lookupSystemBin(name); err == nil {
		bin = resolved
	}
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	cmd.Stdout = c.log
	cmd.Stderr = c.log
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func (c *engineCtx) chroot(args ...string) error {
	return c.chrootInput("", args...)
}

func (c *engineCtx) chrootInput(stdin string, args ...string) error {
	if err := c.ensureChrootVirtualMounts(); err != nil {
		return err
	}
	fullArgs := append([]string{c.plan.TargetRoot, "/usr/bin/env", "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}, args...)
	return c.runInput(stdin, "chroot", fullArgs...)
}

func computeLayout(plan *InstallPlan) partitionLayout {
	if plan.Mode == "replace" {
		return partitionLayout{
			Esp:  plan.EspPartition,
			Root: plan.TargetPartition,
			Home: plan.HomePartition,
		}
	}
	n := 1
	var l partitionLayout
	if plan.TableType == "gpt" {
		l.Esp = MakePartPath(plan.Device, n)
		n++
	}
	if swapPartitionMiB(plan.Swap) > 0 {
		l.Swap = MakePartPath(plan.Device, n)
		n++
	}
	l.Root = MakePartPath(plan.Device, n)
	return l
}

// MakePartPath builds the n-th partition device path (/dev/sda1 vs /dev/nvme0n1p1).
func MakePartPath(device string, n int) string {
	if device == "" {
		return ""
	}
	last := rune(device[len(device)-1])
	if unicode.IsDigit(last) {
		return fmt.Sprintf("%sp%d", device, n)
	}
	return fmt.Sprintf("%s%d", device, n)
}

func swapPartitionMiB(choice string) int {
	switch choice {
	case "small":
		return 2048
	case "suspend":
		return detectRAMMiB()
	default:
		return 0
	}
}

func detectRAMMiB() int {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 2048
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == "MemTotal:" {
			var kb int
			if _, err := fmt.Sscanf(fields[1], "%d", &kb); err == nil && kb > 0 {
				return kb / 1024
			}
		}
	}
	return 2048
}

func (c *engineCtx) verifyFormattingTools() error {
	p := c.plan
	required := []string{"mkfs." + p.FsType}
	if p.Mode != "replace" {
		if p.TableType == "gpt" {
			required = append(required, "mkfs.vfat")
		}
		if swapPartitionMiB(p.Swap) > 0 {
			required = append(required, "mkswap")
		}
	}
	for _, tool := range required {
		if _, err := lookupSystemBin(tool); err != nil {
			return fmt.Errorf("required formatting tool %q not found on live system: %w", tool, err)
		}
	}
	return nil
}

func stepPartition(c *engineCtx) error {
	p := c.plan
	if err := ValidatePlan(p); err != nil {
		return err
	}
	if err := c.verifyFormattingTools(); err != nil {
		return err
	}

	if p.Mode == "replace" {
		for _, part := range []string{p.TargetPartition, p.EspPartition, p.HomePartition} {
			if strings.TrimSpace(part) == "" {
				continue
			}
			if err := ensureDeviceNotMounted(part); err != nil {
				return err
			}
		}
		_ = c.run("wipefs", "-a", p.TargetPartition)
		if err := c.formatFs(p.TargetPartition, p.FsType); err != nil {
			return err
		}
		c.settleDevices()
		return nil
	}

	if err := ensureDeviceNotMounted(p.Device); err != nil {
		return err
	}

	var lines []string
	if p.TableType == "gpt" {
		lines = append(lines, "label: gpt", ",512MiB,U")
	} else {
		lines = append(lines, "label: dos")
	}
	if sz := swapPartitionMiB(p.Swap); sz > 0 {
		lines = append(lines, fmt.Sprintf(",%dMiB,S", sz))
	}
	if p.TableType == "gpt" {
		lines = append(lines, ",,L")
	} else {
		lines = append(lines, ",,L,*")
	}
	script := strings.Join(lines, "\n") + "\n"

	if err := c.run("wipefs", "-a", p.Device); err != nil {
		return err
	}
	if err := c.runInput(script, "sfdisk", "--wipe", "always", p.Device); err != nil {
		return err
	}
	c.settleDevices()

	l := computeLayout(p)
	if l.Esp != "" {
		if err := c.formatFs(l.Esp, "vfat"); err != nil {
			return err
		}
	}
	if l.Swap != "" {
		if err := c.formatFs(l.Swap, "swap"); err != nil {
			return err
		}
	}
	if err := c.formatFs(l.Root, p.FsType); err != nil {
		return err
	}
	c.settleDevices()
	return nil
}

func (c *engineCtx) settleDevices() {
	if _, err := lookupSystemBin("udevadm"); err == nil {
		_ = c.run("udevadm", "settle")
		return
	}
	if _, err := lookupSystemBin("mdev"); err == nil {
		_ = c.run("mdev", "-s")
	}
}

func (c *engineCtx) formatFs(device, fs string) error {
	_ = c.run("wipefs", "-a", device)
	switch fs {
	case "vfat", "fat", "fat32":
		return c.run("mkfs.vfat", "-F", "32", device)
	case "swap":
		return c.run("mkswap", device)
	case "ext4", "ext3", "ext2":
		return c.run("mkfs."+fs, "-F", device)
	case "btrfs", "xfs", "f2fs":
		return c.run("mkfs."+fs, "-f", device)
	default:
		return c.run("mkfs."+fs, device)
	}
}

func ensureDeviceNotMounted(dev string) error {
	return checkDeviceNotInUse(dev, "/proc/mounts", "/proc/swaps", "/sys/class/block")
}

func matchesDiskOrPartition(candidateDev, targetDev string) bool {
	if candidateDev == "" || targetDev == "" {
		return false
	}
	if candidateDev == targetDev {
		return true
	}
	if !strings.HasPrefix(candidateDev, targetDev) {
		return false
	}
	rest := strings.TrimPrefix(candidateDev, targetDev)
	if len(rest) == 0 {
		return true
	}
	// Avoid false positives such as /dev/sda vs /dev/sdaa
	if rest[0] >= '0' && rest[0] <= '9' {
		return true
	}
	if len(rest) > 1 && rest[0] == 'p' && rest[1] >= '0' && rest[1] <= '9' {
		return true
	}
	return false
}

func checkDeviceNotInUse(dev, procMountsPath, procSwapsPath, sysClassBlockDir string) error {
	cleanDev := filepath.Clean(strings.TrimSpace(dev))
	if cleanDev == "" || cleanDev == "." {
		return fmt.Errorf("empty device path")
	}

	targets := []string{cleanDev}
	if resolved, err := filepath.EvalSymlinks(cleanDev); err == nil {
		realDev := filepath.Clean(resolved)
		if realDev != "" && realDev != cleanDev {
			targets = append(targets, realDev)
		}
	}

	matchesAnyTarget := func(src string) bool {
		cleanSrc := filepath.Clean(sys.UnescapeMountPath(src))
		for _, t := range targets {
			if matchesDiskOrPartition(cleanSrc, t) {
				return true
			}
		}
		if resolvedSrc, err := filepath.EvalSymlinks(cleanSrc); err == nil {
			realSrc := filepath.Clean(resolvedSrc)
			for _, t := range targets {
				if matchesDiskOrPartition(realSrc, t) {
					return true
				}
			}
		}
		return false
	}

	// 1. Check active filesystem mounts in /proc/mounts
	if mountEntries, err := sys.ReadProcMounts(procMountsPath); err == nil {
		for _, entry := range mountEntries {
			if strings.HasPrefix(entry.Source, "/") && matchesAnyTarget(entry.Source) {
				return fmt.Errorf("device %s (or partition %s on %s) is currently mounted", dev, entry.Source, entry.MountPoint)
			}
		}
	}

	// 2. Check active swap devices in /proc/swaps
	if raw, err := os.ReadFile(procSwapsPath); err == nil {
		for i, ln := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(ln)
			if len(fields) == 0 {
				continue
			}
			if i == 0 && strings.EqualFold(fields[0], "Filename") {
				continue
			}
			if strings.HasPrefix(fields[0], "/") && matchesAnyTarget(fields[0]) {
				return fmt.Errorf("device %s (or partition %s) is currently active as swap", dev, fields[0])
			}
		}
	}

	// 3. Check active LVM / dm-crypt (LUKS) / mdraid holders in /sys/class/block/*/holders
	if sysClassBlockDir != "" {
		entries, err := os.ReadDir(sysClassBlockDir)
		if err == nil {
			targetBases := make([]string, 0, len(targets))
			for _, t := range targets {
				if strings.HasPrefix(t, "/dev/") {
					targetBases = append(targetBases, filepath.Base(t))
				}
			}
			for _, e := range entries {
				name := e.Name()
				matched := false
				for _, tb := range targetBases {
					if matchesDiskOrPartition(name, tb) {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
				holdersDir := filepath.Join(sysClassBlockDir, name, "holders")
				holders, hErr := os.ReadDir(holdersDir)
				if hErr != nil || len(holders) == 0 {
					continue
				}
				names := make([]string, 0, len(holders))
				for _, h := range holders {
					names = append(names, h.Name())
				}
				return fmt.Errorf("device %s (/dev/%s) has active device-mapper/RAID holders: %s", dev, name, strings.Join(names, ", "))
			}
		}
	}

	return nil
}

func stepMount(c *engineCtx) error {
	p := c.plan
	l := computeLayout(p)
	if err := os.MkdirAll(p.TargetRoot, 0755); err != nil {
		return err
	}

	if p.FsType == "btrfs" {
		tmpDir, err := os.MkdirTemp("", "krill-btrfs-")
		if err != nil {
			return err
		}
		defer os.Remove(tmpDir)

		if err := c.run("mount", l.Root, tmpDir); err != nil {
			return err
		}
		subvols := []string{"@", "@home", "@cache", "@log", "@snapshots"}
		if p.Swap == "file" {
			subvols = append(subvols, "@swap")
		}
		for _, sv := range subvols {
			svPath := filepath.Join(tmpDir, sv)
			if !pathExists(svPath) {
				if err := c.run("btrfs", "subvolume", "create", svPath); err != nil {
					_ = c.run("umount", tmpDir)
					return err
				}
			}
		}
		if err := c.run("umount", tmpDir); err != nil {
			return err
		}

		opts := "defaults"
		if p.TableType == "gpt" {
			opts = "defaults,compress=zstd:1"
		}
		if err := c.run("mount", "-o", "subvol=@,"+opts, l.Root, p.TargetRoot); err != nil {
			return err
		}
		_ = syscall.Mount("", p.TargetRoot, "", syscall.MS_PRIVATE, "")

		type subMount struct{ sv, dir string }
		var mounts []subMount
		if l.Home == "" {
			mounts = append(mounts, subMount{"@home", c.tpath("home")})
		}
		mounts = append(mounts,
			subMount{"@cache", c.tpath("var/cache")},
			subMount{"@log", c.tpath("var/log")},
			subMount{"@snapshots", c.tpath(".snapshots")},
		)
		if p.Swap == "file" {
			mounts = append(mounts, subMount{"@swap", c.tpath("swap")})
		}
		for _, m := range mounts {
			if err := os.MkdirAll(m.dir, 0755); err != nil {
				return err
			}
			if err := c.run("mount", "-o", "subvol="+m.sv+","+opts, l.Root, m.dir); err != nil {
				return err
			}
		}
	} else {
		if err := c.run("mount", "-t", p.FsType, l.Root, p.TargetRoot); err != nil {
			return err
		}
		_ = syscall.Mount("", p.TargetRoot, "", syscall.MS_PRIVATE, "")
	}

	if l.Home != "" {
		homeDir := c.tpath("home")
		if err := os.MkdirAll(homeDir, 0755); err != nil {
			return err
		}
		if err := c.run("mount", l.Home, homeDir); err != nil {
			return err
		}
	}

	if l.Esp != "" {
		espDir := c.tpath("boot/efi")
		if err := os.MkdirAll(espDir, 0755); err != nil {
			return err
		}
		if err := c.run("mount", "-t", "vfat", l.Esp, espDir); err != nil {
			return err
		}
	}
	return nil
}

func (c *engineCtx) ensureChrootVirtualMounts() error {
	return setupTargetVirtualMounts(
		c.plan.TargetRoot,
		func(args ...string) error { return c.run("mount", args...) },
		func(dir string) error { return syscall.Mount("", dir, "", uintptr(syscall.MS_SLAVE|syscall.MS_REC), "") },
		func(src, dir string) error {
			return syscall.Mount(src, dir, "", uintptr(syscall.MS_REMOUNT|syscall.MS_BIND|syscall.MS_RDONLY), "")
		},
		c.logf,
	)
}

func setupTargetVirtualMounts(
	targetRoot string,
	runMount func(args ...string) error,
	makeRSlave func(dir string) error,
	remountRO func(src, dir string) error,
	logWarn func(format string, a ...any),
) error {
	if isMountedPoint(targetRoot) {
		_ = syscall.Mount("", targetRoot, "", syscall.MS_PRIVATE, "")
	}

	mountOnce := func(dir string, optional bool, args ...string) (bool, error) {
		if isMountedPoint(dir) {
			return false, nil
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			if optional {
				return false, nil
			}
			return false, err
		}
		if err := runMount(append(args, dir)...); err != nil {
			if optional {
				if logWarn != nil {
					logWarn("warning: optional mount %s skipped: %v", dir, err)
				}
				return false, nil
			}
			return false, err
		}
		return true, nil
	}

	if _, err := mountOnce(filepath.Join(targetRoot, "proc"), false, "-t", "proc", "proc"); err != nil {
		return err
	}
	if _, err := mountOnce(filepath.Join(targetRoot, "sys"), false, "-t", "sysfs", "sys"); err != nil {
		return err
	}

	// Bind /dev recursively (--rbind, falling back to --bind) and IMMEDIATELY switch propagation
	// to MS_SLAVE|MS_REC before mounting devpts so a new devpts instance can never propagate
	// back onto the live host's /dev/pts when host /dev is MS_SHARED (systemd default).
	devDir := filepath.Join(targetRoot, "dev")
	if !isMountedPoint(devDir) {
		if err := os.MkdirAll(devDir, 0755); err != nil {
			return err
		}
		if err := runMount("--rbind", "/dev", devDir); err != nil {
			if bindErr := runMount("--bind", "/dev", devDir); bindErr != nil {
				return bindErr
			}
		}
	}
	if makeRSlave != nil {
		_ = makeRSlave(devDir)
	}

	devPtsDir := filepath.Join(targetRoot, "dev/pts")
	if !isMountedPoint(devPtsDir) {
		if _, err := mountOnce(devPtsDir, false, "-t", "devpts", "-o", "gid=5,mode=0620,ptmxmode=0666", "devpts"); err != nil {
			// Fallback without options for minimal BusyBox mount implementations
			if _, fbErr := mountOnce(devPtsDir, false, "-t", "devpts", "devpts"); fbErr != nil {
				return fbErr
			}
		}
	}

	if _, err := mountOnce(filepath.Join(targetRoot, "run"), false, "-t", "tmpfs", "tmpfs"); err != nil {
		return err
	}

	if pathExists("/run/udev") {
		runUdevDir := filepath.Join(targetRoot, "run/udev")
		mountedNow, err := mountOnce(runUdevDir, true, "--bind", "/run/udev")
		if err != nil {
			return err
		}
		if mountedNow || isMountedPoint(runUdevDir) {
			if makeRSlave != nil {
				_ = makeRSlave(runUdevDir)
			}
			if remountRO != nil {
				_ = remountRO("/run/udev", runUdevDir)
			}
		}
	}

	if pathExists("/sys/firmware/efi/efivars") {
		_, _ = mountOnce(filepath.Join(targetRoot, "sys/firmware/efi/efivars"), true, "-t", "efivarfs", "efivarfs")
	}

	return nil
}

func isMountedPoint(target string) bool {
	mounted, err := sys.IsMountPoint(target)
	return err == nil && mounted
}

func stepUnpackfs(c *engineCtx) error {
	args := []string{"-f", "-no-progress", "-d", c.plan.TargetRoot}
	if c.plan.HomePartition != "" {
		args = append(args, "-excludes", c.plan.UnpackSource, "home")
	} else {
		args = append(args, c.plan.UnpackSource)
	}
	return c.run("unsquashfs", args...)
}

func stepMachineID(c *engineCtx) error {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return err
	}
	id := hex.EncodeToString(b[:]) + "\n"

	etcDir := c.tpath("etc")
	if err := os.MkdirAll(etcDir, 0755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(etcDir, "machine-id"), []byte(id), 0644); err != nil {
		return err
	}
	dbusDir := c.tpath("var/lib/dbus")
	if pathExists(dbusDir) {
		dbusID := filepath.Join(dbusDir, "machine-id")
		_ = os.Remove(dbusID)
		if err := os.Symlink("/etc/machine-id", dbusID); err != nil {
			_ = os.WriteFile(dbusID, []byte(id), 0644)
		}
	}
	return nil
}

func stepFstab(c *engineCtx) error {
	p := c.plan
	l := computeLayout(p)

	lines := []string{"# /etc/fstab - generated by penguins-eggs (krill)"}
	rootUUID := c.blkidValue(l.Root, "UUID")
	rootSpec := l.Root
	if rootUUID != "" {
		rootSpec = "UUID=" + rootUUID
	}

	if p.FsType == "btrfs" {
		opts := "defaults"
		if p.TableType == "gpt" {
			opts = "defaults,compress=zstd:1"
		}
		lines = append(lines, fmt.Sprintf("%s / btrfs subvol=/@,%s 0 1", rootSpec, opts))
		if l.Home == "" {
			lines = append(lines, fmt.Sprintf("%s /home btrfs subvol=/@home,%s 0 2", rootSpec, opts))
		}
		lines = append(lines,
			fmt.Sprintf("%s /var/cache btrfs subvol=/@cache,%s 0 2", rootSpec, opts),
			fmt.Sprintf("%s /var/log btrfs subvol=/@log,%s 0 2", rootSpec, opts),
			fmt.Sprintf("%s /.snapshots btrfs subvol=/@snapshots,%s 0 2", rootSpec, opts),
		)
		if p.Swap == "file" {
			lines = append(lines, fmt.Sprintf("%s /swap btrfs subvol=/@swap,defaults,noatime 0 2", rootSpec))
			if err := c.createSwapfile(c.tpath("swap/swapfile")); err != nil {
				return err
			}
			lines = append(lines, "/swap/swapfile none swap sw 0 0")
		}
	} else {
		lines = append(lines, fmt.Sprintf("%s / %s defaults,noatime 0 1", rootSpec, p.FsType))
		if p.Swap == "file" {
			if err := c.createSwapfile(c.tpath("swapfile")); err != nil {
				return err
			}
			lines = append(lines, "/swapfile none swap sw 0 0")
		}
	}

	if l.Home != "" {
		homeSpec := l.Home
		if u := c.blkidValue(l.Home, "UUID"); u != "" {
			homeSpec = "UUID=" + u
		}
		homeFs := c.blkidValue(l.Home, "TYPE")
		if homeFs == "" {
			homeFs = "ext4"
		}
		lines = append(lines, fmt.Sprintf("%s /home %s defaults 0 2", homeSpec, homeFs))
	}

	if l.Esp != "" {
		espSpec := l.Esp
		if u := c.blkidValue(l.Esp, "UUID"); u != "" {
			espSpec = "UUID=" + u
		}
		lines = append(lines, fmt.Sprintf("%s /boot/efi vfat defaults,umask=0077 0 2", espSpec))
	}

	if l.Swap != "" {
		swapSpec := l.Swap
		if u := c.blkidValue(l.Swap, "UUID"); u != "" {
			swapSpec = "UUID=" + u
		}
		lines = append(lines, fmt.Sprintf("%s none swap sw 0 0", swapSpec))
	}

	return os.WriteFile(c.tpath("etc/fstab"), []byte(strings.Join(lines, "\n")+"\n"), 0644)
}

func (c *engineCtx) blkidValue(device, tag string) string {
	blkidBin, err := lookupSystemBin("blkid")
	if err != nil {
		return ""
	}
	if out, err := exec.Command(blkidBin, "-s", tag, "-o", "value", device).Output(); err == nil {
		if v := strings.TrimSpace(string(out)); v != "" {
			return v
		}
	}
	// Fallback for BusyBox blkid (which lacks -s / -o and prints: /dev/vda2: UUID="..." TYPE="...")
	rawOut, err := exec.Command(blkidBin, device).Output()
	if err != nil {
		return ""
	}
	return parseBusyboxBlkidTag(string(rawOut), tag)
}

func parseBusyboxBlkidTag(output, tag string) string {
	prefix := tag + `="`
	idx := strings.Index(output, prefix)
	if idx < 0 {
		return ""
	}
	rest := output[idx+len(prefix):]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

func (c *engineCtx) createSwapfile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	if c.plan.FsType == "btrfs" {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			return err
		}
		f.Close()
		_ = c.run("chattr", "+C", path)
	}
	if err := c.run("fallocate", "-l", "2G", path); err != nil {
		if err := c.run("dd", "if=/dev/zero", "of="+path, "bs=1M", "count=2048"); err != nil {
			return err
		}
	}
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	return c.run("mkswap", path)
}

func stepLocale(c *engineCtx) error {
	lang := strings.TrimSpace(c.plan.Language)
	if lang == "" {
		lang = "en_US.UTF-8"
	}
	if pathExists(c.tpath("etc/default")) {
		_ = os.WriteFile(c.tpath("etc/default/locale"), []byte("LANG="+lang+"\n"), 0644)
	}
	_ = os.WriteFile(c.tpath("etc/locale.conf"), []byte("LANG="+lang+"\n"), 0644)

	localeGen := c.tpath("etc/locale.gen")
	if pathExists(localeGen) {
		raw, _ := os.ReadFile(localeGen)
		entry := lang + " UTF-8"
		if !strings.Contains(string(raw), "\n"+entry) {
			_ = os.WriteFile(localeGen, append(raw, []byte("\n"+entry+"\n")...), 0644)
		}
		if pathExists(c.tpath("usr/sbin/locale-gen")) || pathExists(c.tpath("usr/bin/locale-gen")) {
			if err := c.chroot("locale-gen"); err != nil {
				c.logf("warning: locale-gen for %s: %v", lang, err)
			}
		}
	}

	if c.plan.Region != "" || c.plan.Zone != "" {
		if err := configureTargetTimezone(c.plan.TargetRoot, c.plan.Region, c.plan.Zone); err != nil {
			c.logf("warning: timezone configuration (%s/%s): %v", c.plan.Region, c.plan.Zone, err)
		}
	}
	return nil
}

func isRegularOrSymlinkZoneFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func configureTargetTimezone(targetRoot, region, zone string) error {
	reg := strings.TrimSpace(region)
	zn := strings.TrimSpace(zone)
	if reg == "" && zn == "" {
		return nil
	}

	var relCandidates []string
	if (strings.EqualFold(reg, "UTC") && (zn == "" || strings.EqualFold(zn, "UTC"))) ||
		(strings.EqualFold(reg, "Etc") && strings.EqualFold(zn, "UTC")) ||
		(reg == "" && strings.EqualFold(zn, "UTC")) {
		// Never probe zoneinfo/UTC/UTC (UTC is a file in zoneinfo, while Etc/UTC is in Etc/)
		relCandidates = []string{"Etc/UTC", "UTC"}
	} else if reg != "" && zn != "" {
		relCandidates = []string{reg + "/" + zn}
	} else if reg != "" {
		relCandidates = []string{reg}
	}

	for _, base := range []string{"usr/share/zoneinfo", "etc/zoneinfo"} {
		for _, rel := range relCandidates {
			cand := filepath.Join(targetRoot, base, filepath.FromSlash(rel))
			if !isRegularOrSymlinkZoneFile(cand) {
				continue
			}
			etcDir := filepath.Join(targetRoot, "etc")
			if err := os.MkdirAll(etcDir, 0755); err != nil {
				return err
			}
			localtimePath := filepath.Join(etcDir, "localtime")
			_ = os.Remove(localtimePath)
			if err := os.Symlink("/"+base+"/"+rel, localtimePath); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(etcDir, "timezone"), []byte(rel+"\n"), 0644)
		}
	}
	return fmt.Errorf("zoneinfo not found for %s/%s", reg, zn)
}

func stepKeyboard(c *engineCtx) error {
	layout := strings.TrimSpace(c.plan.KbdLayout)
	if layout == "" {
		layout = "us"
	}
	model := strings.TrimSpace(c.plan.KbdModel)
	if model == "" {
		model = "pc105"
	}
	variant := strings.TrimSpace(c.plan.KbdVariant)
	if variant == "default" || variant == "(default)" {
		variant = ""
	}

	if pathExists(c.tpath("etc/default")) {
		conf := fmt.Sprintf("XKBMODEL=%q\nXKBLAYOUT=%q\nXKBVARIANT=%q\nXKBOPTIONS=\"\"\n\nBACKSPACE=\"guess\"\n", model, layout, variant)
		_ = os.WriteFile(c.tpath("etc/default/keyboard"), []byte(conf), 0644)
	}
	_ = os.WriteFile(c.tpath("etc/vconsole.conf"), []byte("KEYMAP="+layout+"\n"), 0644)

	// Alpine Linux / OpenRC: directly configure /etc/keymap/*.bmap.gz and /etc/conf.d/loadkmap
	// in pure Go (avoiding setup-keymap, which invokes apk over the network and loops endlessly on stdin EOF).
	if isAlpineKeymapTarget(c.plan.TargetRoot) {
		configureAlpineKeymap(c.plan.TargetRoot, layout, variant)
	}

	if pathExists(c.tpath("etc/X11")) {
		xDir := c.tpath("etc/X11/xorg.conf.d")
		_ = os.MkdirAll(xDir, 0755)
		variantLine := ""
		if variant != "" {
			variantLine = fmt.Sprintf("    Option \"XkbVariant\" %q\n", variant)
		}
		xConf := fmt.Sprintf("Section \"InputClass\"\n    Identifier \"system-keyboard\"\n    MatchIsKeyboard \"on\"\n    Option \"XkbLayout\" %q\n    Option \"XkbModel\" %q\n%sEndSection\n", layout, model, variantLine)
		_ = os.WriteFile(filepath.Join(xDir, "00-keyboard.conf"), []byte(xConf), 0644)
	}
	return nil
}

func isAlpineKeymapTarget(targetRoot string) bool {
	return pathExists(filepath.Join(targetRoot, "etc/conf.d/loadkmap")) ||
		pathExists(filepath.Join(targetRoot, "etc/init.d/loadkmap")) ||
		pathExists(filepath.Join(targetRoot, "usr/share/bkeymaps")) ||
		hasTargetBin(targetRoot, "setup-keymap")
}

func configureAlpineKeymap(targetRoot, layout, variant string) {
	layout = strings.TrimSpace(layout)
	variant = strings.TrimSpace(variant)
	if layout == "" {
		return
	}

	var candidates []string
	addCand := func(base string) {
		if base == "" {
			return
		}
		candidates = append(candidates, base+".bmap.gz", base+".bmap")
	}
	if variant != "" && variant != layout {
		if strings.HasPrefix(variant, layout+"-") {
			addCand(variant)
		} else {
			addCand(layout + "-" + variant)
			addCand(variant)
		}
	}
	addCand(layout)

	var selectedName string
	bmapLayoutDir := filepath.Join(targetRoot, "usr/share/bkeymaps", layout)
	for _, cand := range candidates {
		src := filepath.Join(bmapLayoutDir, cand)
		if st, err := os.Stat(src); err == nil && !st.IsDir() {
			destDir := filepath.Join(targetRoot, "etc/keymap")
			if mkErr := os.MkdirAll(destDir, 0755); mkErr == nil {
				dest := filepath.Join(destDir, cand)
				if cpErr := sys.CopyFileStreaming(src, dest); cpErr == nil {
					selectedName = cand
					break
				}
			}
		}
	}

	if selectedName == "" {
		if entries, err := os.ReadDir(bmapLayoutDir); err == nil {
			for _, e := range entries {
				name := e.Name()
				if !e.IsDir() && (strings.HasSuffix(name, ".bmap.gz") || strings.HasSuffix(name, ".bmap")) {
					destDir := filepath.Join(targetRoot, "etc/keymap")
					if mkErr := os.MkdirAll(destDir, 0755); mkErr == nil {
						if cpErr := sys.CopyFileStreaming(filepath.Join(bmapLayoutDir, name), filepath.Join(destDir, name)); cpErr == nil {
							selectedName = name
							break
						}
					}
				}
			}
		}
	}

	// Offline fallback when kbd-bkeymaps was absent from the ISO but the keymap already exists in /etc/keymap
	if selectedName == "" {
		etcKeymapDir := filepath.Join(targetRoot, "etc/keymap")
		for _, cand := range candidates {
			if st, err := os.Stat(filepath.Join(etcKeymapDir, cand)); err == nil && !st.IsDir() {
				selectedName = cand
				break
			}
		}
	}

	if selectedName == "" {
		return
	}

	confDir := filepath.Join(targetRoot, "etc/conf.d")
	if err := os.MkdirAll(confDir, 0755); err != nil {
		return
	}
	confPath := filepath.Join(confDir, "loadkmap")
	keymapSetting := "KEYMAP=/etc/keymap/" + selectedName

	if raw, err := os.ReadFile(confPath); err == nil {
		lines := strings.Split(string(raw), "\n")
		replaced := false
		for i, ln := range lines {
			t := strings.TrimSpace(ln)
			if strings.HasPrefix(t, "KEYMAP=") {
				lines[i] = keymapSetting
				replaced = true
			}
		}
		if !replaced {
			if len(lines) > 0 && lines[len(lines)-1] == "" {
				lines[len(lines)-1] = keymapSetting
				lines = append(lines, "")
			} else {
				lines = append(lines, keymapSetting, "")
			}
		}
		_ = os.WriteFile(confPath, []byte(strings.Join(lines, "\n")), 0644)
	} else {
		_ = os.WriteFile(confPath, []byte(keymapSetting+"\n"), 0644)
	}

	if pathExists(filepath.Join(targetRoot, "etc/init.d/loadkmap")) {
		bootRunlevel := filepath.Join(targetRoot, "etc/runlevels/boot")
		if err := os.MkdirAll(bootRunlevel, 0755); err == nil {
			linkPath := filepath.Join(bootRunlevel, "loadkmap")
			if _, lErr := os.Lstat(linkPath); lErr != nil {
				_ = os.Symlink("/etc/init.d/loadkmap", linkPath)
			}
		}
	}
}

func stepNetwork(c *engineCtx) error {
	nmConns := c.tpath("etc/NetworkManager/system-connections")
	if c.plan.LiveMeta.Mode != sys.ModeClone && c.plan.LiveMeta.Mode != sys.ModeCrypted {
		if entries, err := os.ReadDir(nmConns); err == nil {
			for _, e := range entries {
				_ = os.RemoveAll(filepath.Join(nmConns, e.Name()))
			}
		}
	}

	if err := sys.SanitizeNetworkConfigs(c.plan.TargetRoot); err != nil {
		return err
	}

	if c.plan.NetType != "static" || strings.TrimSpace(c.plan.NetAddress) == "" {
		_, err := sys.EnsureGenericWiredDHCP(c.plan.TargetRoot)
		return err
	}

	iface := strings.TrimSpace(c.plan.NetIface)
	if iface == "" || iface == "auto" {
		if detected := DetectNetworkInterfaces(""); len(detected) > 0 {
			iface = detected[0]
		} else {
			return fmt.Errorf("missing network interface for static configuration")
		}
	}
	prefix := netmaskToPrefix(c.plan.NetNetmask)
	cidr := fmt.Sprintf("%s/%d", strings.TrimSpace(c.plan.NetAddress), prefix)
	gw := strings.TrimSpace(c.plan.NetGateway)

	var dnsList []string
	for _, d := range strings.FieldsFunc(c.plan.NetDNS, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		if trimmed := strings.TrimSpace(d); trimmed != "" {
			dnsList = append(dnsList, trimmed)
		}
	}

	mgr := sys.DetectNetworkManager(c.plan.TargetRoot)

	if mgr == sys.NetMgrNetworkManager || pathExists(c.tpath("etc/NetworkManager")) {
		if err := os.MkdirAll(nmConns, 0755); err != nil {
			return err
		}
		var b [16]byte
		_, _ = rand.Read(b[:])
		uuid := fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])

		gwLine := ""
		if gw != "" {
			gwLine = "gateway=" + gw + "\n"
		}
		dnsLine := ""
		if len(dnsList) > 0 {
			dnsLine = "dns=" + strings.Join(dnsList, ";") + ";\n"
		}
		nmConf := fmt.Sprintf("[connection]\nid=krill-static\nuuid=%s\ntype=ethernet\ninterface-name=%s\nautoconnect=true\n\n[ipv4]\nmethod=manual\naddress1=%s\n%s%signore-auto-dns=true\n\n[ipv6]\nmethod=auto\n",
			uuid, iface, cidr, gwLine, dnsLine)
		if err := os.WriteFile(filepath.Join(nmConns, "krill-static.nmconnection"), []byte(nmConf), 0600); err != nil {
			return err
		}
		if mgr == sys.NetMgrNetworkManager {
			_, _ = sys.EnsureGenericWiredDHCP(c.plan.TargetRoot)
		}
		return nil
	}

	if hasTargetNetplanYAML(c.plan.TargetRoot) {
		return writeTargetStaticNetplan(c.plan.TargetRoot, iface, cidr, gw, dnsList)
	}

	if mgr == sys.NetMgrSystemdNetworkd {
		if _, err := sys.EnsureGenericWiredDHCP(c.plan.TargetRoot); err != nil {
			return err
		}
		netDir := c.tpath("etc/systemd/network")
		if err := os.MkdirAll(netDir, 0755); err != nil {
			return err
		}
		var b strings.Builder
		fmt.Fprintf(&b, "[Match]\nName=%s\n\n[Network]\nAddress=%s\n", iface, cidr)
		if gw != "" {
			fmt.Fprintf(&b, "Gateway=%s\n", gw)
		}
		for _, d := range dnsList {
			fmt.Fprintf(&b, "DNS=%s\n", d)
		}
		return os.WriteFile(filepath.Join(netDir, "10-krill-static.network"), []byte(b.String()), 0644)
	}

	ifacesFile := c.tpath("etc/network/interfaces")
	if pathExists(ifacesFile) {
		raw, _ := os.ReadFile(ifacesFile)
		stanza := fmt.Sprintf("\nauto %s\niface %s inet static\n    address %s\n", iface, iface, cidr)
		if gw != "" {
			stanza += fmt.Sprintf("    gateway %s\n", gw)
		}
		if len(dnsList) > 0 {
			stanza += fmt.Sprintf("    dns-nameservers %s\n", strings.Join(dnsList, " "))
		}
		if err := os.WriteFile(ifacesFile, append(raw, []byte(stanza)...), 0644); err != nil {
			return err
		}
		_, _ = sys.EnsureGenericWiredDHCP(c.plan.TargetRoot)
		return nil
	}

	if pathExists(c.tpath("etc/sysconfig/network")) {
		cfg := fmt.Sprintf("BOOTPROTO='static'\nSTARTMODE='auto'\nIPADDR='%s'\n", cidr)
		if err := os.WriteFile(c.tpath("etc/sysconfig/network", "ifcfg-"+iface), []byte(cfg), 0644); err != nil {
			return err
		}
		if gw != "" {
			_ = os.WriteFile(c.tpath("etc/sysconfig/network/routes"), []byte(fmt.Sprintf("default %s - %s\n", gw, iface)), 0644)
		}
		return nil
	}

	if pathExists(c.tpath("etc/sysconfig/network-scripts")) {
		var b strings.Builder
		fmt.Fprintf(&b, "TYPE=Ethernet\nBOOTPROTO=none\nONBOOT=yes\nDEVICE=%s\nIPADDR=%s\nPREFIX=%d\n",
			iface, strings.TrimSpace(c.plan.NetAddress), prefix)
		if gw != "" {
			fmt.Fprintf(&b, "GATEWAY=%s\n", gw)
		}
		for i, d := range dnsList {
			fmt.Fprintf(&b, "DNS%d=%s\n", i+1, d)
		}
		return os.WriteFile(c.tpath("etc/sysconfig/network-scripts", "ifcfg-"+iface), []byte(b.String()), 0644)
	}

	return nil
}

func hasTargetNetplanYAML(targetRoot string) bool {
	entries, err := os.ReadDir(filepath.Join(targetRoot, "etc/netplan"))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && (strings.HasSuffix(e.Name(), ".yaml") || strings.HasSuffix(e.Name(), ".yml")) {
			return true
		}
	}
	return false
}

func writeTargetStaticNetplan(targetRoot, iface, cidr, gw string, dnsList []string) error {
	netplanDir := filepath.Join(targetRoot, "etc/netplan")
	if entries, err := os.ReadDir(netplanDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && (strings.HasSuffix(e.Name(), ".yaml") || strings.HasSuffix(e.Name(), ".yml")) {
				_ = os.Remove(filepath.Join(netplanDir, e.Name()))
			}
		}
	}
	if err := os.MkdirAll(netplanDir, 0755); err != nil {
		return err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "network:\n  version: 2\n  ethernets:\n    %s:\n      dhcp4: false\n      addresses:\n        - %s\n", iface, cidr)
	if gw != "" {
		fmt.Fprintf(&b, "      routes:\n        - to: default\n          via: %s\n", gw)
	}
	if len(dnsList) > 0 {
		fmt.Fprintf(&b, "      nameservers:\n        addresses: [%s]\n", strings.Join(dnsList, ", "))
	}
	if err := os.WriteFile(filepath.Join(netplanDir, "01-krill-static.yaml"), []byte(b.String()), 0600); err != nil {
		return err
	}
	if sys.DetectNetworkManager(targetRoot) == sys.NetMgrSystemdNetworkd {
		_, _ = sys.EnsureGenericWiredDHCP(targetRoot)
		_ = os.Remove(filepath.Join(targetRoot, "etc/systemd/network/20-wired.network"))
	}
	return nil
}

func parseIPv4Prefix(maskStr string) (int, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(maskStr), "/")
	if s == "" {
		return 24, true
	}
	if !strings.Contains(s, ".") {
		bits, err := strconv.Atoi(s)
		if err == nil && bits >= 1 && bits <= 32 {
			return bits, true
		}
		return 0, false
	}
	ip := net.ParseIP(s)
	if ip == nil {
		return 0, false
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return 0, false
	}
	ones, bits := net.IPv4Mask(ip4[0], ip4[1], ip4[2], ip4[3]).Size()
	if bits != 32 || ones <= 0 {
		return 0, false
	}
	return ones, true
}

func netmaskToPrefix(maskStr string) int {
	if ones, ok := parseIPv4Prefix(maskStr); ok {
		return ones
	}
	return 24
}

func stepRemoveLiveUser(c *engineCtx) error {
	liveUser := strings.TrimSpace(c.plan.LiveMeta.LiveUser)
	if liveUser == "" || liveUser == c.plan.Login {
		return nil
	}
	if hasTargetBin(c.plan.TargetRoot, "userdel") {
		args := []string{"userdel"}
		if c.plan.HomePartition == "" {
			args = append(args, "-r")
		}
		args = append(args, liveUser)
		if err := c.chroot(args...); err != nil {
			c.logf("warning: userdel %s: %v", liveUser, err)
		}
		return nil
	}
	if hasTargetBin(c.plan.TargetRoot, "deluser") {
		args := []string{"deluser"}
		if c.plan.HomePartition == "" {
			args = append(args, "--remove-home")
		}
		args = append(args, liveUser)
		if err := c.chroot(args...); err != nil {
			c.logf("warning: deluser %s: %v", liveUser, err)
		}
	}
	return nil
}

func stepUsers(c *engineCtx) error {
	p := c.plan
	shell := "/bin/bash"
	if !pathExists(c.tpath("bin/bash")) && !pathExists(c.tpath("usr/bin/bash")) {
		if pathExists(c.tpath("bin/ash")) {
			shell = "/bin/ash"
		} else {
			shell = "/bin/sh"
		}
	}

	userHome := c.tpath("home", p.Login)
	homeExisted := pathExists(userHome)

	fullname := strings.TrimSpace(p.Fullname)
	if fullname == "" {
		fullname = p.Login
	}
	validGroups := filterExistingTargetGroups(c.tpath("etc/group"), p.Groups)

	if hasTargetBin(c.plan.TargetRoot, "useradd") {
		args := []string{"useradd"}
		if homeExisted {
			args = append(args, "-M")
		} else {
			args = append(args, "-m")
		}
		args = append(args, "-s", shell, "-c", fullname)
		if len(validGroups) > 0 {
			args = append(args, "-G", strings.Join(validGroups, ","))
		}
		args = append(args, p.Login)
		if err := c.chroot(args...); err != nil {
			return err
		}
	} else {
		// BusyBox adduser / addgroup fallback (minimal Alpine without the shadow package)
		args := []string{"adduser", "-D", "-s", shell, "-g", fullname}
		if homeExisted {
			args = append(args, "-H")
		}
		args = append(args, p.Login)
		if err := c.chroot(args...); err != nil {
			return err
		}
		for _, grp := range validGroups {
			_ = c.chroot("addgroup", p.Login, grp)
		}
	}

	if homeExisted {
		_ = c.chroot("chown", "-R", p.Login+":"+p.Login, "/home/"+p.Login)
	}

	rootPass := p.RootPass
	if rootPass == "" {
		rootPass = p.UserPass
	}

	// Set user and root passwords (chpasswd or native Go $6$ SHA-512 fallback)
	if err := c.setAccountPassword(p.Login, p.UserPass); err != nil {
		return err
	}
	if err := c.setAccountPassword("root", rootPass); err != nil {
		return err
	}

	return writeTargetHostname(c.plan.TargetRoot, p.Hostname)
}

func stepCloneHostname(c *engineCtx) error {
	if strings.TrimSpace(c.plan.Hostname) == "" {
		return nil
	}
	return writeTargetHostname(c.plan.TargetRoot, c.plan.Hostname)
}

func writeTargetHostname(targetRoot, hostname string) error {
	h := strings.TrimSpace(hostname)
	if h == "" {
		return nil
	}
	if err := os.WriteFile(filepath.Join(targetRoot, "etc/hostname"), []byte(h+"\n"), 0644); err != nil {
		return err
	}
	hosts := fmt.Sprintf("127.0.0.1\tlocalhost\n127.0.1.1\t%s\n\n::1\tlocalhost ip6-localhost ip6-loopback\n", h)
	return os.WriteFile(filepath.Join(targetRoot, "etc/hosts"), []byte(hosts), 0644)
}

func (c *engineCtx) setAccountPassword(username, plainPass string) error {
	if err := c.chrootInput(username+":"+plainPass+"\n", "chpasswd"); err == nil {
		return nil
	}
	// Pure Go stdlib fallback ($6$ SHA-512) directly on the target's /etc/shadow
	hash, err := sys.HashShadowPassword(plainPass)
	if err != nil {
		return err
	}
	shadowPath := c.tpath("etc/shadow")
	raw, err := os.ReadFile(shadowPath)
	if err != nil {
		return err
	}
	lines := strings.Split(string(raw), "\n")
	updated := false
	for i, ln := range lines {
		if strings.HasPrefix(ln, username+":") {
			fields := strings.Split(ln, ":")
			if len(fields) >= 2 {
				fields[1] = hash
				lines[i] = strings.Join(fields, ":")
				updated = true
				break
			}
		}
	}
	if !updated {
		return fmt.Errorf("account %s not found in %s", username, shadowPath)
	}
	return os.WriteFile(shadowPath, []byte(strings.Join(lines, "\n")), 0640)
}

func filterExistingTargetGroups(groupFile string, groups []string) []string {
	raw, err := os.ReadFile(groupFile)
	if err != nil {
		return nil
	}
	content := string(raw)
	seen := make(map[string]bool)
	var out []string
	for _, g := range groups {
		if g == "" || seen[g] {
			continue
		}
		if strings.HasPrefix(content, g+":") || strings.Contains(content, "\n"+g+":") {
			seen[g] = true
			out = append(out, g)
		}
	}
	return out
}

func stepDisplayManager(c *engineCtx) error {
	// Always remove stale live autologin configs before configuring (or disabling) the new user
	_ = os.Remove(c.tpath("etc/lightdm/lightdm.conf.d/99-eggs-autologin.conf"))
	_ = os.Remove(c.tpath("etc/sddm.conf.d/99-eggs-autologin.conf"))
	for _, gdm := range []string{"etc/gdm3/daemon.conf", "etc/gdm3/custom.conf", "etc/gdm/custom.conf"} {
		p := c.tpath(gdm)
		if raw, err := os.ReadFile(p); err == nil && strings.Contains(string(raw), "AutomaticLogin="+c.plan.LiveMeta.LiveUser) {
			_ = os.WriteFile(p, []byte("[daemon]\nAutomaticLoginEnable=false\n"), 0644)
		}
	}

	if !c.plan.Autologin {
		return nil
	}
	login := c.plan.Login

	if pathExists(c.tpath("etc/lightdm")) {
		dir := c.tpath("etc/lightdm/lightdm.conf.d")
		_ = os.MkdirAll(dir, 0755)
		conf := fmt.Sprintf("[Seat:*]\nautologin-user=%s\nautologin-user-timeout=0\n", login)
		_ = os.WriteFile(filepath.Join(dir, "90-autologin.conf"), []byte(conf), 0644)
	}

	if pathExists(c.tpath("usr/bin/sddm")) || pathExists(c.tpath("usr/share/sddm")) || pathExists(c.tpath("etc/sddm.conf.d")) {
		dir := c.tpath("etc/sddm.conf.d")
		_ = os.MkdirAll(dir, 0755)
		conf := fmt.Sprintf("[Autologin]\nUser=%s\nRelogin=false\n", login)
		_ = os.WriteFile(filepath.Join(dir, "autologin.conf"), []byte(conf), 0644)
	}

	for _, gdm := range []string{"etc/gdm3/daemon.conf", "etc/gdm3/custom.conf", "etc/gdm/custom.conf"} {
		p := c.tpath(gdm)
		if pathExists(p) {
			conf := fmt.Sprintf("[daemon]\nAutomaticLoginEnable=true\nAutomaticLogin=%s\n", login)
			_ = os.WriteFile(p, []byte(conf), 0644)
		}
	}
	return nil
}

func stepFinalizer(c *engineCtx) error {
	if err := c.ensureChrootVirtualMounts(); err != nil {
		return err
	}
	return FinalizeInstalledSystem(FinalizeOptions{
		TargetRoot:            c.plan.TargetRoot,
		TargetDevice:          c.plan.Device,
		DistroID:              c.plan.DistroID,
		InitramfsDriver:       c.plan.InitramfsDriverName,
		PreserveStaticNetwork: c.plan.NetType == "static" && strings.TrimSpace(c.plan.NetAddress) != "",
		Output:                c.log,
	})
}

func stepUmount(c *engineCtx) error {
	dispatchKrillCensus(c.plan)
	return sys.EternitDecontaminate(c.plan.TargetRoot)
}

func dispatchKrillCensus(plan *InstallPlan) {
	if plan == nil || plan.LiveMeta.Mode == sys.ModeCrypted || strings.TrimSpace(plan.TargetRoot) == "" {
		return
	}
	if alreadyDispatchedTargetCensus(plan.TargetRoot) {
		return
	}
	_, isCrypted, isClone := census.DetectLiveSourceMode(plan.UnpackSource)
	if isCrypted {
		return
	}
	parentID := census.DetectParentID(plan.TargetRoot)
	if parentID == "" {
		parentID = census.DetectParentIDFromSource(plan.UnpackSource)
	}
	census.Send(census.EventOptions{
		Action:      "sysinstall",
		EggsVersion: plan.AppVersion,
		Anonymous:   plan.Anonymous,
		Clone:       plan.LiveMeta.Mode == sys.ModeClone || isClone,
		TargetRoot:  plan.TargetRoot,
		TargetUser:  plan.Login,
		ParentID:    parentID,
	})
}

// DispatchSysinstallCensus sends the "sysinstall" census event before target unmounting
// in Calamares (`eggs sysinstall --finalize`), honoring --crypted, --anonymous, and idempotency.
// It refuses to dispatch if the installed target is not mounted or resolvable, preventing
// leaks of the live session's volatile machine-id or spurious sends on early GUI exit.
func DispatchSysinstallCensus(targetRoot string, squashPath string, appVersion string, anonymous bool) {
	resolvedRoot, err := ResolveTargetRoot(targetRoot)
	if err != nil || resolvedRoot == "" {
		return
	}
	if alreadyDispatchedTargetCensus(resolvedRoot) {
		return
	}
	sq := strings.TrimSpace(squashPath)
	if sq == "" {
		if found, err := FindSquashfsPath(); err == nil {
			sq = found
		}
	}
	meta := ReadLiveMetadata("/", sq)
	if meta.Mode == sys.ModeCrypted {
		return
	}
	_, isCrypted, isClone := census.DetectLiveSourceMode(sq)
	if isCrypted {
		return
	}
	parentID := census.DetectParentID(resolvedRoot)
	if parentID == "" {
		parentID = census.DetectParentIDFromSource(sq)
	}
	census.Send(census.EventOptions{
		Action:      "sysinstall",
		EggsVersion: appVersion,
		Anonymous:   anonymous,
		Clone:       meta.Mode == sys.ModeClone || isClone,
		TargetRoot:  resolvedRoot,
		ParentID:    parentID,
	})
}

func alreadyDispatchedTargetCensus(targetRoot string) bool {
	targetRoot = strings.TrimSpace(targetRoot)
	if targetRoot == "" {
		return false
	}
	censusPath := filepath.Join(targetRoot, "etc", "penguins-eggs.d", "census.json")
	rawCensus, err := os.ReadFile(censusPath)
	if err != nil {
		return false
	}
	var existing census.Payload
	if err := json.Unmarshal(rawCensus, &existing); err != nil || existing.Action != "sysinstall" || existing.UUID == "" {
		return false
	}
	for _, rel := range []string{"etc/machine-id", "var/lib/dbus/machine-id"} {
		if rawMID, mErr := os.ReadFile(filepath.Join(targetRoot, rel)); mErr == nil {
			mid := strings.TrimSpace(string(rawMID))
			if len(mid) == 32 && census.DeriveUUIDFromMachineID(mid) == existing.UUID {
				return true
			}
		}
	}
	return false
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
