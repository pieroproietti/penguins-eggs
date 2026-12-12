package detect

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"penguins-eggs/src/sys"
)

// SELinuxMode rappresenta la modalità configurata o runtime di SELinux.
type SELinuxMode string

const (
	SELinuxNone       SELinuxMode = "none"
	SELinuxDisabled   SELinuxMode = "disabled"
	SELinuxPermissive SELinuxMode = "permissive"
	SELinuxEnforcing  SELinuxMode = "enforcing"
)

// SELinuxStatus descrive lo stato di SELinux rilevato su un filesystem target o sull'host attivo.
type SELinuxStatus struct {
	Present        bool        // Configurazione o runtime SELinux rilevati sul sistema
	ConfiguredMode SELinuxMode // Modalità in /etc/selinux/config, /usr/etc/selinux/config o /etc/default/grub
	PolicyType     string      // SELINUXTYPE (es. "targeted")
	RuntimeMode    SELinuxMode // Stato del kernel in /sys/fs/selinux/enforce (valorizzato quando rootDir == "/")
	HasAutorelabel bool        // Presenza di selinux-autorelabel.service / generator per processare /.autorelabel
}

// NeedsLiveDisable indica se la ISO live generata da questo sistema richiede `selinux=0`
// sulla riga di comando del kernel (necessario perché lo SquashFS viene compresso con -no-xattrs).
func (s SELinuxStatus) NeedsLiveDisable() bool {
	return s.ConfiguredMode == SELinuxEnforcing ||
		s.ConfiguredMode == SELinuxPermissive ||
		s.RuntimeMode == SELinuxEnforcing ||
		s.RuntimeMode == SELinuxPermissive
}

// NeedsTargetRelabel indica se il sistema installato su disco si aspetta SELinux attivo
// (enforcing o permissive) e richiede quindi il ciclo di relabeling al primo boot.
func (s SELinuxStatus) NeedsTargetRelabel() bool {
	return s.ConfiguredMode == SELinuxEnforcing || s.ConfiguredMode == SELinuxPermissive
}

// Summary restituisce una descrizione compatta per `eggs detect` e per il report di preflight.
func (s SELinuxStatus) Summary() string {
	if !s.Present {
		return "non presente"
	}
	mode := s.ConfiguredMode
	if mode == "" || mode == SELinuxNone {
		mode = s.RuntimeMode
	}
	if mode == "" || mode == SELinuxNone {
		mode = SELinuxDisabled
	}

	var details []string
	if s.PolicyType != "" {
		details = append(details, "policy="+s.PolicyType)
	}
	if s.RuntimeMode != "" && s.RuntimeMode != SELinuxNone {
		details = append(details, "runtime="+string(s.RuntimeMode))
	}
	if s.NeedsTargetRelabel() {
		if s.HasAutorelabel {
			details = append(details, "autorelabel=sì")
		} else {
			details = append(details, "autorelabel=no")
		}
	}
	if len(details) == 0 {
		return string(mode)
	}
	return fmt.Sprintf("%s (%s)", mode, strings.Join(details, ", "))
}

// DetectSELinux ispeziona in modo agnostico dalla distribuzione la configurazione SELinux
// in `rootDir` (file `/etc/selinux/config`, fallback `/usr/etc/selinux/config`, `/etc/default/grub`,
// supporto systemd `selinux-autorelabel` ed eventuale stato runtime in `/sys/fs/selinux/enforce`).
func DetectSELinux(rootDir string) SELinuxStatus {
	if strings.TrimSpace(rootDir) == "" {
		rootDir = "/"
	}
	cleanRoot := filepath.Clean(rootDir)

	st := SELinuxStatus{
		ConfiguredMode: SELinuxNone,
		RuntimeMode:    SELinuxNone,
	}

	// 1. Configurazione esplicita (/etc/selinux/config oppure /usr/etc/selinux/config su layout transazionali/SUSE)
	for _, relCfg := range []string{"etc/selinux/config", "usr/etc/selinux/config"} {
		raw, err := os.ReadFile(filepath.Join(cleanRoot, relCfg))
		if err != nil {
			continue
		}
		st.Present = true
		mode, policy := parseSELinuxConfig(string(raw))
		if mode != SELinuxNone {
			st.ConfiguredMode = mode
		} else {
			st.ConfiguredMode = SELinuxDisabled
		}
		st.PolicyType = policy
		break
	}

	// 2. Fallback da /etc/default/grub (es. distro che attivano SELinux via `security=selinux` senza /etc/selinux/config)
	if rawGrub, err := os.ReadFile(filepath.Join(cleanRoot, "etc/default/grub")); err == nil {
		if grubMode := detectSELinuxFromGrubDefaults(string(rawGrub)); grubMode != SELinuxNone {
			st.Present = true
			if st.ConfiguredMode == SELinuxNone || grubMode == SELinuxDisabled {
				st.ConfiguredMode = grubMode
			}
		}
	}

	// 3. Verifica disponibilità del meccanismo systemd di autorelabel al boot (`/.autorelabel`)
	for _, relUnit := range []string{
		"usr/lib/systemd/system/selinux-autorelabel.service",
		"lib/systemd/system/selinux-autorelabel.service",
		"etc/systemd/system/selinux-autorelabel.service",
		"usr/lib/systemd/system-generators/selinux-autorelabel-generator",
		"usr/lib/systemd/system-generators/selinux-autorelabel-generator.sh",
	} {
		if sys.FileExists(cleanRoot, relUnit) {
			st.HasAutorelabel = true
			break
		}
	}

	// 4. Stato runtime del kernel (solo durante l'ispezione dell'host vivo "/")
	if cleanRoot == "/" {
		if rawEnf, err := os.ReadFile("/sys/fs/selinux/enforce"); err == nil {
			st.Present = true
			switch strings.TrimSpace(string(rawEnf)) {
			case "1":
				st.RuntimeMode = SELinuxEnforcing
			case "0":
				st.RuntimeMode = SELinuxPermissive
			}
		} else if st.Present {
			st.RuntimeMode = SELinuxDisabled
		}
	}

	return st
}

// ApplySELinuxBootParams aggiunge `selinux=0` ai parametri di avvio della ISO live
// quando il sistema sorgente utilizza SELinux (evitando blocchi su SquashFS `-no-xattrs`).
func ApplySELinuxBootParams(boot BootParams, selinux SELinuxStatus) BootParams {
	if !selinux.NeedsLiveDisable() {
		return boot
	}
	for _, tok := range strings.Fields(boot.KernelArgs) {
		if strings.HasPrefix(tok, "selinux=") {
			return boot
		}
	}
	boot.KernelArgs = strings.TrimSpace(boot.KernelArgs + " selinux=0")
	return boot
}

func parseSELinuxConfig(content string) (SELinuxMode, string) {
	mode := SELinuxNone
	policy := ""
	for _, ln := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch k {
		case "SELINUX":
			switch strings.ToLower(v) {
			case "enforcing":
				mode = SELinuxEnforcing
			case "permissive":
				mode = SELinuxPermissive
			case "disabled":
				mode = SELinuxDisabled
			}
		case "SELINUXTYPE":
			policy = v
		}
	}
	return mode, policy
}

func detectSELinuxFromGrubDefaults(content string) SELinuxMode {
	var tokens []string
	for _, ln := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if k != "GRUB_CMDLINE_LINUX" && k != "GRUB_CMDLINE_LINUX_DEFAULT" {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		tokens = append(tokens, strings.Fields(v)...)
	}

	hasEnable := false
	hasPermissive := false
	for _, tok := range tokens {
		switch tok {
		case "selinux=0":
			return SELinuxDisabled
		case "security=selinux", "selinux=1":
			hasEnable = true
		case "enforcing=0":
			hasPermissive = true
		}
	}
	if hasEnable {
		if hasPermissive {
			return SELinuxPermissive
		}
		return SELinuxEnforcing
	}
	return SELinuxNone
}
