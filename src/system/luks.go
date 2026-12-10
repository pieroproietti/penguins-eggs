package system

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// DefaultLuksPassphrase è la passphrase di default proposta da eggs produce --crypted.
const DefaultLuksPassphrase = "evolution"

// LuksCryptoConfig definisce i parametri crittografici per cryptsetup luksFormat.
type LuksCryptoConfig struct {
	Cipher        string // Default: "aes-xts-plain64"
	KeySize       int    // Default: 512 (AES-256-XTS)
	Hash          string // Default: "sha256"
	SectorSize    int    // Default: 512 (compatibile con loop device)
	Pbkdf         string // Default: "argon2id" ("argon2id", "argon2i", "pbkdf2")
	PbkdfMemory   int    // KiB per argon2 (default: 524288 = 512 MiB)
	PbkdfParallel int    // Thread per argon2 (default: 4)
	IterTime      int    // Millisecondi per pbkdf2 (default: 2000)
}

// DefaultLuksCryptoConfig restituisce il profilo LUKS2 di massima sicurezza raccomandato.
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

// Normalized applica valori di default sicuri ai campi eventualmente lasciati a zero.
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
	// Sui loop device di boot live il sector-size 512 garantisce compatibilità universale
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

// FormatCryptsetupArgs genera la lista di flag per `cryptsetup luksFormat`.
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

// bellPremountScript è lo script initramfs-tools live-premount (BELL: Boot Encrypted Linux Live)
// che individua /live/root.img sul supporto ISO/USB, lo sblocca in sola lettura su
// /dev/mapper/live-root (via Plymouth o console) e cede il controllo a live-boot.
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

// bellInitramfsHook forza l'inclusione nell'initrd di cryptsetup, losetup, librerie
// di supporto (libgcc_s, provider OpenSSL) e moduli kernel dm-crypt/crypto anche quando
// l'hook host cryptroot viene disinnescato per evitare l'errore su root OverlayFS.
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

for mod in loop dm_mod dm_crypt ext4 squashfs algif_skcipher af_alg xts cbc essiv authenc sha256 sha256_generic sha512 sha512_generic aes_generic aesni_intel serpent_generic twofish_generic; do
    manual_add_modules "$mod" 2>/dev/null || true
done

copy_modules_dir kernel/crypto 2>/dev/null || true
exit 0
`

// BuildBellEncryptedInitramfs genera l'initramfs LUKS2 (BELL) dentro liveroot per Debian/Devuan (live-boot),
// disinnescando temporaneamente l'hook host cryptroot e ripristinando liveroot pulito al termine.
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

	// Disabilita resume da swap dell'host e assicura moduli virtio/isofs/overlay
	if err := os.WriteFile(filepath.Join(confDir, "resume"), []byte("RESUME=none\n"), 0644); err != nil {
		return err
	}
	if err := appendInitramfsModules(filepath.Join(initToolsDir, "modules"),
		[]string{"virtio_pci", "virtio_blk", "virtio_scsi", "isofs", "overlay", "dm_crypt", "loop"}); err != nil {
		return err
	}

	premountFile := filepath.Join(premountDir, "boot-encrypted-root.sh")
	hookFile := filepath.Join(hooksDir, "eggs-bell-luks")
	crypttabFile := filepath.Join(liveRoot, "etc/crypttab")

	origCrypttab, hadCrypttab := readFileOptional(crypttabFile)

	// Ripristino garantito di liveroot prima che mksquashfs lo comprima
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
		return fmt.Errorf("scrittura script BELL live-premount: %w", err)
	}
	if err := os.WriteFile(hookFile, []byte(bellInitramfsHook), 0755); err != nil {
		return fmt.Errorf("scrittura hook initramfs BELL: %w", err)
	}
	if err := os.WriteFile(crypttabFile, []byte("# Dummy entry for BELL encrypted live initrd\ncryptroot UUID=none none luks\n"), 0644); err != nil {
		return fmt.Errorf("scrittura /etc/crypttab temporaneo: %w", err)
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

	cmd := exec.Command("chroot", liveRoot,
		"/usr/bin/env",
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"DEBIAN_FRONTEND=noninteractive",
		"CRYPTSETUP=y",
		"mkinitramfs", "-o", "/"+relTmp, kernelVersion,
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("mkinitramfs LUKS fallito (%s): %w", kernelVersion, err)
	}

	return CopyFileStreaming(hostTmp, outputPath)
}

// LuksWrapOptions configura l'incapsulamento di filesystem.squashfs nel container LUKS2 root.img.
type LuksWrapOptions struct {
	SquashfsPath string           // Es. "<isodir>/live/filesystem.squashfs"
	DestRootImg  string           // Es. "<isodir>/live/root.img"
	InnerLiveDir string           // Directory interna nel container ext4 (default: "live")
	Passphrase   string           // Passphrase LUKS2 (mai scritta su disco, passata via stdin)
	Crypto       LuksCryptoConfig // Parametri algoritmici LUKS2
}

// ComputeLuksContainerSize calcola la dimensione allineata a 4 MiB per contenere uno SquashFS
// di sqfsBytes byte più overhead ext4 (4%), header LUKS2 (32 MiB) e margine di sicurezza (120 MiB).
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

// WrapSquashfsInLuks incapsula SquashfsPath dentro un volume LUKS2 formattato ext4
// e salva il container finale in DestRootImg (rimuovendo lo SquashFS in chiaro dalla ISO).
func WrapSquashfsInLuks(opts LuksWrapOptions) error {
	if strings.TrimSpace(opts.Passphrase) == "" {
		return fmt.Errorf("passphrase LUKS vuota")
	}
	st, err := os.Stat(opts.SquashfsPath)
	if err != nil {
		return fmt.Errorf("squashfs non trovato (%s): %w", opts.SquashfsPath, err)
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

	fmt.Printf("    [LUKS2] SquashFS: %d MiB -> Container root.img: %d MiB\n",
		st.Size()/(1024*1024), containerSize/(1024*1024))

	mounted := false
	opened := false
	defer func() {
		if mounted {
			_ = syscall.Unmount(mntDir, 0)
			_ = syscall.Unmount(mntDir, syscall.MNT_DETACH)
		}
		_ = os.Remove(mntDir)
		if opened {
			_ = exec.Command("cryptsetup", "close", mapperName).Run()
		}
		_ = os.Remove(tmpImg)
	}()

	// 1. Allocazione file sparse container
	f, err := os.OpenFile(tmpImg, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0600)
	if err != nil {
		return fmt.Errorf("creazione container temporaneo %s: %w", tmpImg, err)
	}
	if tErr := f.Truncate(containerSize); tErr != nil {
		f.Close()
		return fmt.Errorf("truncate container %s: %w", tmpImg, tErr)
	}
	f.Close()

	// 2. cryptsetup luksFormat (passphrase inviata via stdin, mai su disco o argv)
	fmtArgs := append([]string{"luksFormat", "--batch-mode"}, opts.Crypto.FormatCryptsetupArgs()...)
	fmtArgs = append(fmtArgs, "--key-file", "-", tmpImg)
	fmt.Println("    [LUKS2] Formattazione volume cifrato (cryptsetup luksFormat)...")
	luksFmt := exec.Command("cryptsetup", fmtArgs...)
	luksFmt.Stdin = strings.NewReader(opts.Passphrase)
	luksFmt.Stdout = os.Stdout
	luksFmt.Stderr = os.Stderr
	if err := luksFmt.Run(); err != nil {
		return fmt.Errorf("cryptsetup luksFormat fallito: %w", err)
	}

	// 3. cryptsetup luksOpen
	fmt.Printf("    [LUKS2] Apertura container -> %s...\n", mapperDev)
	luksOpen := exec.Command("cryptsetup", "luksOpen", "--key-file", "-", tmpImg, mapperName)
	luksOpen.Stdin = strings.NewReader(opts.Passphrase)
	luksOpen.Stdout = os.Stdout
	luksOpen.Stderr = os.Stderr
	if err := luksOpen.Run(); err != nil {
		return fmt.Errorf("cryptsetup luksOpen fallito: %w", err)
	}
	opened = true

	// 4. Formattazione ext4 senza journal e senza blocchi riservati root
	fmt.Println("    [LUKS2] Creazione filesystem ext4 interno (label: live-root)...")
	mkfs := exec.Command("mkfs.ext4", "-q", "-m", "0", "-O", "^has_journal", "-L", "live-root", mapperDev)
	mkfs.Stdout = os.Stdout
	mkfs.Stderr = os.Stderr
	if err := mkfs.Run(); err != nil {
		return fmt.Errorf("mkfs.ext4 su %s fallito: %w", mapperDev, err)
	}

	// 5. Mount e spostamento di filesystem.squashfs dentro il container cifrato
	if err := os.MkdirAll(mntDir, 0700); err != nil {
		return err
	}
	if err := syscall.Mount(mapperDev, mntDir, "ext4", 0, ""); err != nil {
		return fmt.Errorf("mount %s su %s fallito: %w", mapperDev, mntDir, err)
	}
	mounted = true

	innerTargetDir := filepath.Join(mntDir, innerDir)
	if err := os.MkdirAll(innerTargetDir, 0755); err != nil {
		return err
	}
	innerSquash := filepath.Join(innerTargetDir, filepath.Base(opts.SquashfsPath))
	fmt.Println("    [LUKS2] Trasferimento SquashFS dentro il container cifrato...")
	if err := moveFileAcrossFS(opts.SquashfsPath, innerSquash); err != nil {
		return fmt.Errorf("trasferimento squashfs nel container LUKS: %w", err)
	}
	syscall.Sync()

	// 6. Chiusura pulita del mount e del mapper LUKS
	if err := syscall.Unmount(mntDir, 0); err != nil {
		return fmt.Errorf("umount container LUKS fallito: %w", err)
	}
	mounted = false

	if err := exec.Command("cryptsetup", "close", mapperName).Run(); err != nil {
		return fmt.Errorf("chiusura mapper LUKS %s fallita: %w", mapperName, err)
	}
	opened = false

	// 7. Posizionamento finale in isodir/live/root.img
	if err := os.MkdirAll(filepath.Dir(opts.DestRootImg), 0755); err != nil {
		return err
	}
	if err := moveFileAcrossFS(tmpImg, opts.DestRootImg); err != nil {
		return fmt.Errorf("spostamento root.img in %s fallito: %w", opts.DestRootImg, err)
	}
	_ = os.Chmod(opts.DestRootImg, 0644)
	fmt.Printf("    [LUKS2] Container cifrato pronto: %s\n", opts.DestRootImg)
	return nil
}

func moveFileAcrossFS(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := CopyFileStreaming(src, dst); err != nil {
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
