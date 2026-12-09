package system

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// RemasterMode definisce la modalità di preparazione della live.
type RemasterMode string

const (
	ModeStandard RemasterMode = "standard"
	ModeClone    RemasterMode = "clone"
	ModeCrypted  RemasterMode = "crypted"
)

// BootstrapOptions configura la creazione dell'ambiente chroot in OverlayFS.
type BootstrapOptions struct {
	WorkDir  string       // Es. "/home/eggs"
	Mode     RemasterMode // standard, clone, crypted
	UseTmpfs bool         // Monta tmpfs su liveroot/tmp (disabilitabile in container/CI ristretti)
}

// BootstrapLiveRoot costruisce la vista isolata del filesystem host dentro <WorkDir>/liveroot
// usando bind-mount sola lettura/privati e OverlayFS scrivibili su /usr e /var.
// In caso di errore intermedio avvia automaticamente EternitDecontaminate su WorkDir.
func BootstrapLiveRoot(opts BootstrapOptions) (liveRoot string, err error) {
	cleanWorkDir, err := ValidateWorkDir(opts.WorkDir)
	if err != nil {
		return "", err
	}
	if opts.Mode == "" {
		opts.Mode = ModeStandard
	}

	liveRoot = filepath.Join(cleanWorkDir, "liveroot")
	overlayDir := filepath.Join(cleanWorkDir, ".overlay")

	// Paracadute automatico: se un qualsiasi passaggio del bootstrap fallisce,
	// Eternit smonta subito tutto ciò che è stato agganciato fino a quel punto.
	defer func() {
		if err != nil {
			_ = EternitDecontaminate(cleanWorkDir)
		}
	}()

	for _, dir := range []string{
		liveRoot,
		filepath.Join(overlayDir, "lowerdir"),
		filepath.Join(overlayDir, "upperdir"),
		filepath.Join(overlayDir, "workdir"),
	} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return "", fmt.Errorf("creazione directory %s: %w", dir, err)
		}
	}

	// 1. Self-bind di liveroot + MS_PRIVATE (necessario es. a pacman CheckSpace in chroot
	//    senza propagare mount sull'host).
	if err := ensureBindMount(liveRoot, liveRoot); err != nil {
		return "", fmt.Errorf("self-bind liveroot: %w", err)
	}
	if err := syscall.Mount("", liveRoot, "", syscall.MS_PRIVATE, ""); err != nil {
		return "", fmt.Errorf("make-private liveroot: %w", err)
	}

	// 2. Copie fisiche modificabili (/etc, /boot e link kernel in /)
	for _, dirName := range []string{"etc", "boot"} {
		src := filepath.Join("/", dirName)
		dst := filepath.Join(liveRoot, dirName)
		if err := copyTreePreserving(src, dst); err != nil {
			return "", fmt.Errorf("copia fisica %s: %w", src, err)
		}
	}
	for _, kLink := range []string{"vmlinuz", "initrd.img", "vmlinuz.old", "initrd.img.old"} {
		src := filepath.Join("/", kLink)
		if _, statErr := os.Lstat(src); statErr == nil {
			if err := copyEntryPreserving(src, filepath.Join(liveRoot, kLink)); err != nil {
				return "", fmt.Errorf("copia link kernel %s: %w", src, err)
			}
		}
	}

	// 3. Symlink usrmerge o bind-mount di sistema
	for _, entry := range []string{"bin", "sbin", "lib", "lib64", "opt", "root", "srv"} {
		src := filepath.Join("/", entry)
		dst := filepath.Join(liveRoot, entry)

		info, statErr := os.Lstat(src)
		if statErr != nil {
			continue // Directory opzionale non presente sull'host (es. /lib64 su alcune distro)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(src)
			if err != nil {
				return "", fmt.Errorf("readlink %s: %w", src, err)
			}
			_ = os.Remove(dst)
			if err := os.Symlink(target, dst); err != nil {
				return "", fmt.Errorf("symlink %s -> %s: %w", dst, target, err)
			}
		} else if info.IsDir() {
			if err := os.MkdirAll(dst, 0755); err != nil {
				return "", err
			}
			if err := ensureBindMount(src, dst); err != nil {
				return "", fmt.Errorf("bind-mount %s: %w", src, err)
			}
		}
	}

	// 4. Bind-mount di /home in sola lettura e MS_SLAVE (solo clone / crypted)
	//    Evita mount-bomb quando WorkDir stesso risiede dentro /home (es. /home/eggs).
	if opts.Mode == ModeClone || opts.Mode == ModeCrypted {
		homeDst := filepath.Join(liveRoot, "home")
		if err := os.MkdirAll(homeDst, 0755); err != nil {
			return "", err
		}
		mounted, err := IsMountPoint(homeDst)
		if err != nil {
			return "", err
		}
		if !mounted {
			if err := syscall.Mount("/home", homeDst, "", syscall.MS_BIND, ""); err != nil {
				return "", fmt.Errorf("bind /home: %w", err)
			}
			if err := syscall.Mount("", homeDst, "", syscall.MS_SLAVE, ""); err != nil {
				return "", fmt.Errorf("make-slave /home: %w", err)
			}
			if err := syscall.Mount("/home", homeDst, "", uintptr(syscall.MS_REMOUNT|syscall.MS_BIND|syscall.MS_RDONLY), ""); err != nil {
				return "", fmt.Errorf("remount ro /home: %w", err)
			}
		}
	}

	// 5. OverlayFS scrivibili per /usr e /var
	for _, ovl := range []string{"usr", "var"} {
		lower := filepath.Join(overlayDir, "lowerdir", ovl)
		upper := filepath.Join(overlayDir, "upperdir", ovl)
		work := filepath.Join(overlayDir, "workdir", ovl)
		merged := filepath.Join(liveRoot, ovl)

		for _, d := range []string{lower, upper, work, merged} {
			if err := os.MkdirAll(d, 0755); err != nil {
				return "", err
			}
		}
		if err := ensureBindMount(filepath.Join("/", ovl), lower); err != nil {
			return "", fmt.Errorf("bind lowerdir %s: %w", ovl, err)
		}
		mounted, err := IsMountPoint(merged)
		if err != nil {
			return "", err
		}
		if !mounted {
			ovlOpts := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s", lower, upper, work)
			if err := syscall.Mount("overlay", merged, "overlay", 0, ovlOpts); err != nil {
				return "", fmt.Errorf("overlayfs %s: %w", merged, err)
			}
		}
	}

	// 6. Filesystem virtuali del kernel (/proc, /sys, /dev, /run)
	if err := ensureTypedMount("proc", filepath.Join(liveRoot, "proc"), "proc", 0, ""); err != nil {
		return "", err
	}
	if err := ensureTypedMount("sys", filepath.Join(liveRoot, "sys"), "sysfs", 0, ""); err != nil {
		return "", err
	}
	if err := ensureDirAndBind("/dev", filepath.Join(liveRoot, "dev")); err != nil {
		return "", err
	}
	if err := ensureDirAndBind("/run", filepath.Join(liveRoot, "run")); err != nil {
		return "", err
	}

	// 7. /tmp (directory sticky 1777 + tmpfs opzionale)
	tmpDst := filepath.Join(liveRoot, "tmp")
	if err := os.MkdirAll(tmpDst, 0777); err != nil {
		return "", err
	}
	if err := os.Chmod(tmpDst, os.ModeSticky|0777); err != nil {
		return "", err
	}
	if opts.UseTmpfs {
		if err := ensureTypedMount("tmpfs", tmpDst, "tmpfs", 0, "mode=1777"); err != nil {
			return "", err
		}
	}

	return liveRoot, nil
}

func ensureDirAndBind(src, dst string) error {
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}
	return ensureBindMount(src, dst)
}

func ensureBindMount(src, dst string) error {
	mounted, err := IsMountPoint(dst)
	if err != nil {
		return err
	}
	if mounted {
		return nil
	}
	return syscall.Mount(src, dst, "", syscall.MS_BIND, "")
}

func ensureTypedMount(source, target, fstype string, flags uintptr, data string) error {
	if err := os.MkdirAll(target, 0755); err != nil {
		return err
	}
	mounted, err := IsMountPoint(target)
	if err != nil {
		return err
	}
	if mounted {
		return nil
	}
	return syscall.Mount(source, target, fstype, flags, data)
}

// copyTreePreserving copia ricorsivamente una directory preservando symlink, permessi e uid/gid.
func copyTreePreserving(srcDir, dstDir string) error {
	return filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dstDir, rel)
		// Non copiare il contenuto della partizione ESP montata dell'host (/boot/efi)
		if path == "/boot/efi" && d.IsDir() {
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
			return filepath.SkipDir
		}
		return copyEntryPreserving(path, target)
	})
}

func copyEntryPreserving(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}

	var uid, gid int = -1, -1
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		uid = int(st.Uid)
		gid = int(st.Gid)
	}

	mode := info.Mode()
	switch {
	case mode&os.ModeSymlink != 0:
		linkTarget, err := os.Readlink(src)
		if err != nil {
			return err
		}
		_ = os.RemoveAll(dst)
		if err := os.Symlink(linkTarget, dst); err != nil {
			return err
		}
		if uid >= 0 {
			_ = os.Lchown(dst, uid, gid)
		}
		return nil

	case mode.IsDir():
		if err := os.MkdirAll(dst, mode.Perm()); err != nil {
			return err
		}
		_ = os.Chmod(dst, mode)
		if uid >= 0 {
			_ = os.Chown(dst, uid, gid)
		}
		return nil

	case mode.IsRegular():
		in, err := os.Open(src)
		if err != nil {
			return err
		}
		defer in.Close()

		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode.Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		_ = os.Chmod(dst, mode)
		if uid >= 0 {
			_ = os.Chown(dst, uid, gid)
		}
		return nil

	default:
		// Ignora socket, FIFO o device node eventualmente presenti in /etc
		return nil
	}
}
