package sys

import (
	"crypto/rand"
	"crypto/sha512"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

const SafeSystemPath = "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// FileExists controlla se un file o eseguibile esiste relativo a rootDir.
func FileExists(rootDir, relPath string) bool {
	fullPath := filepath.Join(rootDir, relPath)
	info, err := os.Stat(fullPath)
	return err == nil && !info.IsDir()
}

// RegularFileExists controlla se path esiste ed è un file regolare.
func RegularFileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// BuildCmd prepara un exec.Cmd diretto (se rootDir è "/") oppure tramite chroot,
// garantendo che /usr/sbin e /sbin siano sempre nel PATH (fondamentale su Debian).
func BuildCmd(rootDir string, name string, args ...string) *exec.Cmd {
	var cmd *exec.Cmd
	if rootDir == "" || rootDir == "/" {
		cmd = exec.Command(name, args...)
	} else {
		chrootBin := "chroot"
		if _, err := os.Stat("/usr/sbin/chroot"); err == nil {
			chrootBin = "/usr/sbin/chroot"
		}
		chrootArgs := append([]string{rootDir, name}, args...)
		cmd = exec.Command(chrootBin, chrootArgs...)
	}
	cmd.Env = append(os.Environ(), SafeSystemPath)
	return cmd
}

// RunCmd esegue un comando direttamente (se rootDir è "/") oppure tramite chroot,
// allegando l'output diagnostico (stdout/stderr) in caso di errore.
func RunCmd(rootDir string, name string, args ...string) error {
	out, err := BuildCmd(rootDir, name, args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// RunCmdOutput esegue un comando e restituisce lo stdout.
func RunCmdOutput(rootDir string, name string, args ...string) ([]byte, error) {
	return BuildCmd(rootDir, name, args...).Output()
}

// LinuxUnameArch converte l'architettura Go (GOARCH) nel nome restituito da `uname -m`
// usato dagli hook runtime archiso e miso (es. /arch/x86_64/airootfs.sfs).
func LinuxUnameArch(goarch string) string {
	switch goarch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "386":
		return "i686"
	default:
		return goarch
	}
}

// CopyFileStreaming copia src in dst in streaming tramite io.Copy creando le directory intermedie.
func CopyFileStreaming(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}

// KernelInfo descrive il kernel individuato nel filesystem target.
type KernelInfo struct {
	Version     string // Es. "6.12.57+deb13-amd64"
	VmlinuzPath string // Percorso completo all'immagine kernel (vmlinuz)
}

// DetectKernel individua la versione del kernel e il relativo file vmlinuz dentro rootDir.
// Preferisce il kernel attualmente in esecuzione (uname -r) se i suoi moduli sono presenti
// in rootDir, altrimenti seleziona la versione più recente installata in lib/modules.
func DetectKernel(rootDir string) (*KernelInfo, error) {
	if rootDir == "" {
		rootDir = "/"
	}

	running := unameRelease()
	var kver string

	if running != "" && hasKernelModules(rootDir, running) {
		kver = running
	} else {
		versions := listInstalledModuleVersions(rootDir)
		if len(versions) == 0 {
			return nil, fmt.Errorf("kernel: nessuna directory moduli trovata in %s/lib/modules", rootDir)
		}
		kver = versions[len(versions)-1]
	}

	vmlinuz, err := findVmlinuzForVersion(rootDir, kver)
	if err != nil {
		return nil, err
	}

	return &KernelInfo{
		Version:     kver,
		VmlinuzPath: vmlinuz,
	}, nil
}

func unameRelease() string {
	var uts syscall.Utsname
	if err := syscall.Uname(&uts); err != nil {
		return ""
	}
	buf := make([]byte, 0, len(uts.Release))
	for _, c := range uts.Release {
		if c == 0 {
			break
		}
		buf = append(buf, byte(c))
	}
	return strings.TrimSpace(string(buf))
}

func hasKernelModules(rootDir, kver string) bool {
	for _, rel := range []string{
		filepath.Join("lib/modules", kver),
		filepath.Join("usr/lib/modules", kver),
	} {
		if st, err := os.Stat(filepath.Join(rootDir, rel)); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

func listInstalledModuleVersions(rootDir string) []string {
	seen := make(map[string]bool)
	var list []string

	for _, base := range []string{"lib/modules", "usr/lib/modules"} {
		entries, err := os.ReadDir(filepath.Join(rootDir, base))
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || len(name) == 0 || name[0] < '0' || name[0] > '9' {
				continue
			}
			if !seen[name] {
				seen[name] = true
				list = append(list, name)
			}
		}
	}

	sort.Strings(list)
	return list
}

func findVmlinuzForVersion(rootDir, kver string) (string, error) {
	candidates := []string{
		filepath.Join(rootDir, "boot", "vmlinuz-"+kver),
		filepath.Join(rootDir, "usr/lib/modules", kver, "vmlinuz"),
		filepath.Join(rootDir, "lib/modules", kver, "vmlinuz"),
	}
	// Su Alpine Linux i moduli risiedono in /lib/modules/<ver>-<rel>-<flavor> (es. 6.12.13-0-lts)
	// mentre il kernel in /boot è nominato per flavor (/boot/vmlinuz-lts, /boot/vmlinuz-virt).
	if dash := strings.LastIndexByte(kver, '-'); dash > 0 && dash+1 < len(kver) {
		flavor := kver[dash+1:]
		candidates = append(candidates, filepath.Join(rootDir, "boot", "vmlinuz-"+flavor))
	}
	candidates = append(candidates,
		filepath.Join(rootDir, "boot", "vmlinuz-linux"),
		filepath.Join(rootDir, "boot", "vmlinuz"),
		filepath.Join(rootDir, "vmlinuz"),
	)

	for _, c := range candidates {
		if RegularFileExists(c) {
			return c, nil
		}
	}

	// Fallback: qualsiasi vmlinuz-* in /boot
	matches, _ := filepath.Glob(filepath.Join(rootDir, "boot", "vmlinuz-*"))
	sort.Strings(matches)
	for i := len(matches) - 1; i >= 0; i-- {
		if RegularFileExists(matches[i]) {
			return matches[i], nil
		}
	}

	return "", fmt.Errorf("kernel: immagine vmlinuz non trovata in %s per versione %s", rootDir, kver)
}

// DetectEmbeddedEFIVendorFile ispeziona un binario GRUB EFI firmato/monolitico alla ricerca
// del prefisso hardcoded "/EFI/<vendor>" (es. "debian", "ubuntu", "openkylin", "kylin").
// Restituisce "" se non trova alcun prefisso vendor specifico o se è "BOOT".
func DetectEmbeddedEFIVendorFile(efiPath string) string {
	raw, err := os.ReadFile(efiPath)
	if err != nil {
		return ""
	}
	return DetectEmbeddedEFIVendor(raw)
}

// DetectEmbeddedEFIVendor estrae il nome della directory vendor da stringhe C-terminate "/EFI/<vendor>\x00".
func DetectEmbeddedEFIVendor(raw []byte) string {
	const needle = "/EFI/"
	data := string(raw)
	offset := 0
	for offset < len(data) {
		idx := strings.Index(data[offset:], needle)
		if idx < 0 {
			break
		}
		start := offset + idx + len(needle)
		end := start
		for end < len(data) && (end-start) <= 32 {
			ch := data[end]
			if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '.' {
				end++
				continue
			}
			break
		}
		vendor := data[start:end]
		if len(vendor) > 0 && end < len(data) && (data[end] == 0 || strings.HasPrefix(data[end:], "/grub.cfg\x00")) {
			if !strings.EqualFold(vendor, "BOOT") {
				return vendor
			}
		}
		offset = start
	}
	return ""
}

const cryptAlphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// HashShadowPassword genera un hash compatibile /etc/shadow ($6$ SHA-512 crypt)
// usando esclusivamente la standard library di Go (zero CGO, zero dipendenze esterne).
// Se password inizia già con "$", viene restituita invariata come hash precalcolato.
func HashShadowPassword(password string) (string, error) {
	if strings.HasPrefix(password, "$") {
		return password, nil
	}
	salt, err := randomCryptSalt(16)
	if err != nil {
		return "", err
	}
	return CryptSHA512(password, salt), nil
}

func randomCryptSalt(length int) (string, error) {
	buf := make([]byte, length)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generazione salt casuale: %w", err)
	}
	out := make([]byte, length)
	for i, b := range buf {
		out[i] = cryptAlphabet[int(b)%len(cryptAlphabet)]
	}
	return string(out), nil
}

// CryptSHA512 implementa la specifica glibc "$6$" (Ulrich Drepper, 5000 round).
func CryptSHA512(password, salt string) string {
	salt = strings.TrimPrefix(salt, "$6$")
	if idx := strings.IndexByte(salt, '$'); idx >= 0 {
		salt = salt[:idx]
	}
	if len(salt) > 16 {
		salt = salt[:16]
	}

	keyBytes := []byte(password)
	saltBytes := []byte(salt)
	keyLen := len(keyBytes)
	saltLen := len(saltBytes)

	// Digest B = SHA512(key + salt + key)
	hB := sha512.New()
	hB.Write(keyBytes)
	hB.Write(saltBytes)
	hB.Write(keyBytes)
	sumB := hB.Sum(nil)

	// Digest A
	hA := sha512.New()
	hA.Write(keyBytes)
	hA.Write(saltBytes)
	for cnt := keyLen; cnt > 64; cnt -= 64 {
		hA.Write(sumB)
	}
	if rem := keyLen % 64; rem > 0 {
		hA.Write(sumB[:rem])
	} else if keyLen > 0 {
		hA.Write(sumB)
	}
	for cnt := keyLen; cnt > 0; cnt >>= 1 {
		if cnt&1 != 0 {
			hA.Write(sumB)
		} else {
			hA.Write(keyBytes)
		}
	}
	sumA := hA.Sum(nil)

	// Sequenza P di lunghezza keyLen derivata da DP = SHA512(key * keyLen)
	hDP := sha512.New()
	for i := 0; i < keyLen; i++ {
		hDP.Write(keyBytes)
	}
	sumDP := hDP.Sum(nil)
	seqP := make([]byte, 0, keyLen)
	for cnt := keyLen; cnt >= 64; cnt -= 64 {
		seqP = append(seqP, sumDP...)
	}
	if rem := keyLen % 64; rem > 0 {
		seqP = append(seqP, sumDP[:rem]...)
	}

	// Sequenza S di lunghezza saltLen derivata da DS = SHA512(salt * (16 + sumA[0]))
	hDS := sha512.New()
	roundsDS := 16 + int(sumA[0])
	for i := 0; i < roundsDS; i++ {
		hDS.Write(saltBytes)
	}
	sumDS := hDS.Sum(nil)
	seqS := make([]byte, 0, saltLen)
	for cnt := saltLen; cnt >= 64; cnt -= 64 {
		seqS = append(seqS, sumDS...)
	}
	if rem := saltLen % 64; rem > 0 {
		seqS = append(seqS, sumDS[:rem]...)
	}

	// 5000 round di stretching
	cur := sumA
	for i := 0; i < 5000; i++ {
		hC := sha512.New()
		if i&1 != 0 {
			hC.Write(seqP)
		} else {
			hC.Write(cur)
		}
		if i%3 != 0 {
			hC.Write(seqS)
		}
		if i%7 != 0 {
			hC.Write(seqP)
		}
		if i&1 != 0 {
			hC.Write(cur)
		} else {
			hC.Write(seqP)
		}
		cur = hC.Sum(nil)
	}

	var out strings.Builder
	out.Grow(4 + saltLen + 86)
	out.WriteString("$6$")
	out.WriteString(salt)
	out.WriteByte('$')

	pairs := [][3]int{
		{0, 21, 42}, {22, 43, 1}, {44, 2, 23}, {3, 24, 45},
		{25, 46, 4}, {47, 5, 26}, {6, 27, 48}, {28, 49, 7},
		{50, 8, 29}, {9, 30, 51}, {31, 52, 10}, {53, 11, 32},
		{12, 33, 54}, {34, 55, 13}, {56, 14, 35}, {15, 36, 57},
		{37, 58, 16}, {59, 17, 38}, {18, 39, 60}, {40, 61, 19},
		{62, 20, 41},
	}
	for _, p := range pairs {
		b64From24Bit(&out, cur[p[0]], cur[p[1]], cur[p[2]], 4)
	}
	b64From24Bit(&out, 0, 0, cur[63], 2)

	return out.String()
}

func b64From24Bit(out *strings.Builder, b2, b1, b0 byte, n int) {
	w := uint32(b2)<<16 | uint32(b1)<<8 | uint32(b0)
	for i := 0; i < n; i++ {
		out.WriteByte(cryptAlphabet[w&0x3f])
		w >>= 6
	}
}
