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

// SyncSkel rigenera /etc/skel partendo dalle configurazioni desktop dell'utente indicato
// (o di SUDO_USER), sanitizzando segnalibri, history, credenziali di rete e portachiavi.
func SyncSkel(targetUser string, out io.Writer) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("tools skel richiede privilegi di root (esegui con sudo)")
	}

	srcUser := strings.TrimSpace(targetUser)
	if srcUser == "" {
		srcUser = strings.TrimSpace(os.Getenv("SUDO_USER"))
	}
	if srcUser == "" || srcUser == "root" {
		return fmt.Errorf("impossibile determinare l'utente sorgente: esegui tramite sudo da un utente desktop oppure passa --user <nome>")
	}

	userHome := filepath.Join("/home", srcUser)
	if u, err := user.Lookup(srcUser); err == nil && u.HomeDir != "" {
		userHome = u.HomeDir
	}
	if st, err := os.Stat(userHome); err != nil || !st.IsDir() {
		return fmt.Errorf("la home dell'utente %q non esiste: %s", srcUser, userHome)
	}

	fmt.Fprintf(out, "==> Rigenerazione /etc/skel dalle configurazioni di %s (%s)...\n", srcUser, userHome)
	_ = os.RemoveAll("/etc/skel")
	if err := os.MkdirAll("/etc/skel", 0755); err != nil {
		return err
	}

	baseFiles := []string{".bash_logout", ".bashrc", ".profile"}
	for _, f := range baseFiles {
		copyIntoDirIfExists(filepath.Join(userHome, f), "/etc/skel", out)
	}

	switch {
	case hasBin("gnome-session") || hasBin("cinnamon-session") || hasBin("mate-session"):
		copyIntoDirIfExists(filepath.Join(userHome, ".config"), "/etc/skel", out)
		copyIntoDirIfExists(filepath.Join(userHome, ".gtkrc-2.0"), "/etc/skel", out)
		_ = os.MkdirAll("/etc/skel/.local/share", 0755)
		copyIntoDirIfExists(filepath.Join(userHome, ".local/share/gnome-shell"), "/etc/skel/.local/share", out)

	case hasBin("startplasma-x11") || hasBin("startplasma-wayland"):
		copyIntoDirIfExists(filepath.Join(userHome, ".config"), "/etc/skel", out)
		copyIntoDirIfExists(filepath.Join(userHome, ".kde"), "/etc/skel", out)

	case hasBin("lxqt-session"):
		_ = os.MkdirAll("/etc/skel/.config", 0755)
		copyIntoDirIfExists(filepath.Join(userHome, ".config/lxqt"), "/etc/skel/.config", out)
		copyIntoDirIfExists(filepath.Join(userHome, ".gtkrc-2.0"), "/etc/skel", out)

	case hasBin("startlxde") || hasBin("lxsession") || hasBin("openbox") || hasBin("openbox-session"):
		copyIntoDirIfExists(filepath.Join(userHome, ".config"), "/etc/skel", out)
		copyIntoDirIfExists(filepath.Join(userHome, ".gtkrc-2.0"), "/etc/skel", out)

	case hasBin("xfce4-session"):
		_ = os.MkdirAll("/etc/skel/.config", 0755)
		copyIntoDirIfExists(filepath.Join(userHome, ".config/xfce4"), "/etc/skel/.config", out)
	}

	for _, extra := range []string{".mozilla", ".kodi", "waydroid-package-manager"} {
		copyIntoDirIfExists(filepath.Join(userHome, extra), "/etc/skel", out)
	}

	// Sanitizzazione dati personali e credenziali
	fmt.Fprintln(out, "==> Sanitizzazione dati personali e permessi root:root su /etc/skel...")
	for _, sensitive := range []string{
		"/etc/skel/.config/user-dirs.dirs",
		"/etc/skel/.config/user-dirs.locale",
		"/etc/skel/.config/gtk-3.0/bookmarks",
		"/etc/skel/.local/share/recently-used.xbel",
		"/etc/skel/.config/xfce4/desktop",
		"/etc/skel/.config/NetworkManager",
		"/etc/skel/.local/share/networkmanagement",
		"/etc/skel/.local/share/keyrings",
	} {
		_ = os.RemoveAll(sensitive)
	}

	_ = filepath.WalkDir("/etc/skel", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		_ = os.Lchown(path, 0, 0)
		if d.Type()&os.ModeSymlink == 0 {
			if d.IsDir() {
				_ = os.Chmod(path, 0755)
			} else {
				_ = os.Chmod(path, 0644)
			}
		}
		return nil
	})

	fmt.Fprintln(out, "==> /etc/skel aggiornato con successo.")
	return nil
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

func copyIntoDirIfExists(src string, destDir string, out io.Writer) {
	st, err := os.Lstat(src)
	if err != nil {
		return
	}
	fmt.Fprintf(out, "  -> Copia: %s\n", src)
	if rsync, lookErr := exec.LookPath("rsync"); lookErr == nil {
		_ = exec.Command(rsync, "-a", src, destDir+"/").Run()
		return
	}
	dst := filepath.Join(destDir, filepath.Base(src))
	if st.IsDir() {
		_ = copyDirSimple(src, dst)
	} else {
		_ = copySingleEntry(src, dst, st)
	}
}

func copyDirSimple(srcDir, dstDir string) error {
	return filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		return copySingleEntry(path, filepath.Join(dstDir, rel), info)
	})
}

func copySingleEntry(src, dst string, info fs.FileInfo) error {
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		_ = os.RemoveAll(dst)
		return os.Symlink(target, dst)
	case info.IsDir():
		return os.MkdirAll(dst, 0755)
	case info.Mode().IsRegular():
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		in, err := os.Open(src)
		if err != nil {
			return err
		}
		defer in.Close()
		outF, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		_, cpErr := io.Copy(outF, in)
		closeErr := outF.Close()
		if cpErr != nil {
			return cpErr
		}
		return closeErr
	}
	return nil
}
