package tools

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
)

// sensitiveSkelRelPaths lists user-home-relative directories and files containing browser
// profiles, credentials, private keys, tokens, or session state that must NEVER be copied to /etc/skel.
var sensitiveSkelRelPaths = map[string]bool{
	".mozilla":                           true,
	".thunderbird":                       true,
	".ssh":                               true,
	".gnupg":                             true,
	".pki":                               true,
	".aws":                               true,
	".kube":                              true,
	".docker":                            true,
	".netrc":                             true,
	".git-credentials":                   true,
	".bash_history":                      true,
	".zsh_history":                       true,
	".lesshst":                           true,
	".python_history":                    true,
	".sqlite_history":                    true,
	".viminfo":                           true,
	".Xauthority":                        true,
	".ICEauthority":                      true,
	".config/google-chrome":              true,
	".config/chromium":                   true,
	".config/BraveSoftware":              true,
	".config/vivaldi":                    true,
	".config/microsoft-edge":             true,
	".config/opera":                      true,
	".config/epiphany":                   true,
	".config/falkon":                     true,
	".config/Midori":                     true,
	".config/librewolf":                  true,
	".config/1Password":                  true,
	".config/Bitwarden":                  true,
	".config/keepassxc":                  true,
	".config/gh":                         true,
	".config/glab-cli":                   true,
	".config/rclone":                     true,
	".config/sops":                       true,
	".config/age":                        true,
	".config/NetworkManager":             true,
	".config/user-dirs.dirs":             true,
	".config/user-dirs.locale":           true,
	".config/gtk-3.0/bookmarks":          true,
	".config/gtk-4.0/bookmarks":          true,
	".config/xfce4/desktop":              true,
	".local/share/keyrings":              true,
	".local/share/kwalletd":              true,
	".local/share/networkmanagement":     true,
	".local/share/recently-used.xbel":    true,
	".local/share/gnome-shell/passwords": true,
}

func isSensitiveSkelRelPath(relFromHome string) bool {
	clean := filepath.ToSlash(filepath.Clean(relFromHome))
	if clean == "." || clean == "" {
		return false
	}
	if sensitiveSkelRelPaths[clean] {
		return true
	}
	for blocked := range sensitiveSkelRelPaths {
		if strings.HasPrefix(clean, blocked+"/") {
			return true
		}
	}
	return false
}

// SyncSkel regenerates /etc/skel from the desktop configurations of the specified user
// (or SUDO_USER), excluding browser/credential directories, preserving safe permissions,
// and staging atomically so distro default files in /etc/skel are never lost on failure.
func SyncSkel(targetUser string, out io.Writer) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("tools skel requires root privileges (run with sudo)")
	}

	srcUser := strings.TrimSpace(targetUser)
	if srcUser == "" {
		srcUser = strings.TrimSpace(os.Getenv("SUDO_USER"))
	}
	if srcUser == "" || srcUser == "root" {
		return fmt.Errorf("cannot determine source user: run via sudo from a desktop user or pass --user <name>")
	}

	userHome := filepath.Join("/home", srcUser)
	if u, err := user.Lookup(srcUser); err == nil && u.HomeDir != "" {
		userHome = u.HomeDir
	}
	if st, err := os.Stat(userHome); err != nil || !st.IsDir() {
		return fmt.Errorf("home directory for user %q does not exist: %s", srcUser, userHome)
	}

	fmt.Fprintf(out, "==> Regenerating /etc/skel from %s's configuration (%s)...\n", srcUser, userHome)
	return syncSkelFromHome(userHome, "/etc/skel", detectDesktopProfile(), true, out)
}

func detectDesktopProfile() string {
	switch {
	case hasBin("gnome-session") || hasBin("cinnamon-session") || hasBin("mate-session"):
		return "gnome"
	case hasBin("startplasma-x11") || hasBin("startplasma-wayland"):
		return "plasma"
	case hasBin("lxqt-session"):
		return "lxqt"
	case hasBin("startlxde") || hasBin("lxsession") || hasBin("openbox") || hasBin("openbox-session"):
		return "lxde"
	case hasBin("xfce4-session"):
		return "xfce"
	default:
		return ""
	}
}

func syncSkelFromHome(userHome, skelPath, desktopProfile string, chownRoot bool, out io.Writer) error {
	cleanHome := filepath.Clean(userHome)
	cleanSkel := filepath.Clean(skelPath)
	if st, err := os.Stat(cleanHome); err != nil || !st.IsDir() {
		return fmt.Errorf("source home directory does not exist: %s", cleanHome)
	}

	parentDir := filepath.Dir(cleanSkel)
	if err := os.MkdirAll(parentDir, 0755); err != nil {
		return fmt.Errorf("prepare parent dir %s: %w", parentDir, err)
	}

	stageDir, err := os.MkdirTemp(parentDir, ".skel-stage-*")
	if err != nil {
		return fmt.Errorf("create staging directory: %w", err)
	}
	stageCommitted := false
	defer func() {
		if !stageCommitted {
			_ = os.RemoveAll(stageDir)
		}
	}()
	if err := os.Chmod(stageDir, 0755); err != nil {
		return err
	}

	// 1. Seed staging directory with existing distro-default /etc/skel files so nothing is lost on merge or error.
	if st, err := os.Stat(cleanSkel); err == nil && st.IsDir() {
		if err := copySkelBaseline(cleanSkel, stageDir); err != nil {
			return fmt.Errorf("backup existing %s into staging: %w", cleanSkel, err)
		}
	}

	// 2. Copy selected desktop & shell configuration files while filtering sensitive paths.
	relTargets := []string{".bash_logout", ".bashrc", ".profile"}
	switch desktopProfile {
	case "gnome":
		relTargets = append(relTargets, ".config", ".gtkrc-2.0", ".local/share/gnome-shell")
	case "plasma":
		relTargets = append(relTargets, ".config", ".kde")
	case "lxqt":
		relTargets = append(relTargets, ".config/lxqt", ".gtkrc-2.0")
	case "lxde":
		relTargets = append(relTargets, ".config", ".gtkrc-2.0")
	case "xfce":
		relTargets = append(relTargets, ".config/xfce4")
	}
	relTargets = append(relTargets, ".kodi", "waydroid-package-manager")

	for _, rel := range relTargets {
		if err := copyFilteredHomeRel(cleanHome, rel, stageDir, out); err != nil {
			return err
		}
	}

	// 3. Scrub any sensitive paths that might have pre-existed in /etc/skel and normalize ownership/permissions
	//    without widening restrictive permissions (e.g. 0600 stays 0600, 0700 stays 0700; group/world write bits stripped).
	fmt.Fprintln(out, "==> Sanitizing personal data and normalizing permissions on /etc/skel...")
	for blocked := range sensitiveSkelRelPaths {
		_ = os.RemoveAll(filepath.Join(stageDir, filepath.FromSlash(blocked)))
	}

	err = filepath.WalkDir(stageDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if chownRoot {
			if err := os.Lchown(path, 0, 0); err != nil {
				return err
			}
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if path == stageDir {
			return os.Chmod(path, 0755)
		}
		info, iErr := d.Info()
		if iErr != nil {
			return iErr
		}
		safePerm := sanitizeSkelPerm(info.Mode().Perm(), d.IsDir())
		return os.Chmod(path, safePerm)
	})
	if err != nil {
		return fmt.Errorf("normalize staged skel permissions: %w", err)
	}

	// 4. Atomically swap stageDir into cleanSkel with rollback if rename fails.
	if _, statErr := os.Lstat(cleanSkel); statErr == nil {
		backupPath := filepath.Join(parentDir, fmt.Sprintf(".skel-backup-%d", os.Getpid()))
		_ = os.RemoveAll(backupPath)
		if err := os.Rename(cleanSkel, backupPath); err != nil {
			return fmt.Errorf("move existing %s to backup: %w", cleanSkel, err)
		}
		if err := os.Rename(stageDir, cleanSkel); err != nil {
			_ = os.Rename(backupPath, cleanSkel)
			return fmt.Errorf("activate staged %s: %w", cleanSkel, err)
		}
		stageCommitted = true
		_ = os.RemoveAll(backupPath)
	} else {
		if err := os.Rename(stageDir, cleanSkel); err != nil {
			return fmt.Errorf("activate %s: %w", cleanSkel, err)
		}
		stageCommitted = true
	}

	fmt.Fprintln(out, "==> /etc/skel updated successfully.")
	return nil
}

// sanitizeSkelPerm strips group/world write bits (0022) while preserving restrictive modes
// (such as 0600 or 0700) and owner execute bits on scripts/directories.
func sanitizeSkelPerm(perm os.FileMode, isDir bool) os.FileMode {
	safe := perm &^ 0022
	if isDir {
		safe |= 0500 // owner must at least be able to traverse/read staged dirs (0700 or 0755)
		if perm&0200 != 0 {
			safe |= 0200
		}
		return safe
	}
	if safe&0400 == 0 {
		safe |= 0400
	}
	return safe
}

func hasBin(name string) bool {
	if _, err := exec.LookPath(name); err == nil {
		return true
	}
	for _, d := range []string{"/usr/local/bin", "/usr/bin", "/bin"} {
		if st, err := os.Stat(filepath.Join(d, name)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

func copySkelBaseline(srcSkel, stageDir string) error {
	return filepath.WalkDir(srcSkel, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcSkel, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if isSensitiveSkelRelPath(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copySingleEntry(path, filepath.Join(stageDir, rel), info)
	})
}

func copyFilteredHomeRel(userHome, relTarget, stageDir string, out io.Writer) error {
	cleanRel := filepath.Clean(filepath.FromSlash(relTarget))
	if isSensitiveSkelRelPath(cleanRel) {
		return nil
	}
	src := filepath.Join(userHome, cleanRel)
	st, err := os.Lstat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	fmt.Fprintf(out, "  -> Copying: %s\n", src)
	if !st.IsDir() {
		return copySingleEntry(src, filepath.Join(stageDir, cleanRel), st)
	}
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relHome, err := filepath.Rel(userHome, path)
		if err != nil {
			return err
		}
		if isSensitiveSkelRelPath(relHome) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copySingleEntry(path, filepath.Join(stageDir, relHome), info)
	})
}

func copySingleEntry(src, dst string, info fs.FileInfo) error {
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		_ = os.RemoveAll(dst)
		return os.Symlink(target, dst)
	case info.IsDir():
		if err := os.MkdirAll(dst, sanitizeSkelPerm(info.Mode().Perm(), true)); err != nil {
			return err
		}
		return os.Chmod(dst, sanitizeSkelPerm(info.Mode().Perm(), true))
	case info.Mode().IsRegular():
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		_ = os.Remove(dst)
		in, err := os.Open(src)
		if err != nil {
			return err
		}
		defer in.Close()
		perm := sanitizeSkelPerm(info.Mode().Perm(), false)
		outF, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
		if err != nil {
			return err
		}
		_, cpErr := io.Copy(outF, in)
		closeErr := outF.Close()
		if cpErr != nil {
			return cpErr
		}
		if closeErr != nil {
			return closeErr
		}
		return os.Chmod(dst, perm)
	}
	return nil
}
