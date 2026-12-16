package detect

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	Present         bool        // SELinux configuration, policy, or runtime detected on the system
	ConfiguredMode  SELinuxMode // Mode in /etc/selinux/config, /usr/etc/selinux/config, or /etc/default/grub
	PolicyType      string      // SELINUXTYPE (e.g., "targeted")
	RuntimeMode     SELinuxMode // Kernel state in /sys/fs/selinux/enforce (populated when rootDir == "/")
	HasAutorelabel  bool        // Presence of selinux-autorelabel service/generator/dracut module
	HasPolicy       bool        // Presence of installed SELinux policy / file_contexts in rootDir
	FileContextsRel string      // Relative path in rootDir to contexts/files/file_contexts (when present)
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
// `/etc/kernel/cmdline`, installed policy/`file_contexts`, systemd/dracut autorelabel support,
// and runtime state in `/sys/fs/selinux/enforce` when inspecting `/`).
func DetectSELinux(rootDir string) SELinuxStatus {
	if strings.TrimSpace(rootDir) == "" {
		rootDir = "/"
	}
	cleanRoot := filepath.Clean(rootDir)

	st := SELinuxStatus{
		ConfiguredMode: SELinuxNone,
		RuntimeMode:    SELinuxNone,
	}

	// 1. Explicit configuration (/etc/selinux/config or /usr/etc/selinux/config on transactional/SUSE layouts),
	//    resolving symlinks strictly within cleanRoot so target inspection never leaks to the live host.
	for _, relCfg := range []string{"etc/selinux/config", "usr/etc/selinux/config"} {
		raw, err := readFileInRoot(cleanRoot, relCfg)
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

	// 2. Fallback/override from bootloader command-line defaults (/etc/default/grub or /etc/kernel/cmdline)
	for _, cmdlineCheck := range []struct {
		rel   string
		parse func(string) SELinuxMode
	}{
		{"etc/default/grub", detectSELinuxFromGrubDefaults},
		{"etc/kernel/cmdline", detectSELinuxFromCmdlineTokens},
	} {
		if rawCmd, err := readFileInRoot(cleanRoot, cmdlineCheck.rel); err == nil {
			if cmdMode := cmdlineCheck.parse(string(rawCmd)); cmdMode != SELinuxNone {
				st.Present = true
				if st.ConfiguredMode == SELinuxNone || cmdMode == SELinuxDisabled {
					st.ConfiguredMode = cmdMode
				}
				break
			}
		}
	}

	// 3. Inspect installed SELinux policy & file_contexts inside cleanRoot
	//    (auto-populating PolicyType when omitted in config or enabled via kernel cmdline).
	detectedPolicy, fileContextsRel, hasPolicy := detectSELinuxPolicyFiles(cleanRoot, st.PolicyType)
	if st.PolicyType == "" && detectedPolicy != "" {
		st.PolicyType = detectedPolicy
	}
	if hasPolicy {
		st.HasPolicy = true
		st.FileContextsRel = fileContextsRel
		st.Present = true
	}

	// 4. Check availability of boot-time autorelabel mechanisms (systemd service/generator or openSUSE 98selinux-microos dracut module)
	for _, relUnit := range []string{
		"usr/lib/systemd/system/selinux-autorelabel.service",
		"lib/systemd/system/selinux-autorelabel.service",
		"etc/systemd/system/selinux-autorelabel.service",
		"usr/lib/systemd/system-generators/selinux-autorelabel-generator",
		"usr/lib/systemd/system-generators/selinux-autorelabel-generator.sh",
		"lib/systemd/system-generators/selinux-autorelabel-generator",
		"lib/systemd/system-generators/selinux-autorelabel-generator.sh",
		"usr/lib/dracut/modules.d/98selinux-microos/selinux-microos-relabel.sh",
		"lib/dracut/modules.d/98selinux-microos/selinux-microos-relabel.sh",
	} {
		if fileExistsInRoot(cleanRoot, relUnit) {
			st.HasAutorelabel = true
			break
		}
	}

	// 5. Kernel runtime state (only when inspecting the live host "/")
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
	var linuxTokens, defaultTokens []string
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
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch k {
		case "GRUB_CMDLINE_LINUX":
			linuxTokens = append(linuxTokens, strings.Fields(v)...)
		case "GRUB_CMDLINE_LINUX_DEFAULT":
			defaultTokens = append(defaultTokens, strings.Fields(v)...)
		}
	}
	// Match /etc/grub.d/10_linux kernel command-line emission order:
	// ${GRUB_CMDLINE_LINUX} followed by ${GRUB_CMDLINE_LINUX_DEFAULT}.
	allTokens := append(linuxTokens, defaultTokens...)
	return evaluateSELinuxCmdlineTokens(allTokens)
}

func detectSELinuxFromCmdlineTokens(content string) SELinuxMode {
	var tokens []string
	for _, ln := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		tokens = append(tokens, strings.Fields(trimmed)...)
	}
	return evaluateSELinuxCmdlineTokens(tokens)
}

func evaluateSELinuxCmdlineTokens(tokens []string) SELinuxMode {
	// Respect Linux kernel left-to-right parameter parsing (last parameter wins).
	selinuxState := 0   // 0=unset, 1=enabled, -1=disabled
	enforcingState := 0 // 0=unset, 1=enforcing, -1=permissive
	for _, tok := range tokens {
		switch tok {
		case "selinux=0":
			selinuxState = -1
		case "security=selinux", "selinux=1":
			selinuxState = 1
		case "enforcing=0":
			enforcingState = -1
		case "enforcing=1":
			enforcingState = 1
		}
	}
	switch selinuxState {
	case -1:
		return SELinuxDisabled
	case 1:
		if enforcingState == -1 {
			return SELinuxPermissive
		}
		return SELinuxEnforcing
	default:
		return SELinuxNone
	}
}

func detectSELinuxPolicyFiles(cleanRoot, configuredPolicy string) (policyType string, fileContextsRel string, hasPolicy bool) {
	var candidates []string
	seen := make(map[string]bool)
	addCand := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			candidates = append(candidates, p)
		}
	}

	addCand(configuredPolicy)
	for _, std := range []string{"targeted", "default", "mls", "minimum"} {
		addCand(std)
	}
	for _, baseRel := range []string{"etc/selinux", "usr/etc/selinux"} {
		if baseAbs, err := resolvePathInRoot(cleanRoot, baseRel); err == nil {
			if entries, rErr := os.ReadDir(baseAbs); rErr == nil {
				for _, e := range entries {
					if e.IsDir() {
						addCand(e.Name())
					}
				}
			}
		}
	}

	for _, pol := range candidates {
		for _, baseRel := range []string{"etc/selinux", "usr/etc/selinux"} {
			fcRel := filepath.ToSlash(filepath.Join(baseRel, pol, "contexts/files/file_contexts"))
			hasFC := fileExistsInRoot(cleanRoot, fcRel)
			hasBinPolicy := hasCompiledPolicyInRoot(cleanRoot, filepath.Join(baseRel, pol, "policy"))
			if hasFC || hasBinPolicy {
				if !hasFC {
					fcRel = ""
				}
				return pol, fcRel, true
			}
		}
	}
	return configuredPolicy, "", false
}

func hasCompiledPolicyInRoot(cleanRoot, relPolicyDir string) bool {
	absDir, err := resolvePathInRoot(cleanRoot, relPolicyDir)
	if err != nil {
		return false
	}
	entries, err := os.ReadDir(absDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "policy.") {
			return true
		}
	}
	return false
}

// resolvePathInRoot resolves relPath inside cleanRoot while confining any absolute
// or relative symlinks to cleanRoot (preventing target inspection from escaping to "/").
func resolvePathInRoot(cleanRoot, relPath string) (string, error) {
	rel := strings.TrimPrefix(filepath.Clean(relPath), "/")
	if cleanRoot == "/" {
		return filepath.Join("/", rel), nil
	}

	cur := cleanRoot
	parts := strings.Split(filepath.ToSlash(rel), "/")
	const maxHops = 16
	hops := 0

	for i := 0; i < len(parts); i++ {
		seg := parts[i]
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if cur != cleanRoot {
				cur = filepath.Dir(cur)
			}
			continue
		}
		next := filepath.Join(cur, seg)
		info, err := os.Lstat(next)
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			hops++
			if hops > maxHops {
				return "", fmt.Errorf("too many symlinks resolving %s in %s", relPath, cleanRoot)
			}
			target, lErr := os.Readlink(next)
			if lErr != nil {
				return "", lErr
			}
			var targetParts []string
			if strings.HasPrefix(target, "/") {
				cur = cleanRoot
				targetParts = strings.Split(strings.TrimPrefix(filepath.ToSlash(target), "/"), "/")
			} else {
				targetParts = strings.Split(filepath.ToSlash(target), "/")
			}
			parts = append(targetParts, parts[i+1:]...)
			i = -1
			continue
		}
		cur = next
	}
	return cur, nil
}

func readFileInRoot(cleanRoot, relPath string) ([]byte, error) {
	resolved, err := resolvePathInRoot(cleanRoot, relPath)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(resolved)
}

func fileExistsInRoot(cleanRoot, relPath string) bool {
	resolved, err := resolvePathInRoot(cleanRoot, relPath)
	if err != nil {
		return false
	}
	st, err := os.Stat(resolved)
	return err == nil && !st.IsDir()
}
