package sys

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// RemasterMode definisce la modalità di preparazione della live.
type RemasterMode string

const (
	ModeStandard RemasterMode = "standard"
	ModeClone    RemasterMode = "clone"
	ModeCrypted  RemasterMode = "crypted"
)

const (
	ebusyRetries   = 10
	ebusyRetryWait = 100 * time.Millisecond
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
		if err := CopyTreePreserving(src, dst); err != nil {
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

// CopyTreePreserving copia ricorsivamente una directory preservando symlink, permessi e uid/gid.
func CopyTreePreserving(srcDir, dstDir string) error {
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

// ValidateWorkDir normalizza workDir e rifiuta percorsi vuoti o pericolosi (come "/").
func ValidateWorkDir(workDir string) (string, error) {
	trimmed := strings.TrimSpace(workDir)
	if trimmed == "" {
		return "", errors.New("eternit: workDir vuoto")
	}
	clean := filepath.Clean(trimmed)
	if !filepath.IsAbs(clean) {
		return "", fmt.Errorf("eternit: workDir deve essere un percorso assoluto: %q", workDir)
	}
	if clean == "/" {
		return "", errors.New("eternit: rifiutato smontaggio su root host '/'")
	}
	return clean, nil
}

// unescapeMountPath decodifica le sequenze ottali usate dal kernel in /proc/mounts
// (es. \040 per spazio, \011 per tab, \012 per newline, \134 per backslash).
func unescapeMountPath(raw string) string {
	if !strings.ContainsRune(raw, '\\') {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+3 < len(raw) {
			oct := raw[i+1 : i+4]
			if val, err := strconv.ParseUint(oct, 8, 8); err == nil {
				b.WriteByte(byte(val))
				i += 3
				continue
			}
		}
		b.WriteByte(raw[i])
	}
	return b.String()
}

// isUnderWorkDir verifica che mountPath coincida con cleanWorkDir o sia un suo sottopercorso,
// evitando falsi positivi di prefisso (es. /home/eggs NON deve toccare /home/eggs-backup).
func isUnderWorkDir(mountPath, cleanWorkDir string) bool {
	return mountPath == cleanWorkDir || strings.HasPrefix(mountPath, cleanWorkDir+"/")
}

// parseWorkDirMounts estrae da un reader in formato /proc/mounts tutti i mount point
// appartenenti a cleanWorkDir, ordinati dal più profondo al più superficiale.
// A parità di profondità (es. self-bind multipli sullo stesso path), rispetta l'ordine LIFO.
func parseWorkDirMounts(r io.Reader, cleanWorkDir string) ([]string, error) {
	type indexedMount struct {
		path  string
		order int
	}

	var found []indexedMount
	scanner := bufio.NewScanner(r)
	idx := 0
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		mp := filepath.Clean(unescapeMountPath(fields[1]))
		if isUnderWorkDir(mp, cleanWorkDir) {
			found = append(found, indexedMount{path: mp, order: idx})
			idx++
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("eternit: errore lettura mount table: %w", err)
	}

	sort.Slice(found, func(i, j int) bool {
		if len(found[i].path) != len(found[j].path) {
			return len(found[i].path) > len(found[j].path)
		}
		// LIFO per mount sovrapposti sullo stesso identico percorso
		return found[i].order > found[j].order
	})

	result := make([]string, len(found))
	for i, m := range found {
		result[i] = m.path
	}
	return result, nil
}

// FindWorkDirMounts legge /proc/mounts e restituisce la lista ordinata bottom-up
// dei mount point ancorati a workDir.
func FindWorkDirMounts(workDir string) ([]string, error) {
	cleanWorkDir, err := ValidateWorkDir(workDir)
	if err != nil {
		return nil, err
	}

	f, err := os.Open("/proc/mounts")
	if err != nil {
		return nil, fmt.Errorf("eternit: impossibile aprire /proc/mounts: %w", err)
	}
	defer f.Close()

	return parseWorkDirMounts(f, cleanWorkDir)
}

// IsMountPoint verifica se targetPath risulta attualmente montato in /proc/mounts.
func IsMountPoint(targetPath string) (bool, error) {
	cleanTarget := filepath.Clean(targetPath)
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return false, err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		if filepath.Clean(unescapeMountPath(fields[1])) == cleanTarget {
			return true, nil
		}
	}
	return false, scanner.Err()
}

// umountPath smonta un singolo percorso con retry bloccante su EBUSY e fallback lazy MNT_DETACH.
func umountPath(path string) error {
	err := syscall.Unmount(path, 0)
	if err == nil {
		return nil
	}
	if !errors.Is(err, syscall.EBUSY) {
		// Se già smontato nel frattempo (EINVAL / ENOENT), non è un errore bloccante
		if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOENT) {
			return nil
		}
		return fmt.Errorf("umount(%q): %w", path, err)
	}

	for attempt := 0; attempt < ebusyRetries; attempt++ {
		time.Sleep(ebusyRetryWait)
		err = syscall.Unmount(path, 0)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.EBUSY) {
			if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOENT) {
				return nil
			}
			return fmt.Errorf("umount(%q): %w", path, err)
		}
	}

	fmt.Fprintf(os.Stderr, "[eternit] %s ancora occupato dopo %d tentativi, forzo lazy detach (MNT_DETACH)\n", path, ebusyRetries)
	if err := syscall.Unmount(path, syscall.MNT_DETACH); err != nil {
		if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOENT) {
			return nil
		}
		return fmt.Errorf("lazy umount(%q): %w", path, err)
	}
	return nil
}

// EternitDecontaminate smonta in sicurezza dal basso verso l'alto tutti i mount point
// presenti sotto workDir e sincronizza i buffer del kernel.
func EternitDecontaminate(workDir string) error {
	cleanWorkDir, err := ValidateWorkDir(workDir)
	if err != nil {
		return err
	}

	mounts, err := FindWorkDirMounts(cleanWorkDir)
	if err != nil {
		return err
	}

	if len(mounts) == 0 {
		return nil
	}

	fmt.Fprintf(os.Stderr, "[eternit] Decontaminazione avviata su %s (%d mount attivi)\n", cleanWorkDir, len(mounts))

	var errs []error
	for _, mp := range mounts {
		if err := umountPath(mp); err != nil {
			fmt.Fprintf(os.Stderr, "[eternit] ERRORE su %s: %v\n", mp, err)
			errs = append(errs, err)
		}
	}

	syscall.Sync()

	if len(errs) > 0 {
		return fmt.Errorf("eternit: decontaminazione incompleta per %s (%d errori)", cleanWorkDir, len(errs))
	}

	fmt.Fprintf(os.Stderr, "[eternit] Area messa in sicurezza: %s\n", cleanWorkDir)
	return nil
}

// EternitGuard intercetta i segnali di interruzione (SIGINT, SIGTERM, SIGHUP)
// e garantisce che EternitDecontaminate venga eseguita una sola volta sia su
// uscita normale/errore/panic (tramite defer Close()) sia su kill/Ctrl+C.
type EternitGuard struct {
	workDir string
	sigCh   chan os.Signal
	doneCh  chan struct{}
	once    sync.Once
	mu      sync.Mutex
	lastErr error
}

// StartEternitGuard attiva immediatamente la sentinella sui segnali per workDir.
// Uso tipico:
//
//	guard, err := sys.StartEternitGuard(workDir)
//	if err != nil { return err }
//	defer guard.Close()
func StartEternitGuard(workDir string) (*EternitGuard, error) {
	cleanWorkDir, err := ValidateWorkDir(workDir)
	if err != nil {
		return nil, err
	}

	g := &EternitGuard{
		workDir: cleanWorkDir,
		sigCh:   make(chan os.Signal, 1),
		doneCh:  make(chan struct{}),
	}

	signal.Notify(g.sigCh, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)

	go func() {
		select {
		case sig := <-g.sigCh:
			fmt.Fprintf(os.Stderr, "\n[eternit] Ricevuto segnale %v: avvio smontaggio di emergenza su %s...\n", sig, g.workDir)
			_ = g.teardown()
			// Termina con exit code convenzionale 128 + signal
			code := 130
			if s, ok := sig.(syscall.Signal); ok {
				code = 128 + int(s)
			}
			os.Exit(code)
		case <-g.doneCh:
			return
		}
	}()

	return g, nil
}

func (g *EternitGuard) teardown() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.once.Do(func() {
		signal.Stop(g.sigCh)
		close(g.doneCh)
		g.lastErr = EternitDecontaminate(g.workDir)
	})
	return g.lastErr
}

// Close disarma il listener dei segnali ed esegue la decontaminazione finale (idempotente).
func (g *EternitGuard) Close() error {
	return g.teardown()
}
