package krill

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"penguins-eggs/src/detect"
	"penguins-eggs/src/sys"
)

// InstallerEngine identifica il motore scelto per l'installazione su disco.
type InstallerEngine string

const (
	EngineAuto      InstallerEngine = "auto"
	EngineCalamares InstallerEngine = "calamares"
	EngineKrill     InstallerEngine = "krill"
)

// LiveMarkerRelPath è il file scritto in liveroot durante `produce` per tramandare
// all'installer la modalità (standard/clone) e l'utente live da rimuovere.
const LiveMarkerRelPath = "etc/penguins-eggs.d/live.conf"

// LiveMetadata descrive l'origine dell'immagine SquashFS che si sta installando.
type LiveMetadata struct {
	Mode            sys.RemasterMode // standard (default) o clone
	LiveUser        string           // Utente temporaneo della live (es. "live"), vuoto in clone
	InitramfsDriver string           // Driver initramfs del sistema (es. "dracut", "archiso", "live-boot")
}

// WriteLiveMetadata registra i metadati della sessione live dentro liveroot prima di mksquashfs.
func WriteLiveMetadata(liveRoot string, meta LiveMetadata) error {
	mode := meta.Mode
	if mode == "" {
		mode = sys.ModeStandard
	}
	dir := filepath.Join(liveRoot, filepath.Dir(LiveMarkerRelPath))
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	var sb strings.Builder
	sb.WriteString("# Generato da penguins-eggs produce (rimosso automaticamente da sysinstall)\n")
	sb.WriteString(fmt.Sprintf("mode=%s\n", mode))
	if mode == sys.ModeStandard && meta.LiveUser != "" {
		sb.WriteString(fmt.Sprintf("live_user=%s\n", meta.LiveUser))
	}
	if initDrv := strings.TrimSpace(meta.InitramfsDriver); initDrv != "" {
		sb.WriteString(fmt.Sprintf("initramfs=%s\n", initDrv))
	}
	return os.WriteFile(filepath.Join(liveRoot, LiveMarkerRelPath), []byte(sb.String()), 0644)
}

// ParseLiveMetadata interpreta il contenuto key=value di live.conf (o sibling.yaml legacy).
func ParseLiveMetadata(raw []byte) LiveMetadata {
	meta := LiveMetadata{
		Mode:     sys.ModeStandard,
		LiveUser: "live",
	}
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		var k, v string
		if idx := strings.IndexByte(trimmed, '='); idx >= 0 {
			k = strings.TrimSpace(trimmed[:idx])
			v = strings.Trim(strings.TrimSpace(trimmed[idx+1:]), `"'`)
		} else if idx := strings.IndexByte(trimmed, ':'); idx >= 0 {
			// Compatibilità con eventuale sibling.yaml (mode: clone)
			k = strings.TrimSpace(trimmed[:idx])
			v = strings.Trim(strings.TrimSpace(trimmed[idx+1:]), `"'`)
		}
		switch k {
		case "mode":
			if v == string(sys.ModeClone) || v == string(sys.ModeCrypted) {
				meta.Mode = sys.RemasterMode(v)
				meta.LiveUser = ""
			} else if v == string(sys.ModeStandard) {
				meta.Mode = sys.ModeStandard
			}
		case "live_user", "user":
			if v != "" {
				meta.LiveUser = v
			}
		case "initramfs", "initramfs_driver":
			if v != "" {
				meta.InitramfsDriver = v
			}
		}
	}
	if meta.Mode != sys.ModeStandard {
		meta.LiveUser = ""
	}
	return meta
}

// ReadLiveMetadata legge i metadati dal sistema live corrente o direttamente dallo SquashFS.
func ReadLiveMetadata(rootDir string, squashPath string) LiveMetadata {
	if rootDir == "" {
		rootDir = "/"
	}
	// 1. Se siamo dentro la live avviata da questo SquashFS, il marker è già in /etc/penguins-eggs.d/live.conf
	for _, rel := range []string{LiveMarkerRelPath, "etc/penguins-eggs.d/sibling.yaml"} {
		if data, err := os.ReadFile(filepath.Join(rootDir, rel)); err == nil && len(data) > 0 {
			return ParseLiveMetadata(data)
		}
	}

	// 2. Altrimenti prova a ispezionare direttamente lo SquashFS con unsquashfs -cat
	if squashPath != "" {
		if unsquash, err := lookupSystemBin("unsquashfs"); err == nil {
			for _, rel := range []string{LiveMarkerRelPath, "etc/penguins-eggs.d/sibling.yaml"} {
				if out, err := exec.Command(unsquash, "-cat", squashPath, rel).Output(); err == nil && len(out) > 0 {
					return ParseLiveMetadata(out)
				}
			}
		}
	}

	// 3. Euristica di fallback: se manca la regola sudoers temporanea della modalità standard,
	// oppure non esiste l'utente "live" ma esistono altri utenti umani, preserva o usa default sicuri.
	meta := LiveMetadata{
		Mode:     sys.ModeStandard,
		LiveUser: detectFallbackLiveUser(rootDir),
	}
	if detect.IsDracutSystem(rootDir) {
		meta.InitramfsDriver = "dracut"
	} else if st, err := os.Stat(filepath.Join(rootDir, "run/initramfs/live")); err == nil && st.IsDir() {
		meta.InitramfsDriver = "dracut"
	}
	return meta
}

func detectFallbackLiveUser(rootDir string) string {
	if sudoUser := os.Getenv("SUDO_USER"); sudoUser != "" && sudoUser != "root" {
		return sudoUser
	}
	if raw, err := os.ReadFile(filepath.Join(rootDir, "etc/sudoers.d/99-live")); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(strings.TrimSpace(ln))
			if len(fields) >= 2 && !strings.HasPrefix(fields[0], "Defaults") && !strings.HasPrefix(fields[0], "%") && !strings.HasPrefix(fields[0], "#") {
				return fields[0]
			}
		}
	}
	return "live"
}

// IsLive restituisce true quando il processo gira dentro una sessione live.
func IsLive() bool {
	return IsLiveAt("/")
}

// IsLiveAt verifica la presenza dei mount point tipici dei 6 stack initramfs live sotto rootDir.
func IsLiveAt(rootDir string) bool {
	if rootDir == "" {
		rootDir = "/"
	}
	liveDirs := []string{
		"run/live/medium",       // Debian / Devuan / openKylin (live-boot)
		"lib/live/mount/medium", // live-boot legacy
		"cdrom/casper",          // Ubuntu / Linux Mint (casper)
		"rofs",                  // Ubuntu casper read-only root
		"run/archiso/bootmnt",   // Arch Linux (archiso)
		"run/miso/bootmnt",      // Manjaro (miso)
		"run/initramfs/live",    // Fedora / openSUSE / Garuda (dracut dmsquash-live)
	}
	for _, rel := range liveDirs {
		if st, err := os.Stat(filepath.Join(rootDir, rel)); err == nil && st.IsDir() {
			return true
		}
	}
	// Sessione live cifrata BELL (--crypted -> /dev/mapper/live-root)
	if _, err := os.Stat(filepath.Join(rootDir, "dev/mapper/live-root")); err == nil {
		return true
	}
	return false
}

// FindSquashfsPath individua l'immagine SquashFS del sistema live corrente.
func FindSquashfsPath() (string, error) {
	return FindSquashfsPathAt("/")
}

// FindSquashfsPathAt cerca lo SquashFS live sotto rootDir per tutti i driver supportati.
func FindSquashfsPathAt(rootDir string) (string, error) {
	if rootDir == "" {
		rootDir = "/"
	}
	candidates := []string{
		// live-boot & openKylin
		"run/live/medium/live/filesystem.squashfs",
		"lib/live/mount/medium/live/filesystem.squashfs",
		"live/filesystem.squashfs",
		// casper (Ubuntu / Mint)
		"cdrom/casper/filesystem.squashfs",
		"run/live/medium/casper/filesystem.squashfs",
		// dracut dmsquash-live (Fedora / openSUSE / Garuda)
		"run/initramfs/live/LiveOS/squashfs.img",
		"run/initramfs/live/live/filesystem.squashfs",
		// archiso (Arch e derivate)
		"run/archiso/bootmnt/arch/airootfs.sfs",
		"run/archiso/bootmnt/arch/x86_64/airootfs.sfs",
		"run/archiso/bootmnt/arch/aarch64/airootfs.sfs",
		"run/archiso/bootmnt/arch/riscv64/airootfs.sfs",
		// miso (Manjaro)
		"run/miso/bootmnt/manjaro/rootfs.sfs",
		"run/miso/bootmnt/manjaro/x86_64/livefs.sfs",
		"run/miso/bootmnt/manjaro/x86_64/rootfs.sfs",
		"run/miso/bootmnt/manjaro/aarch64/livefs.sfs",
		"run/miso/bootmnt/manjaro/aarch64/rootfs.sfs",
	}
	for _, rel := range candidates {
		full := filepath.Join(rootDir, rel)
		if st, err := os.Stat(full); err == nil && !st.IsDir() {
			return full, nil
		}
	}
	return "", fmt.Errorf("immagine SquashFS live non trovata (assicurati di eseguire sysinstall da una ISO live avviata)")
}

// HasActiveDisplay verifica se è attiva una sessione grafica X11 o Wayland.
func HasActiveDisplay() bool {
	return strings.TrimSpace(os.Getenv("DISPLAY")) != "" ||
		strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != ""
}

// HasCalamaresBinary verifica se l'eseguibile `calamares` è installato nel sistema.
func HasCalamaresBinary() bool {
	_, err := lookupSystemBin("calamares")
	return err == nil
}

// SelectEngine decide quale installer lanciare:
//   - se `requested` è esplicitamente `calamares` o `krill`, rispetta la scelta;
//   - se `unattended` è true, seleziona sempre `krill`;
//   - in modalità `auto`, sceglie `calamares` se il binario è presente ed esiste un display grafico,
//     altrimenti ripiega su `krill` (TUI).
func SelectEngine(requested InstallerEngine, unattended bool, calamaresInstalled bool, hasDisplay bool) (InstallerEngine, error) {
	switch requested {
	case EngineCalamares:
		if unattended {
			return "", fmt.Errorf("--unattended è supportato solo dal motore TUI 'krill'")
		}
		if !calamaresInstalled {
			return "", fmt.Errorf("calamares non è installato su questo sistema (usa 'eggs sysinstall krill' o 'eggs sysinstall')")
		}
		if !hasDisplay {
			return "", fmt.Errorf("nessun server grafico attivo (DISPLAY/WAYLAND_DISPLAY assenti): impossibile avviare Calamares GUI, usa 'eggs sysinstall krill'")
		}
		return EngineCalamares, nil

	case EngineKrill:
		return EngineKrill, nil

	case "", EngineAuto:
		if !unattended && calamaresInstalled && hasDisplay {
			return EngineCalamares, nil
		}
		return EngineKrill, nil

	default:
		return "", fmt.Errorf("motore installer sconosciuto %q (valori validi: calamares, krill)", requested)
	}
}

func lookupSystemBin(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	for _, dir := range []string{"/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin"} {
		cand := filepath.Join(dir, name)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() && st.Mode()&0111 != 0 {
			return cand, nil
		}
	}
	return "", fmt.Errorf("binario %s non trovato", name)
}
