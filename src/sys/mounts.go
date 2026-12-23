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

// RemasterMode defines the live preparation mode.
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

// BootstrapOptions configures creation of the OverlayFS chroot environment.
type BootstrapOptions struct {
	WorkDir  string       // e.g., "/home/eggs"
	Mode     RemasterMode // standard, clone, crypted
	UseTmpfs bool         // Mounts tmpfs on liveroot/tmp (can be disabled in restricted containers/CI)
}

// BootstrapLiveRoot builds an isolated view of the host filesystem inside <WorkDir>/liveroot
// using read-only/private bind mounts and writable OverlayFS mounts on /usr and /var.
// On any intermediate error, it automatically triggers EternitDecontaminate on WorkDir.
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

	// Automatic fail-safe: if any bootstrap step fails,
	// Eternit immediately unmounts everything attached up to that point.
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
			return "", fmt.Errorf("create directory %s: %w", dir, err)
		}
	}

	// 1. Self-bind liveroot + MS_PRIVATE (needed e.g. for pacman CheckSpace in chroot
	//    without propagating mounts back to the host).
	if err := ensureBindMount(liveRoot, liveRoot); err != nil {
		return "", fmt.Errorf("self-bind liveroot: %w", err)
	}
	if err := syscall.Mount("", liveRoot, "", syscall.MS_PRIVATE, ""); err != nil {
		return "", fmt.Errorf("make-private liveroot: %w", err)
	}

	// 2. Mutable physical copies (/etc, /boot, and kernel links in /)
	for _, dirName := range []string{"etc", "boot"} {
		src := filepath.Join("/", dirName)
		dst := filepath.Join(liveRoot, dirName)
		if err := CopyTreePreserving(src, dst); err != nil {
			return "", fmt.Errorf("physical copy %s: %w", src, err)
		}
	}
	for _, kLink := range []string{"vmlinuz", "initrd.img", "vmlinuz.old", "initrd.img.old"} {
		src := filepath.Join("/", kLink)
		if _, statErr := os.Lstat(src); statErr == nil {
			if err := copyEntryPreserving(src, filepath.Join(liveRoot, kLink)); err != nil {
				return "", fmt.Errorf("copy kernel link %s: %w", src, err)
			}
		}
	}

	// 3. Usrmerge symlinks or isolated read-only slave bind mounts
	for _, entry := range []string{"bin", "sbin", "lib", "lib64", "opt", "root", "srv", "snap"} {
		src := filepath.Join("/", entry)
		dst := filepath.Join(liveRoot, entry)

		info, statErr := os.Lstat(src)
		if statErr != nil {
			continue // Optional directory absent on the host (e.g., /lib64 on some distros)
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
			if err := ensureReadOnlySlaveBindMount(src, dst); err != nil {
				return "", fmt.Errorf("bind-mount %s: %w", src, err)
			}
		}
	}

	// 4. Read-only and MS_SLAVE bind mount of /home (clone / crypted only)
	//    Prevents mount bombs when WorkDir itself resides under /home (e.g., /home/eggs).
	if opts.Mode == ModeClone || opts.Mode == ModeCrypted {
		homeDst := filepath.Join(liveRoot, "home")
		if err := ensureReadOnlySlaveBindMount("/home", homeDst); err != nil {
			return "", fmt.Errorf("bind /home: %w", err)
		}
	}

	// 5. Writable OverlayFS mounts for /usr and /var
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
		if err := ensureReadOnlySlaveBindMount(filepath.Join("/", ovl), lower); err != nil {
			return "", fmt.Errorf("bind lowerdir %s: %w", ovl, err)
		}
		mounted, err := IsMountPoint(merged)
		if err != nil {
			return "", err
		}
		if !mounted {
			ovlOpts := fmt.Sprintf(
				"lowerdir=%s,upperdir=%s,workdir=%s",
				EscapeOverlayOptionPath(lower),
				EscapeOverlayOptionPath(upper),
				EscapeOverlayOptionPath(work),
			)
			if err := syscall.Mount("overlay", merged, "overlay", 0, ovlOpts); err != nil {
				return "", fmt.Errorf("overlayfs %s: %w", merged, err)
			}
		}
	}

	// 6. Virtual kernel filesystems (/proc, /sys, /dev, /run)
	if err := ensureTypedMount("proc", filepath.Join(liveRoot, "proc"), "proc", 0, ""); err != nil {
		return "", err
	}
	if err := ensureTypedMount("sys", filepath.Join(liveRoot, "sys"), "sysfs", 0, ""); err != nil {
		return "", err
	}
	if err := ensureRecursiveSlaveBindMount("/dev", filepath.Join(liveRoot, "dev")); err != nil {
		return "", fmt.Errorf("bind-mount /dev: %w", err)
	}
	if err := ensureTypedMount("tmpfs", filepath.Join(liveRoot, "run"), "tmpfs", 0, "mode=0755"); err != nil {
		return "", fmt.Errorf("mount tmpfs /run: %w", err)
	}
	if st, statErr := os.Stat("/run/udev"); statErr == nil && st.IsDir() {
		if err := ensureReadOnlySlaveBindMount("/run/udev", filepath.Join(liveRoot, "run/udev")); err != nil {
			return "", fmt.Errorf("bind-mount /run/udev: %w", err)
		}
	}

	// 7. /tmp (sticky 1777 directory + optional tmpfs)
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

func ensureReadOnlySlaveBindMount(src, dst string) error {
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}
	mounted, err := IsMountPoint(dst)
	if err != nil {
		return err
	}
	if !mounted {
		if err := syscall.Mount(src, dst, "", syscall.MS_BIND, ""); err != nil {
			return err
		}
	}
	if err := syscall.Mount("", dst, "", syscall.MS_SLAVE, ""); err != nil {
		return fmt.Errorf("make-slave %s: %w", dst, err)
	}
	if err := syscall.Mount(src, dst, "", uintptr(syscall.MS_REMOUNT|syscall.MS_BIND|syscall.MS_RDONLY), ""); err != nil {
		return fmt.Errorf("remount ro %s: %w", dst, err)
	}
	return nil
}

func ensureRecursiveSlaveBindMount(src, dst string) error {
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}
	mounted, err := IsMountPoint(dst)
	if err != nil {
		return err
	}
	if !mounted {
		if err := syscall.Mount(src, dst, "", uintptr(syscall.MS_BIND|syscall.MS_REC), ""); err != nil {
			return err
		}
	}
	if err := syscall.Mount("", dst, "", uintptr(syscall.MS_SLAVE|syscall.MS_REC), ""); err != nil {
		return fmt.Errorf("make-rslave %s: %w", dst, err)
	}
	return nil
}

// EscapeOverlayOptionPath escapes characters (backslash, comma, colon) that have
// syntactic meaning in Linux OverlayFS mount options (lowerdir=, upperdir=, workdir=).
func EscapeOverlayOptionPath(p string) string {
	if !strings.ContainsAny(p, `\,:`) {
		return p
	}
	var b strings.Builder
	b.Grow(len(p) + 4)
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '\\', ',', ':':
			b.WriteByte('\\')
		}
		b.WriteByte(p[i])
	}
	return b.String()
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

// isEphemeralResolverFile reports whether name matches atomic temporary or backup
// files created alongside resolv.conf by NetworkManager, systemd, or DHCP hooks
// (for example "resolv.conf.8NDM03", ".resolv.conf.NetworkManager", ".#resolv.conf...").
func isEphemeralResolverFile(name string) bool {
	return strings.HasPrefix(name, "resolv.conf.") ||
		strings.HasPrefix(name, ".resolv.conf.") ||
		strings.HasPrefix(name, ".#resolv.conf") ||
		name == "resolv.conf~"
}

// CopyTreePreserving recursively copies a directory while preserving symlinks, permissions, and uid/gid.
// Ephemeral entries that vanish concurrently between directory listing and copy (os.ErrNotExist)
// as well as transient resolver tempfiles (e.g. resolv.conf.XXXXXX) are skipped gracefully.
func CopyTreePreserving(srcDir, dstDir string) error {
	return filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path != srcDir && errors.Is(walkErr, os.ErrNotExist) {
				fmt.Fprintf(os.Stderr, "[sys] copy: skipping vanished entry %s\n", path)
				return nil
			}
			return walkErr
		}
		if d != nil && !d.IsDir() && isEphemeralResolverFile(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dstDir, rel)
		// Do not copy the contents of the host's mounted ESP partition (/boot/efi)
		if path == "/boot/efi" && d.IsDir() {
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
			return filepath.SkipDir
		}
		vanished, err := copyEntryPreservingStatus(path, target)
		if err != nil {
			return err
		}
		if vanished && d != nil && d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
}

func copyEntryPreserving(src, dst string) error {
	_, err := copyEntryPreservingStatus(src, dst)
	return err
}

func copyEntryPreservingStatus(src, dst string) (vanished bool, err error) {
	for attempt := 0; attempt < 2; attempt++ {
		info, err := os.Lstat(src)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				fmt.Fprintf(os.Stderr, "[sys] copy: skipping vanished entry %s\n", src)
				return true, nil
			}
			return false, err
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
				if errors.Is(err, os.ErrNotExist) {
					fmt.Fprintf(os.Stderr, "[sys] copy: skipping vanished symlink %s\n", src)
					return true, nil
				}
				// If src was atomically replaced by a regular file between Lstat and Readlink, retry once.
				if attempt == 0 && errors.Is(err, syscall.EINVAL) {
					continue
				}
				return false, err
			}
			_ = os.RemoveAll(dst)
			if err := os.Symlink(linkTarget, dst); err != nil {
				return false, err
			}
			if uid >= 0 {
				_ = os.Lchown(dst, uid, gid)
			}
			return false, nil

		case mode.IsDir():
			if err := os.MkdirAll(dst, mode.Perm()); err != nil {
				return false, err
			}
			_ = os.Chmod(dst, mode)
			if uid >= 0 {
				_ = os.Chown(dst, uid, gid)
			}
			return false, nil

		case mode.IsRegular():
			in, err := os.Open(src)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					fmt.Fprintf(os.Stderr, "[sys] copy: skipping vanished file %s\n", src)
					return true, nil
				}
				return false, err
			}
			defer in.Close()

			out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode.Perm())
			if err != nil {
				return false, err
			}
			if _, err := io.Copy(out, in); err != nil {
				out.Close()
				return false, err
			}
			if err := out.Close(); err != nil {
				return false, err
			}
			_ = os.Chmod(dst, mode)
			if uid >= 0 {
				_ = os.Chown(dst, uid, gid)
			}
			return false, nil

		default:
			// Ignore sockets, FIFOs, or device nodes that might exist under /etc
			return false, nil
		}
	}
	return false, nil
}

var (
	forbiddenExactWorkDirs = map[string]bool{
		"/":          true,
		"/home":      true,
		"/media":     true,
		"/mnt":       true,
		"/opt":       true,
		"/root":      true,
		"/run":       true,
		"/srv":       true,
		"/tmp":       true,
		"/var":       true,
		"/var/cache": true,
		"/var/lib":   true,
		"/var/log":   true,
		"/var/run":   true,
		"/var/tmp":   true,
	}

	forbiddenSubtreeWorkDirs = []string{
		"/bin",
		"/boot",
		"/dev",
		"/etc",
		"/lib",
		"/lib32",
		"/lib64",
		"/libx32",
		"/proc",
		"/sbin",
		"/sys",
		"/usr",
	}
)

func isForbiddenWorkDirPath(clean string) bool {
	if forbiddenExactWorkDirs[clean] {
		return true
	}
	for _, prefix := range forbiddenSubtreeWorkDirs {
		if clean == prefix || strings.HasPrefix(clean, prefix+"/") {
			return true
		}
	}
	return false
}

// ValidateWorkDir normalizes workDir and rejects empty, relative, or critical system paths.
func ValidateWorkDir(workDir string) (string, error) {
	trimmed := strings.TrimSpace(workDir)
	if trimmed == "" {
		return "", errors.New("eternit: empty workDir")
	}
	if strings.ContainsAny(trimmed, "\x00\r\n") {
		return "", fmt.Errorf("eternit: workDir contains invalid control characters: %q", workDir)
	}
	clean := filepath.Clean(trimmed)
	if !filepath.IsAbs(clean) {
		return "", fmt.Errorf("eternit: workDir must be an absolute path: %q", workDir)
	}
	if clean == "/" {
		return "", errors.New("eternit: refusing to unmount host root '/'")
	}
	if isForbiddenWorkDirPath(clean) {
		return "", fmt.Errorf("eternit: refusing critical system directory as workDir: %q", clean)
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		realClean := filepath.Clean(resolved)
		if isForbiddenWorkDirPath(realClean) {
			return "", fmt.Errorf("eternit: workDir %q resolves via symlink to critical system directory %q", clean, realClean)
		}
	}
	return clean, nil
}

// ProcMountEntry represents a single decoded row from /proc/mounts.
type ProcMountEntry struct {
	Source     string
	MountPoint string
	FsType     string
	Options    []string
}

// UnescapeMountPath decodes octal escape sequences used by the Linux kernel in /proc/mounts
// (e.g., \040 for space, \011 for tab, \012 for newline, \134 for backslash).
func UnescapeMountPath(raw string) string {
	return unescapeMountPath(raw)
}

// ParseProcMounts parses a /proc/mounts-formatted stream, decoding octal path escapes.
func ParseProcMounts(r io.Reader) ([]ProcMountEntry, error) {
	var entries []ProcMountEntry
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 3 {
			continue
		}
		var opts []string
		if len(fields) >= 4 && fields[3] != "" {
			opts = strings.Split(fields[3], ",")
		}
		entries = append(entries, ProcMountEntry{
			Source:     unescapeMountPath(fields[0]),
			MountPoint: filepath.Clean(unescapeMountPath(fields[1])),
			FsType:     fields[2],
			Options:    opts,
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

// ReadProcMounts reads and decodes /proc/mounts (or a custom path for testing).
func ReadProcMounts(procMountsPath string) ([]ProcMountEntry, error) {
	if procMountsPath == "" {
		procMountsPath = "/proc/mounts"
	}
	f, err := os.Open(procMountsPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseProcMounts(f)
}

// MountedDeviceAt returns the mounted source device for the exact mountPoint in /proc/mounts, or "".
func MountedDeviceAt(mountPoint string) string {
	clean := filepath.Clean(mountPoint)
	entries, err := ReadProcMounts("/proc/mounts")
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.MountPoint == clean {
			return e.Source
		}
	}
	return ""
}

// HasMountOrSubmounts reports whether dir itself or any path beneath dir is mounted in /proc/mounts.
func HasMountOrSubmounts(dir string) bool {
	clean := filepath.Clean(dir)
	entries, err := ReadProcMounts("/proc/mounts")
	if err != nil {
		return false
	}
	prefix := clean + string(filepath.Separator)
	for _, e := range entries {
		if e.MountPoint == clean || strings.HasPrefix(e.MountPoint, prefix) {
			return true
		}
	}
	return false
}

// unescapeMountPath decodes octal escape sequences used by the kernel in /proc/mounts
// (e.g., \040 for space, \011 for tab, \012 for newline, \134 for backslash).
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

// isUnderWorkDir checks whether mountPath equals cleanWorkDir or is a subpath under it,
// avoiding false prefix matches (e.g., /home/eggs MUST NOT touch /home/eggs-backup).
func isUnderWorkDir(mountPath, cleanWorkDir string) bool {
	return mountPath == cleanWorkDir || strings.HasPrefix(mountPath, cleanWorkDir+"/")
}

// parseWorkDirMounts extracts from a /proc/mounts-formatted reader all mount points
// belonging to cleanWorkDir, ordered from deepest to shallowest.
// For equal path depth (e.g., multiple self-binds on the same path), it preserves LIFO order.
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
		return nil, fmt.Errorf("eternit: failed reading mount table: %w", err)
	}

	sort.Slice(found, func(i, j int) bool {
		if len(found[i].path) != len(found[j].path) {
			return len(found[i].path) > len(found[j].path)
		}
		// LIFO for stacked mounts on the exact same path
		return found[i].order > found[j].order
	})

	result := make([]string, len(found))
	for i, m := range found {
		result[i] = m.path
	}
	return result, nil
}

// FindWorkDirMounts reads /proc/mounts and returns the bottom-up ordered list
// of mount points rooted under workDir.
func FindWorkDirMounts(workDir string) ([]string, error) {
	cleanWorkDir, err := ValidateWorkDir(workDir)
	if err != nil {
		return nil, err
	}

	f, err := os.Open("/proc/mounts")
	if err != nil {
		return nil, fmt.Errorf("eternit: failed opening /proc/mounts: %w", err)
	}
	defer f.Close()

	return parseWorkDirMounts(f, cleanWorkDir)
}

// IsMountPoint checks whether targetPath is currently listed as mounted in /proc/mounts.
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

// umountPath unmounts a single path with blocking retries on EBUSY and a lazy MNT_DETACH fallback.
func umountPath(path string) error {
	err := syscall.Unmount(path, 0)
	if err == nil {
		return nil
	}
	if !errors.Is(err, syscall.EBUSY) {
		// If already unmounted in the meantime (EINVAL / ENOENT), treat as non-fatal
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

	fmt.Fprintf(os.Stderr, "[eternit] %s still busy after %d attempts, forcing lazy detach (MNT_DETACH)\n", path, ebusyRetries)
	if err := syscall.Unmount(path, syscall.MNT_DETACH); err != nil {
		if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOENT) {
			return nil
		}
		return fmt.Errorf("lazy umount(%q): %w", path, err)
	}
	return nil
}

// EternitDecontaminate safely unmounts bottom-up all mount points
// under workDir and flushes kernel buffers.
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

	fmt.Fprintf(os.Stderr, "[eternit] Decontamination started on %s (%d active mounts)\n", cleanWorkDir, len(mounts))

	var errs []error
	for _, mp := range mounts {
		if err := umountPath(mp); err != nil {
			fmt.Fprintf(os.Stderr, "[eternit] ERROR on %s: %v\n", mp, err)
			errs = append(errs, err)
		}
	}

	syscall.Sync()

	if len(errs) > 0 {
		return fmt.Errorf("eternit: incomplete decontamination for %s (%d errors)", cleanWorkDir, len(errs))
	}

	fmt.Fprintf(os.Stderr, "[eternit] Workspace secured: %s\n", cleanWorkDir)
	return nil
}

type registeredCleanup struct {
	id string
	fn func()
}

var (
	eternitCleanupMu    sync.Mutex
	eternitCleanupHooks []registeredCleanup
)

// RegisterEternitCleanup registers a process-level emergency cleanup callback (such as
// unmounting /tmp/eggs-luks-mnt-<pid>, closing /dev/mapper/eggs-luks-build-<pid>, and removing
// temporary LUKS images in /var/tmp) so StartEternitGuard executes it in LIFO order before os.Exit on SIGINT/SIGTERM.
func RegisterEternitCleanup(id string, fn func()) {
	if id == "" || fn == nil {
		return
	}
	eternitCleanupMu.Lock()
	defer eternitCleanupMu.Unlock()
	for i := range eternitCleanupHooks {
		if eternitCleanupHooks[i].id == id {
			eternitCleanupHooks[i].fn = fn
			return
		}
	}
	eternitCleanupHooks = append(eternitCleanupHooks, registeredCleanup{id: id, fn: fn})
}

// UnregisterEternitCleanup removes a previously registered emergency cleanup callback once normal teardown succeeds.
func UnregisterEternitCleanup(id string) {
	if id == "" {
		return
	}
	eternitCleanupMu.Lock()
	defer eternitCleanupMu.Unlock()
	for i := range eternitCleanupHooks {
		if eternitCleanupHooks[i].id == id {
			eternitCleanupHooks = append(eternitCleanupHooks[:i], eternitCleanupHooks[i+1:]...)
			return
		}
	}
}

func runRegisteredEternitCleanups() {
	eternitCleanupMu.Lock()
	hooks := make([]registeredCleanup, len(eternitCleanupHooks))
	copy(hooks, eternitCleanupHooks)
	eternitCleanupHooks = nil
	eternitCleanupMu.Unlock()

	for i := len(hooks) - 1; i >= 0; i-- {
		hooks[i].fn()
	}
}

// CleanupLuksTempArtifactsForPID detaches and removes any temporary LUKS2 build mount,
// dm-crypt mapper, and /var/tmp image file associated with pid.
func CleanupLuksTempArtifactsForPID(pid int) {
	if pid <= 0 {
		return
	}
	mntDir := fmt.Sprintf("/tmp/eggs-luks-mnt-%d", pid)
	mapperName := fmt.Sprintf("eggs-luks-build-%d", pid)
	mapperDev := "/dev/mapper/" + mapperName
	tmpImg := fmt.Sprintf("/var/tmp/eggs-root-luks-%d.img", pid)

	if mounted, err := IsMountPoint(mntDir); err == nil && mounted {
		_ = umountPath(mntDir)
	} else if _, stErr := os.Lstat(mntDir); stErr == nil {
		_ = syscall.Unmount(mntDir, 0)
		_ = syscall.Unmount(mntDir, syscall.MNT_DETACH)
	}
	_ = os.Remove(mntDir)

	if _, err := os.Lstat(mapperDev); err == nil {
		_ = RunCmd("/", "cryptsetup", "close", mapperName)
	}
	_ = os.Remove(tmpImg)
}

// EternitGuard intercepts termination signals (SIGINT, SIGTERM, SIGHUP)
// and guarantees that EternitDecontaminate (plus any registered LUKS/temp cleanup hooks)
// runs once on either normal/error/panic exit (via defer Close()) or kill/Ctrl+C.
type EternitGuard struct {
	workDir string
	sigCh   chan os.Signal
	doneCh  chan struct{}
	once    sync.Once
	mu      sync.Mutex
	lastErr error
}

// StartEternitGuard immediately activates the signal guard for workDir.
// Typical usage:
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
			fmt.Fprintf(os.Stderr, "\n[eternit] Received signal %v: starting emergency unmount on %s...\n", sig, g.workDir)
			_ = g.teardown()
			// Exit with conventional code 128 + signal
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
		runRegisteredEternitCleanups()
		CleanupLuksTempArtifactsForPID(os.Getpid())
		g.lastErr = EternitDecontaminate(g.workDir)
	})
	return g.lastErr
}

// Close disarms the signal listener and performs final decontamination (idempotent).
func (g *EternitGuard) Close() error {
	return g.teardown()
}
