package ovary

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"penguins-eggs/src/sys"
)

const (
	humanUIDMin = 1000
	humanUIDMax = 59999
)

// LiveUserOptions configures live user creation and host credential cleanup.
type LiveUserOptions struct {
	Username string // Default: "live"
	Password string // Default: "evolution"
	Hostname string // Default: keeps host hostname or "live"
}

// WriteSquashfsExcludeFile generates the exclusion file (-ef) for mksquashfs inside workDir,
// excluding pseudo-filesystems, unique host identities, package/container caches,
// the workspace itself, and any external build paths (e.g. --target-dir / --output under /home)
// to prevent infinite recursion when packing liveroot.
func WriteSquashfsExcludeFile(workDir string, mode sys.RemasterMode, extraBuildPaths ...string) (string, error) {
	cleanWork, err := sys.ValidateWorkDir(workDir)
	if err != nil {
		return "", err
	}

	relWork := strings.TrimPrefix(cleanWork, "/")

	excludes := []string{
		// 1. Virtual filesystems and temporary directories
		// Exclude top-level virtual/mountpoint directories themselves so single-pass
		// mksquashfs -p pseudo-definitions recreate them empty with canonical permissions.
		"dev",
		"proc",
		"sys",
		"run",
		"tmp",
		"var/tmp/*",
		"var/tmp/.??*",
		"mnt",
		"media",
		"lost+found",

		// 2. Self-exclusion of the build area (prevents recursion over squashfs/ISO/overlay)
		relWork,
		filepath.Join(relWork, "*"),
		filepath.Join(relWork, ".overlay") + "/*",
		filepath.Join(relWork, "isodir") + "/*",
		filepath.Join(relWork, "liveroot"),

		// 3. Hardware, network, and machine identity state (regenerated at live boot)
		"boot/efi/EFI",
		"boot/eggs-initrd.img",
		"boot/eggs-initrd-luks.img",
		"boot/initramfs-0-rescue-*.img",
		"boot/vmlinuz-0-rescue-*",
		"etc/mtab",
		"etc/machine-id",
		"var/lib/dbus/machine-id",
		"var/lib/systemd/random-seed",
		"etc/penguins-eggs.d/.census_id",
		"etc/penguins-eggs.d/census.json",
		"etc/resolv.conf",
		"etc/adjtime",
		"etc/udev/rules.d/70-persistent-cd.rules",
		"etc/udev/rules.d/70-persistent-net.rules",
		"var/lib/NetworkManager/secret_key",
		"var/lib/NetworkManager/*.lease",
		"var/lib/NetworkManager/timestamps",
		"var/lib/systemd/network/*",
		"etc/ssh/ssh_host_*",
		"etc/rc*.d/*cryptdisks*",
		"etc/dracut.conf.d/calamares-luks.conf",
		"etc/selinux/.relabelled",
		"etc/selinux/.autorelabel",
		".autorelabel",
		"crypto_keyfile.bin",
		"etc/grub.d/42_openkylin_multiboot",
		"etc/openkylin-installer",
		"etc/openkylin-installer/*",
		"swapfile",

		// 4. Package manager caches and volatile logs
		"var/cache/apt/archives/*",
		"var/cache/apt/*.bin",
		"var/lib/apt/lists/*",
		"var/cache/pacman/pkg/*",
		"var/lib/pacman/sync/*",
		"var/cache/dnf/*",
		"var/cache/libdnf5/*",
		"var/cache/zypp/*",
		"var/cache/PackageKit/*",
		"var/cache/penguins-eggs/*",
		"var/log/journal/*",
		"var/lib/dhcp/*",
		"var/mail/*",
		"var/spool/mail/*",

		// 5. Heavy container / VM storage on the host
		"var/lib/docker/*",
		"var/lib/containerd/*",
		"var/lib/containers/*",
		"var/lib/lxc/*",
		"var/lib/lxd/*",
		"var/lib/machines/*",
		"var/lib/libvirt/images/*",
		"var/lib/snapd/cache/*",
	}

	// Exclude external --target-dir / isodir / --output paths when located under /home
	// (or other trees visible inside liveroot) to prevent recursive SquashFS packing in --clone/--crypted mode.
	excludes = append(excludes, collectExternalBuildExcludes(cleanWork, extraBuildPaths...)...)

	// Additional swap files declared in the host's /etc/fstab
	excludes = append(excludes, detectHostSwapFiles("/etc/fstab")...)

	// Custom patterns defined by the user in /etc/penguins-eggs.d/custom.exclude.list
	excludes = append(excludes, readCustomExcludeFile("/etc/penguins-eggs.d/custom.exclude.list")...)

	if mode != sys.ModeClone && mode != sys.ModeCrypted {
		excludes = append(excludes,
			"etc/NetworkManager/system-connections/*",
			"root/*",
			"root/.??*",
		)
	} else {
		excludes = append(excludes,
			"root/.bash_history",
			"root/.zsh_history",
			"root/.cache",
		)
	}

	outPath := filepath.Join(cleanWork, "excludes.list")
	content := strings.Join(excludes, "\n") + "\n"
	if err := os.WriteFile(outPath, []byte(content), 0644); err != nil {
		return "", err
	}
	return outPath, nil
}

func collectExternalBuildExcludes(cleanWork string, extraBuildPaths ...string) []string {
	seen := make(map[string]bool)
	var extra []string
	addExclude := func(rel string) {
		rel = strings.TrimPrefix(filepath.ToSlash(filepath.Clean(rel)), "/")
		if rel == "" || rel == "." || seen[rel] {
			return
		}
		seen[rel] = true
		extra = append(extra, rel)
	}

	for _, raw := range extraBuildPaths {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		absPath := trimmed
		if !filepath.IsAbs(absPath) {
			if resolved, err := filepath.Abs(absPath); err == nil {
				absPath = resolved
			}
		}
		cleanP := filepath.Clean(absPath)
		if cleanP == "/" || cleanP == cleanWork || strings.HasPrefix(cleanP, cleanWork+"/") {
			continue
		}
		if !strings.HasPrefix(cleanP, "/home/") {
			continue
		}

		relP := strings.TrimPrefix(cleanP, "/")
		// Do not wipe a user's entire /home/<user> directory in --clone mode if --target-dir=/home/<user>;
		// instead exclude its isodir staging subdirectory while specific .iso output files are excluded directly.
		relParts := strings.Split(relP, "/")
		isDirectUserHome := len(relParts) == 2 && !strings.HasSuffix(strings.ToLower(relP), ".iso")
		if isDirectUserHome {
			isoSub := filepath.ToSlash(filepath.Join(relP, "isodir"))
			addExclude(isoSub)
			addExclude(isoSub + "/*")
			continue
		}

		addExclude(relP)
		isFileLike := strings.HasSuffix(strings.ToLower(relP), ".iso")
		if st, err := os.Stat(cleanP); err == nil {
			isFileLike = !st.IsDir()
		}
		if !isFileLike {
			addExclude(relP + "/*")
		}
	}
	return extra
}

func detectHostSwapFiles(fstabPath string) []string {
	f, err := os.Open(fstabPath)
	if err != nil {
		return nil
	}
	defer f.Close()

	var swaps []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[2] == "swap" && strings.HasPrefix(fields[0], "/") && !strings.HasPrefix(fields[0], "/dev/") {
			swaps = append(swaps, strings.TrimPrefix(fields[0], "/"))
		}
	}
	return swaps
}

func readCustomExcludeFile(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var custom []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		custom = append(custom, strings.TrimPrefix(line, "/"))
	}
	return custom
}

// SanitizeLiveSystem cleans fstab, crypttab, and base files in liveroot before generating initramfs/squashfs.
func SanitizeLiveSystem(liveRoot string, hostname string) error {
	etcDir := filepath.Join(liveRoot, "etc")
	if err := os.MkdirAll(etcDir, 0755); err != nil {
		return err
	}

	if err := os.WriteFile(filepath.Join(etcDir, "fstab"), []byte("# UNCONFIGURED FSTAB FOR LIVE SYSTEM\n"), 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(etcDir, "crypttab"), []byte("# UNCONFIGURED CRYPTTAB FOR LIVE SYSTEM\n"), 0644); err != nil {
		return err
	}

	// Remove openKylin OEM installer hook and Calamares/Garuda host-specific LUKS drop-in
	_ = os.Remove(filepath.Join(etcDir, "grub.d", "42_openkylin_multiboot"))
	_ = os.RemoveAll(filepath.Join(etcDir, "openkylin-installer"))
	_ = os.Remove(filepath.Join(etcDir, "dracut.conf.d", "calamares-luks.conf"))

	// Prevent interactive systemd-firstboot prompts on minimal (naked) systems
	localtime := filepath.Join(etcDir, "localtime")
	if _, err := os.Lstat(localtime); os.IsNotExist(err) {
		_ = os.Symlink("/usr/share/zoneinfo/UTC", localtime)
	}

	if !sys.RegularFileExists(filepath.Join(etcDir, "default", "locale")) && !sys.RegularFileExists(filepath.Join(etcDir, "locale.conf")) {
		_ = os.WriteFile(filepath.Join(etcDir, "locale.conf"), []byte("LANG=C.UTF-8\n"), 0644)
	}

	hostnamePath := filepath.Join(etcDir, "hostname")
	if hostname != "" {
		if err := os.WriteFile(hostnamePath, []byte(hostname+"\n"), 0644); err != nil {
			return err
		}
	} else if !sys.RegularFileExists(hostnamePath) {
		if err := os.WriteFile(hostnamePath, []byte("live\n"), 0644); err != nil {
			return err
		}
	}

	if err := sys.ConfigureWiredNetwork(liveRoot); err != nil {
		return fmt.Errorf("configure live network: %w", err)
	}

	if err := writeLiveConfigOverrideIfInstalled(liveRoot, ""); err != nil {
		return fmt.Errorf("configure live-config overrides: %w", err)
	}

	return nil
}

// ConfigureStandardLiveUser removes human host users from /etc/{passwd,shadow,group,gshadow,subuid,subgid},
// injects the live user (UID/GID 1000) with a home directory populated from /etc/skel, and enables NOPASSWD sudo and autologin (TTY + GUI).
func ConfigureStandardLiveUser(liveRoot string, opts LiveUserOptions) error {
	user := strings.TrimSpace(opts.Username)
	if user == "" {
		user = "live"
	}
	if err := sys.ValidatePosixUsername(user); err != nil {
		return err
	}
	pass := opts.Password
	if pass == "" {
		pass = "evolution"
	}

	passHash, err := sys.HashShadowPassword(pass)
	if err != nil {
		return err
	}

	etcDir := filepath.Join(liveRoot, "etc")
	passwdPath := filepath.Join(etcDir, "passwd")
	shadowPath := filepath.Join(etcDir, "shadow")
	groupPath := filepath.Join(etcDir, "group")
	gshadowPath := filepath.Join(etcDir, "gshadow")
	subuidPath := filepath.Join(etcDir, "subuid")
	subgidPath := filepath.Join(etcDir, "subgid")

	// 1. Sanitize account files by removing human host users (1000..59999)
	keptUsers, removedUsers, err := filterIDRangeFile(passwdPath, humanUIDMin, humanUIDMax, user)
	if err != nil {
		return fmt.Errorf("sanitize passwd: %w", err)
	}
	keptGroups, _, err := filterIDRangeFile(groupPath, humanUIDMin, humanUIDMax, user)
	if err != nil {
		return fmt.Errorf("sanitize group: %w", err)
	}
	if err := scrubUsersFromGroupMembers(groupPath, removedUsers); err != nil {
		return fmt.Errorf("scrub group members: %w", err)
	}
	if err := filterByAllowedNames(shadowPath, keptUsers, 0640); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("sanitize shadow: %w", err)
	}
	if err := filterByAllowedNames(gshadowPath, keptGroups, 0640); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("sanitize gshadow: %w", err)
	}
	if err := scrubUsersFromGShadowMembers(gshadowPath, removedUsers); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("scrub gshadow members: %w", err)
	}
	_ = filterByAllowedNames(subuidPath, keptUsers, 0644)
	_ = filterByAllowedNames(subgidPath, keptUsers, 0644)

	// 2. Add the live user (1000:1000) and sync the root password if enabled on the host
	shell := "/bin/bash"
	if !sys.FileExists(liveRoot, "bin/bash") && !sys.FileExists(liveRoot, "usr/bin/bash") {
		if sys.FileExists(liveRoot, "bin/ash") {
			shell = "/bin/ash"
		} else {
			shell = "/bin/sh"
		}
	}
	homeRel := filepath.Join("home", user)

	if err := appendLine(passwdPath, fmt.Sprintf("%s:x:1000:1000:Live User:/%s:%s", user, homeRel, shell), 0644); err != nil {
		return err
	}
	if err := appendLine(groupPath, fmt.Sprintf("%s:x:1000:", user), 0644); err != nil {
		return err
	}
	if err := appendLine(shadowPath, fmt.Sprintf("%s:%s:19750:0:99999:7:::", user, passHash), 0640); err != nil {
		return err
	}
	if sys.RegularFileExists(gshadowPath) {
		_ = appendLine(gshadowPath, fmt.Sprintf("%s:!::", user), 0640)
	}

	if err := syncRootPasswordIfEnabled(shadowPath, passHash); err != nil {
		return err
	}

	// 3. Add the live user to standard distro groups
	standardGroups := []string{
		"sudo", "wheel", "adm", "dialout", "cdrom", "floppy",
		"audio", "dip", "video", "plugdev", "netdev", "users", "lpadmin",
	}
	if err := addUserToExistingGroups(groupPath, user, standardGroups); err != nil {
		return err
	}

	// 4. Create /home/<user> populated from /etc/skel with 1000:1000 ownership
	liveHome := filepath.Join(liveRoot, homeRel)
	_ = os.RemoveAll(liveHome)
	if err := os.MkdirAll(liveHome, 0755); err != nil {
		return err
	}
	skelDir := filepath.Join(etcDir, "skel")
	if info, err := os.Stat(skelDir); err == nil && info.IsDir() {
		if err := sys.CopyTreePreserving(skelDir, liveHome); err != nil {
			return fmt.Errorf("populate home from /etc/skel: %w", err)
		}
	}
	_ = chownRecursive(liveHome, 1000, 1000)

	// 5. NOPASSWD sudoers for the live session
	sudoersDir := filepath.Join(etcDir, "sudoers.d")
	if err := os.MkdirAll(sudoersDir, 0755); err != nil {
		return err
	}
	sudoersContent := fmt.Sprintf(
		"Defaults env_keep += \"DISPLAY XAUTHORITY WAYLAND_DISPLAY XDG_RUNTIME_DIR\"\n%s ALL=(ALL) NOPASSWD:ALL\n%%sudo ALL=(ALL) NOPASSWD:ALL\n%%wheel ALL=(ALL) NOPASSWD:ALL\n",
		user,
	)
	if err := os.WriteFile(filepath.Join(sudoersDir, "99-live"), []byte(sudoersContent), 0440); err != nil {
		return err
	}

	// NOPASSWD doas support for Alpine Linux / systems with OpenDoas
	if sys.FileExists(liveRoot, "usr/bin/doas") || sys.FileExists(liveRoot, "etc/doas.conf") {
		doasDir := filepath.Join(etcDir, "doas.d")
		if err := os.MkdirAll(doasDir, 0755); err == nil {
			doasContent := fmt.Sprintf("permit nopass %s\npermit nopass :wheel\n", user)
			_ = os.WriteFile(filepath.Join(doasDir, "99-live.conf"), []byte(doasContent), 0600)
		}
	}

	// 6. Autologin on TTY1 console (essential for naked Debian!) and Display Manager if installed
	if err := configureAutologin(liveRoot, user); err != nil {
		return err
	}

	if err := writeLiveConfigOverrideIfInstalled(liveRoot, user); err != nil {
		return fmt.Errorf("configure live-config overrides: %w", err)
	}

	return nil
}

func hasLiveConfigInstalled(liveRoot string) bool {
	for _, rel := range []string{
		"usr/bin/live-config",
		"bin/live-config",
		"usr/lib/live/config",
		"lib/live/config",
	} {
		if _, err := os.Stat(filepath.Join(liveRoot, rel)); err == nil {
			return true
		}
	}
	return false
}

// writeLiveConfigOverrideIfInstalled writes /etc/live/config.conf.d/zz-eggs-live.conf when
// Debian's live-config package is installed in liveRoot (e.g. Debian Live, LMDE, Kali, Sparky,
// Devuan Live), preventing live-config from clobbering the remastered /etc/hostname, configured
// or cloned users/passwords, sudoers, TTY/DM autologin, locale, timezone, and keyboard.
// When liveUser is empty (clone/crypted mode), polkit and debconf components are skipped too.
func writeLiveConfigOverrideIfInstalled(liveRoot, liveUser string) error {
	if !hasLiveConfigInstalled(liveRoot) {
		return nil
	}

	host := readFirstEtcHostname(liveRoot)
	noComponents := []string{
		"hostname",
		"user-setup",
		"sudo",
		"locales",
		"locales-all",
		"tzdata",
		"keyboard-configuration",
		"gdm3",
		"kdm",
		"lightdm",
		"lxdm",
		"nodm",
		"slim",
		"sddm",
		"xinit",
		"systemd",
		"sysvinit",
	}
	if strings.TrimSpace(liveUser) == "" {
		noComponents = append(noComponents, "debconf", "polkit")
	}

	var sb strings.Builder
	sb.WriteString("# Generated by penguins-eggs produce (removed on disk install)\n")
	if host != "" {
		sb.WriteString(fmt.Sprintf("LIVE_HOSTNAME=%q\n", host))
	}
	if strings.TrimSpace(liveUser) != "" {
		sb.WriteString(fmt.Sprintf("LIVE_USERNAME=%q\n", strings.TrimSpace(liveUser)))
	}
	sb.WriteString(fmt.Sprintf("LIVE_CONFIG_NOCOMPONENTS=%q\n", strings.Join(noComponents, ",")))

	confDir := filepath.Join(liveRoot, "etc/live/config.conf.d")
	if err := os.MkdirAll(confDir, 0755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(confDir, "zz-eggs-live.conf"), []byte(sb.String()), 0644)
}

func readFirstEtcHostname(rootDir string) string {
	raw, err := os.ReadFile(filepath.Join(rootDir, "etc/hostname"))
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || trimmed == "(none)" {
			continue
		}
		return trimmed
	}
	return ""
}

func filterIDRangeFile(path string, minID, maxID int, targetName string) (map[string]bool, map[string]bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}

	kept := make(map[string]bool)
	removed := make(map[string]bool)
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, ":")
		if len(fields) < 3 {
			out = append(out, line)
			continue
		}
		name := fields[0]
		if name == targetName {
			removed[name] = true
			continue
		}
		id, convErr := strconv.Atoi(fields[2])
		if convErr == nil && id >= minID && id <= maxID {
			removed[name] = true
			continue
		}
		kept[name] = true
		out = append(out, line)
	}

	content := strings.Join(out, "\n") + "\n"
	return kept, removed, os.WriteFile(path, []byte(content), 0644)
}

func filterCSVUsers(csv string, excluded map[string]bool) string {
	if csv == "" || len(excluded) == 0 {
		return csv
	}
	parts := strings.Split(csv, ",")
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" || excluded[trimmed] {
			continue
		}
		kept = append(kept, trimmed)
	}
	return strings.Join(kept, ",")
}

func scrubUsersFromGroupMembers(groupPath string, removed map[string]bool) error {
	if len(removed) == 0 {
		return nil
	}
	raw, err := os.ReadFile(groupPath)
	if err != nil {
		return err
	}
	lines := strings.Split(string(raw), "\n")
	changed := false
	for i, line := range lines {
		if line == "" {
			continue
		}
		fields := strings.Split(line, ":")
		if len(fields) < 4 || fields[3] == "" {
			continue
		}
		filtered := filterCSVUsers(fields[3], removed)
		if filtered != fields[3] {
			fields[3] = filtered
			lines[i] = strings.Join(fields, ":")
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return os.WriteFile(groupPath, []byte(strings.Join(lines, "\n")), 0644)
}

func scrubUsersFromGShadowMembers(gshadowPath string, removed map[string]bool) error {
	if len(removed) == 0 {
		return nil
	}
	raw, err := os.ReadFile(gshadowPath)
	if err != nil {
		return err
	}
	lines := strings.Split(string(raw), "\n")
	changed := false
	for i, line := range lines {
		if line == "" {
			continue
		}
		fields := strings.Split(line, ":")
		if len(fields) < 4 {
			continue
		}
		newAdmins := filterCSVUsers(fields[2], removed)
		newMembers := filterCSVUsers(fields[3], removed)
		if newAdmins != fields[2] || newMembers != fields[3] {
			fields[2] = newAdmins
			fields[3] = newMembers
			lines[i] = strings.Join(fields, ":")
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if err := os.WriteFile(gshadowPath, []byte(strings.Join(lines, "\n")), 0640); err != nil {
		return err
	}
	return os.Chmod(gshadowPath, 0640)
}

func filterByAllowedNames(path string, allowed map[string]bool, perm os.FileMode) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" {
			continue
		}
		name := strings.SplitN(line, ":", 2)[0]
		if allowed[name] {
			out = append(out, line)
		}
	}

	content := ""
	if len(out) > 0 {
		content = strings.Join(out, "\n") + "\n"
	}
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		return err
	}
	return os.Chmod(path, perm)
}

func appendLine(path, line string, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, perm)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteString(line + "\n"); err != nil {
		return err
	}
	return os.Chmod(path, perm)
}

func syncRootPasswordIfEnabled(shadowPath, passHash string) error {
	raw, err := os.ReadFile(shadowPath)
	if err != nil {
		return nil
	}
	lines := strings.Split(string(raw), "\n")
	changed := false
	for i, line := range lines {
		if strings.HasPrefix(line, "root:$") {
			fields := strings.Split(line, ":")
			if len(fields) >= 2 {
				fields[1] = passHash
				lines[i] = strings.Join(fields, ":")
				changed = true
			}
		}
	}
	if !changed {
		return nil
	}
	if err := os.WriteFile(shadowPath, []byte(strings.Join(lines, "\n")), 0640); err != nil {
		return err
	}
	return os.Chmod(shadowPath, 0640)
}

func addUserToExistingGroups(groupPath, username string, targetGroups []string) error {
	raw, err := os.ReadFile(groupPath)
	if err != nil {
		return err
	}
	wanted := make(map[string]bool, len(targetGroups))
	for _, g := range targetGroups {
		wanted[g] = true
	}

	lines := strings.Split(string(raw), "\n")
	for i, line := range lines {
		if line == "" {
			continue
		}
		fields := strings.Split(line, ":")
		if len(fields) < 4 || !wanted[fields[0]] {
			continue
		}
		members := []string{}
		if fields[3] != "" {
			members = strings.Split(fields[3], ",")
		}
		already := false
		for _, m := range members {
			if m == username {
				already = true
				break
			}
		}
		if !already {
			members = append(members, username)
			fields[3] = strings.Join(members, ",")
			lines[i] = strings.Join(fields, ":")
		}
	}
	return os.WriteFile(groupPath, []byte(strings.Join(lines, "\n")), 0644)
}

func chownRecursive(root string, uid, gid int) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		_ = os.Lchown(path, uid, gid)
		return nil
	})
}

func configureAutologin(liveRoot, user string) error {
	hasAgetty := false
	agettyBin := "/sbin/agetty"
	if sys.FileExists(liveRoot, "usr/sbin/agetty") {
		agettyBin = "/usr/sbin/agetty"
		hasAgetty = true
	} else if sys.FileExists(liveRoot, "sbin/agetty") {
		hasAgetty = true
	}
	gettyDropinDir := filepath.Join(liveRoot, "etc/systemd/system/getty@tty1.service.d")
	if err := os.MkdirAll(gettyDropinDir, 0755); err != nil {
		return err
	}
	gettyConf := fmt.Sprintf("[Service]\nExecStart=\nExecStart=-%s --autologin %s --noclear %%I $TERM\n", agettyBin, user)
	if err := os.WriteFile(filepath.Join(gettyDropinDir, "autologin.conf"), []byte(gettyConf), 0644); err != nil {
		return err
	}

	inittabPath := filepath.Join(liveRoot, "etc/inittab")
	if raw, err := os.ReadFile(inittabPath); err == nil {
		lines := strings.Split(string(raw), "\n")
		changed := false
		needBusyboxWrapper := false
		for i, ln := range lines {
			// SysVinit / Devuan: 1:2345:respawn:/sbin/getty 38400 tty1
			if strings.HasPrefix(ln, "1:2345:respawn:") && strings.Contains(ln, "getty") && !strings.Contains(ln, "--autologin") {
				lines[i] = fmt.Sprintf("1:2345:respawn:%s --autologin %s 38400 tty1", agettyBin, user)
				changed = true
				continue
			}
			// BusyBox init / Alpine OpenRC: tty1::respawn:/sbin/getty 38400 tty1
			if strings.HasPrefix(ln, "tty1::respawn:") && strings.Contains(ln, "getty") &&
				!strings.Contains(ln, "--autologin") && !strings.Contains(ln, "eggs-autologin") {
				if hasAgetty {
					lines[i] = fmt.Sprintf("tty1::respawn:%s --autologin %s 38400 tty1", agettyBin, user)
				} else {
					lines[i] = "tty1::respawn:/sbin/getty -n -l /usr/local/sbin/eggs-autologin 38400 tty1"
					needBusyboxWrapper = true
				}
				changed = true
			}
		}
		if needBusyboxWrapper {
			wrapperPath := filepath.Join(liveRoot, "usr/local/sbin/eggs-autologin")
			if err := os.MkdirAll(filepath.Dir(wrapperPath), 0755); err == nil {
				wrapperBody := fmt.Sprintf("#!/bin/sh\nexec /bin/login -f %s\n", user)
				_ = os.WriteFile(wrapperPath, []byte(wrapperBody), 0755)
			}
		}
		if changed {
			_ = os.WriteFile(inittabPath, []byte(strings.Join(lines, "\n")), 0644)
		}
	}

	lightdmDir := filepath.Join(liveRoot, "etc/lightdm")
	if info, err := os.Stat(lightdmDir); err == nil && info.IsDir() {
		confDir := filepath.Join(lightdmDir, "lightdm.conf.d")
		_ = os.MkdirAll(confDir, 0755)
		content := fmt.Sprintf("[Seat:*]\nautologin-user=%s\nautologin-user-timeout=0\n", user)
		_ = os.WriteFile(filepath.Join(confDir, "99-eggs-autologin.conf"), []byte(content), 0644)
	}

	if info, err := os.Stat(filepath.Join(liveRoot, "usr/share/sddm")); err == nil && info.IsDir() {
		sddmDir := filepath.Join(liveRoot, "etc/sddm.conf.d")
		_ = os.MkdirAll(sddmDir, 0755)
		session := detectFirstXSession(liveRoot)
		content := fmt.Sprintf("[Autologin]\nUser=%s\nSession=%s\nRelogin=false\n", user, session)
		_ = os.WriteFile(filepath.Join(sddmDir, "99-eggs-autologin.conf"), []byte(content), 0644)
	}

	for _, gdmRel := range []string{"etc/gdm3/daemon.conf", "etc/gdm3/custom.conf", "etc/gdm/custom.conf"} {
		gdmPath := filepath.Join(liveRoot, gdmRel)
		if sys.RegularFileExists(gdmPath) {
			gdmConf := fmt.Sprintf("[daemon]\nAutomaticLoginEnable=true\nAutomaticLogin=%s\n", user)
			_ = os.WriteFile(gdmPath, []byte(gdmConf), 0644)
		}
	}

	return nil
}

func detectFirstXSession(liveRoot string) string {
	for _, dir := range []string{"usr/share/wayland-sessions", "usr/share/xsessions"} {
		matches, _ := filepath.Glob(filepath.Join(liveRoot, dir, "*.desktop"))
		if len(matches) > 0 {
			return strings.TrimSuffix(filepath.Base(matches[0]), ".desktop")
		}
	}
	return ""
}
