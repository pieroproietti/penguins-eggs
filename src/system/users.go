package system

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	humanUIDMin = 1000
	humanUIDMax = 59999
)

// LiveUserOptions configura la creazione dell'utente live e la pulizia delle credenziali host.
type LiveUserOptions struct {
	Username string // Default: "live"
	Password string // Default: "evolution"
	Hostname string // Default: mantiene hostname host o "live"
}

// SanitizeLiveSystem ripulisce fstab, crypttab e file base in liveroot prima di generare initramfs/squashfs.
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

	// Rimuove hook OEM installer di openKylin dal filesystem live
	_ = os.Remove(filepath.Join(etcDir, "grub.d", "42_openkylin_multiboot"))
	_ = os.RemoveAll(filepath.Join(etcDir, "openkylin-installer"))

	// Evita prompt interattivi di systemd-firstboot su sistemi minimali (naked)
	localtime := filepath.Join(etcDir, "localtime")
	if _, err := os.Lstat(localtime); os.IsNotExist(err) {
		_ = os.Symlink("/usr/share/zoneinfo/UTC", localtime)
	}

	if !regularFileExists(filepath.Join(etcDir, "default", "locale")) && !regularFileExists(filepath.Join(etcDir, "locale.conf")) {
		_ = os.WriteFile(filepath.Join(etcDir, "locale.conf"), []byte("LANG=C.UTF-8\n"), 0644)
	}

	hostnamePath := filepath.Join(etcDir, "hostname")
	if hostname != "" {
		if err := os.WriteFile(hostnamePath, []byte(hostname+"\n"), 0644); err != nil {
			return err
		}
	} else if !regularFileExists(hostnamePath) {
		if err := os.WriteFile(hostnamePath, []byte("live\n"), 0644); err != nil {
			return err
		}
	}

	return nil
}

// ConfigureStandardLiveUser rimuove gli utenti umani dell'host da /etc/{passwd,shadow,group,gshadow,subuid,subgid},
// inietta l'utente live (UID/GID 1000) con home popolata da /etc/skel, abilita sudo NOPASSWD e autologin (TTY + GUI).
func ConfigureStandardLiveUser(liveRoot string, opts LiveUserOptions) error {
	user := strings.TrimSpace(opts.Username)
	if user == "" {
		user = "live"
	}
	pass := opts.Password
	if pass == "" {
		pass = "evolution"
	}

	passHash, err := HashShadowPassword(pass)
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

	// 1. Sanitizza file account rimuovendo gli utenti umani dell'host (1000..59999)
	keptUsers, err := filterIDRangeFile(passwdPath, humanUIDMin, humanUIDMax, user)
	if err != nil {
		return fmt.Errorf("sanitizzazione passwd: %w", err)
	}
	keptGroups, err := filterIDRangeFile(groupPath, humanUIDMin, humanUIDMax, user)
	if err != nil {
		return fmt.Errorf("sanitizzazione group: %w", err)
	}
	if err := filterByAllowedNames(shadowPath, keptUsers, 0640); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("sanitizzazione shadow: %w", err)
	}
	if err := filterByAllowedNames(gshadowPath, keptGroups, 0640); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("sanitizzazione gshadow: %w", err)
	}
	_ = filterByAllowedNames(subuidPath, keptUsers, 0644)
	_ = filterByAllowedNames(subgidPath, keptUsers, 0644)

	// 2. Aggiunge l'utente live (1000:1000) e allinea eventuale password di root se abilitata sull'host
	shell := "/bin/bash"
	if !regularFileExists(filepath.Join(liveRoot, "bin/bash")) && !regularFileExists(filepath.Join(liveRoot, "usr/bin/bash")) {
		shell = "/bin/sh"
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
	if regularFileExists(gshadowPath) {
		_ = appendLine(gshadowPath, fmt.Sprintf("%s:!::", user), 0640)
	}

	if err := syncRootPasswordIfEnabled(shadowPath, passHash); err != nil {
		return err
	}

	// 3. Iscrive l'utente live ai gruppi standard presenti nella distro
	standardGroups := []string{
		"sudo", "wheel", "adm", "dialout", "cdrom", "floppy",
		"audio", "dip", "video", "plugdev", "netdev", "users", "lpadmin",
	}
	if err := addUserToExistingGroups(groupPath, user, standardGroups); err != nil {
		return err
	}

	// 4. Crea /home/<user> popolandola da /etc/skel con permessi 1000:1000
	liveHome := filepath.Join(liveRoot, homeRel)
	_ = os.RemoveAll(liveHome)
	if err := os.MkdirAll(liveHome, 0755); err != nil {
		return err
	}
	skelDir := filepath.Join(etcDir, "skel")
	if info, err := os.Stat(skelDir); err == nil && info.IsDir() {
		if err := copyTreePreserving(skelDir, liveHome); err != nil {
			return fmt.Errorf("popolamento home da /etc/skel: %w", err)
		}
	}
	_ = chownRecursive(liveHome, 1000, 1000)

	// 5. Sudoers NOPASSWD per la sessione live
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

	// 6. Autologin su console TTY1 (fondamentale per Debian naked!) e Display Manager se installato
	if err := configureAutologin(liveRoot, user); err != nil {
		return err
	}

	return nil
}

// filterIDRangeFile rimuove le righe il cui 3° campo (UID/GID) cade in [minID..maxID]
// o il cui nome coincide già con targetName, restituendo l'insieme dei nomi mantenuti.
func filterIDRangeFile(path string, minID, maxID int, targetName string) (map[string]bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	kept := make(map[string]bool)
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
			continue
		}
		id, convErr := strconv.Atoi(fields[2])
		if convErr == nil && id >= minID && id <= maxID {
			continue
		}
		kept[name] = true
		out = append(out, line)
	}

	content := strings.Join(out, "\n") + "\n"
	return kept, os.WriteFile(path, []byte(content), 0644)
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

// syncRootPasswordIfEnabled sostituisce l'hash di root con quello dell'utente live
// solo se root aveva già una password attiva (inizia con "$"), lasciandolo bloccato
// sulle distro sudo-only (es. Ubuntu).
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
	// 1. Systemd TTY1 getty autologin (sistemi naked / CLI)
	agettyBin := "/sbin/agetty"
	if regularFileExists(filepath.Join(liveRoot, "usr/sbin/agetty")) {
		agettyBin = "/usr/sbin/agetty"
	}
	gettyDropinDir := filepath.Join(liveRoot, "etc/systemd/system/getty@tty1.service.d")
	if err := os.MkdirAll(gettyDropinDir, 0755); err != nil {
		return err
	}
	gettyConf := fmt.Sprintf("[Service]\nExecStart=\nExecStart=-%s --autologin %s --noclear %%I $TERM\n", agettyBin, user)
	if err := os.WriteFile(filepath.Join(gettyDropinDir, "autologin.conf"), []byte(gettyConf), 0644); err != nil {
		return err
	}

	// 2. SysVinit /etc/inittab (es. Devuan naked)
	inittabPath := filepath.Join(liveRoot, "etc/inittab")
	if raw, err := os.ReadFile(inittabPath); err == nil {
		lines := strings.Split(string(raw), "\n")
		for i, ln := range lines {
			if strings.HasPrefix(ln, "1:2345:respawn:") && strings.Contains(ln, "getty") && !strings.Contains(ln, "--autologin") {
				lines[i] = fmt.Sprintf("1:2345:respawn:%s --autologin %s 38400 tty1", agettyBin, user)
			}
		}
		_ = os.WriteFile(inittabPath, []byte(strings.Join(lines, "\n")), 0644)
	}

	// 3. LightDM (se presente)
	lightdmDir := filepath.Join(liveRoot, "etc/lightdm")
	if info, err := os.Stat(lightdmDir); err == nil && info.IsDir() {
		confDir := filepath.Join(lightdmDir, "lightdm.conf.d")
		_ = os.MkdirAll(confDir, 0755)
		content := fmt.Sprintf("[Seat:*]\nautologin-user=%s\nautologin-user-timeout=0\n", user)
		_ = os.WriteFile(filepath.Join(confDir, "99-eggs-autologin.conf"), []byte(content), 0644)
	}

	// 4. SDDM (se presente)
	if info, err := os.Stat(filepath.Join(liveRoot, "usr/share/sddm")); err == nil && info.IsDir() {
		sddmDir := filepath.Join(liveRoot, "etc/sddm.conf.d")
		_ = os.MkdirAll(sddmDir, 0755)
		session := detectFirstXSession(liveRoot)
		content := fmt.Sprintf("[Autologin]\nUser=%s\nSession=%s\nRelogin=false\n", user, session)
		_ = os.WriteFile(filepath.Join(sddmDir, "99-eggs-autologin.conf"), []byte(content), 0644)
	}

	// 5. GDM3 / GDM (se presente)
	for _, gdmRel := range []string{"etc/gdm3/daemon.conf", "etc/gdm3/custom.conf", "etc/gdm/custom.conf"} {
		gdmPath := filepath.Join(liveRoot, gdmRel)
		if regularFileExists(gdmPath) {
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
