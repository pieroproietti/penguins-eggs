package ovary

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"penguins-eggs/src/sys"
)

// DefaultLuksPassphrase is the default passphrase suggested by eggs produce --crypted.
const DefaultLuksPassphrase = "evolution"

// LuksCryptoConfig defines cryptographic parameters for cryptsetup luksFormat.
type LuksCryptoConfig struct {
	Cipher        string // Default: "aes-xts-plain64"
	KeySize       int    // Default: 512 (AES-256-XTS)
	Hash          string // Default: "sha256"
	SectorSize    int    // Default: 512 (compatible with loop devices)
	Pbkdf         string // Default: "argon2id" ("argon2id", "argon2i", "pbkdf2")
	PbkdfMemory   int    // KiB for argon2 (default: 524288 = 512 MiB)
	PbkdfParallel int    // Threads for argon2 (default: 4)
	IterTime      int    // Milliseconds for pbkdf2 (default: 2000)
}

// DefaultLuksCryptoConfig returns the recommended maximum-security LUKS2 profile.
func DefaultLuksCryptoConfig() LuksCryptoConfig {
	return LuksCryptoConfig{
		Cipher:        "aes-xts-plain64",
		KeySize:       512,
		Hash:          "sha256",
		SectorSize:    512,
		Pbkdf:         "argon2id",
		PbkdfMemory:   524288,
		PbkdfParallel: 4,
		IterTime:      2000,
	}
}

// Normalized applies safe default values to any zeroed fields.
func (c LuksCryptoConfig) Normalized() LuksCryptoConfig {
	def := DefaultLuksCryptoConfig()
	if strings.TrimSpace(c.Cipher) == "" {
		c.Cipher = def.Cipher
	}
	if c.KeySize <= 0 {
		c.KeySize = def.KeySize
	}
	if strings.TrimSpace(c.Hash) == "" {
		c.Hash = def.Hash
	}
	// On live-boot loop devices, a 512-byte sector size ensures universal compatibility
	if c.SectorSize != 512 && c.SectorSize != 4096 {
		c.SectorSize = 512
	}
	if strings.TrimSpace(c.Pbkdf) == "" {
		c.Pbkdf = def.Pbkdf
	}
	if c.PbkdfMemory <= 0 {
		c.PbkdfMemory = def.PbkdfMemory
	}
	if c.PbkdfParallel <= 0 {
		c.PbkdfParallel = def.PbkdfParallel
	}
	if c.IterTime <= 0 {
		c.IterTime = def.IterTime
	}
	return c
}

// FormatCryptsetupArgs generates the flag list for `cryptsetup luksFormat`.
func (c LuksCryptoConfig) FormatCryptsetupArgs() []string {
	n := c.Normalized()
	args := []string{
		"--type", "luks2",
		"--cipher", n.Cipher,
		"--key-size", strconv.Itoa(n.KeySize),
		"--hash", n.Hash,
		"--sector-size", strconv.Itoa(n.SectorSize),
		"--pbkdf", n.Pbkdf,
	}
	switch n.Pbkdf {
	case "argon2id", "argon2i":
		args = append(args,
			"--pbkdf-memory", strconv.Itoa(n.PbkdfMemory),
			"--pbkdf-parallel", strconv.Itoa(n.PbkdfParallel),
		)
	case "pbkdf2":
		args = append(args, "--iter-time", strconv.Itoa(n.IterTime))
	}
	return args
}

// bellPremountScript is the initramfs-tools live-premount script (BELL: Boot Encrypted Linux Live)
// that locates /live/root.img on the ISO/USB medium, unlocks it read-only at
// /dev/mapper/live-root (via Plymouth or console), and hands control over to live-boot.
const bellPremountScript = `#!/bin/sh
# /scripts/live-premount/boot-encrypted-root.sh
# BELL: Boot Encrypted Linux Live

case "$1" in
    prereqs)
        echo ""
        exit 0
        ;;
esac

echo "BELL: Boot Encrypted Linux Live"

modprobe loop 2>/dev/null || true
modprobe sr_mod 2>/dev/null || true
modprobe cdrom 2>/dev/null || true
modprobe usb_storage 2>/dev/null || true
modprobe uas 2>/dev/null || true
modprobe sd_mod 2>/dev/null || true
modprobe nvme 2>/dev/null || true
modprobe isofs 2>/dev/null || true
modprobe vfat 2>/dev/null || true
modprobe dm_mod 2>/dev/null || true
modprobe dm_crypt 2>/dev/null || true
modprobe algif_skcipher 2>/dev/null || true
modprobe af_alg 2>/dev/null || true
modprobe xts 2>/dev/null || true
modprobe ext4 2>/dev/null || true
modprobe squashfs 2>/dev/null || true
sleep 2

mkdir -p /mnt/live-media
BELL_MEDIA_MNT="/mnt/live-media"
LIVE_DEV=""

MAX_WAIT_DEV=20
COUNT_DEV=0
while [ -z "$LIVE_DEV" ] && [ $COUNT_DEV -lt $MAX_WAIT_DEV ]; do
    ls /dev >/dev/null 2>&1
    for dev in /dev/sr* /dev/sd* /dev/vd* /dev/nvme*n* /dev/mmcblk*; do
        if [ ! -b "$dev" ]; then continue; fi
        if mount -o ro "$dev" "$BELL_MEDIA_MNT" 2>/dev/null; then
            if [ -f "${BELL_MEDIA_MNT}/live/root.img" ]; then
                echo "BELL: Found encrypted live media on $dev"
                LIVE_DEV="$dev"
                break 2
            else
                umount "$BELL_MEDIA_MNT" 2>/dev/null || true
            fi
        fi
    done
    sleep 1
    COUNT_DEV=$((COUNT_DEV + 1))
done

if [ -z "$LIVE_DEV" ]; then
    echo "BELL: Error: no live BELL drive found!"
    ls /dev
    exit 1
fi

ROOT_IMG="${BELL_MEDIA_MNT}/live/root.img"
LOSETUP_BIN="/sbin/losetup"
[ -x /usr/sbin/losetup ] && LOSETUP_BIN="/usr/sbin/losetup"

LOOP_DEV=$("$LOSETUP_BIN" -f --show "$ROOT_IMG" 2>/dev/null)
if [ -z "$LOOP_DEV" ] || [ ! -b "$LOOP_DEV" ]; then
    echo "BELL: Error: loop association failed for $ROOT_IMG!"
    exit 1
fi
echo "BELL: $ROOT_IMG associated to $LOOP_DEV"

MAX_ATTEMPTS=3
ATTEMPT=1
UNLOCKED=0

while [ $ATTEMPT -le $MAX_ATTEMPTS ]; do
    if command -v plymouth >/dev/null 2>&1 && plymouth --ping 2>/dev/null; then
        if plymouth ask-for-password --prompt="Enter passphrase ($ATTEMPT/$MAX_ATTEMPTS)" | cryptsetup open --readonly --key-file - "$LOOP_DEV" live-root; then
            UNLOCKED=1
            break
        elif [ $ATTEMPT -lt $MAX_ATTEMPTS ]; then
            plymouth display-message --text="Incorrect passphrase. Try again..."
            sleep 2
        fi
    else
        echo "Please enter passphrase for $LOOP_DEV ($ATTEMPT/$MAX_ATTEMPTS):"
        if cryptsetup open --readonly "$LOOP_DEV" live-root; then
            UNLOCKED=1
            break
        elif [ $ATTEMPT -lt $MAX_ATTEMPTS ]; then
            echo "Incorrect passphrase. Please try again."
        fi
    fi
    ATTEMPT=$((ATTEMPT + 1))
    sleep 1
done

if [ $UNLOCKED -eq 0 ]; then
    if command -v plymouth >/dev/null 2>&1 && plymouth --ping 2>/dev/null; then
        plymouth display-message --text="LUKS Unlock Failed: Max attempts reached"
        sleep 5
    fi
    "$LOSETUP_BIN" -d "$LOOP_DEV" 2>/dev/null || true
    exit 1
fi

MAX_WAIT_MAP=10
COUNT_MAP=0
while [ ! -b /dev/mapper/live-root ] && [ $COUNT_MAP -lt $MAX_WAIT_MAP ]; do
    sleep 1
    COUNT_MAP=$((COUNT_MAP + 1))
done

if [ ! -b /dev/mapper/live-root ]; then
    echo "BELL: Error: /dev/mapper/live-root did not appear."
    cryptsetup close live-root 2>/dev/null || true
    "$LOSETUP_BIN" -d "$LOOP_DEV" 2>/dev/null || true
    exit 1
fi

echo "BELL: /dev/mapper/live-root ready. Handing off to live-boot."
exit 0
`

// bellInitramfsHook forces inclusion of cryptsetup, losetup, support libraries
// (libgcc_s, OpenSSL providers), and dm-crypt/crypto kernel modules into the initrd even when
// the host cryptroot hook is temporarily disabled to prevent errors on an OverlayFS root.
const bellInitramfsHook = `#!/bin/sh
PREREQ=""
case "$1" in
    prereqs)
        echo "${PREREQ}"
        exit 0
        ;;
esac

. /usr/share/initramfs-tools/hook-functions

for bin in /sbin/cryptsetup /usr/sbin/cryptsetup /sbin/dmsetup /usr/sbin/dmsetup /sbin/losetup /usr/sbin/losetup /usr/bin/rsync; do
    if [ -x "$bin" ]; then
        dest="/sbin"
        case "$bin" in */bin/*) dest="/bin" ;; esac
        copy_exec "$bin" "$dest" || true
    fi
done

copy_libgcc || true

for ossl_dir in /usr/lib/*/ossl-modules /lib/*/ossl-modules; do
    if [ -d "$ossl_dir" ]; then
        for mod in "$ossl_dir"/*.so; do
            [ -f "$mod" ] && copy_exec "$mod" || true
        done
    fi
done

for mod in loop sr_mod cdrom isofs vfat dm_mod dm_crypt ext4 squashfs algif_skcipher af_alg xts cbc essiv authenc sha256 sha256_generic sha512 sha512_generic aes_generic aesni_intel serpent_generic twofish_generic; do
    manual_add_modules "$mod" 2>/dev/null || true
done

copy_modules_dir kernel/crypto 2>/dev/null || true

mkdir -p "${DESTDIR}/etc/live/boot"
cat <<'EOF_EGGS_LIVEBOOT_CONF' > "${DESTDIR}/etc/live/boot/zz-eggs-liveboot.conf"
# Generated by penguins-eggs for live-boot early userspace (BELL)
NONETWORKING="true"
LIVE_SWAP="false"
export NONETWORKING LIVE_SWAP
EOF_EGGS_LIVEBOOT_CONF

rm -f "${DESTDIR}/conf/uuid.conf" "${DESTDIR}/cryptroot/crypttab"
exit 0
`

var execBellMkinitramfs = func(liveRoot, relTmp, kernelVersion string) error {
	cmd := exec.Command("chroot", liveRoot,
		"/usr/bin/env",
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"DEBIAN_FRONTEND=noninteractive",
		"CRYPTSETUP=y",
		"mkinitramfs", "-o", "/"+relTmp, kernelVersion,
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// BuildBellEncryptedInitramfs builds the LUKS2 (BELL) initramfs inside liveroot for Debian/Devuan (live-boot),
// temporarily disabling the host cryptroot hook and restoring a clean liveroot upon completion.
func BuildBellEncryptedInitramfs(liveRoot string, kernelVersion string, outputPath string) error {
	initToolsDir := filepath.Join(liveRoot, "etc/initramfs-tools")
	confDir := filepath.Join(initToolsDir, "conf.d")
	premountDir := filepath.Join(initToolsDir, "scripts/live-premount")
	hooksDir := filepath.Join(initToolsDir, "hooks")

	for _, d := range []string{confDir, premountDir, hooksDir, filepath.Dir(outputPath)} {
		if err := os.MkdirAll(d, 0755); err != nil {
			return err
		}
	}

	if err := os.WriteFile(filepath.Join(confDir, "resume"), []byte("RESUME=none\n"), 0644); err != nil {
		return err
	}
	liveDropin := filepath.Join(confDir, "zz-eggs-live")
	liveConf := "# Temporary penguins-eggs live initramfs overrides (BELL)\nMODULES=most\nBUSYBOX=y\nRESUME=none\n"
	if err := os.WriteFile(liveDropin, []byte(liveConf), 0644); err != nil {
		return err
	}
	defer os.Remove(liveDropin)

	if err := appendInitramfsModules(filepath.Join(initToolsDir, "modules"),
		[]string{"virtio_pci", "virtio_blk", "virtio_scsi", "sr_mod", "cdrom", "loop", "squashfs", "isofs", "vfat", "ext4", "overlay", "dm_crypt"}); err != nil {
		return err
	}

	premountFile := filepath.Join(premountDir, "boot-encrypted-root.sh")
	hookFile := filepath.Join(hooksDir, "eggs-bell-luks")
	crypttabFile := filepath.Join(liveRoot, "etc/crypttab")

	origCrypttab, hadCrypttab := readFileOptional(crypttabFile)

	cryptrootHook := filepath.Join(liveRoot, "usr/share/initramfs-tools/hooks/cryptroot")
	cryptrootDisabled := cryptrootHook + ".eggs-disabled"
	hadCryptroot := false

	defer func() {
		if hadCryptroot {
			_ = os.Rename(cryptrootDisabled, cryptrootHook)
		}
		_ = os.Remove(premountFile)
		_ = os.Remove(hookFile)
		if hadCrypttab {
			_ = os.WriteFile(crypttabFile, origCrypttab, 0644)
		} else {
			_ = os.Remove(crypttabFile)
		}
	}()

	if err := os.WriteFile(premountFile, []byte(bellPremountScript), 0755); err != nil {
		return fmt.Errorf("write BELL live-premount script: %w", err)
	}
	if err := os.WriteFile(hookFile, []byte(bellInitramfsHook), 0755); err != nil {
		return fmt.Errorf("write BELL initramfs hook: %w", err)
	}
	if err := os.WriteFile(crypttabFile, []byte("# Dummy entry for BELL encrypted live initrd\ncryptroot UUID=none none luks\n"), 0644); err != nil {
		return fmt.Errorf("write temporary /etc/crypttab: %w", err)
	}

	if _, err := os.Stat(cryptrootHook); err == nil {
		if err := os.Rename(cryptrootHook, cryptrootDisabled); err == nil {
			hadCryptroot = true
		}
	}

	relTmp := "boot/eggs-initrd-luks.img"
	hostTmp := filepath.Join(liveRoot, relTmp)
	_ = os.Remove(hostTmp)
	defer os.Remove(hostTmp)

	if err := execBellMkinitramfs(liveRoot, relTmp, kernelVersion); err != nil {
		return fmt.Errorf("LUKS mkinitramfs failed (%s): %w", kernelVersion, err)
	}

	return sys.CopyFileStreaming(hostTmp, outputPath)
}

// LuksWrapOptions configures wrapping filesystem.squashfs inside the LUKS2 root.img container.
type LuksWrapOptions struct {
	SquashfsPath string           // e.g., "<isodir>/live/filesystem.squashfs"
	DestRootImg  string           // e.g., "<isodir>/live/root.img"
	InnerLiveDir string           // Inner directory inside the ext4 container (default: "live")
	Passphrase   string           // LUKS2 passphrase (never written to disk, passed via stdin)
	Crypto       LuksCryptoConfig // LUKS2 cipher parameters
}

// ComputeLuksContainerSize computes the 4 MiB-aligned container size to hold a SquashFS
// of sqfsBytes plus ext4 overhead (4%), LUKS2 header (32 MiB), and safety margin (120 MiB).
func ComputeLuksContainerSize(sqfsBytes int64) int64 {
	const (
		luksHeader = int64(32 * 1024 * 1024)
		safetyBuf  = int64(120 * 1024 * 1024)
		align      = int64(4 * 1024 * 1024)
	)
	overhead := sqfsBytes * 4 / 100
	total := sqfsBytes + overhead + luksHeader + safetyBuf
	return ((total + align - 1) / align) * align
}

// WrapSquashfsInLuks wraps SquashfsPath inside an ext4-formatted LUKS2 volume
// and saves the final container to DestRootImg (removing the plaintext SquashFS from the ISO).
func WrapSquashfsInLuks(opts LuksWrapOptions) error {
	if strings.TrimSpace(opts.Passphrase) == "" {
		return fmt.Errorf("empty LUKS passphrase")
	}
	st, err := os.Stat(opts.SquashfsPath)
	if err != nil {
		return fmt.Errorf("squashfs not found (%s): %w", opts.SquashfsPath, err)
	}

	innerDir := strings.Trim(strings.TrimSpace(opts.InnerLiveDir), "/")
	if innerDir == "" {
		innerDir = "live"
	}

	containerSize := ComputeLuksContainerSize(st.Size())
	pid := os.Getpid()
	tmpImg := fmt.Sprintf("/var/tmp/eggs-root-luks-%d.img", pid)
	mntDir := fmt.Sprintf("/tmp/eggs-luks-mnt-%d", pid)
	mapperName := fmt.Sprintf("eggs-luks-build-%d", pid)
	mapperDev := "/dev/mapper/" + mapperName
	cleanupID := fmt.Sprintf("luks-wrap-%d", pid)

	fmt.Printf("    [LUKS2] SquashFS: %d MiB -> Container root.img: %d MiB\n",
		st.Size()/(1024*1024), containerSize/(1024*1024))

	var (
		stateMu     sync.Mutex
		mounted     bool
		opened      bool
		cleanupOnce sync.Once
	)
	setState := func(isMounted, isOpened bool) {
		stateMu.Lock()
		mounted = isMounted
		opened = isOpened
		stateMu.Unlock()
	}
	cleanupFn := func() {
		cleanupOnce.Do(func() {
			stateMu.Lock()
			wasMounted := mounted
			wasOpened := opened
			mounted = false
			opened = false
			stateMu.Unlock()

			if wasMounted {
				_ = syscall.Unmount(mntDir, 0)
				_ = syscall.Unmount(mntDir, syscall.MNT_DETACH)
			}
			_ = os.Remove(mntDir)
			if wasOpened {
				_ = exec.Command("cryptsetup", "close", mapperName).Run()
			}
			_ = os.Remove(tmpImg)
		})
	}
	sys.RegisterEternitCleanup(cleanupID, cleanupFn)
	defer func() {
		sys.UnregisterEternitCleanup(cleanupID)
		cleanupFn()
	}()

	f, err := os.OpenFile(tmpImg, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0600)
	if err != nil {
		return fmt.Errorf("create temporary container %s: %w", tmpImg, err)
	}
	if tErr := f.Truncate(containerSize); tErr != nil {
		f.Close()
		return fmt.Errorf("truncate container %s: %w", tmpImg, tErr)
	}
	f.Close()

	fmtArgs := append([]string{"luksFormat", "--batch-mode"}, opts.Crypto.FormatCryptsetupArgs()...)
	fmtArgs = append(fmtArgs, "--key-file", "-", tmpImg)
	fmt.Println("    [LUKS2] Formatting encrypted volume (cryptsetup luksFormat)...")
	luksFmt := exec.Command("cryptsetup", fmtArgs...)
	luksFmt.Stdin = strings.NewReader(opts.Passphrase)
	luksFmt.Stdout = os.Stdout
	luksFmt.Stderr = os.Stderr
	if err := luksFmt.Run(); err != nil {
		return fmt.Errorf("cryptsetup luksFormat failed: %w", err)
	}

	fmt.Printf("    [LUKS2] Opening container -> %s...\n", mapperDev)
	luksOpen := exec.Command("cryptsetup", "luksOpen", "--key-file", "-", tmpImg, mapperName)
	luksOpen.Stdin = strings.NewReader(opts.Passphrase)
	luksOpen.Stdout = os.Stdout
	luksOpen.Stderr = os.Stderr
	if err := luksOpen.Run(); err != nil {
		return fmt.Errorf("cryptsetup luksOpen failed: %w", err)
	}
	setState(false, true)

	fmt.Println("    [LUKS2] Creating inner ext4 filesystem (label: live-root)...")
	mkfs := exec.Command("mkfs.ext4", "-q", "-m", "0", "-O", "^has_journal", "-L", "live-root", mapperDev)
	mkfs.Stdout = os.Stdout
	mkfs.Stderr = os.Stderr
	if err := mkfs.Run(); err != nil {
		return fmt.Errorf("mkfs.ext4 on %s failed: %w", mapperDev, err)
	}

	if err := os.MkdirAll(mntDir, 0700); err != nil {
		return err
	}
	if err := syscall.Mount(mapperDev, mntDir, "ext4", 0, ""); err != nil {
		return fmt.Errorf("mount %s on %s failed: %w", mapperDev, mntDir, err)
	}
	setState(true, true)

	innerTargetDir := filepath.Join(mntDir, innerDir)
	if err := os.MkdirAll(innerTargetDir, 0755); err != nil {
		return err
	}
	innerSquash := filepath.Join(innerTargetDir, filepath.Base(opts.SquashfsPath))
	fmt.Println("    [LUKS2] Moving SquashFS into encrypted container...")
	if err := moveFileAcrossFS(opts.SquashfsPath, innerSquash); err != nil {
		return fmt.Errorf("move squashfs into LUKS container: %w", err)
	}
	syscall.Sync()

	if err := syscall.Unmount(mntDir, 0); err != nil {
		return fmt.Errorf("unmount LUKS container failed: %w", err)
	}
	setState(false, true)

	if err := exec.Command("cryptsetup", "close", mapperName).Run(); err != nil {
		return fmt.Errorf("close LUKS mapper %s failed: %w", mapperName, err)
	}
	setState(false, false)

	if err := os.MkdirAll(filepath.Dir(opts.DestRootImg), 0755); err != nil {
		return err
	}
	if err := moveFileAcrossFS(tmpImg, opts.DestRootImg); err != nil {
		return fmt.Errorf("move root.img to %s failed: %w", opts.DestRootImg, err)
	}
	_ = os.Chmod(opts.DestRootImg, 0644)
	fmt.Printf("    [LUKS2] Encrypted container ready: %s\n", opts.DestRootImg)
	return nil
}

func moveFileAcrossFS(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := sys.CopyFileStreaming(src, dst); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return os.Remove(src)
}

func readFileOptional(path string) ([]byte, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	return raw, true
}

func appendInitramfsModules(modulesPath string, required []string) error {
	existing, _ := os.ReadFile(modulesPath)
	lines := strings.Split(string(existing), "\n")
	present := make(map[string]bool, len(lines))
	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			present[strings.Fields(trimmed)[0]] = true
		}
	}

	var toAppend []string
	for _, mod := range required {
		if !present[mod] {
			toAppend = append(toAppend, mod)
		}
	}
	if len(toAppend) == 0 {
		return nil
	}
	f, err := os.OpenFile(modulesPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		_, _ = f.WriteString("\n")
	}
	_, err = f.WriteString(strings.Join(toAppend, "\n") + "\n")
	return err
}
