package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCalculateGrubPathFromMounts(t *testing.T) {
	mounts := strings.Join([]string{
		"/dev/nvme0n1p2 / btrfs rw,subvol=/@ 0 0",
		"/dev/nvme0n1p3 /home ext4 rw 0 0",
	}, "\n")

	gotRootBtrfs := calculateGrubPathFromMounts("/opt/isos/arch.iso", mounts)
	if gotRootBtrfs != "/@/opt/isos/arch.iso" {
		t.Errorf("btrfs GRUB path = %q, expected %q", gotRootBtrfs, "/@/opt/isos/arch.iso")
	}

	gotHomeExt4 := calculateGrubPathFromMounts("/home/eggs/egg-of-arch.iso", mounts)
	if gotHomeExt4 != "/eggs/egg-of-arch.iso" {
		t.Errorf("/home partition GRUB path = %q, expected %q", gotHomeExt4, "/eggs/egg-of-arch.iso")
	}
}

func TestParseIsoBootConfigArchAndDebian(t *testing.T) {
	archCfg := `
menuentry "Arch Linux (Live)" {
    linux /live/vmlinuz archisolabel=ARCH_NAKED archisobasedir=live cow_spacesize=2G quiet splash
    initrd /live/initramfs-linux.img
}
`
	k, i, p := parseIsoBootConfig(archCfg)
	if k != "/live/vmlinuz" || i != "/live/initramfs-linux.img" ||
		!strings.Contains(p, "archisobasedir=live") ||
		!strings.Contains(p, "archisolabel=ARCH_NAKED") ||
		!strings.Contains(p, "img_loop=$isofile") {
		t.Errorf("parseIsoBootConfig(arch) = (%q, %q, %q)", k, i, p)
	}

	dracutCfg := `
menuentry "Fedora (Live)" {
    linux /live/vmlinuz root=live:CDLABEL=FEDORA_44_NAKED rd.live.image rd.live.dir=live rd.live.squashimg=filesystem.squashfs rd.live.overlay.overlayfs=1 quiet
    initrd /live/initrd.img
}
`
	kdr, idr, pdr := parseIsoBootConfig(dracutCfg)
	if kdr != "/live/vmlinuz" || idr != "/live/initrd.img" ||
		!strings.Contains(pdr, "root=live:CDLABEL=FEDORA_44_NAKED") ||
		!strings.Contains(pdr, "rd.live.dir=live") ||
		!strings.Contains(pdr, "rd.live.squashimg=filesystem.squashfs") ||
		!strings.Contains(pdr, "rd.live.overlay.overlayfs=1") {
		t.Errorf("parseIsoBootConfig(dracut) = (%q, %q, %q)", kdr, idr, pdr)
	}

	debCfg := `
UI vesamenu.c32
LABEL live
    LINUX /live/vmlinuz
    APPEND boot=live components quiet splash
    INITRD /live/initrd.img
`
	kd, id, pd := parseIsoBootConfig(debCfg)
	if kd != "/live/vmlinuz" || id != "/live/initrd.img" || !strings.Contains(pd, "findiso=$isofile") {
		t.Errorf("parseIsoBootConfig(debian) = (%q, %q, %q)", kd, id, pd)
	}
}

func TestBashCompletionScriptExecution(t *testing.T) {
	bashBin, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found in PATH")
	}

	tmpDir := t.TempDir()
	scriptPath := filepath.Join(tmpDir, "eggs.bash")
	if err := os.WriteFile(scriptPath, []byte(BashCompletionScript()), 0644); err != nil {
		t.Fatal(err)
	}

	isoSample := filepath.Join(tmpDir, "egg-of-debian.iso")
	if err := os.WriteFile(isoSample, []byte("iso"), 0644); err != nil {
		t.Fatal(err)
	}

	runComplete := func(words ...string) string {
		t.Helper()
		var quoted []string
		for _, w := range words {
			quoted = append(quoted, "'"+strings.ReplaceAll(w, "'", "'\\''")+"'")
		}
		cword := len(words) - 1
		// Explicitly disable extglob to guarantee compatibility with standard Bash shells
		snippet := "shopt -u extglob; source '" + scriptPath + "'; " +
			"COMP_WORDS=(" + strings.Join(quoted, " ") + "); " +
			"COMP_CWORD=" + itoaTest(cword) + "; " +
			"_eggs_completions; printf '%s\\n' \"${COMPREPLY[@]}\""
		out, runErr := exec.Command(bashBin, "--noprofile", "--norc", "-c", snippet).CombinedOutput()
		if runErr != nil {
			t.Fatalf("bash completion execution failed for %v: %v\n%s", words, runErr, string(out))
		}
		return string(out)
	}

	// 1. Top-level commands (produce without remaster, wizard, or hidden commands prerequisites/completion/detect)
	topOut := runComplete("eggs", "")
	for _, must := range []string{"adapt", "config", "destroy", "export", "mcp", "produce", "sysinstall", "tools", "uninstall"} {
		if !strings.Contains(topOut, must) {
			t.Errorf("top-level completion is missing %q, got:\n%s", must, topOut)
		}
	}
	if strings.Contains(topOut, "prerequisites") {
		t.Errorf("top-level completion must not contain hidden command 'prerequisites', got:\n%s", topOut)
	}
	if strings.Contains(topOut, "completion") {
		t.Errorf("top-level completion must not contain hidden command 'completion', got:\n%s", topOut)
	}
	if strings.Contains(topOut, "detect") {
		t.Errorf("top-level completion must not contain hidden command 'detect', got:\n%s", topOut)
	}
	if strings.Contains(topOut, "remaster") {
		t.Errorf("top-level completion must no longer contain 'remaster', got:\n%s", topOut)
	}
	if strings.Contains(topOut, "wizard") {
		t.Errorf("top-level completion must no longer contain 'wizard', got:\n%s", topOut)
	}
	for _, line := range strings.Split(topOut, "\n") {
		if strings.TrimSpace(line) == "kill" {
			t.Errorf("top-level completion must no longer contain 'kill', got:\n%s", topOut)
		}
	}
	for _, script := range []struct {
		name string
		body string
	}{
		{"zsh", ZshCompletionScript()},
		{"fish", FishCompletionScript()},
	} {
		if strings.Contains(script.body, `"prerequisites"`) || strings.Contains(script.body, `'prerequisites:`) {
			t.Errorf("%s completion must not expose hidden command 'prerequisites'", script.name)
		}
		if strings.Contains(script.body, `-a "completion"`) || strings.Contains(script.body, `'completion:`) {
			t.Errorf("%s completion must not expose hidden command 'completion'", script.name)
		}
		if strings.Contains(script.body, `-a "detect"`) || strings.Contains(script.body, `'detect:`) {
			t.Errorf("%s completion must not expose hidden command 'detect'", script.name)
		}
		if strings.Contains(script.body, `-a "kill"`) || strings.Contains(script.body, `'kill:`) {
			t.Errorf("%s completion must no longer expose removed alias 'kill'", script.name)
		}
	}

	// 2. Subcommands: tools, export, mcp, sysinstall, completion
	if got := runComplete("eggs", "tools", "gr"); !strings.Contains(got, "grub40") {
		t.Errorf("completion 'eggs tools gr' does not contain grub40: %q", got)
	}
	if got := runComplete("eggs", "export", ""); !strings.Contains(got, "iso") || !strings.Contains(got, "pkg") || !strings.Contains(got, "log") {
		t.Errorf("completion 'eggs export' is incomplete: %q", got)
	}
	if got := runComplete("eggs", "export", "pkg", "--"); !strings.Contains(got, "--all") || !strings.Contains(got, "--clean") || !strings.Contains(got, "--bin") {
		t.Errorf("completion 'eggs export pkg --' does not contain --all/--clean/--bin: %q", got)
	}
	if got := runComplete("eggs", "mcp", ""); !strings.Contains(got, "start") || !strings.Contains(got, "enable") {
		t.Errorf("completion 'eggs mcp' is incomplete: %q", got)
	}
	if got := runComplete("eggs", "sysinstall", "kr"); !strings.Contains(got, "krill") {
		t.Errorf("completion 'eggs sysinstall kr' does not contain krill: %q", got)
	}
	if got := runComplete("eggs", "completion", ""); !strings.Contains(got, "bash") || !strings.Contains(got, "zsh") || !strings.Contains(got, "fish") {
		t.Errorf("completion 'eggs completion' does not contain bash/zsh/fish: %q", got)
	}
	if got := runComplete("eggs", "completion", "--"); !strings.Contains(got, "--install") || !strings.Contains(got, "--root") {
		t.Errorf("completion 'eggs completion --' does not contain --install/--root: %q", got)
	}
	if got := runComplete("eggs", "completion", "--install", "--root", "/tmp", ""); !strings.Contains(got, "bash") || !strings.Contains(got, "fish") {
		t.Errorf("completion 'eggs completion --install --root /tmp' does not suggest shells: %q", got)
	}
	if got := runComplete("eggs", "uninstall", "--"); !strings.Contains(got, "--purge") || !strings.Contains(got, "--prefix") || !strings.Contains(got, "--usr-bin") {
		t.Errorf("completion 'eggs uninstall --' is missing uninstall flags: %q", got)
	}

	// 3. Flags and enum values (--compression, --crypted, --fstype)
	if got := runComplete("eggs", "produce", "--comp"); !strings.Contains(got, "--compression") {
		t.Errorf("completion 'eggs produce --comp' does not contain --compression: %q", got)
	}
	if got := runComplete("eggs", "produce", "--cry"); !strings.Contains(got, "--crypted") || strings.Contains(got, "--cryptedclone") {
		t.Errorf("completion 'eggs produce --cry' expected only --crypted, got: %q", got)
	}
	if got := runComplete("eggs", "produce", "--pa"); strings.Contains(got, "--path") {
		t.Errorf("completion 'eggs produce --pa' must no longer contain --path: %q", got)
	}
	if got := runComplete("eggs", "destroy", "--pa"); strings.Contains(got, "--path") {
		t.Errorf("completion 'eggs destroy --pa' must no longer contain --path: %q", got)
	}
	if got := runComplete("eggs", "produce", "--wiz"); strings.Contains(got, "--wizard") {
		t.Errorf("completion 'eggs produce --wiz' must no longer contain --wizard: %q", got)
	}
	if got := runComplete("eggs", "produce", "--anon"); !strings.Contains(got, "--anonymous") {
		t.Errorf("completion 'eggs produce --anon' does not contain --anonymous: %q", got)
	}
	if got := runComplete("eggs", "sysinstall", "--anon"); !strings.Contains(got, "--anonymous") {
		t.Errorf("completion 'eggs sysinstall --anon' does not contain --anonymous: %q", got)
	}
	if got := runComplete("eggs", "produce", "--compression", ""); !strings.Contains(got, "zstd") || !strings.Contains(got, "xz") {
		t.Errorf("completion '--compression' does not contain zstd/xz: %q", got)
	}
	if got := runComplete("eggs", "tools", ""); strings.Contains(got, "build") || strings.Contains(got, "repo") {
		t.Errorf("completion 'eggs tools' must no longer contain 'build' or 'repo': %q", got)
	}
	if got := runComplete("eggs", "sysinstall", "krill", "--fstype", ""); !strings.Contains(got, "btrfs") || !strings.Contains(got, "ext4") {
		t.Errorf("completion '--fstype' does not contain btrfs/ext4: %q", got)
	}

	// 4. .iso file completion on 'eggs tools grub40'
	if got := runComplete("eggs", "tools", "grub40", filepath.Join(tmpDir, "egg-")); !strings.Contains(got, isoSample) {
		t.Errorf("ISO completion for 'tools grub40' did not find %s, got: %q", isoSample, got)
	}
}

func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
