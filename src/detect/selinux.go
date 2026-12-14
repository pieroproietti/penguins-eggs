package detect

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"penguins-eggs/src/sys"
)

// SELinuxMode represents the configured or runtime SELinux mode.
type SELinuxMode string

const (
	SELinuxNone       SELinuxMode = "none"
	SELinuxDisabled   SELinuxMode = "disabled"
	SELinuxPermissive SELinuxMode = "permissive"
	SELinuxEnforcing  SELinuxMode = "enforcing"
)

// SELinuxStatus describes the SELinux state detected on a target filesystem or running host.
type SELinuxStatus struct {
	Present        bool        // SELinux configuration or runtime detected on the system
	ConfiguredMode SELinuxMode // Mode in /etc/selinux/config, /usr/etc/selinux/config, or /etc/default/grub
	PolicyType     string      // SELINUXTYPE (e.g., "targeted")
	RuntimeMode    SELinuxMode // Kernel state in /sys/fs/selinux/enforce (populated when rootDir == "/")
	HasAutorelabel bool        // Presence of selinux-autorelabel.service / generator to process /.autorelabel
}

// NeedsLiveDisable reports whether the live ISO built from this system requires `selinux=0`
// on the kernel command line (necessary because SquashFS is compressed with -no-xattrs).
func (s SELinuxStatus) NeedsLiveDisable() bool {
	return s.ConfiguredMode == SELinuxEnforcing ||
		s.ConfiguredMode == SELinuxPermissive ||
		s.RuntimeMode == SELinuxEnforcing ||
		s.RuntimeMode == SELinuxPermissive
}

// NeedsTargetRelabel reports whether the installed disk system expects SELinux active
// (enforcing or permissive) and therefore requires a relabeling pass on first boot.
func (s SELinuxStatus) NeedsTargetRelabel() bool {
	return s.ConfiguredMode == SELinuxEnforcing || s.ConfiguredMode == SELinuxPermissive
}

// Summary returns a compact description for `eggs detect` and the preflight report.
func (s SELinuxStatus) Summary() string {
	if !s.Present {
		return "not present"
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
			details = append(details, "autorelabel=yes")
		} else {
			details = append(details, "autorelabel=no")
		}
	}
	if len(details) == 0 {
		return string(mode)
	}
	return fmt.Sprintf("%s (%s)", mode, strings.Join(details, ", "))
}

// DetectSELinux inspects SELinux configuration in `rootDir` in a distro-agnostic way
// (`/etc/selinux/config`, `/usr/etc/selinux/config` fallback, `/etc/default/grub`,
// systemd `selinux-autorelabel` support, and runtime state in `/sys/fs/selinux/enforce`).
func DetectSELinux(rootDir string) SELinuxStatus {
	if strings.TrimSpace(rootDir) == "" {
		rootDir = "/"
	}
	cleanRoot := filepath.Clean(rootDir)

	st := SELinuxStatus{
		ConfiguredMode: SELinuxNone,
		RuntimeMode:    SELinuxNone,
	}

	// 1. Explicit configuration (/etc/selinux/config or /usr/etc/selinux/config on transactional/SUSE layouts)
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

	// 2. Fallback from /etc/default/grub (e.g., distros enabling SELinux via `security=selinux` without /etc/selinux/config)
	if rawGrub, err := os.ReadFile(filepath.Join(cleanRoot, "etc/default/grub")); err == nil {
		if grubMode := detectSELinuxFromGrubDefaults(string(rawGrub)); grubMode != SELinuxNone {
			st.Present = true
			if st.ConfiguredMode == SELinuxNone || grubMode == SELinuxDisabled {
				st.ConfiguredMode = grubMode
			}
		}
	}

	// 3. Check availability of systemd boot-time autorelabel mechanism (`/.autorelabel`)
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

	// 4. Kernel runtime state (only when inspecting the live host "/")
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

// ApplySELinuxBootParams appends `selinux=0` to the live ISO boot parameters
// when the source system uses SELinux (preventing denials on `-no-xattrs` SquashFS).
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
