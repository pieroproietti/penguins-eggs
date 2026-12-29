package detect

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"penguins-eggs/src/sys"
)

type CasperDriver struct{}

func (c *CasperDriver) Name() string {
	return "casper"
}

func (c *CasperDriver) Detect(rootDir string) bool {
	if IsDracutSystem(rootDir) {
		return false
	}
	return sys.FileExists(rootDir, "usr/share/initramfs-tools/scripts/casper") ||
		sys.FileExists(rootDir, "usr/lib/initramfs-tools/scripts/casper")
}

func (c *CasperDriver) Build(rootDir string, kernelVersion string, outputPath string) error {
	cleanup, err := prepareInitramfsToolsConfig(rootDir)
	if err != nil {
		return fmt.Errorf("prepare initramfs-tools (casper): %w", err)
	}
	defer cleanup()

	casperCleanup, err := prepareCasperInitramfsOverrides(rootDir)
	if err != nil {
		return fmt.Errorf("prepare casper overrides: %w", err)
	}
	defer casperCleanup()

	if err := os.MkdirAll(filepath.Dir(outputPath), 0755); err != nil {
		return err
	}
	if sys.FileExists(rootDir, "usr/sbin/mkinitramfs") || sys.FileExists(rootDir, "sbin/mkinitramfs") {
		relTmp := filepath.Join("boot", "eggs-initrd.img")
		hostTmp := filepath.Join(rootDir, relTmp)
		return buildViaMkinitramfs(rootDir, kernelVersion, relTmp, hostTmp, outputPath, "casper")
	}
	if err := sys.RunCmd(rootDir, "update-initramfs", "-c", "-k", kernelVersion); err != nil {
		if uErr := sys.RunCmd(rootDir, "update-initramfs", "-u", "-k", kernelVersion); uErr != nil {
			return fmt.Errorf("update-initramfs failed on casper (%s): %w", kernelVersion, uErr)
		}
	}
	srcInitrd := filepath.Join(rootDir, "boot", "initrd.img-"+kernelVersion)
	return sys.CopyFileStreaming(srcInitrd, outputPath)
}

func (c *CasperDriver) BootConfig(volumeLabel string) BootParams {
	return BootParams{
		LiveDir:       "casper",
		KernelArgs:    "boot=casper noprompt fsck.mode=skip quiet splash",
		RamKernelArg:  "toram",
		SquashFSName:  "filesystem.squashfs",
		InitramfsName: "initrd.img",
	}
}

type casperLiveContext struct {
	Mode     string // "standard", "clone", "crypted"
	LiveUser string
	Hostname string
}

// prepareCasperInitramfsOverrides installs a temporary initramfs-tools hook
// (/etc/initramfs-tools/hooks/zz-eggs-casper) for the duration of mkinitramfs
// and removes it in the returned cleanup function (even on build errors),
// leaving /etc/casper.conf and all dpkg-owned files in liveroot untouched.
//
// Inside the generated live initrd (${DESTDIR}), zz-eggs-casper:
//   - writes ${DESTDIR}/etc/casper.conf with FLAVOUR="penguins-eggs" (preventing casper
//     from clobbering HOST and USERNAME from /cdrom/.disk/info), HOST set to the remastered
//     /etc/hostname, and (in standard mode) USERNAME aligned with the configured live user;
//   - strips conflicting casper-bottom scripts from ${DESTDIR} (13swap, 15autologin,
//     25adduser in all modes; plus 44pk_allow_ubuntu, 52gnome_initial_setup, and
//     59disable_mozc_autosetup in clone/crypted mode);
//   - clears any stray uuid.conf from a host CASPER_GENERATE_UUID env var.
func prepareCasperInitramfsOverrides(rootDir string) (func(), error) {
	if rootDir == "" {
		rootDir = "/"
	}
	ctx := readCasperLiveContext(rootDir)

	origBytes, _ := os.ReadFile(filepath.Join(rootDir, "etc", "casper.conf"))
	patchedConf := patchCasperConf(string(origBytes), ctx)

	hooksDir := filepath.Join(rootDir, "etc", "initramfs-tools", "hooks")
	if err := os.MkdirAll(hooksDir, 0755); err != nil {
		return nil, err
	}
	hookPath := filepath.Join(hooksDir, "zz-eggs-casper")
	hookScript := buildCasperCleanupHook(ctx.Mode != "standard", patchedConf)
	if err := os.WriteFile(hookPath, []byte(hookScript), 0755); err != nil {
		return nil, err
	}

	cleanup := func() {
		_ = os.Remove(hookPath)
	}
	return cleanup, nil
}

func readCasperLiveContext(rootDir string) casperLiveContext {
	ctx := casperLiveContext{
		Mode:     "standard",
		LiveUser: "live",
		Hostname: readSafeEtcHostname(rootDir),
	}

	for _, rel := range []string{"etc/penguins-eggs.d/live.conf", "etc/penguins-eggs.d/sibling.yaml"} {
		raw, err := os.ReadFile(filepath.Join(rootDir, rel))
		if err != nil || len(raw) == 0 {
			continue
		}
		for _, ln := range strings.Split(string(raw), "\n") {
			trimmed := strings.TrimSpace(ln)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			var k, v string
			if idx := strings.IndexByte(trimmed, '='); idx >= 0 {
				k = strings.TrimSpace(trimmed[:idx])
				v = strings.Trim(strings.TrimSpace(trimmed[idx+1:]), `"'`)
			} else if idx := strings.IndexByte(trimmed, ':'); idx >= 0 {
				k = strings.TrimSpace(trimmed[:idx])
				v = strings.Trim(strings.TrimSpace(trimmed[idx+1:]), `"'`)
			}
			switch k {
			case "mode":
				switch v {
				case "clone", "crypted":
					ctx.Mode = v
					ctx.LiveUser = ""
				case "standard":
					ctx.Mode = "standard"
				}
			case "live_user", "user":
				if v != "" && ctx.Mode == "standard" {
					ctx.LiveUser = v
				}
			}
		}
		break
	}

	if ctx.Mode != "standard" {
		ctx.LiveUser = ""
	}
	return ctx
}

func patchCasperConf(content string, ctx casperLiveContext) string {
	updates := []struct {
		key string
		val string
	}{
		{"FLAVOUR", "penguins-eggs"},
	}
	if ctx.Hostname != "" {
		updates = append(updates, struct{ key, val string }{"HOST", ctx.Hostname})
	}
	if ctx.Mode == "standard" && ctx.LiveUser != "" {
		updates = append(updates, struct{ key, val string }{"USERNAME", ctx.LiveUser})
	}

	out := content
	for _, u := range updates {
		out = upsertShellExportVar(out, u.key, u.val)
	}
	return out
}

func upsertShellExportVar(content, key, value string) string {
	exportLine := fmt.Sprintf("export %s=%q", key, value)
	if strings.TrimSpace(content) == "" {
		return exportLine + "\n"
	}

	lines := strings.Split(content, "\n")
	replaced := false
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "export "+key+"=") || strings.HasPrefix(trimmed, key+"=") {
			lines[i] = exportLine
			replaced = true
		}
	}
	out := strings.Join(lines, "\n")
	if !replaced {
		if !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += exportLine + "\n"
	}
	return out
}

func buildCasperCleanupHook(isClone bool, casperConfContent string) string {
	// Always remove casper-bottom scripts that conflict with penguins-eggs:
	//  - 13swap: auto-activates swap partitions on local hard disks (blocking Krill partitioning)
	//  - 15autologin: overwrites SDDM/LightDM/GDM3 autologin configs with stale/empty entries
	//  - 25adduser: runs `passwd -d $USERNAME` (wiping configured/cloned passwords) and writes bogus sudoers
	// In clone/crypted mode also remove scripts that create /home/$USERNAME/.config or grant live polkit rules.
	removeScripts := []string{
		"13swap",
		"15autologin",
		"25adduser",
	}
	if isClone {
		removeScripts = append(removeScripts,
			"44pk_allow_ubuntu",
			"52gnome_initial_setup",
			"59disable_mozc_autosetup",
		)
	}

	delimiter := "EOF_EGGS_CASPER_CONF"
	for strings.Contains(casperConfContent, delimiter) {
		delimiter += "_END"
	}
	if casperConfContent != "" && !strings.HasSuffix(casperConfContent, "\n") {
		casperConfContent += "\n"
	}

	var sb strings.Builder
	sb.WriteString(`#!/bin/sh
# Temporary penguins-eggs initramfs-tools hook (removed right after mkinitramfs).
# Runs in /etc/initramfs-tools/hooks after /usr/share/initramfs-tools/hooks/casper
# and before mkinitramfs runs cache_run_scripts on ${DESTDIR}/scripts/casper-bottom.
PREREQ=""
prereqs()
{
    echo "$PREREQ"
}
case "$1" in
    prereqs)
        prereqs
        exit 0
        ;;
esac

mkdir -p "${DESTDIR}/etc"
cat <<'` + delimiter + `' > "${DESTDIR}/etc/casper.conf"
` + casperConfContent + delimiter + `

`)
	for _, script := range removeScripts {
		sb.WriteString(fmt.Sprintf("rm -f \"${DESTDIR}/scripts/casper-bottom/%s\"\n", script))
	}
	sb.WriteString(`
# Ensure a host CASPER_GENERATE_UUID env var cannot embed an unmatched random UUID
rm -f "${DESTDIR}/conf/uuid.conf" "${DESTDIR}/conf/conf.d/default-boot-to-casper.conf"

exit 0
`)
	return sb.String()
}

func readSafeEtcHostname(rootDir string) string {
	raw, err := os.ReadFile(filepath.Join(rootDir, "etc", "hostname"))
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || trimmed == "(none)" {
			continue
		}
		var b strings.Builder
		for _, r := range trimmed {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '.' {
				b.WriteRune(r)
			}
		}
		clean := strings.Trim(b.String(), "-.")
		if clean != "" {
			return clean
		}
	}
	return ""
}
