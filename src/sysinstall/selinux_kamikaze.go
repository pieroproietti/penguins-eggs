package sysinstall

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	kamikazeScriptRel  = "usr/local/bin/krill-selinux-cleanup.sh"
	kamikazeServiceRel = "etc/systemd/system/krill-selinux-cleanup.service"
	kamikazeWantRel    = "etc/systemd/system/multi-user.target.wants/krill-selinux-cleanup.service"
)

// canArmSELinuxKamikaze verifica se il sistema target installato possiede tutti i requisiti
// per eseguire il ciclo automatico in due fasi (autorelabel al primo boot in permissive mode
// + servizio Kamikaze systemd che ripulisce GRUB e riavvia in modalità enforcing).
func canArmSELinuxKamikaze(prof *TargetProfile) bool {
	if prof == nil || !prof.SELinux.NeedsTargetRelabel() || !prof.SELinux.HasAutorelabel {
		return false
	}
	root := prof.TargetRoot
	if !prof.IsUEFI && runtime.GOARCH == "riscv64" {
		return false
	}
	// Esclude target Arch/Pacman configurati con systemd-boot anziché GRUB
	if prof.IsUEFI && prof.PkgManagerName == "pacman" && (pathExists(filepath.Join(root, "boot/loader/loader.conf")) ||
		pathExists(filepath.Join(root, "boot/efi/loader/loader.conf")) ||
		(!hasTargetBin(root, "grub-install") && hasTargetBin(root, "bootctl"))) {
		return false
	}
	if !pathExists(filepath.Join(root, "etc/default/grub")) {
		return false
	}
	hasSystemd := hasTargetBin(root, "systemctl") ||
		pathExists(filepath.Join(root, "usr/lib/systemd/system")) ||
		pathExists(filepath.Join(root, "lib/systemd/system")) ||
		pathExists(filepath.Join(root, "etc/systemd/system"))
	return hasSystemd
}

// injectKamikazeGrubDefaults prepara /etc/default/grub per la Fase 1 del ciclo Kamikaze:
//   - inietta `enforcing=0` in GRUB_CMDLINE_LINUX (o GRUB_CMDLINE_LINUX_DEFAULT se assente),
//     rimuovendo eventuali `selinux=0` che impedirebbero il caricamento della policy durante il relabel;
//   - riduce temporaneamente `GRUB_TIMEOUT=1` per velocizzare i riavvii tecnici, restituendo
//     il timeout originale da ripristinare in Fase 2 (default "5").
func injectKamikazeGrubDefaults(grubDefaultPath string) string {
	origTimeout := "5"
	raw, err := os.ReadFile(grubDefaultPath)
	if err != nil {
		return origTimeout
	}

	lines := strings.Split(string(raw), "\n")
	hasTimeout := false
	cmdlineIdx := -1
	cmdlineDefaultIdx := -1

	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(trimmed, "GRUB_TIMEOUT="):
			val := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "GRUB_TIMEOUT=")), `"'`)
			if n, nErr := strconv.Atoi(val); nErr == nil && n > 1 {
				origTimeout = strconv.Itoa(n)
			}
			lines[i] = "GRUB_TIMEOUT=1"
			hasTimeout = true
		case strings.HasPrefix(trimmed, "GRUB_CMDLINE_LINUX="):
			cmdlineIdx = i
			lines[i] = updateGrubCmdlineTokens(ln, "GRUB_CMDLINE_LINUX", nil, []string{"selinux=0"})
		case strings.HasPrefix(trimmed, "GRUB_CMDLINE_LINUX_DEFAULT="):
			cmdlineDefaultIdx = i
			lines[i] = updateGrubCmdlineTokens(ln, "GRUB_CMDLINE_LINUX_DEFAULT", nil, []string{"selinux=0"})
		}
	}

	if cmdlineIdx >= 0 {
		lines[cmdlineIdx] = updateGrubCmdlineTokens(lines[cmdlineIdx], "GRUB_CMDLINE_LINUX", []string{"enforcing=0"}, []string{"selinux=0"})
	} else if cmdlineDefaultIdx >= 0 {
		lines[cmdlineDefaultIdx] = updateGrubCmdlineTokens(lines[cmdlineDefaultIdx], "GRUB_CMDLINE_LINUX_DEFAULT", []string{"enforcing=0"}, []string{"selinux=0"})
	} else {
		lines = append(lines, `GRUB_CMDLINE_LINUX="enforcing=0"`)
	}

	if !hasTimeout {
		lines = append(lines, "GRUB_TIMEOUT=1")
	}

	_ = os.WriteFile(grubDefaultPath, []byte(strings.Join(lines, "\n")), 0644)
	return origTimeout
}

// installKamikazeSELinuxService installa e abilita nel target lo script e l'unità systemd
// di Fase 2 (`krill-selinux-cleanup.service`), che scatta automaticamente al boot successivo
// alla rimozione di `/.autorelabel` (`ConditionPathExists=!/.autorelabel`), ripulisce
// `enforcing=0` da GRUB, ripristina il timeout originale, si auto-disabilita e riavvia.
func installKamikazeSELinuxService(prof *TargetProfile, origTimeout string, out io.Writer) error {
	if _, err := strconv.Atoi(origTimeout); err != nil || origTimeout == "" {
		origTimeout = "5"
	}
	root := prof.TargetRoot
	efiID := sanitizeBootloaderID(prof.DistroID)

	scriptPath := filepath.Join(root, kamikazeScriptRel)
	if err := os.MkdirAll(filepath.Dir(scriptPath), 0755); err != nil {
		return err
	}

	scriptBody := fmt.Sprintf(`#!/bin/sh
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
exec > /var/log/krill-selinux-cleanup.log 2>&1

echo "[$(date)] Starting SELinux parameter cleanup from GRUB..."

if [ -f /etc/default/grub ]; then
    sed -i -E 's/(^|[[:space:]"'\''])enforcing=0([[:space:]"'\'']|$)/\1\2/g; s/  +/ /g; s/=" /="/g; s/ "$/"/g; s/='\'' /='\''/g; s/ '\''$/'\''/g' /etc/default/grub
    sed -i 's/^GRUB_TIMEOUT=1$/GRUB_TIMEOUT=%s/' /etc/default/grub
fi

echo "[$(date)] /etc/default/grub updated. Regenerating GRUB configuration..."

if command -v grub2-mkconfig >/dev/null 2>&1; then
    [ -d /boot/grub2 ] && grub2-mkconfig -o /boot/grub2/grub.cfg
    EFI_ID="%s"
    if [ -n "$EFI_ID" ] && [ -d "/boot/efi/EFI/$EFI_ID" ]; then
        grub2-mkconfig -o "/boot/efi/EFI/$EFI_ID/grub.cfg"
    fi
    if [ -f /boot/efi/EFI/BOOT/grub.cfg ] && grep -q "enforcing=0" /boot/efi/EFI/BOOT/grub.cfg 2>/dev/null; then
        grub2-mkconfig -o /boot/efi/EFI/BOOT/grub.cfg
    fi
elif command -v update-grub >/dev/null 2>&1; then
    update-grub
elif command -v grub-mkconfig >/dev/null 2>&1; then
    [ -d /boot/grub ] && grub-mkconfig -o /boot/grub/grub.cfg
fi

echo "[$(date)] GRUB successfully regenerated. Disabling service..."

systemctl disable krill-selinux-cleanup.service || true
rm -f /etc/systemd/system/multi-user.target.wants/krill-selinux-cleanup.service

echo "[$(date)] Kamikaze operation completed. Executing final reboot..."

wall "Krill: Post-installation and SELinux configuration completed. Final reboot in progress..." 2>/dev/null || true
sleep 2
systemctl reboot
`, origTimeout, efiID)

	if err := os.WriteFile(scriptPath, []byte(scriptBody), 0755); err != nil {
		return err
	}

	servicePath := filepath.Join(root, kamikazeServiceRel)
	if err := os.MkdirAll(filepath.Dir(servicePath), 0755); err != nil {
		return err
	}

	serviceBody := `[Unit]
Description=Krill SELinux Post-Install Cleanup
# Scatta solo dopo che selinux-autorelabel ha completato il relabeling e rimosso /.autorelabel
ConditionPathExists=!/.autorelabel
After=multi-user.target

[Service]
Type=oneshot
ExecStart=/usr/local/bin/krill-selinux-cleanup.sh
RemainAfterExit=no

[Install]
WantedBy=multi-user.target
`
	if err := os.WriteFile(servicePath, []byte(serviceBody), 0644); err != nil {
		return err
	}

	wantPath := filepath.Join(root, kamikazeWantRel)
	if err := os.MkdirAll(filepath.Dir(wantPath), 0755); err != nil {
		return err
	}
	_ = os.Remove(wantPath)
	if err := os.Symlink("/"+kamikazeServiceRel, wantPath); err != nil {
		return err
	}

	if hasTargetBin(root, "systemctl") {
		_ = chrootRun(root, out, "systemctl", "enable", "krill-selinux-cleanup.service")
	}
	return nil
}

// disableTargetSELinuxFallback disabilita SELinux sul sistema installato quando SELinux risulta
// attivo nella configurazione ma manca il servizio `selinux-autorelabel` (o GRUB/systemd)
// necessario per rietichettare in sicurezza il filesystem estratto dallo SquashFS `-no-xattrs`.
func disableTargetSELinuxFallback(targetRoot string) {
	_ = os.Remove(filepath.Join(targetRoot, ".autorelabel"))

	etcCfg := filepath.Join(targetRoot, "etc/selinux/config")
	usrEtcCfg := filepath.Join(targetRoot, "usr/etc/selinux/config")

	srcCfg := etcCfg
	if !pathExists(etcCfg) && pathExists(usrEtcCfg) {
		srcCfg = usrEtcCfg
	}
	if raw, err := os.ReadFile(srcCfg); err == nil {
		var lines []string
		found := false
		for _, ln := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(strings.TrimSpace(ln), "SELINUX=") {
				lines = append(lines, "SELINUX=disabled")
				found = true
			} else {
				lines = append(lines, ln)
			}
		}
		if !found {
			lines = append(lines, "SELINUX=disabled")
		}
		if err := os.MkdirAll(filepath.Dir(etcCfg), 0755); err == nil {
			_ = os.WriteFile(etcCfg, []byte(strings.Join(lines, "\n")), 0644)
		}
	}

	grubDefaultPath := filepath.Join(targetRoot, "etc/default/grub")
	if raw, err := os.ReadFile(grubDefaultPath); err == nil {
		lines := strings.Split(string(raw), "\n")
		patched := false
		for i, ln := range lines {
			trimmed := strings.TrimSpace(ln)
			if strings.HasPrefix(trimmed, "GRUB_CMDLINE_LINUX_DEFAULT=") {
				lines[i] = updateGrubCmdlineTokens(ln, "GRUB_CMDLINE_LINUX_DEFAULT", []string{"selinux=0"}, []string{"enforcing=0", "selinux=1", "security=selinux"})
				patched = true
			} else if strings.HasPrefix(trimmed, "GRUB_CMDLINE_LINUX=") {
				lines[i] = updateGrubCmdlineTokens(ln, "GRUB_CMDLINE_LINUX", nil, []string{"enforcing=0", "selinux=1", "security=selinux"})
			}
		}
		if !patched {
			for i, ln := range lines {
				if strings.HasPrefix(strings.TrimSpace(ln), "GRUB_CMDLINE_LINUX=") {
					lines[i] = updateGrubCmdlineTokens(ln, "GRUB_CMDLINE_LINUX", []string{"selinux=0"}, []string{"enforcing=0", "selinux=1", "security=selinux"})
					patched = true
					break
				}
			}
		}
		_ = os.WriteFile(grubDefaultPath, []byte(strings.Join(lines, "\n")), 0644)
	}
}

func updateGrubCmdlineTokens(line string, key string, prependTokens []string, removeTokens []string) string {
	_, rawVal, ok := strings.Cut(line, "=")
	if !ok {
		return line
	}
	trimmedVal := strings.TrimSpace(rawVal)
	quote := `"`
	if strings.HasPrefix(trimmedVal, `'`) && strings.HasSuffix(trimmedVal, `'`) && len(trimmedVal) >= 2 {
		quote = `'`
		trimmedVal = trimmedVal[1 : len(trimmedVal)-1]
	} else if strings.HasPrefix(trimmedVal, `"`) && strings.HasSuffix(trimmedVal, `"`) && len(trimmedVal) >= 2 {
		trimmedVal = trimmedVal[1 : len(trimmedVal)-1]
	}

	removeSet := make(map[string]bool, len(removeTokens))
	for _, r := range removeTokens {
		removeSet[r] = true
	}

	existing := strings.Fields(trimmedVal)
	var kept []string
	seen := make(map[string]bool)

	for _, add := range prependTokens {
		if add != "" && !seen[add] {
			kept = append(kept, add)
			seen[add] = true
		}
	}
	for _, tok := range existing {
		if removeSet[tok] || seen[tok] {
			continue
		}
		kept = append(kept, tok)
		seen[tok] = true
	}

	return fmt.Sprintf("%s=%s%s%s", key, quote, strings.Join(kept, " "), quote)
}
