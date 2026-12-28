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

	casperCleanup, err := prepareCasperConfig(rootDir)
	if err != nil {
		return fmt.Errorf("prepare casper.conf: %w", err)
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
		KernelArgs:    "boot=casper quiet splash",
		SquashFSName:  "filesystem.squashfs",
		InitramfsName: "initrd.img",
	}
}

// prepareCasperConfig temporarily aligns HOST in /etc/casper.conf with /etc/hostname
// while building initrd.img (restoring /etc/casper.conf afterwards so dpkg conffiles
// inside filesystem.squashfs stay clean), preventing casper-bottom/18hostname from
// overwriting the remastered hostname (e.g. "naked", "colibri") with "ubuntu".
func prepareCasperConfig(rootDir string) (func(), error) {
	host := readSafeEtcHostname(rootDir)
	if host == "" {
		return func() {}, nil
	}

	casperConfPath := filepath.Join(rootDir, "etc", "casper.conf")
	if err := os.MkdirAll(filepath.Dir(casperConfPath), 0755); err != nil {
		return nil, err
	}

	origBytes, origErr := os.ReadFile(casperConfPath)
	hadOrig := origErr == nil
	origMode := os.FileMode(0644)
	if st, statErr := os.Stat(casperConfPath); statErr == nil {
		origMode = st.Mode().Perm()
	}

	patched := patchCasperConfHostname(string(origBytes), host)
	if err := os.WriteFile(casperConfPath, []byte(patched), origMode); err != nil {
		return nil, err
	}

	cleanup := func() {
		if hadOrig {
			_ = os.WriteFile(casperConfPath, origBytes, origMode)
		} else {
			_ = os.Remove(casperConfPath)
		}
	}
	return cleanup, nil
}

func patchCasperConfHostname(content string, host string) string {
	hostLine := fmt.Sprintf("export HOST=%q", host)
	if strings.TrimSpace(content) == "" {
		return hostLine + "\n"
	}

	lines := strings.Split(content, "\n")
	replaced := false
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "export HOST=") || strings.HasPrefix(trimmed, "HOST=") {
			lines[i] = hostLine
			replaced = true
		}
	}
	out := strings.Join(lines, "\n")
	if !replaced {
		if !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += hostLine + "\n"
	}
	return out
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
