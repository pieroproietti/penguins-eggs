package krill

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"penguins-eggs/src/census"
	"penguins-eggs/src/sys"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSelectEngine(t *testing.T) {
	cases := []struct {
		name      string
		req       InstallerEngine
		unattend  bool
		hasCal    bool
		hasDisp   bool
		want      InstallerEngine
		expectErr bool
	}{
		{"auto with Calamares and Display selects Calamares", EngineAuto, false, true, true, EngineCalamares, false},
		{"auto without Display falls back to Krill", EngineAuto, false, true, false, EngineKrill, false},
		{"auto without Calamares falls back to Krill", EngineAuto, false, false, true, EngineKrill, false},
		{"auto with unattended forces Krill", EngineAuto, true, true, true, EngineKrill, false},
		{"explicit krill always succeeds", EngineKrill, false, true, true, EngineKrill, false},
		{"explicit calamares without display fails", EngineCalamares, false, true, false, "", true},
		{"explicit calamares with unattended fails", EngineCalamares, true, true, true, "", true},
		{"invalid engine fails", InstallerEngine("foo"), false, true, true, "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SelectEngine(tc.req, tc.unattend, tc.hasCal, tc.hasDisp)
			if tc.expectErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("expected %q, got %q", tc.want, got)
			}
		})
	}
}

func TestLiveMetadataRoundTripAndClone(t *testing.T) {
	tmp := t.TempDir()

	if err := WriteLiveMetadata(tmp, LiveMetadata{Mode: sys.ModeStandard, LiveUser: "live"}); err != nil {
		t.Fatalf("WriteLiveMetadata standard: %v", err)
	}
	got := ReadLiveMetadata(tmp, "")
	if got.Mode != sys.ModeStandard || got.LiveUser != "live" {
		t.Fatalf("unexpected standard metadata: %+v", got)
	}

	if err := WriteLiveMetadata(tmp, LiveMetadata{Mode: sys.ModeClone, LiveUser: "ignored"}); err != nil {
		t.Fatalf("WriteLiveMetadata clone: %v", err)
	}
	gotClone := ReadLiveMetadata(tmp, "")
	if gotClone.Mode != sys.ModeClone || gotClone.LiveUser != "" {
		t.Fatalf("unexpected clone metadata: %+v", gotClone)
	}
}

func TestParseLsblkStorageFiltersLiveAndWindows(t *testing.T) {
	sample := []byte(`{
		"blockdevices": [
			{
				"path": "/dev/loop0",
				"name": "loop0",
				"size": 2147483648,
				"type": "disk",
				"ro": true,
				"mountpoints": ["/run/live/rootfs/filesystem.squashfs"]
			},
			{
				"path": "/dev/sda",
				"name": "sda",
				"model": "Live USB",
				"size": 8589934592,
				"type": "disk",
				"ro": false,
				"mountpoints": [null],
				"children": [
					{
						"path": "/dev/sda1",
						"name": "sda1",
						"size": 8589000000,
						"type": "part",
						"fstype": "iso9660",
						"ro": false,
						"mountpoints": ["/run/live/medium"]
					}
				]
			},
			{
				"path": "/dev/vda",
				"name": "vda",
				"model": "VirtIO Disk",
				"size": 34359738368,
				"type": "disk",
				"ro": false,
				"mountpoints": [null],
				"children": [
					{
						"path": "/dev/vda1",
						"name": "vda1",
						"size": 536870912,
						"type": "part",
						"fstype": "vfat",
						"parttype": "c12a7328-f81f-11d2-ba4b-00a0c93ec93b",
						"ro": false,
						"mountpoints": [null]
					},
					{
						"path": "/dev/vda2",
						"name": "vda2",
						"size": 10737418240,
						"type": "part",
						"fstype": "ntfs",
						"ro": false,
						"mountpoints": [null]
					},
					{
						"path": "/dev/vda3",
						"name": "vda3",
						"size": 21474836480,
						"type": "part",
						"fstype": "ext4",
						"ro": false,
						"mountpoints": [null]
					}
				]
			}
		]
	}`)

	disks, parts, err := ParseLsblkStorage(sample)
	if err != nil {
		t.Fatalf("ParseLsblkStorage: %v", err)
	}
	if len(disks) != 1 || disks[0].Path != "/dev/vda" {
		t.Fatalf("expected only /dev/vda among installable disks, got: %+v", disks)
	}

	roots := CandidateRootPartitions(parts)
	if len(roots) != 1 || roots[0].Path != "/dev/vda3" {
		t.Fatalf("expected only /dev/vda3 as candidate root partition (NTFS/EFI/live excluded), got: %+v", roots)
	}

	efis := CandidateEFIPartitions(parts)
	if len(efis) != 1 || efis[0].Path != "/dev/vda1" {
		t.Fatalf("expected /dev/vda1 as ESP partition, got: %+v", efis)
	}
}

func TestSetupCalamaresConfigStandardAndClone(t *testing.T) {
	fakeRoot := t.TempDir()
	// Simulate a Debian live root with active systemd
	for _, dir := range []string{
		"etc",
		"var/lib/dpkg",
		"usr/share/initramfs-tools/scripts",
		"run/live/medium/live",
		"run/systemd/private",
	} {
		if err := os.MkdirAll(filepath.Join(fakeRoot, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(fakeRoot, "etc/os-release"), []byte("ID=debian\nPRETTY_NAME=\"Debian GNU/Linux 13\"\n"), 0644)
	_ = os.WriteFile(filepath.Join(fakeRoot, "var/lib/dpkg/status"), []byte(""), 0644)
	_ = os.WriteFile(filepath.Join(fakeRoot, "usr/share/initramfs-tools/scripts/live"), []byte("#!/bin/sh\n"), 0755)
	squashFile := filepath.Join(fakeRoot, "run/live/medium/live/filesystem.squashfs")
	_ = os.WriteFile(squashFile, []byte("fake-squashfs"), 0644)

	// 1. Standard mode
	if err := WriteLiveMetadata(fakeRoot, LiveMetadata{Mode: sys.ModeStandard, LiveUser: "live"}); err != nil {
		t.Fatal(err)
	}
	cfgStandard := filepath.Join(t.TempDir(), "installer.d")
	if err := SetupCalamaresConfig(CalamaresOptions{
		ConfigDir:  cfgStandard,
		EggsBinary: "/usr/bin/eggs",
		AppVersion: "test-1.0",
		RootDir:    fakeRoot,
	}); err != nil {
		t.Fatalf("SetupCalamaresConfig standard: %v", err)
	}

	settingsStd, err := os.ReadFile(filepath.Join(cfgStandard, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(settingsStd), "- users") || !strings.Contains(string(settingsStd), "- removeuser") {
		t.Fatalf("standard settings.conf should include users and removeuser:\n%s", string(settingsStd))
	}
	if !strings.Contains(string(settingsStd), "shellprocess@eggs-finalizer") {
		t.Fatalf("settings.conf should use shellprocess@eggs-finalizer:\n%s", string(settingsStd))
	}
	if strings.Contains(string(settingsStd), "krill-chroot-runner") {
		t.Fatalf("settings.conf must no longer reference krill-chroot-runner:\n%s", string(settingsStd))
	}

	finalizerMod, err := os.ReadFile(filepath.Join(cfgStandard, "modules/shellprocess_eggs-finalizer.conf"))
	if err != nil {
		t.Fatalf("shellprocess_eggs-finalizer.conf missing: %v", err)
	}
	if !strings.Contains(string(finalizerMod), "/usr/bin/eggs sysinstall --finalize --target-root @@ROOT@@") {
		t.Fatalf("unexpected finalizer command in shellprocess_eggs-finalizer.conf:\n%s", string(finalizerMod))
	}
	if strings.Contains(string(finalizerMod), "--anonymous") {
		t.Fatalf("shellprocess_eggs-finalizer.conf must not include --anonymous by default:\n%s", string(finalizerMod))
	}

	// Verify --anonymous propagation to the Calamares finalizer
	cfgAnon := filepath.Join(t.TempDir(), "installer-anon.d")
	if err := SetupCalamaresConfig(CalamaresOptions{
		ConfigDir:  cfgAnon,
		EggsBinary: "/usr/bin/eggs",
		AppVersion: "test-1.0",
		Anonymous:  true,
		RootDir:    fakeRoot,
	}); err != nil {
		t.Fatalf("SetupCalamaresConfig anonymous: %v", err)
	}
	finalizerAnon, err := os.ReadFile(filepath.Join(cfgAnon, "modules/shellprocess_eggs-finalizer.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(finalizerAnon), "/usr/bin/eggs sysinstall --finalize --target-root @@ROOT@@ --anonymous") {
		t.Fatalf("Calamares with Anonymous=true must pass --anonymous to finalizer:\n%s", string(finalizerAnon))
	}
	if _, err := os.Stat(filepath.Join(cfgStandard, "krill-chroot-runner.sh")); !os.IsNotExist(err) {
		t.Fatalf("krill-chroot-runner.sh should no longer be generated")
	}

	machineID, err := os.ReadFile(filepath.Join(cfgStandard, "modules/machineid.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(machineID), "systemd: true") {
		t.Fatalf("machineid.conf with systemd present should have systemd: true:\n%s", string(machineID))
	}

	if _, err := os.Stat(filepath.Join(cfgStandard, "branding/eggs/logo.png")); err != nil {
		t.Fatalf("fallback logo.png was not generated: %v", err)
	}

	// 2. Clone mode without systemd (e.g. Devuan clone)
	_ = os.RemoveAll(filepath.Join(fakeRoot, "run/systemd"))
	if err := WriteLiveMetadata(fakeRoot, LiveMetadata{Mode: sys.ModeClone}); err != nil {
		t.Fatal(err)
	}
	cfgClone := filepath.Join(t.TempDir(), "installer-clone.d")
	if err := SetupCalamaresConfig(CalamaresOptions{
		ConfigDir:  cfgClone,
		EggsBinary: "/usr/bin/eggs",
		AppVersion: "test-1.0",
		RootDir:    fakeRoot,
	}); err != nil {
		t.Fatalf("SetupCalamaresConfig clone: %v", err)
	}

	settingsClone, err := os.ReadFile(filepath.Join(cfgClone, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(settingsClone), "- users") || strings.Contains(string(settingsClone), "- removeuser") {
		t.Fatalf("clone settings.conf must NOT include users or removeuser:\n%s", string(settingsClone))
	}

	machineIDNoSysd, err := os.ReadFile(filepath.Join(cfgClone, "modules/machineid.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(machineIDNoSysd), "systemd: false") {
		t.Fatalf("machineid.conf without systemd should have systemd: false:\n%s", string(machineIDNoSysd))
	}
}

func TestDetectFirstFinalizerAndCleanLiveArtifacts(t *testing.T) {
	if _, err := ResolveTargetRoot("/"); err == nil {
		t.Fatal("ResolveTargetRoot('/') must reject the host root")
	}

	target := t.TempDir()
	for _, dir := range []string{
		"etc/penguins-eggs.d/installer.d",
		"etc/sudoers.d",
		"etc/systemd/system/getty@tty1.service.d",
		"usr/local/bin",
		"usr/share/applications",
		"home/artisan/Desktop",
		"var/lib/pacman/local",
		"usr/bin",
	} {
		if err := os.MkdirAll(filepath.Join(target, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}

	// Simulate Garuda (pacman + dracut) with Btrfs fstab and swap UUID
	_ = os.WriteFile(filepath.Join(target, "etc/os-release"), []byte("ID=garuda\nPRETTY_NAME=\"Garuda Linux\"\n"), 0644)
	_ = os.WriteFile(filepath.Join(target, "usr/bin/pacman"), []byte(""), 0755)
	_ = os.WriteFile(filepath.Join(target, "usr/bin/dracut"), []byte(""), 0755)
	fstab := "UUID=1111-2222 / btrfs subvol=/@,defaults 0 1\nUUID=aaaa-bbbb none swap sw 0 0\n"
	_ = os.WriteFile(filepath.Join(target, "etc/fstab"), []byte(fstab), 0644)

	// Verify "@@ROOT@@" placeholder fallback -> $ROOT environment variable
	t.Setenv("ROOT", target)
	resolved, err := ResolveTargetRoot("@@ROOT@@")
	if err != nil || resolved != target {
		t.Fatalf("ResolveTargetRoot(@@ROOT@@) = %q, err=%v (expected %q)", resolved, err, target)
	}

	prof, err := DetectInstalledTarget("@@ROOT@@", "/dev/nvme0n1p2", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget: %v", err)
	}
	if prof.PkgManagerName != "pacman" || prof.InitramfsDriverName != "dracut" {
		t.Fatalf("unexpected Detect-first profile: pkg=%s init=%s", prof.PkgManagerName, prof.InitramfsDriverName)
	}
	if prof.TargetDisk != "/dev/nvme0n1" {
		t.Fatalf("expected TargetDisk /dev/nvme0n1, got %q", prof.TargetDisk)
	}
	if prof.RootFsType != "btrfs" || prof.SwapUUID != "aaaa-bbbb" {
		t.Fatalf("fstab parsed incorrectly: fs=%s swap=%s", prof.RootFsType, prof.SwapUUID)
	}

	// Populate live artifacts (including parent-id, which must be preserved) and verify CleanLiveArtifacts
	_ = os.WriteFile(filepath.Join(target, "etc/penguins-eggs.d/parent-id"), []byte("11111111-2222-5333-8444-555555555555\n"), 0644)
	_ = os.WriteFile(filepath.Join(target, "etc/penguins-eggs.d/live.conf"), []byte("mode=standard\n"), 0644)
	_ = os.WriteFile(filepath.Join(target, "etc/sudoers.d/99-live"), []byte("live ALL=(ALL) NOPASSWD: ALL\n"), 0440)
	_ = os.WriteFile(filepath.Join(target, "usr/local/bin/trust-desktop"), []byte("#!/bin/sh\n"), 0755)
	_ = os.WriteFile(filepath.Join(target, "usr/share/applications/install-system.desktop"), []byte("[Desktop Entry]\n"), 0755)
	_ = os.WriteFile(filepath.Join(target, "home/artisan/Desktop/install-system.desktop"), []byte("[Desktop Entry]\n"), 0755)
	_ = os.WriteFile(filepath.Join(target, "etc/inittab"), []byte("1:2345:respawn:/sbin/agetty --autologin live tty1 38400 linux\n"), 0644)

	if err := CleanLiveArtifacts(target, io.Discard); err != nil {
		t.Fatalf("CleanLiveArtifacts: %v", err)
	}

	for _, gone := range []string{
		"etc/penguins-eggs.d/live.conf",
		"etc/penguins-eggs.d/installer.d",
		"etc/sudoers.d/99-live",
		"usr/local/bin/trust-desktop",
		"usr/share/applications/install-system.desktop",
		"home/artisan/Desktop/install-system.desktop",
	} {
		if _, err := os.Stat(filepath.Join(target, gone)); !os.IsNotExist(err) {
			t.Fatalf("live artifact %s was not removed", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(target, "etc/penguins-eggs.d/parent-id")); err != nil {
		t.Fatalf("etc/penguins-eggs.d/parent-id must not be removed by CleanLiveArtifacts: %v", err)
	}

	inittabRaw, _ := os.ReadFile(filepath.Join(target, "etc/inittab"))
	if strings.Contains(string(inittabRaw), "--autologin") {
		t.Fatalf("--autologin was not stripped from /etc/inittab: %q", string(inittabRaw))
	}

	// Verify openKylin diversion restoration on /usr/sbin/grub-install and /EFI/<vendor>/grub.cfg mirroring
	if err := os.MkdirAll(filepath.Join(target, "usr/sbin"), 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(target, "usr/sbin/grub-install"), []byte("#!/usr/bin/python3\n# ESP lock 2C9D-17A5\n"), 0755)
	_ = os.WriteFile(filepath.Join(target, "usr/sbin/grub-install.openkylin-original"), []byte("GNU-GRUB-ORIGINAL"), 0755)
	if err := CleanLiveArtifacts(target, io.Discard); err != nil {
		t.Fatalf("CleanLiveArtifacts openKylin: %v", err)
	}
	restoredGrub, err := os.ReadFile(filepath.Join(target, "usr/sbin/grub-install"))
	if err != nil || string(restoredGrub) != "GNU-GRUB-ORIGINAL" {
		t.Fatalf("original grub-install was not restored: %q (%v)", string(restoredGrub), err)
	}

	espOpenKylin := filepath.Join(target, "boot/efi/EFI/openkylin")
	if err := os.MkdirAll(espOpenKylin, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(espOpenKylin, "grub.cfg"), []byte("search.fs_uuid 1234 root\n"), 0644)
	_ = os.WriteFile(filepath.Join(espOpenKylin, "grubx64.efi"), []byte("PE32\x00/EFI/kylin\x00sbat"), 0644)
	mirrorVendorESPGrubCfg(target, espOpenKylin, "openkylin", currentEFIArchSpec())
	mirrored, err := os.ReadFile(filepath.Join(target, "boot/efi/EFI/kylin/grub.cfg"))
	if err != nil || !strings.Contains(string(mirrored), "search.fs_uuid 1234 root") {
		t.Fatalf("/EFI/kylin/grub.cfg mirror missing or invalid: %q (%v)", string(mirrored), err)
	}
}

func TestSELinuxKamikazeLifecycleAndFallback(t *testing.T) {
	// 1. System with active SELinux + selinux-autorelabel.service + GRUB (e.g. Fedora, RHEL, openSUSE, or Debian with SELinux)
	root := t.TempDir()
	for _, dir := range []string{
		"etc/selinux",
		"etc/default",
		"usr/bin",
		"usr/lib/systemd/system",
	} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("ID=fedora\nPRETTY_NAME=\"Fedora Linux\"\n"), 0644)
	_ = os.WriteFile(filepath.Join(root, "usr/bin/dnf"), []byte(""), 0755)
	_ = os.WriteFile(filepath.Join(root, "usr/bin/rpm"), []byte(""), 0755)
	_ = os.WriteFile(filepath.Join(root, "usr/bin/dracut"), []byte(""), 0755)
	_ = os.WriteFile(filepath.Join(root, "etc/selinux/config"), []byte("SELINUX=enforcing\nSELINUXTYPE=targeted\n"), 0644)
	_ = os.WriteFile(filepath.Join(root, "usr/lib/systemd/system/selinux-autorelabel.service"), []byte("[Unit]\n"), 0644)
	_ = os.WriteFile(filepath.Join(root, "etc/default/grub"), []byte("GRUB_TIMEOUT=7\nGRUB_DISTRIBUTOR=\"Fedora\"\nGRUB_CMDLINE_LINUX=\"rhgb quiet\"\nGRUB_ENABLE_BLSCFG=true\n"), 0644)

	prof, err := DetectInstalledTarget(root, "/dev/vda2", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget(fedora): %v", err)
	}
	if !prof.SELinux.NeedsTargetRelabel() || !prof.SELinux.HasAutorelabel {
		t.Fatalf("invalid SELinux target profile: %+v", prof.SELinux)
	}
	if !canArmSELinuxKamikaze(prof) {
		t.Fatalf("expected canArmSELinuxKamikaze true for profile %+v", prof)
	}

	// Phase 1: BLS disabled, enforcing=0 injected, timeout lowered to 1s
	grubPath := filepath.Join(root, "etc/default/grub")
	enableGrubOSProber(grubPath, true)
	origTimeout := injectKamikazeGrubDefaults(grubPath)
	if origTimeout != "7" {
		t.Fatalf("origTimeout = %q, expected \"7\"", origTimeout)
	}

	grubPhase1, err := os.ReadFile(grubPath)
	if err != nil {
		t.Fatal(err)
	}
	p1 := string(grubPhase1)
	if !strings.Contains(p1, `GRUB_CMDLINE_LINUX="enforcing=0 rhgb quiet"`) {
		t.Fatalf("unexpected Phase 1 GRUB_CMDLINE_LINUX:\n%s", p1)
	}
	if !strings.Contains(p1, "GRUB_TIMEOUT=1") || !strings.Contains(p1, "GRUB_ENABLE_BLSCFG=false") {
		t.Fatalf("Phase 1 GRUB parameters do not match:\n%s", p1)
	}

	// Also verify that a host with explicit selinux=0 in /etc/default/grub has selinux=0 stripped when injecting enforcing=0
	explicitDis := updateGrubCmdlineTokens(`GRUB_CMDLINE_LINUX="rhgb quiet selinux=0"`, "GRUB_CMDLINE_LINUX", []string{"enforcing=0"}, []string{"selinux=0"})
	if explicitDis != `GRUB_CMDLINE_LINUX="enforcing=0 rhgb quiet"` {
		t.Fatalf("unexpected updateGrubCmdlineTokens: %s", explicitDis)
	}

	// Phase 2: Kamikaze script + systemd service generation
	if err := installKamikazeSELinuxService(prof, origTimeout, io.Discard); err != nil {
		t.Fatalf("installKamikazeSELinuxService: %v", err)
	}

	scriptBytes, err := os.ReadFile(filepath.Join(root, kamikazeScriptRel))
	if err != nil {
		t.Fatalf("Kamikaze script missing: %v", err)
	}
	if !strings.Contains(string(scriptBytes), `EFI_ID="fedora"`) || !strings.Contains(string(scriptBytes), "GRUB_TIMEOUT=7") {
		t.Fatalf("Kamikaze script missing EFI_ID or original timeout:\n%s", string(scriptBytes))
	}

	unitBytes, err := os.ReadFile(filepath.Join(root, kamikazeServiceRel))
	if err != nil {
		t.Fatalf("Kamikaze unit missing: %v", err)
	}
	if !strings.Contains(string(unitBytes), "ConditionPathExists=!/.autorelabel") {
		t.Fatalf("Kamikaze unit missing ConditionPathExists=!/.autorelabel:\n%s", string(unitBytes))
	}
	if strings.Contains(string(unitBytes), "After=local-fs.target multi-user.target") {
		t.Fatalf("Kamikaze unit must not create systemd ordering cycle with After=... multi-user.target:\n%s", string(unitBytes))
	}
	if linkDest, err := os.Readlink(filepath.Join(root, kamikazeWantRel)); err != nil || linkDest != "/"+kamikazeServiceRel {
		t.Fatalf("invalid multi-user.target.wants symlink: dest=%q err=%v", linkDest, err)
	}

	// Execute the generated script with mocked binaries in a local sandbox to verify sed and GRUB regeneration
	mockBin := filepath.Join(root, "mockbin")
	for _, dir := range []string{mockBin, filepath.Join(root, "boot/grub2"), filepath.Join(root, "boot/efi/EFI/fedora"), filepath.Join(root, "var/log")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	mkconfigLog := filepath.Join(root, "mkconfig.calls")
	_ = os.WriteFile(filepath.Join(mockBin, "grub2-mkconfig"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> '"+mkconfigLog+"'\n"), 0755)
	_ = os.WriteFile(filepath.Join(mockBin, "systemctl"), []byte("#!/bin/sh\nexit 0\n"), 0755)
	_ = os.WriteFile(filepath.Join(mockBin, "wall"), []byte("#!/bin/sh\nexit 0\n"), 0755)
	_ = os.WriteFile(filepath.Join(mockBin, "sleep"), []byte("#!/bin/sh\nexit 0\n"), 0755)

	sandboxedScript := strings.NewReplacer(
		"export PATH=", "export PATH="+mockBin+":",
		"/var/log/krill-selinux-cleanup.log", filepath.Join(root, "var/log/krill-selinux-cleanup.log"),
		"/etc/default/grub", grubPath,
		"/boot/grub2", filepath.Join(root, "boot/grub2"),
		"/boot/efi", filepath.Join(root, "boot/efi"),
		"/etc/systemd/system", filepath.Join(root, "etc/systemd/system"),
	).Replace(string(scriptBytes))
	runnerPath := filepath.Join(root, "run-kamikaze.sh")
	if err := os.WriteFile(runnerPath, []byte(sandboxedScript), 0755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/bin/sh", runnerPath).CombinedOutput(); err != nil {
		t.Fatalf("Kamikaze script execution failed: %v (%s)", err, string(out))
	}

	grubPhase2, err := os.ReadFile(grubPath)
	if err != nil {
		t.Fatal(err)
	}
	p2 := string(grubPhase2)
	if strings.Contains(p2, "enforcing=0") || !strings.Contains(p2, `GRUB_CMDLINE_LINUX="rhgb quiet"`) || !strings.Contains(p2, "GRUB_TIMEOUT=7") {
		t.Fatalf("GRUB not properly restored after Phase 2:\n%s", p2)
	}
	callsRaw, _ := os.ReadFile(mkconfigLog)
	if !strings.Contains(string(callsRaw), "boot/grub2/grub.cfg") {
		t.Fatalf("grub2-mkconfig was not invoked on /boot/grub2/grub.cfg:\n%s", string(callsRaw))
	}
	if strings.Contains(string(callsRaw), "boot/efi/EFI/fedora/grub.cfg") {
		t.Fatalf("Fedora (dnf) Phase 2 must NOT overwrite ESP forwarding stub /boot/efi/EFI/fedora/grub.cfg:\n%s", string(callsRaw))
	}
	if _, err := os.Lstat(filepath.Join(root, kamikazeWantRel)); !os.IsNotExist(err) {
		t.Fatalf("multi-user.target.wants symlink was not removed after Phase 2")
	}

	// 2. Safe fallback on a target with active SELinux but missing selinux-autorelabel.service
	noRelabelRoot := t.TempDir()
	for _, dir := range []string{"usr/etc/selinux", "etc/default", "usr/bin"} {
		if err := os.MkdirAll(filepath.Join(noRelabelRoot, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(noRelabelRoot, "etc/os-release"), []byte("ID=opensuse-slowroll\n"), 0644)
	_ = os.WriteFile(filepath.Join(noRelabelRoot, "usr/bin/zypper"), []byte(""), 0755)
	_ = os.WriteFile(filepath.Join(noRelabelRoot, "usr/bin/rpm"), []byte(""), 0755)
	_ = os.WriteFile(filepath.Join(noRelabelRoot, "usr/bin/dracut"), []byte(""), 0755)
	_ = os.WriteFile(filepath.Join(noRelabelRoot, "usr/etc/selinux/config"), []byte("SELINUX=enforcing\nSELINUXTYPE=targeted\n"), 0644)
	_ = os.WriteFile(filepath.Join(noRelabelRoot, "etc/default/grub"), []byte("GRUB_CMDLINE_LINUX_DEFAULT=\"splash=silent quiet security=selinux selinux=1\"\n"), 0644)

	profFallback, err := DetectInstalledTarget(noRelabelRoot, "/dev/vda2", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget(fallback): %v", err)
	}
	if !profFallback.SELinux.NeedsTargetRelabel() || profFallback.SELinux.HasAutorelabel || canArmSELinuxKamikaze(profFallback) {
		t.Fatalf("expected fallback without autorelabel, got: %+v", profFallback.SELinux)
	}

	disableTargetSELinuxFallback(noRelabelRoot)
	cfgAfter, err := os.ReadFile(filepath.Join(noRelabelRoot, "etc/selinux/config"))
	if err != nil || !strings.Contains(string(cfgAfter), "SELINUX=disabled") {
		t.Fatalf("fallback /etc/selinux/config not written properly: %q (%v)", string(cfgAfter), err)
	}
	grubAfter, _ := os.ReadFile(filepath.Join(noRelabelRoot, "etc/default/grub"))
	if !strings.Contains(string(grubAfter), "selinux=0") || strings.Contains(string(grubAfter), "selinux=1") || strings.Contains(string(grubAfter), "security=selinux") {
		t.Fatalf("fallback /etc/default/grub not sanitized: %q", string(grubAfter))
	}
}

func TestGarudaDracutInCalamaresAndKrillFinalizer(t *testing.T) {
	// Simulate a Garuda system (pacman + dracut) where mkinitcpio and archiso hooks are also present
	// (real-world scenario with garuda-tools/archiso), two real kernels (linux-zen + linux-lts), an orphan
	// DKMS directory with no kernel, a stale host LUKS drop-in, and stale UUIDs in /etc/default/grub.
	target := t.TempDir()
	files := map[string]string{
		"etc/os-release":                 "ID=garuda\nID_LIKE=arch\nPRETTY_NAME=\"Garuda Linux\"\n",
		"usr/bin/pacman":                 "#!/bin/sh\n",
		"usr/bin/dracut":                 "#!/bin/sh\n",
		"usr/bin/dracut-rebuild":         "#!/bin/sh\n",
		"usr/bin/btrfs":                  "#!/bin/sh\n",
		"usr/bin/mkinitcpio":             "#!/bin/sh\n",
		"usr/lib/initcpio/hooks/archiso": "# archiso\n",
		"usr/share/libalpm/hooks/90-dracut-install.hook":   "[Trigger]\n",
		"usr/lib/dracut/modules.d/90btrfs/module-setup.sh": "#!/bin/sh\n",
		"usr/lib/dracut/modules.d/90crypt/module-setup.sh": "#!/bin/sh\n",
		// Orphan DKMS directory (no vmlinuz/pkgbase/modules.dep) -> must be ignored
		"usr/lib/modules/6.10.1-zen1-1-zen/updates/dkms/dummy.ko": "dkms",
		// Kernel 1: linux-lts
		"usr/lib/modules/6.6.65-1-lts/pkgbase": "linux-lts\n",
		"usr/lib/modules/6.6.65-1-lts/vmlinuz": "VMLINUZ-LTS",
		// Kernel 2: linux-zen (Garuda default)
		"usr/lib/modules/6.12.7-zen1-1-zen/pkgbase": "linux-zen\n",
		"usr/lib/modules/6.12.7-zen1-1-zen/vmlinuz": "VMLINUZ-ZEN",
		// Stale source-host initramfs images to be removed before regeneration
		"boot/initramfs-oldhost.img":            "STALE",
		"boot/initramfs-linux-zen-fallback.img": "STALE-FALLBACK",
		// Live SquashFS mounted by dracut dmsquash-live
		"run/initramfs/live/LiveOS/squashfs.img": "FAKE-SQUASHFS",
		// Original host Calamares LUKS drop-in (missing /crypto_keyfile.bin on the new target)
		"etc/dracut.conf.d/calamares-luks.conf": "install_items+=\" /crypto_keyfile.bin \"\n",
		// New target Btrfs /etc/fstab (no swap) and /etc/default/grub with stale host UUIDs
		"etc/fstab":        "UUID=9999-8888 / btrfs subvol=/@,defaults 0 1\n",
		"etc/default/grub": "GRUB_TIMEOUT=5\nGRUB_CMDLINE_LINUX_DEFAULT=\"quiet splash resume=UUID=old-swap-1234 rd.luks.uuid=old-luks-5678 loglevel=3\"\n",
	}
	for rel, content := range files {
		full := filepath.Join(target, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0755); err != nil {
			t.Fatal(err)
		}
	}

	if err := WriteLiveMetadata(target, LiveMetadata{
		Mode:            sys.ModeStandard,
		LiveUser:        "live",
		InitramfsDriver: "dracut",
	}); err != nil {
		t.Fatalf("WriteLiveMetadata: %v", err)
	}

	// 1. Verify Calamares configuration generated on Garuda:
	//    - shellprocess_eggs-finalizer.conf must pass `--initramfs dracut`
	//    - fstab.conf must not use `keyscript=/bin/cat` (specific to Debian initramfs-tools)
	calCfgDir := filepath.Join(t.TempDir(), "calamares-garuda.d")
	if err := SetupCalamaresConfig(CalamaresOptions{
		ConfigDir:  calCfgDir,
		EggsBinary: "/usr/bin/eggs",
		AppVersion: "test-garuda",
		RootDir:    target,
	}); err != nil {
		t.Fatalf("SetupCalamaresConfig(garuda): %v", err)
	}

	calFinalizer, err := os.ReadFile(filepath.Join(calCfgDir, "modules/shellprocess_eggs-finalizer.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calFinalizer), "/usr/bin/eggs sysinstall --finalize --initramfs dracut --target-root @@ROOT@@") {
		t.Fatalf("Calamares on Garuda must invoke finalizer with --initramfs dracut:\n%s", string(calFinalizer))
	}

	calFstab, err := os.ReadFile(filepath.Join(calCfgDir, "modules/fstab.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(calFstab), "keyscript=") || !strings.Contains(string(calFstab), "crypttabOptions: luks") {
		t.Fatalf("fstab.conf on dracut must not contain keyscript=/bin/cat:\n%s", string(calFstab))
	}

	// 2. Verify target detection and stale drop-in cleanup in Krill / Finalizer
	prof, err := DetectInstalledTarget(target, "/dev/nvme0n1p2", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget(garuda): %v", err)
	}
	if prof.PkgManagerName != "pacman" || prof.InitramfsDriverName != "dracut" {
		t.Fatalf("DetectInstalledTarget on Garuda with mkinitcpio/archiso must detect pacman+dracut, got %s+%s",
			prof.PkgManagerName, prof.InitramfsDriverName)
	}

	if err := CleanLiveArtifacts(target, io.Discard); err != nil {
		t.Fatalf("CleanLiveArtifacts: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "etc/dracut.conf.d/calamares-luks.conf")); !os.IsNotExist(err) {
		t.Fatal("stale calamares-luks.conf should have been removed by CleanLiveArtifacts")
	}

	// Even after CleanLiveArtifacts (which removed live.conf), DetectInstalledTarget must continue detecting dracut
	profAfterClean, err := DetectInstalledTarget(target, "/dev/nvme0n1p2", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget post-clean: %v", err)
	}
	if profAfterClean.InitramfsDriverName != "dracut" {
		t.Fatalf("expected post-clean InitramfsDriverName dracut, got %q", profAfterClean.InitramfsDriverName)
	}

	// 3. Verify regenerateTargetInitramfs execution: it must ALWAYS invoke dracut (never mkinitcpio)
	//    for both real kernels (linux-lts and linux-zen), ignoring the orphan DKMS directory.
	origChrootExec := chrootExec
	defer func() { chrootExec = origChrootExec }()

	var calls []string
	chrootExec = func(tRoot string, _ io.Writer, name string, args ...string) error {
		if name == "mkinitcpio" {
			t.Fatalf("ERROR: mkinitcpio invoked on Garuda instead of dracut (%v)", args)
		}
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name == "dracut" && len(args) > 0 {
			outImg := args[len(args)-1]
			fullImg := filepath.Join(tRoot, strings.TrimPrefix(outImg, "/"))
			return os.WriteFile(fullImg, []byte("DRACUT-IMG"), 0644)
		}
		return nil
	}

	if err := regenerateTargetInitramfs(profAfterClean, io.Discard); err != nil {
		t.Fatalf("regenerateTargetInitramfs(garuda): %v", err)
	}

	if len(calls) != 2 {
		t.Fatalf("expected 2 dracut invocations (linux-lts + linux-zen), got %d: %v", len(calls), calls)
	}
	wantZen := "dracut -N --no-hostonly-cmdline -f --omit dmsquash-live --add btrfs --kver 6.12.7-zen1-1-zen /boot/initramfs-linux-zen.img"
	wantLts := "dracut -N --no-hostonly-cmdline -f --omit dmsquash-live --add btrfs --kver 6.6.65-1-lts /boot/initramfs-linux-lts.img"
	if calls[0] != wantZen || calls[1] != wantLts {
		t.Fatalf("unexpected dracut invocations:\ngot[0]:  %s\nwant[0]: %s\ngot[1]:  %s\nwant[1]: %s",
			calls[0], wantZen, calls[1], wantLts)
	}

	// Verify vmlinuz-<pkgbase> copy and stale initramfs removal
	for _, mustExist := range []string{
		"boot/vmlinuz-linux-lts",
		"boot/vmlinuz-linux-zen",
		"boot/initramfs-linux-lts.img",
		"boot/initramfs-linux-zen.img",
	} {
		if !pathExists(filepath.Join(target, mustExist)) {
			t.Errorf("expected file missing in /boot: %s", mustExist)
		}
	}
	for _, mustGone := range []string{
		"boot/initramfs-oldhost.img",
		"boot/initramfs-linux-zen-fallback.img",
	} {
		if pathExists(filepath.Join(target, mustGone)) {
			t.Errorf("stale initramfs was not removed: %s", mustGone)
		}
	}

	// 4. Verify stale UUID cleanup (resume= and rd.luks.uuid=) from /etc/default/grub
	grubPath := filepath.Join(target, "etc/default/grub")
	sanitizeTargetGrubCmdline(grubPath, "", false)
	cleanedGrub, _ := os.ReadFile(grubPath)
	if strings.Contains(string(cleanedGrub), "old-swap-1234") || strings.Contains(string(cleanedGrub), "old-luks-5678") {
		t.Fatalf("stale host UUIDs were not removed from /etc/default/grub:\n%s", string(cleanedGrub))
	}
	if !strings.Contains(string(cleanedGrub), `GRUB_CMDLINE_LINUX_DEFAULT="quiet splash loglevel=3"`) {
		t.Fatalf("valid GRUB parameters were altered:\n%s", string(cleanedGrub))
	}
}

func TestKrillBubbleTeaModelScreensAndInstallFlow(t *testing.T) {
	squash := filepath.Join(t.TempDir(), "filesystem.squashfs")
	if err := os.WriteFile(squash, []byte("fake-squashfs"), 0644); err != nil {
		t.Fatal(err)
	}

	m, err := newKrillModel(KrillOptions{
		SquashPath: squash,
		AppVersion: "26.12.10",
		Hostname:   "garuda-test",
	})
	if err != nil {
		// Skip the TUI test on containerized CI runners with no installable block devices
		if strings.Contains(err.Error(), "no disk") {
			t.Skipf("no disk detected in test environment: %v", err)
		}
		t.Fatalf("newKrillModel: %v", err)
	}

	// Verify rendering of all Lipgloss screens
	archLbl := m.archLabel()
	for _, st := range []krillPage{
		stateWelcome, stateLocation, stateKeyboard, stateNetwork,
		stateDisk, stateUsers, stateSummary, stateInstall,
	} {
		m.state = st
		out := m.View()
		if !strings.Contains(out, "KRILL TUI SYSTEM INSTALLER") {
			t.Fatalf("title missing in state %d:\n%s", st, out)
		}
		if !strings.Contains(out, archLbl) {
			t.Fatalf("architecture %q missing in state %d:\n%s", archLbl, st, out)
		}
	}

	// Verify progress bar update and completion on the Install step
	m.state = stateInstall
	updated, _ := m.Update(krillInstallProgressMsg{Step: 3, Total: 6, Message: "Extracting SquashFS..."})
	m = updated.(krillModel)
	installOut := m.View()
	if m.percent != 0.5 || !strings.Contains(installOut, "Extracting SquashFS...") || !strings.Contains(installOut, "Architecture:") {
		t.Fatalf("TUI progress update mismatch: percent=%v\n%s", m.percent, installOut)
	}

	updated, _ = m.Update(krillInstallDoneMsg{err: nil})
	m = updated.(krillModel)
	if !m.installDone || m.percent != 1.0 || !strings.Contains(m.View(), "Restart system now") {
		t.Fatalf("unexpected final Install screen:\n%s", m.View())
	}
}

func TestRuntimeLiveMediumDetectionInKrillAndCalamares(t *testing.T) {
	// Non-live system with empty directories (/mnt, /cdrom, /run/live/medium) -> IsLiveAt == false
	nonLive := t.TempDir()
	for _, d := range []string{"mnt", "cdrom", "run/live/medium"} {
		if err := os.MkdirAll(filepath.Join(nonLive, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if IsLiveAt(nonLive) {
		t.Fatal("IsLiveAt must be false when mountpoints contain neither /.disk/info nor a SquashFS")
	}

	// Verify medium and SquashFS detection for dracut (/run/initramfs/live/live/filesystem.squashfs) and archiso (/run/archiso/bootmnt/live/x86_64/airootfs.sfs)
	dracutRoot := t.TempDir()
	dracutSq := filepath.Join(dracutRoot, "run/initramfs/live/live/filesystem.squashfs")
	if err := os.MkdirAll(filepath.Dir(dracutSq), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dracutRoot, "run/initramfs/live/.disk"), 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dracutRoot, "run/initramfs/live/.disk/info"), []byte("Fedora (penguins-eggs live)\n"), 0644)
	_ = os.WriteFile(dracutSq, []byte("FAKE-SQUASHFS"), 0644)

	if !IsLiveAt(dracutRoot) {
		t.Fatal("expected IsLiveAt(dracutRoot) to be true")
	}
	gotSq, err := FindSquashfsPathAt(dracutRoot)
	if err != nil || gotSq != dracutSq {
		t.Fatalf("FindSquashfsPathAt(dracutRoot) = (%q, %v), expected %q", gotSq, err, dracutSq)
	}

	archRoot := t.TempDir()
	archSq := filepath.Join(archRoot, "run/archiso/bootmnt/live/x86_64/airootfs.sfs")
	if err := os.MkdirAll(filepath.Dir(archSq), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(archRoot, "run/archiso/bootmnt/.disk"), 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(archRoot, "run/archiso/bootmnt/.disk/info"), []byte("Arch Linux (penguins-eggs live)\n"), 0644)
	_ = os.WriteFile(archSq, []byte("FAKE-ARCHISO-SFS"), 0644)

	if !IsLiveAt(archRoot) {
		t.Fatal("expected IsLiveAt(archRoot) to be true")
	}
	gotArchSq, err := FindSquashfsPathAt(archRoot)
	if err != nil || gotArchSq != archSq {
		t.Fatalf("FindSquashfsPathAt(archRoot) = (%q, %v), expected %q", gotArchSq, err, archSq)
	}
}

func TestUbuntuDebianHybridPrefersUpdateInitramfsInFinalizerAndCalamares(t *testing.T) {
	writeTree := func(t *testing.T, root string, files map[string]string) {
		t.Helper()
		for rel, body := range files {
			full := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0755); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Simulate Ubuntu 26.x with both update-initramfs (initramfs-tools) and dracut installed,
	// even if the live session recorded initramfs=dracut or /run/initramfs/live.
	target := t.TempDir()
	kver := "6.14.0-15-generic"
	writeTree(t, target, map[string]string{
		"etc/os-release":                              "ID=ubuntu\nID_LIKE=debian\nPRETTY_NAME=\"Ubuntu 26.04\"\n",
		"usr/bin/apt-get":                             "#!/bin/sh\n",
		"usr/bin/dpkg":                                "#!/bin/sh\n",
		"usr/sbin/update-initramfs":                   "#!/bin/sh\n",
		"usr/sbin/mkinitramfs":                        "#!/bin/sh\n",
		"usr/bin/dracut":                              "#!/bin/sh\n",
		"usr/sbin/depmod":                             "#!/bin/sh\n",
		"lib/modules/" + kver + "/modules.order":      "kernel/fs/ext4/ext4.ko\n",
		"boot/vmlinuz-" + kver:                        "VMLINUZ",
		"boot/initrd.img-" + kver:                     "OLD-INITRD",
		"run/initramfs/live/live/filesystem.squashfs": "FAKE-SQUASHFS",
		"run/initramfs/live/.disk/info":               "Ubuntu 26.04 live\n",
		"etc/fstab":                                   "UUID=1111-2222 / ext4 defaults 0 1\n",
	})
	if err := WriteLiveMetadata(target, LiveMetadata{
		Mode:            sys.ModeStandard,
		LiveUser:        "live",
		InitramfsDriver: "dracut",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Calamares must not force --initramfs dracut when update-initramfs is present on Ubuntu/Debian
	calCfg := filepath.Join(t.TempDir(), "calamares-ubuntu.d")
	if err := SetupCalamaresConfig(CalamaresOptions{
		ConfigDir:  calCfg,
		EggsBinary: "/usr/bin/eggs",
		AppVersion: "test-ubuntu",
		RootDir:    target,
	}); err != nil {
		t.Fatalf("SetupCalamaresConfig(ubuntu hybrid): %v", err)
	}
	calFinRaw, err := os.ReadFile(filepath.Join(calCfg, "modules/shellprocess_eggs-finalizer.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(calFinRaw), "--initramfs dracut") {
		t.Fatalf("Calamares on Ubuntu with update-initramfs must not force --initramfs dracut:\n%s", string(calFinRaw))
	}
	calFstabRaw, err := os.ReadFile(filepath.Join(calCfg, "modules/fstab.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calFstabRaw), "keyscript=/bin/cat") {
		t.Fatalf("fstab.conf on Ubuntu with initramfs-tools must keep keyscript=/bin/cat:\n%s", string(calFstabRaw))
	}

	// 2. DetectInstalledTarget (even with explicitInitramfs="dracut") must prefer initramfs-tools over dracut
	prof, err := detectInstalledTarget(target, "/dev/vda2", "", "dracut")
	if err != nil {
		t.Fatalf("detectInstalledTarget(ubuntu hybrid): %v", err)
	}
	if prof.InitramfsDriverName == "dracut" {
		t.Fatalf("detectInstalledTarget on Ubuntu with update-initramfs must not pick dracut, got %q", prof.InitramfsDriverName)
	}

	// 3. regenerateTargetInitramfs must run depmod -a <kver> and then update-initramfs (never dracut)
	origChrootExec := chrootExec
	defer func() { chrootExec = origChrootExec }()

	var calls []string
	chrootExec = func(_ string, _ io.Writer, name string, args ...string) error {
		if name == "dracut" {
			t.Fatalf("ERROR: dracut invoked on Ubuntu equipped with update-initramfs (%v)", args)
		}
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	}

	if err := regenerateTargetInitramfs(prof, io.Discard); err != nil {
		t.Fatalf("regenerateTargetInitramfs(ubuntu hybrid): %v", err)
	}
	wantCalls := []string{
		"depmod -a " + kver,
		"update-initramfs -u -k all",
	}
	if strings.Join(calls, "\n") != strings.Join(wantCalls, "\n") {
		t.Fatalf("unexpected chroot calls:\ngot:  %v\nwant: %v", calls, wantCalls)
	}

	// If /boot/initrd.img-<kver> does not exist yet in the target, it must invoke update-initramfs -c -k <kver>
	_ = os.Remove(filepath.Join(target, "boot/initrd.img-"+kver))
	calls = nil
	if err := regenerateTargetInitramfs(prof, io.Discard); err != nil {
		t.Fatalf("regenerateTargetInitramfs(ubuntu hybrid create): %v", err)
	}
	wantCreateCalls := []string{
		"depmod -a " + kver,
		"update-initramfs -c -k " + kver,
	}
	if strings.Join(calls, "\n") != strings.Join(wantCreateCalls, "\n") {
		t.Fatalf("unexpected chroot calls (create):\ngot:  %v\nwant: %v", calls, wantCreateCalls)
	}
}

func TestDracutSafeOutputPathsForGrubAndBLS(t *testing.T) {
	writeTree := func(t *testing.T, root string, files map[string]string) {
		t.Helper()
		for rel, body := range files {
			full := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0755); err != nil {
				t.Fatal(err)
			}
		}
	}

	origChrootExec := chrootExec
	defer func() { chrootExec = origChrootExec }()

	// 1. Ubuntu/Debian without initramfs-tools (dracut only), GRUB boot, and mounted /boot/efi (no BLS):
	//    must run depmod -a <kver> and dracut -f --no-uefi --omit dmsquash-live /boot/initrd.img-<kver> <kver>.
	ubuntuDracut := t.TempDir()
	uKver := "6.14.0-15-generic"
	writeTree(t, ubuntuDracut, map[string]string{
		"etc/os-release":                        "ID=ubuntu\nID_LIKE=debian\n",
		"etc/machine-id":                        "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n",
		"usr/bin/apt-get":                       "#!/bin/sh\n",
		"usr/bin/dracut":                        "#!/bin/sh\n",
		"usr/sbin/depmod":                       "#!/bin/sh\n",
		"lib/modules/" + uKver + "/modules.dep": "",
		"boot/vmlinuz-" + uKver:                 "VMLINUZ",
		"boot/efi/EFI/ubuntu/grub.cfg":          "search.fs_uuid 1111 root\n",
	})
	profUbuntuDracut, err := DetectInstalledTarget(ubuntuDracut, "/dev/vda2", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget(ubuntuDracut): %v", err)
	}
	if profUbuntuDracut.InitramfsDriverName != "dracut" {
		t.Fatalf("Ubuntu without initramfs-tools must use dracut, got %q", profUbuntuDracut.InitramfsDriverName)
	}

	var calls []string
	chrootExec = func(_ string, _ io.Writer, name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	}
	if err := regenerateTargetInitramfs(profUbuntuDracut, io.Discard); err != nil {
		t.Fatalf("regenerateTargetInitramfs(ubuntuDracut): %v", err)
	}
	wantUbuntuCalls := []string{
		"depmod -a " + uKver,
		"dracut -f --no-uefi --omit dmsquash-live /boot/initrd.img-" + uKver + " " + uKver,
	}
	if strings.Join(calls, "\n") != strings.Join(wantUbuntuCalls, "\n") {
		t.Fatalf("unexpected Ubuntu GRUB dracut calls:\ngot:  %v\nwant: %v", calls, wantUbuntuCalls)
	}

	// 2. Fedora (dnf + dracut + GRUB, even with /boot/loader/entries but WITHOUT /boot/efi/loader/entries):
	//    must generate /boot/initramfs-<kver>.img with --no-uefi, without probing /boot/efi/<machine-id>/<kver>.
	fedoraRoot := t.TempDir()
	fKver := "6.12.5-200.fc41.x86_64"
	writeTree(t, fedoraRoot, map[string]string{
		"etc/os-release":  "ID=fedora\n",
		"etc/machine-id":  "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb\n",
		"usr/bin/dnf":     "#!/bin/sh\n",
		"usr/bin/rpm":     "#!/bin/sh\n",
		"usr/bin/dracut":  "#!/bin/sh\n",
		"usr/sbin/depmod": "#!/bin/sh\n",
		"usr/lib/modules/" + fKver + "/modules.order": "",
		"boot/vmlinuz-" + fKver:                       "VMLINUZ",
		"boot/loader/entries/old-host.conf":           "title Fedora\n",
	})
	profFedora, err := DetectInstalledTarget(fedoraRoot, "/dev/vda2", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget(fedoraRoot): %v", err)
	}
	calls = nil
	if err := regenerateTargetInitramfs(profFedora, io.Discard); err != nil {
		t.Fatalf("regenerateTargetInitramfs(fedoraRoot): %v", err)
	}
	wantFedoraCalls := []string{
		"depmod -a " + fKver,
		"dracut -f --no-uefi --omit dmsquash-live /boot/initramfs-" + fKver + ".img " + fKver,
	}
	if strings.Join(calls, "\n") != strings.Join(wantFedoraCalls, "\n") {
		t.Fatalf("unexpected Fedora GRUB dracut calls:\ngot:  %v\nwant: %v", calls, wantFedoraCalls)
	}

	// 3. openSUSE with pre-existing /boot/initrd-<kver> naming in /boot -> must preserve /boot naming
	suseRoot := t.TempDir()
	sKver := "6.12.0-1-default"
	writeTree(t, suseRoot, map[string]string{
		"etc/os-release":  "ID=opensuse-tumbleweed\n",
		"etc/machine-id":  "cccccccccccccccccccccccccccccccc\n",
		"usr/bin/zypper":  "#!/bin/sh\n",
		"usr/bin/rpm":     "#!/bin/sh\n",
		"usr/bin/dracut":  "#!/bin/sh\n",
		"usr/sbin/depmod": "#!/bin/sh\n",
		"usr/lib/modules/" + sKver + "/modules.order": "",
		"boot/vmlinuz-" + sKver:                       "VMLINUZ",
		"boot/initrd-" + sKver:                        "OLD-SUSE-INITRD",
	})
	profSuse, err := DetectInstalledTarget(suseRoot, "/dev/vda2", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget(suseRoot): %v", err)
	}
	calls = nil
	if err := regenerateTargetInitramfs(profSuse, io.Discard); err != nil {
		t.Fatalf("regenerateTargetInitramfs(suseRoot): %v", err)
	}
	wantSuseCalls := []string{
		"depmod -a " + sKver,
		"dracut -f --no-uefi --omit dmsquash-live /boot/initrd-" + sKver + " " + sKver,
	}
	if strings.Join(calls, "\n") != strings.Join(wantSuseCalls, "\n") {
		t.Fatalf("unexpected openSUSE dracut calls:\ngot:  %v\nwant: %v", calls, wantSuseCalls)
	}

	// 4. Dracut system with ESP BLS layout (/boot/efi/loader/entries):
	//    must pre-create /boot/efi/<machine-id>/<kver> before invoking dracut.
	blsRoot := t.TempDir()
	blsKver := "6.14.0-1-bls"
	blsMid := "0123456789abcdef0123456789abcdef"
	writeTree(t, blsRoot, map[string]string{
		"etc/os-release":  "ID=fedora\n",
		"etc/machine-id":  blsMid + "\n",
		"usr/bin/dnf":     "#!/bin/sh\n",
		"usr/bin/rpm":     "#!/bin/sh\n",
		"usr/bin/dracut":  "#!/bin/sh\n",
		"usr/sbin/depmod": "#!/bin/sh\n",
		"usr/lib/modules/" + blsKver + "/modules.order": "",
		"boot/efi/loader/loader.conf":                   "timeout 5\n",
	})
	if err := os.MkdirAll(filepath.Join(blsRoot, "boot/efi/loader/entries"), 0755); err != nil {
		t.Fatal(err)
	}
	profBLS, err := DetectInstalledTarget(blsRoot, "/dev/vda2", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget(blsRoot): %v", err)
	}

	expectedBLSDir := filepath.Join(blsRoot, "boot/efi", blsMid, blsKver)
	calls = nil
	chrootExec = func(_ string, _ io.Writer, name string, args ...string) error {
		if name == "dracut" {
			if st, statErr := os.Stat(expectedBLSDir); statErr != nil || !st.IsDir() {
				t.Fatalf("BLS directory %s had to exist BEFORE dracut invocation: %v", expectedBLSDir, statErr)
			}
		}
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	}
	if err := regenerateTargetInitramfs(profBLS, io.Discard); err != nil {
		t.Fatalf("regenerateTargetInitramfs(blsRoot): %v", err)
	}
	wantBLSCalls := []string{
		"depmod -a " + blsKver,
		"dracut -f --omit dmsquash-live --kver " + blsKver,
	}
	if strings.Join(calls, "\n") != strings.Join(wantBLSCalls, "\n") {
		t.Fatalf("unexpected BLS dracut calls:\ngot:  %v\nwant: %v", calls, wantBLSCalls)
	}
}

func TestKrillFastEnterAndFullFieldEditing(t *testing.T) {
	squash := filepath.Join(t.TempDir(), "filesystem.squashfs")
	if err := os.WriteFile(squash, []byte("fake-squashfs"), 0644); err != nil {
		t.Fatal(err)
	}

	m, err := newKrillModel(KrillOptions{
		SquashPath: squash,
		AppVersion: "26.12.12",
		Hostname:   "colibri",
		Autologin:  false,
	})
	if err != nil {
		if strings.Contains(err.Error(), "no disk") {
			t.Skipf("no disk detected in test environment: %v", err)
		}
		t.Fatalf("newKrillModel: %v", err)
	}

	if m.autologin {
		t.Fatal("newKrillModel must respect opts.Autologin=false")
	}

	sendKey := func(k tea.KeyMsg) {
		updated, _ := m.Update(k)
		m = updated.(krillModel)
	}
	sendType := func(tType tea.KeyType) {
		sendKey(tea.KeyMsg{Type: tType})
	}
	sendRunes := func(s string) {
		for _, r := range s {
			sendKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
	}

	// 1. Fast "press ENTER through the end" flow: 6 ENTERs advance straight from Welcome to Summary
	expectedPages := []krillPage{
		stateLocation,
		stateKeyboard,
		stateNetwork,
		stateDisk,
		stateUsers,
		stateSummary,
	}
	for i, wantState := range expectedPages {
		sendType(tea.KeyEnter)
		if m.state != wantState {
			t.Fatalf("after ENTER #%d state = %d, expected %d (errMsg=%q)", i+1, m.state, wantState, m.errMsg)
		}
	}

	// From Summary, ENTER on "No" returns to Welcome while preserving fields for review
	sendType(tea.KeyEnter)
	if m.state != stateWelcome {
		t.Fatalf("ENTER on No in Summary should return to Welcome, got %d", m.state)
	}

	// 2. Full field editing: Keyboard (Model + Layout + Variant), static Network, Users
	m.state = stateKeyboard
	m.kbdFocus = 0 // Model -> switch to pc104
	m.kbdModelIdx = 0
	sendType(tea.KeyRight)
	if m.kbdModelList[m.kbdModelIdx] == "pc105" && len(m.kbdModelList) > 1 {
		t.Fatal("keyboard Model did not change with right arrow")
	}
	sendType(tea.KeyDown) // Layout
	if m.kbdFocus != 1 {
		t.Fatalf("expected kbdFocus 1 (Layout), got %d", m.kbdFocus)
	}
	sendType(tea.KeyDown) // Variant
	if m.kbdFocus != 2 {
		t.Fatalf("expected kbdFocus 2 (Variant), got %d", m.kbdFocus)
	}
	m.kbdVariantIdx = indexOfStr(m.kbdVariantList, "default")
	sendType(tea.KeyRight) // nodeadkeys
	if m.kbdVariantList[m.kbdVariantIdx] != "nodeadkeys" {
		t.Fatalf("expected Variant nodeadkeys, got %q", m.kbdVariantList[m.kbdVariantIdx])
	}
	sendType(tea.KeyEnter) // -> Network

	// Network: switch to static with empty IP -> ENTER must block with error and focus IP address
	if m.state != stateNetwork {
		t.Fatalf("expected stateNetwork, got %d", m.state)
	}
	m.ifaceList = []string{"eth0", "enp0s8"}
	m.ifaceIdx = 0
	sendType(tea.KeyRight) // dhcp -> static
	if !m.netStatic {
		t.Fatal("netStatic should have become true")
	}
	sendType(tea.KeyDown) // Interface
	sendType(tea.KeyRight)
	if m.ifaceList[m.ifaceIdx] != "enp0s8" {
		t.Fatalf("expected interface enp0s8, got %q", m.ifaceList[m.ifaceIdx])
	}

	m.netInputs[0].SetValue("")
	sendType(tea.KeyEnter)
	if m.state != stateNetwork || m.errMsg == "" || m.netFocus != 2 {
		t.Fatalf("static network without IP should stay on stateNetwork with focus=2 and error, got state=%d focus=%d err=%q",
			m.state, m.netFocus, m.errMsg)
	}

	// Fill valid IP and CIDR netmask (/24), then ENTER advances immediately to Disk
	sendRunes("192.168.50.10")
	sendType(tea.KeyTab) // Netmask
	m.netInputs[1].SetValue("/24")
	m.netInputs[2].SetValue("192.168.50.1")
	m.netInputs[3].SetValue("1.1.1.1")
	sendType(tea.KeyEnter)
	if m.state != stateDisk {
		t.Fatalf("valid static network should advance to stateDisk in 1 ENTER, got state=%d err=%q", m.state, m.errMsg)
	}

	// Disk -> Users: verify "[ " / " ]" visual frame, edit username, and toggle autologin
	sendType(tea.KeyEnter)
	if m.state != stateUsers {
		t.Fatalf("expected stateUsers, got %d", m.state)
	}
	usersView := m.View()
	if !strings.Contains(usersView, "[ ") || !strings.Contains(usersView, " ]") {
		t.Fatalf("text fields in Users must clearly display [ ... ] delimiters:\n%s", usersView)
	}

	sendType(tea.KeyTab) // Login
	m.userInputs[userFieldLogin].SetValue("")
	sendRunes("piero")
	m.userFocus = userFieldAutologin
	sendKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}}) // toggle autologin -> true
	if !m.autologin {
		t.Fatal("Space on autologin should enable the flag")
	}

	plan, err := m.buildPlan()
	if err != nil {
		t.Fatalf("buildPlan after interactive edits: %v", err)
	}
	if plan.KbdVariant != "nodeadkeys" || plan.NetType != "static" || plan.NetIface != "enp0s8" ||
		plan.NetAddress != "192.168.50.10" || plan.Login != "piero" || !plan.Autologin {
		t.Fatalf("generated plan does not reflect TUI edits: %+v", plan)
	}

	// 3. Verify XKBMODEL, XKBLAYOUT, and XKBVARIANT writing in stepKeyboard
	tRoot := t.TempDir()
	for _, d := range []string{"etc/default", "etc/X11"} {
		if err := os.MkdirAll(filepath.Join(tRoot, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	plan.TargetRoot = tRoot
	plan.KbdModel = "pc104"
	plan.KbdLayout = "it"
	plan.KbdVariant = "nodeadkeys"
	if err := stepKeyboard(&engineCtx{plan: plan}); err != nil {
		t.Fatalf("stepKeyboard: %v", err)
	}
	kbdDef, err := os.ReadFile(filepath.Join(tRoot, "etc/default/keyboard"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(kbdDef), `XKBMODEL="pc104"`) ||
		!strings.Contains(string(kbdDef), `XKBLAYOUT="it"`) ||
		!strings.Contains(string(kbdDef), `XKBVARIANT="nodeadkeys"`) {
		t.Fatalf("unexpected /etc/default/keyboard:\n%s", string(kbdDef))
	}
	x11Conf, err := os.ReadFile(filepath.Join(tRoot, "etc/X11/xorg.conf.d/00-keyboard.conf"))
	if err != nil || !strings.Contains(string(x11Conf), `Option "XkbVariant" "nodeadkeys"`) {
		t.Fatalf("00-keyboard.conf missing XkbVariant:\n%s", string(x11Conf))
	}

	// 4. Verify ValidateNetworkPlan on invalid inputs
	badPlans := []*InstallPlan{
		{NetType: "static", NetIface: "eth0", NetAddress: "999.1.1.1"},
		{NetType: "static", NetIface: "eth0", NetAddress: "192.168.1.2", NetNetmask: "255.0.255.0"},
		{NetType: "static", NetIface: "eth0", NetAddress: "192.168.1.2", NetGateway: "not-an-ip"},
		{NetType: "static", NetIface: "eth0", NetAddress: "192.168.1.2", NetDNS: "bad-dns"},
	}
	for _, bp := range badPlans {
		if err := ValidateNetworkPlan(bp); err == nil {
			t.Fatalf("ValidateNetworkPlan should have rejected %+v", bp)
		}
	}

	// 5. Verify automatic reboot enabled by default when installation completes
	if !m.restartEnabled || !m.restartChecked {
		t.Fatalf("restartEnabled/restartChecked must be true by default, got enabled=%v checked=%v",
			m.restartEnabled, m.restartChecked)
	}
	m.state = stateInstall
	updatedDone, _ := m.Update(krillInstallDoneMsg{err: nil})
	m = updatedDone.(krillModel)

	// ENTER with checked [x] checkbox must set restartNow=true
	mEnter := m
	resEnter, _ := mEnter.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !resEnter.(krillModel).restartNow {
		t.Fatal("ENTER at installation end with default restartChecked=true must set restartNow")
	}

	// Esc must exit without rebooting even when restartChecked=true
	mEsc := m
	resEsc, _ := mEsc.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if resEsc.(krillModel).restartNow {
		t.Fatal("Esc at installation end must not set restartNow")
	}

	// Space unchecks the option, and subsequent ENTER does not reboot
	sendKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	if m.restartChecked {
		t.Fatal("Space should uncheck restartChecked")
	}
	sendType(tea.KeyEnter)
	if m.restartNow {
		t.Fatal("ENTER with restartChecked=false must not set restartNow")
	}

	// With NoPoweroff=true both flags must be disabled
	mNoPower, err := newKrillModel(KrillOptions{
		SquashPath: squash,
		NoPoweroff: true,
	})
	if err != nil {
		t.Fatalf("newKrillModel NoPoweroff: %v", err)
	}
	if mNoPower.restartEnabled || mNoPower.restartChecked {
		t.Fatalf("with NoPoweroff=true restartEnabled/restartChecked must be false, got %v/%v",
			mNoPower.restartEnabled, mNoPower.restartChecked)
	}
}

func TestSysinstallCensusNoDuplicateOrCancelledCalamaresDispatch(t *testing.T) {
	tmp := t.TempDir()

	// Isolate local census config and persistence paths
	t.Setenv("EGGS_CUSTOM_YAML_PATH", filepath.Join(tmp, "nonexistent-custom.yaml"))
	t.Setenv("EGGS_ANONYMOUS", "")
	t.Setenv("EGGS_CENSUS_PAYLOAD_PATH", filepath.Join(tmp, "local-census.json"))
	t.Setenv("ROOT", "")
	t.Setenv("TARGET_ROOT", "")

	var (
		mu       sync.Mutex
		received []census.Payload
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var p census.Payload
		if err := json.Unmarshal(body, &p); err == nil {
			mu.Lock()
			received = append(received, p)
			mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	origEndpoint := census.Endpoint
	census.Endpoint = srv.URL
	defer func() { census.Endpoint = origEndpoint }()

	squash := filepath.Join(tmp, "filesystem.squashfs")
	if err := os.WriteFile(squash, []byte("sqsh"), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Calamares launched and closed/cancelled by the user (exit 0 without running --finalize):
	// MUST NOT dispatch any spurious sysinstall event using the live machine-id.
	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}
	fakeCalamares := filepath.Join(binDir, "calamares")
	if err := os.WriteFile(fakeCalamares, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	err := RunCalamares(CalamaresOptions{
		ConfigDir:  filepath.Join(tmp, "calamares-cfg"),
		LogPath:    filepath.Join(tmp, "calamares.log"),
		SquashPath: squash,
		EggsBinary: "/usr/bin/eggs",
		AppVersion: "26.12.12-1613",
		RootDir:    tmp,
	})
	if err != nil {
		t.Fatalf("RunCalamares: %v", err)
	}

	mu.Lock()
	countAfterCancel := len(received)
	mu.Unlock()
	if countAfterCancel != 0 {
		t.Fatalf("RunCalamares closed without --finalize must not send census, received %d events", countAfterCancel)
	}

	// 2. DispatchSysinstallCensus without a valid targetRoot ("") must never fall back to the live machine-id
	DispatchSysinstallCensus("", squash, "26.12.12-1613", false)
	mu.Lock()
	countEmptyRoot := len(received)
	mu.Unlock()
	if countEmptyRoot != 0 {
		t.Fatalf("DispatchSysinstallCensus(\"\") with no mounted target must not send census, received %d events", countEmptyRoot)
	}

	// 3. DispatchSysinstallCensus on an installed target sends exactly 1 event with the target's machine-id,
	// and is idempotent when called twice on the same target.
	targetRoot := filepath.Join(tmp, "installed-target")
	if err := os.MkdirAll(filepath.Join(targetRoot, "etc", "penguins-eggs.d"), 0755); err != nil {
		t.Fatal(err)
	}
	targetMID := "abcdef0123456789abcdef0123456789"
	parentUUID := "29d947b7-2653-57a1-a476-5ac1f0520033"
	if err := os.WriteFile(filepath.Join(targetRoot, "etc", "machine-id"), []byte(targetMID+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetRoot, "etc", "os-release"), []byte("ID=debian\nVERSION_ID=\"13\"\nVERSION_CODENAME=trixie\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetRoot, "etc", "penguins-eggs.d", "parent-id"), []byte(parentUUID+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	DispatchSysinstallCensus(targetRoot, squash, "26.12.12-1613", false)
	DispatchSysinstallCensus(targetRoot, squash, "26.12.12-1613", false)

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 1 {
		t.Fatalf("expected exactly 1 sysinstall event, received %d: %+v", len(received), received)
	}
	wantUUID := census.DeriveUUIDFromMachineID(targetMID)
	if received[0].UUID != wantUUID {
		t.Fatalf("event UUID = %q, expected target-derived UUID %q", received[0].UUID, wantUUID)
	}
	if received[0].ParentID != parentUUID {
		t.Fatalf("ParentID = %q, expected %q", received[0].ParentID, parentUUID)
	}
	if received[0].Action != "sysinstall" {
		t.Fatalf("Action = %q, expected sysinstall", received[0].Action)
	}
}

func TestFinalizeAlpineMkinitfsGrubAndBtrfs(t *testing.T) {
	origChroot := chrootExec
	defer func() { chrootExec = origChroot }()

	writeTree := func(t *testing.T, root string, files map[string]string) {
		t.Helper()
		for rel, content := range files {
			full := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0755); err != nil {
				t.Fatal(err)
			}
		}
	}

	alpRoot := t.TempDir()
	kver := "6.12.13-0-lts"
	writeTree(t, alpRoot, map[string]string{
		"etc/os-release":                         "ID=alpine\nVERSION_ID=3.21.0\nPRETTY_NAME=\"Alpine Linux v3.21\"\n",
		"etc/fstab":                              "UUID=1111-2222 / btrfs subvol=/@,defaults,compress=zstd:1 0 1\nUUID=3333-4444 /boot/efi vfat defaults 0 2\n",
		"etc/inittab":                            "tty1::respawn:/sbin/getty -n -l /usr/local/sbin/eggs-autologin 38400 tty1\ntty2::respawn:/sbin/getty 38400 tty2\n",
		"etc/doas.d/99-live.conf":                "permit nopass live\n",
		"usr/local/sbin/eggs-autologin":          "#!/bin/sh\nexec /bin/login -f live\n",
		"etc/mkinitfs/mkinitfs.conf":             "features=\"ata base ide scsi usb virtio ext4 oalive\"\n",
		"etc/default/grub":                       "GRUB_TIMEOUT=2\nGRUB_CMDLINE_LINUX_DEFAULT=\"modules=sd-mod,usb-storage,ext4 quiet rootfstype=ext4\"\n",
		"sbin/apk":                               "#!/bin/sh\n",
		"sbin/mkinitfs":                          "#!/bin/sh\n",
		"sbin/rc-update":                         "#!/bin/sh\n",
		"sbin/depmod":                            "#!/bin/sh\n",
		"usr/sbin/grub-install":                  "#!/bin/sh\n",
		"usr/sbin/grub-mkconfig":                 "#!/bin/sh\n",
		"etc/init.d/btrfs-scan":                  "#!/sbin/openrc-run\n",
		"lib/modules/" + kver + "/modules.order": "",
		"boot/vmlinuz-lts":                       "ALPINE-LTS-KERNEL",
	})

	prof, err := DetectInstalledTarget(alpRoot, "/dev/vda", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget(alpine): %v", err)
	}
	if prof.PkgManagerName != "apk" || prof.InitramfsDriverName != "alpine" || prof.RootFsType != "btrfs" {
		t.Fatalf("unexpected Alpine TargetProfile: %+v", prof)
	}

	if err := CleanLiveArtifacts(alpRoot, io.Discard); err != nil {
		t.Fatalf("CleanLiveArtifacts(alpine): %v", err)
	}
	inittabAfter, _ := os.ReadFile(filepath.Join(alpRoot, "etc/inittab"))
	if strings.Contains(string(inittabAfter), "eggs-autologin") || !strings.Contains(string(inittabAfter), "tty1::respawn:/sbin/getty 38400 tty1") {
		t.Fatalf("Alpine inittab was not stripped of eggs-autologin:\n%s", string(inittabAfter))
	}
	for _, removed := range []string{"etc/doas.d/99-live.conf", "usr/local/sbin/eggs-autologin"} {
		if pathExists(filepath.Join(alpRoot, removed)) {
			t.Errorf("live artifact %s was not removed", removed)
		}
	}

	var calls []string
	chrootExec = func(rDir string, _ io.Writer, name string, args ...string) error {
		call := name + " " + strings.Join(args, " ")
		calls = append(calls, call)
		if name == "grub-install" {
			arch := currentEFIArchSpec()
			espDir := filepath.Join(rDir, "boot/efi/EFI/alpine")
			_ = os.MkdirAll(espDir, 0755)
			_ = os.WriteFile(filepath.Join(espDir, arch.GrubBin), []byte("FAKE-GRUB-EFI"), 0644)
		}
		return nil
	}

	if err := regenerateTargetInitramfs(prof, io.Discard); err != nil {
		t.Fatalf("regenerateTargetInitramfs(alpine): %v", err)
	}

	mkConfAfter, _ := os.ReadFile(filepath.Join(alpRoot, "etc/mkinitfs/mkinitfs.conf"))
	if !strings.Contains(string(mkConfAfter), "btrfs") || strings.Contains(string(mkConfAfter), "oalive") {
		t.Fatalf("mkinitfs.conf was not updated properly for Btrfs: %s", string(mkConfAfter))
	}

	wantInitCalls := []string{
		"depmod -a " + kver,
		"rc-update add btrfs-scan boot",
		"mkinitfs -o /boot/initramfs-lts " + kver,
	}
	if strings.Join(calls, "\n") != strings.Join(wantInitCalls, "\n") {
		t.Fatalf("unexpected Alpine initramfs calls:\ngot:  %v\nwant: %v", calls, wantInitCalls)
	}

	// Verify Alpine + Btrfs UEFI bootloader installation (--no-nvram, --modules=btrfs zstd, / bind-mount, and /etc/default/grub)
	prof.IsUEFI = true
	calls = nil
	if err := installTargetBootloader(prof, io.Discard); err != nil {
		t.Fatalf("installTargetBootloader(alpine uefi btrfs): %v", err)
	}

	grubDefAfter, _ := os.ReadFile(filepath.Join(alpRoot, "etc/default/grub"))
	for _, want := range []string{"rootfstype=btrfs", "modules=sd-mod,usb-storage,btrfs"} {
		if !strings.Contains(string(grubDefAfter), want) {
			t.Errorf("Alpine /etc/default/grub not aligned to Btrfs (missing %q):\n%s", want, string(grubDefAfter))
		}
	}

	joinedBootCalls := strings.Join(calls, "\n")
	for _, wantCall := range []string{
		"mount --bind / /",
		"--no-nvram --modules=btrfs zstd",
		"grub-mkconfig -o /boot/grub/grub.cfg",
		"umount -l /",
	} {
		if !strings.Contains(joinedBootCalls, wantCall) {
			t.Errorf("expected call %q missing from:\n%s", wantCall, joinedBootCalls)
		}
	}

	if gotUUID := parseBusyboxBlkidTag(`/dev/vda2: LABEL="root" UUID="deadbeef-1234" TYPE="btrfs"`, "UUID"); gotUUID != "deadbeef-1234" {
		t.Errorf("parseBusyboxBlkidTag UUID = %q, expected deadbeef-1234", gotUUID)
	}
}

func TestDetectStorageFromSysfsAndAlpineWheelSudoers(t *testing.T) {
	writeTree := func(t *testing.T, root string, files map[string]string) {
		t.Helper()
		for rel, content := range files {
			full := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}

	// 1. Verify pure Go fallback on /sys/block (BusyBox Alpine scenarios without util-linux lsblk -J)
	sysRoot := t.TempDir()
	sysBlock := filepath.Join(sysRoot, "sys/block")
	procMounts := filepath.Join(sysRoot, "proc/mounts")
	writeTree(t, sysRoot, map[string]string{
		"sys/block/loop0/size":         "387072\n",
		"sys/block/loop0/ro":           "1\n",
		"sys/block/ram0/size":          "8192\n",
		"sys/block/ram0/ro":            "0\n",
		"sys/block/sr0/size":           "501760\n",
		"sys/block/sr0/ro":             "1\n",
		"sys/block/sda/size":           "33554432\n", // 16 GiB (512-byte sectors)
		"sys/block/sda/ro":             "0\n",
		"sys/block/sda/device/model":   "QEMU HARDDISK   \n",
		"sys/block/sda/sda1/partition": "1\n",
		"sys/block/sda/sda1/size":      "1048576\n", // 512 MiB
		"sys/block/sda/sda1/ro":        "0\n",
		"sys/block/sda/sda2/partition": "2\n",
		"sys/block/sda/sda2/size":      "32501760\n", // ~15.5 GiB
		"sys/block/sda/sda2/ro":        "0\n",
		"sys/block/sdb/size":           "16777216\n", // 8 GiB live USB
		"sys/block/sdb/ro":             "0\n",
		"sys/block/sdb/sdb1/partition": "1\n",
		"sys/block/sdb/sdb1/size":      "16775168\n",
		"sys/block/sdb/sdb1/ro":        "0\n",
		"proc/mounts": "/dev/sr0 /lib/live/mount/medium iso9660 ro 0 0\n" +
			"/dev/sdb1 /run/live/medium vfat ro 0 0\n" +
			"/dev/loop0 /lib/live/mount/rootfs/filesystem.squashfs squashfs ro 0 0\n",
	})

	disks, parts, err := DetectStorageFromSysfs(sysBlock, procMounts)
	if err != nil {
		t.Fatalf("DetectStorageFromSysfs: %v", err)
	}
	if len(disks) != 1 || disks[0].Path != "/dev/sda" || disks[0].Model != "QEMU HARDDISK" {
		t.Fatalf("expected only /dev/sda (QEMU HARDDISK) among installable disks via sysfs, got: %+v", disks)
	}
	roots := CandidateRootPartitions(parts)
	if len(roots) != 1 || roots[0].Path != "/dev/sda2" {
		t.Fatalf("expected /dev/sda2 as candidate root partition via sysfs, got: %+v", roots)
	}

	// 2. Verify that CleanLiveArtifacts on Alpine enables %wheel in /etc/sudoers.d/10-installer
	// and :wheel in /etc/doas.d/wheel.conf when default package files leave %wheel commented out
	alpTarget := t.TempDir()
	writeTree(t, alpTarget, map[string]string{
		"etc/group":               "root:x:0:root\nwheel:x:10:root,artisan\nartisan:x:1000:\n",
		"etc/sudoers":             "root ALL=(ALL:ALL) ALL\n# %wheel ALL=(ALL:ALL) ALL\n@includedir /etc/sudoers.d\n",
		"etc/sudoers.d/wheel":     "# %wheel ALL=(ALL:ALL) ALL\n# %wheel ALL=(ALL:ALL) NOPASSWD: ALL\n",
		"etc/sudoers.d/99-live":   "live ALL=(ALL) NOPASSWD:ALL\n%wheel ALL=(ALL) NOPASSWD:ALL\n",
		"etc/doas.d/99-live.conf": "permit nopass live\npermit nopass :wheel\n",
		"usr/bin/sudo":            "#!/bin/sh\n",
		"usr/bin/doas":            "#!/bin/sh\n",
	})
	_ = os.Chmod(filepath.Join(alpTarget, "usr/bin/sudo"), 0755)
	_ = os.Chmod(filepath.Join(alpTarget, "usr/bin/doas"), 0755)

	if err := CleanLiveArtifacts(alpTarget, io.Discard); err != nil {
		t.Fatalf("CleanLiveArtifacts(alpTarget): %v", err)
	}

	sudoDropin, err := os.ReadFile(filepath.Join(alpTarget, "etc/sudoers.d/10-installer"))
	if err != nil || !strings.Contains(string(sudoDropin), "%wheel ALL=(ALL:ALL) ALL") {
		t.Fatalf("etc/sudoers.d/10-installer missing or lacking %%wheel: %q (%v)", string(sudoDropin), err)
	}
	doasDropin, err := os.ReadFile(filepath.Join(alpTarget, "etc/doas.d/wheel.conf"))
	if err != nil || !strings.Contains(string(doasDropin), "permit persist :wheel") {
		t.Fatalf("etc/doas.d/wheel.conf missing or lacking :wheel: %q (%v)", string(doasDropin), err)
	}
}

func TestStepKeyboardAlpineNeverInvokesSetupKeymap(t *testing.T) {
	targetRoot := t.TempDir()

	for rel, content := range map[string]string{
		// If setup-keymap were invoked (or tried to chroot), without mounting /proc and /dev c.chroot
		// would fail or attempt privileged mounts: verify stepKeyboard completes immediately in pure Go
		// without ever executing setup-keymap.
		"usr/sbin/setup-keymap":                    "#!/bin/sh\nwhile true; do :; done\n",
		"etc/init.d/loadkmap":                      "#!/sbin/openrc-run\n",
		"etc/conf.d/loadkmap":                      "# Comment\nKEYMAP=/etc/keymap/us.bmap.gz\n",
		"usr/share/bkeymaps/it/it.bmap.gz":         "BMAP_IT_STD",
		"usr/share/bkeymaps/it/it-winkeys.bmap.gz": "BMAP_IT_WINKEYS",
		"etc/zoneinfo/Europe/Rome":                 "TZif2_ROME",
	} {
		full := filepath.Join(targetRoot, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0755); err != nil {
			t.Fatal(err)
		}
	}

	logFile, err := os.Create(filepath.Join(t.TempDir(), "krill.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()

	ctx := &engineCtx{
		plan: &InstallPlan{
			TargetRoot: targetRoot,
			KbdModel:   "pc105",
			KbdLayout:  "it",
			KbdVariant: "winkeys",
			Language:   "it_IT.UTF-8",
			Region:     "Europe",
			Zone:       "Rome",
		},
		log: logFile,
	}

	if err := stepLocale(ctx); err != nil {
		t.Fatalf("stepLocale(alpine /etc/zoneinfo): %v", err)
	}
	if linkDest, lErr := os.Readlink(filepath.Join(targetRoot, "etc/localtime")); lErr != nil || linkDest != "/etc/zoneinfo/Europe/Rome" {
		t.Fatalf("etc/localtime = %q (%v), expected /etc/zoneinfo/Europe/Rome", linkDest, lErr)
	}

	if err := stepKeyboard(ctx); err != nil {
		t.Fatalf("stepKeyboard(alpine): %v", err)
	}

	copiedBmap, err := os.ReadFile(filepath.Join(targetRoot, "etc/keymap/it-winkeys.bmap.gz"))
	if err != nil || string(copiedBmap) != "BMAP_IT_WINKEYS" {
		t.Fatalf("/etc/keymap/it-winkeys.bmap.gz was not copied properly: %q (%v)", string(copiedBmap), err)
	}

	loadkmapConf, err := os.ReadFile(filepath.Join(targetRoot, "etc/conf.d/loadkmap"))
	if err != nil || !strings.Contains(string(loadkmapConf), "KEYMAP=/etc/keymap/it-winkeys.bmap.gz") {
		t.Fatalf("etc/conf.d/loadkmap was not updated: %q (%v)", string(loadkmapConf), err)
	}

	if bootLink, lErr := os.Readlink(filepath.Join(targetRoot, "etc/runlevels/boot/loadkmap")); lErr != nil || bootLink != "/etc/init.d/loadkmap" {
		t.Fatalf("/etc/runlevels/boot/loadkmap symlink missing or invalid: %q (%v)", bootLink, lErr)
	}

	if l, v := parseAlpineLoadkmapConfig(string(loadkmapConf)); l != "it" || v != "winkeys" {
		t.Fatalf("parseAlpineLoadkmapConfig = (%q, %q), expected (it, winkeys)", l, v)
	}
}

func TestOpenSUSESlowrollSELinuxPostInstallFlow(t *testing.T) {
	origChroot := chrootExec
	defer func() { chrootExec = origChroot }()

	root := t.TempDir()
	kver := "6.12.6-1-default"
	files := map[string]string{
		"etc/os-release":     "ID=\"opensuse-slowroll\"\nID_LIKE=\"opensuse suse\"\nPRETTY_NAME=\"openSUSE Slowroll\"\n",
		"etc/machine-id":     "11223344556677889900aabbccddeeff\n",
		"etc/fstab":          "UUID=aaaa-1111 / btrfs subvol=/@,defaults,compress=zstd:1 0 1\nUUID=bbbb-2222 /boot/efi vfat defaults 0 2\n",
		"etc/selinux/config": "SELINUX=enforcing\nSELINUXTYPE=targeted\n",
		// Stale .relabelled marker left behind by source openSUSE Slowroll VM before `eggs produce`
		"etc/selinux/.relabelled":                           "",
		"etc/selinux/targeted/contexts/files/file_contexts": "/.*\tsystem_u:object_r:default_t:s0\n",
		"etc/selinux/targeted/policy/policy.33":             "SELINUX-POLICY",
		// openSUSE /etc/default/grub with empty GRUB_CMDLINE_LINUX and trailing enforcing=1 in GRUB_CMDLINE_LINUX_DEFAULT
		"etc/default/grub": "GRUB_DISTRIBUTOR=\nGRUB_TIMEOUT=8\nGRUB_CMDLINE_LINUX_DEFAULT=\"splash=silent quiet security=selinux selinux=1 enforcing=1\"\nGRUB_CMDLINE_LINUX=\"\"\n",
		// openSUSE SELinux autorelabel components (98selinux-microos + generator, NO selinux-autorelabel.service)
		"usr/lib/dracut/modules.d/98selinux-microos/module-setup.sh":            "#!/bin/bash\n",
		"usr/lib/dracut/modules.d/98selinux-microos/selinux-microos-relabel.sh": "#!/bin/sh\n",
		"usr/lib/systemd/system-generators/selinux-autorelabel-generator":       "#!/bin/sh\n",
		// Binaries
		"usr/bin/zypper":                             "#!/bin/sh\n",
		"usr/bin/rpm":                                "#!/bin/sh\n",
		"usr/bin/dracut":                             "#!/bin/sh\n",
		"usr/bin/systemctl":                          "#!/bin/sh\n",
		"usr/sbin/depmod":                            "#!/bin/sh\n",
		"usr/sbin/setfiles":                          "#!/bin/sh\n",
		"usr/sbin/grub2-install":                     "#!/bin/sh\n",
		"usr/sbin/grub2-mkconfig":                    "#!/bin/sh\n",
		"usr/lib/modules/" + kver + "/modules.order": "",
		"boot/vmlinuz-" + kver:                       "VMLINUZ",
		"boot/initrd-" + kver:                        "OLD-INITRD",
		// Pre-existing stale vendor ESP grub.cfg (e.g. from replace-partition install) that must be overwritten
		"boot/efi/EFI/opensuse/grub.cfg": "STALE-OPENSUSE-CFG\n",
	}
	for rel, body := range files {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	// Simulate mounted virtual/subvolume directories present during krill finalization
	for _, mdir := range []string{"proc", "sys", "dev", "run", "boot/efi", ".snapshots", "boot/grub2"} {
		if err := os.MkdirAll(filepath.Join(root, mdir), 0755); err != nil {
			t.Fatal(err)
		}
	}

	// 1. CleanLiveArtifacts must purge stale /etc/selinux/.relabelled
	if err := CleanLiveArtifacts(root, io.Discard); err != nil {
		t.Fatalf("CleanLiveArtifacts(opensuse): %v", err)
	}
	if pathExists(filepath.Join(root, "etc/selinux/.relabelled")) {
		t.Fatal("stale /etc/selinux/.relabelled must be removed by CleanLiveArtifacts")
	}

	// 2. DetectInstalledTarget must detect enforcing/targeted SELinux, policy, and autorelabel support
	prof, err := DetectInstalledTarget(root, "/dev/vda2", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget(opensuse-slowroll): %v", err)
	}
	if prof.PkgManagerName != "zypper" || prof.InitramfsDriverName != "dracut" {
		t.Fatalf("unexpected openSUSE profile: pkg=%s init=%s", prof.PkgManagerName, prof.InitramfsDriverName)
	}
	if !prof.SELinux.NeedsTargetRelabel() || !prof.SELinux.HasAutorelabel || !prof.SELinux.HasPolicy {
		t.Fatalf("unexpected openSUSE SELinux detection: %+v", prof.SELinux)
	}
	if !usesOpenSUSESELinuxAutorelabel(prof) || !canArmSELinuxKamikaze(prof) || !canOfflineRelabelSELinux(prof) {
		t.Fatalf("expected openSUSE autorelabel + kamikaze + offline setfiles to all be enabled")
	}

	var calls []string
	var grubSnapshotAtMkconfig string
	chrootExec = func(rDir string, _ io.Writer, name string, args ...string) error {
		call := name + " " + strings.Join(args, " ")
		calls = append(calls, call)
		switch name {
		case "grub2-install":
			arch := currentEFIArchSpec()
			espDir := filepath.Join(rDir, "boot/efi/EFI", prof.DistroID)
			_ = os.MkdirAll(espDir, 0755)
			// Signed openSUSE GRUB binary embedding "/EFI/opensuse" vendor path
			_ = os.WriteFile(filepath.Join(espDir, arch.GrubBin), []byte("PE32\x00/EFI/opensuse\x00sbat"), 0644)
		case "grub2-mkconfig":
			rawGrub, _ := os.ReadFile(filepath.Join(rDir, "etc/default/grub"))
			grubSnapshotAtMkconfig = string(rawGrub)
			if len(args) >= 2 && args[0] == "-o" {
				dest := filepath.Join(rDir, strings.TrimPrefix(args[1], "/"))
				_ = os.MkdirAll(filepath.Dir(dest), 0755)
				_ = os.WriteFile(dest, []byte("# grub.cfg\n"+grubSnapshotAtMkconfig), 0644)
			}
		}
		return nil
	}

	// 3. regenerateTargetInitramfs must explicitly include `--add selinux-microos` so dracut packs
	//    98selinux-microos even when the live ISO booted with `selinux=0`.
	if err := regenerateTargetInitramfs(prof, io.Discard); err != nil {
		t.Fatalf("regenerateTargetInitramfs(opensuse): %v", err)
	}
	wantInitCalls := []string{
		"depmod -a " + kver,
		"dracut -f --no-uefi --omit dmsquash-live --add selinux-microos /boot/initrd-" + kver + " " + kver,
	}
	if strings.Join(calls, "\n") != strings.Join(wantInitCalls, "\n") {
		t.Fatalf("unexpected openSUSE dracut calls:\ngot:  %v\nwant: %v", calls, wantInitCalls)
	}

	// 4. installTargetBootloader (UEFI) must prepare both /.autorelabel and /etc/selinux/.autorelabel,
	//    inject `enforcing=0 autorelabel=1` into GRUB_CMDLINE_LINUX_DEFAULT (stripping enforcing=1)
	//    BEFORE grub2-mkconfig, mirror updated grub.cfg to /boot/efi/EFI/opensuse/grub.cfg,
	//    install Kamikaze Phase 2 service, and run offline `setfiles -m -F ... /`.
	prof.IsUEFI = true
	calls = nil
	// Re-plant stale .relabelled to verify installTargetBootloader also clears it directly
	_ = os.WriteFile(filepath.Join(root, "etc/selinux/.relabelled"), []byte{}, 0644)

	if err := installTargetBootloader(prof, io.Discard); err != nil {
		t.Fatalf("installTargetBootloader(opensuse uefi): %v", err)
	}

	if !pathExists(filepath.Join(root, ".autorelabel")) {
		t.Fatal("/.autorelabel was not created")
	}
	if !pathExists(filepath.Join(root, "etc/selinux/.autorelabel")) {
		t.Fatal("/etc/selinux/.autorelabel was not created for openSUSE")
	}
	if pathExists(filepath.Join(root, "etc/selinux/.relabelled")) {
		t.Fatal("stale /etc/selinux/.relabelled was not removed before boot")
	}

	wantCmdlineP1 := `GRUB_CMDLINE_LINUX_DEFAULT="enforcing=0 autorelabel=1 splash=silent quiet security=selinux selinux=1"`
	if !strings.Contains(grubSnapshotAtMkconfig, wantCmdlineP1) ||
		strings.Contains(grubSnapshotAtMkconfig, "enforcing=1") ||
		!strings.Contains(grubSnapshotAtMkconfig, "GRUB_TIMEOUT=1") ||
		!strings.Contains(grubSnapshotAtMkconfig, "GRUB_ENABLE_BLSCFG=false") {
		t.Fatalf("GRUB defaults at grub2-mkconfig time did not match expected Phase 1 config:\n%s", grubSnapshotAtMkconfig)
	}

	// Verify mirrored vendor /boot/efi/EFI/opensuse/grub.cfg was updated with Phase 1 parameters (not left stale)
	vendorGrubCfg, err := os.ReadFile(filepath.Join(root, "boot/efi/EFI/opensuse/grub.cfg"))
	if err != nil || !strings.Contains(string(vendorGrubCfg), "enforcing=0 autorelabel=1") {
		t.Fatalf("/boot/efi/EFI/opensuse/grub.cfg was not updated with Phase 1 config:\n%s (%v)", string(vendorGrubCfg), err)
	}

	// Verify offline setfiles invocation was executed last (covering all installed files + existing exclude mounts only)
	wantSetfiles := "setfiles -m -F -e /proc -e /sys -e /dev -e /run -e /boot/efi -e /.snapshots /etc/selinux/targeted/contexts/files/file_contexts /"
	foundSetfiles := false
	for _, c := range calls {
		if c == wantSetfiles {
			foundSetfiles = true
		}
	}
	if !foundSetfiles {
		t.Fatalf("expected offline setfiles call:\n  %s\nin chroot calls:\n  %s", wantSetfiles, strings.Join(calls, "\n"))
	}

	// Verify openSUSE Kamikaze unit does not deadlock on ConditionPathExists=!/.autorelabel
	unitBytes, err := os.ReadFile(filepath.Join(root, kamikazeServiceRel))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(unitBytes), "ConditionPathExists=!/.autorelabel") {
		t.Fatalf("openSUSE Kamikaze service must not deadlock on ConditionPathExists=!/.autorelabel:\n%s", string(unitBytes))
	}

	// 5. Execute generated Phase 2 cleanup script in a sandboxed shell and verify it strips both
	//    `enforcing=0` and `autorelabel=1`, restores GRUB_TIMEOUT=8, removes leftover .autorelabel markers,
	//    and regenerates /boot/grub2/grub.cfg + all EFI grub.cfg files (including /EFI/opensuse/grub.cfg).
	scriptBytes, err := os.ReadFile(filepath.Join(root, kamikazeScriptRel))
	if err != nil {
		t.Fatal(err)
	}
	mockBin := filepath.Join(root, "mockbin")
	for _, dir := range []string{mockBin, filepath.Join(root, "var/log")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	mkconfigLog := filepath.Join(root, "mkconfig-suse.calls")
	_ = os.WriteFile(filepath.Join(mockBin, "grub2-mkconfig"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> '"+mkconfigLog+"'\n"), 0755)
	_ = os.WriteFile(filepath.Join(mockBin, "systemctl"), []byte("#!/bin/sh\nexit 0\n"), 0755)
	_ = os.WriteFile(filepath.Join(mockBin, "wall"), []byte("#!/bin/sh\nexit 0\n"), 0755)
	_ = os.WriteFile(filepath.Join(mockBin, "sleep"), []byte("#!/bin/sh\nexit 0\n"), 0755)

	grubPath := filepath.Join(root, "etc/default/grub")
	sandboxed := strings.NewReplacer(
		"export PATH=", "export PATH="+mockBin+":",
		"/var/log/krill-selinux-cleanup.log", filepath.Join(root, "var/log/krill-selinux-cleanup.log"),
		"rm -f /.autorelabel /etc/selinux/.autorelabel",
		"rm -f "+filepath.Join(root, ".autorelabel")+" "+filepath.Join(root, "etc/selinux/.autorelabel"),
		"/etc/default/grub", grubPath,
		"/boot/grub2", filepath.Join(root, "boot/grub2"),
		"/boot/efi", filepath.Join(root, "boot/efi"),
		"/etc/systemd/system", filepath.Join(root, "etc/systemd/system"),
	).Replace(string(scriptBytes))
	runnerPath := filepath.Join(root, "run-suse-kamikaze.sh")
	if err := os.WriteFile(runnerPath, []byte(sandboxed), 0755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/bin/sh", runnerPath).CombinedOutput(); err != nil {
		t.Fatalf("openSUSE Kamikaze script failed: %v (%s)", err, string(out))
	}

	grubPhase2, err := os.ReadFile(grubPath)
	if err != nil {
		t.Fatal(err)
	}
	p2 := string(grubPhase2)
	if strings.Contains(p2, "enforcing=0") || strings.Contains(p2, "autorelabel=1") {
		t.Fatalf("Phase 2 did not strip enforcing=0 / autorelabel=1 from /etc/default/grub:\n%s", p2)
	}
	if !strings.Contains(p2, `GRUB_CMDLINE_LINUX_DEFAULT="splash=silent quiet security=selinux selinux=1"`) ||
		!strings.Contains(p2, "GRUB_TIMEOUT=8") {
		t.Fatalf("Phase 2 /etc/default/grub did not restore expected openSUSE parameters:\n%s", p2)
	}
	if pathExists(filepath.Join(root, ".autorelabel")) || pathExists(filepath.Join(root, "etc/selinux/.autorelabel")) {
		t.Fatal("Phase 2 script did not clean up .autorelabel markers")
	}
	mkCallsRaw, _ := os.ReadFile(mkconfigLog)
	mkCalls := string(mkCallsRaw)
	for _, wantDest := range []string{
		"boot/grub2/grub.cfg",
		"boot/efi/EFI/opensuse-slowroll/grub.cfg",
		"boot/efi/EFI/BOOT/grub.cfg",
		"boot/efi/EFI/opensuse/grub.cfg",
	} {
		if !strings.Contains(mkCalls, wantDest) {
			t.Errorf("Phase 2 grub2-mkconfig did not update %s:\n%s", wantDest, mkCalls)
		}
	}
}

func TestOfflineSELinuxSetfilesWithoutAutorelabelService(t *testing.T) {
	origChroot := chrootExec
	defer func() { chrootExec = origChroot }()

	// Target with SELINUX=enforcing, setfiles, and file_contexts, but WITHOUT selinux-autorelabel installed:
	// must label offline via setfiles and keep SELINUX=enforcing (never disabling SELinux unless setfiles fails).
	root := t.TempDir()
	files := map[string]string{
		"etc/os-release":     "ID=\"opensuse-tumbleweed\"\n",
		"etc/selinux/config": "SELINUX=enforcing\nSELINUXTYPE=targeted\n",
		"etc/selinux/targeted/contexts/files/file_contexts": "/.*\tsystem_u:object_r:default_t:s0\n",
		"etc/default/grub":        "GRUB_TIMEOUT=5\nGRUB_CMDLINE_LINUX_DEFAULT=\"quiet security=selinux selinux=1\"\n",
		"usr/bin/zypper":          "#!/bin/sh\n",
		"usr/bin/rpm":             "#!/bin/sh\n",
		"usr/bin/dracut":          "#!/bin/sh\n",
		"usr/sbin/setfiles":       "#!/bin/sh\n",
		"usr/sbin/grub2-install":  "#!/bin/sh\n",
		"usr/sbin/grub2-mkconfig": "#!/bin/sh\n",
		"boot/grub2/grub.cfg":     "",
	}
	for rel, body := range files {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}

	prof, err := DetectInstalledTarget(root, "/dev/vda2", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget: %v", err)
	}
	prof.IsUEFI = true
	if prof.SELinux.HasAutorelabel || canArmSELinuxKamikaze(prof) {
		t.Fatalf("expected HasAutorelabel=false, got %+v", prof.SELinux)
	}
	if !canOfflineRelabelSELinux(prof) {
		t.Fatal("expected canOfflineRelabelSELinux=true when setfiles + file_contexts exist")
	}

	var calls []string
	chrootExec = func(rDir string, _ io.Writer, name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name == "grub2-install" {
			arch := currentEFIArchSpec()
			espDir := filepath.Join(rDir, "boot/efi/EFI/opensuse-tumbleweed")
			_ = os.MkdirAll(espDir, 0755)
			_ = os.WriteFile(filepath.Join(espDir, arch.GrubBin), []byte("FAKE-EFI"), 0644)
		}
		return nil
	}

	if err := installTargetBootloader(prof, io.Discard); err != nil {
		t.Fatalf("installTargetBootloader(offline setfiles): %v", err)
	}

	cfgRaw, _ := os.ReadFile(filepath.Join(root, "etc/selinux/config"))
	if !strings.Contains(string(cfgRaw), "SELINUX=enforcing") {
		t.Fatalf("SELINUX=enforcing must be preserved when offline setfiles succeeds:\n%s", string(cfgRaw))
	}
	wantFirst := "setfiles -m -F /etc/selinux/targeted/contexts/files/file_contexts /"
	wantPost := "setfiles -m -F -e /boot/efi /etc/selinux/targeted/contexts/files/file_contexts /boot /etc"
	joined := strings.Join(calls, "\n")
	if !strings.Contains(joined, wantFirst) || !strings.Contains(joined, wantPost) {
		t.Fatalf("expected offline setfiles passes missing from calls:\n%s", joined)
	}
}

func TestUnifiedGPTLayoutAndUEFIGrubRemovableFallback(t *testing.T) {
	origChroot := chrootExec
	defer func() { chrootExec = origChroot }()

	// 1. Unified GPT erase layout: p1 = ESP, p2 = swap (when enabled), p3 = root (same across amd64, arm64, riscv64)
	erasePlan := &InstallPlan{
		Mode:      "erase",
		Device:    "/dev/vda",
		TableType: "gpt",
		Swap:      "small",
	}
	layout := computeLayout(erasePlan)
	if layout.Esp != "/dev/vda1" || layout.Swap != "/dev/vda2" || layout.Root != "/dev/vda3" {
		t.Fatalf("unexpected GPT layout: %+v", layout)
	}

	// 2. Verify BOOTRISCV64.EFI fallback population from /EFI/debian/grubriscv64.efi
	riscvSpec := efiArchSpec{"riscv64-efi", "grubriscv64.efi", "BOOTRISCV64.EFI", "shimriscv64.efi"}
	tmpESP := t.TempDir()
	espDebian := filepath.Join(tmpESP, "EFI/debian")
	espBoot := filepath.Join(tmpESP, "EFI/BOOT")
	if err := os.MkdirAll(espDebian, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(espBoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(espDebian, "grubriscv64.efi"), []byte("RISCV64-EFI-CORE"), 0644); err != nil {
		t.Fatal(err)
	}
	populateFallbackESPBoot(espDebian, espBoot, riscvSpec)
	gotBoot, err := os.ReadFile(filepath.Join(espBoot, "BOOTRISCV64.EFI"))
	if err != nil || string(gotBoot) != "RISCV64-EFI-CORE" {
		t.Fatalf("BOOTRISCV64.EFI not populated properly: %q (%v)", string(gotBoot), err)
	}

	// 2b. Verify loongarch64-efi spec and BOOTLOONGARCH64.EFI fallback population
	for _, loongArg := range []string{"loong64", "loongarch64"} {
		loongSpec := efiArchSpecFor(loongArg)
		if loongSpec.GrubTarget != "loongarch64-efi" || loongSpec.GrubBin != "grubloongarch64.efi" || loongSpec.BootBin != "BOOTLOONGARCH64.EFI" || loongSpec.ShimBin != "shimloongarch64.efi" {
			t.Fatalf("efiArchSpecFor(%q) = %+v, unexpected spec", loongArg, loongSpec)
		}
	}
	loongESP := t.TempDir()
	loongDebian := filepath.Join(loongESP, "EFI/debian")
	loongBoot := filepath.Join(loongESP, "EFI/BOOT")
	if err := os.MkdirAll(loongDebian, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(loongBoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(loongDebian, "grubloongarch64.efi"), []byte("LOONGARCH64-EFI-CORE"), 0644); err != nil {
		t.Fatal(err)
	}
	populateFallbackESPBoot(loongDebian, loongBoot, efiArchSpecFor("loong64"))
	if gotLoong, err := os.ReadFile(filepath.Join(loongBoot, "BOOTLOONGARCH64.EFI")); err != nil || string(gotLoong) != "LOONGARCH64-EFI-CORE" {
		t.Fatalf("BOOTLOONGARCH64.EFI not populated properly: %q (%v)", string(gotLoong), err)
	}

	// 3. Verify installUEFIBootloader retry chain when NVRAM registration fails upfront (e.g. QEMU RISCV_VIRT_CODE.fd without VARS):
	//    standard call fails without writing EFI -> --no-nvram fails -> --removable --no-nvram succeeds and writes BOOT<ARCH>.EFI.
	root := t.TempDir()
	for _, rel := range []string{"usr/sbin/grub-install", "usr/sbin/update-grub"} {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}

	arch := currentEFIArchSpec()
	prof := &TargetProfile{
		TargetRoot:     root,
		TargetDisk:     "/dev/vda",
		DistroID:       "debian",
		PkgManagerName: "apt",
		IsUEFI:         true,
		RootFsType:     "ext4",
	}

	var calls []string
	chrootExec = func(rDir string, _ io.Writer, name string, args ...string) error {
		joined := name + " " + strings.Join(args, " ")
		calls = append(calls, joined)
		if name == "grub-install" {
			if slices.Contains(args, "--removable") && slices.Contains(args, "--no-nvram") {
				bootDir := filepath.Join(rDir, "boot/efi/EFI/BOOT")
				_ = os.MkdirAll(bootDir, 0755)
				_ = os.WriteFile(filepath.Join(bootDir, arch.BootBin), []byte("REMOVABLE-EFI"), 0644)
				return nil
			}
			return fmt.Errorf("EFI variables are not supported on this system")
		}
		return nil
	}

	if err := installUEFIBootloader(prof, io.Discard); err != nil {
		t.Fatalf("installUEFIBootloader removable fallback failed: %v", err)
	}

	if len(calls) != 4 {
		t.Fatalf("expected 4 chroot calls (standard, --no-nvram, --removable --no-nvram, update-grub), got %d:\n%s", len(calls), strings.Join(calls, "\n"))
	}
	if !strings.Contains(calls[1], "--no-nvram") || strings.Contains(calls[1], "--removable") {
		t.Errorf("second call should retry with --no-nvram: %s", calls[1])
	}
	if !strings.Contains(calls[2], "--removable --no-nvram") {
		t.Errorf("third call should fallback to --removable --no-nvram: %s", calls[2])
	}
	if calls[3] != "update-grub " {
		t.Errorf("fourth call should run update-grub, got %q", calls[3])
	}
	if raw, err := os.ReadFile(filepath.Join(root, "boot/efi/EFI/BOOT", arch.BootBin)); err != nil || string(raw) != "REMOVABLE-EFI" {
		t.Fatalf("removable EFI binary %s missing or invalid: %q (%v)", arch.BootBin, string(raw), err)
	}
}

func TestRISCV64FirmwareAndPlanValidation(t *testing.T) {
	if got := FirmwareLabelForArch("riscv64", false); got != "Non-UEFI" {
		t.Errorf("FirmwareLabelForArch(riscv64, false) = %q, want Non-UEFI", got)
	}
	if got := FirmwareLabelForArch("riscv64", true); got != "UEFI" {
		t.Errorf("FirmwareLabelForArch(riscv64, true) = %q, want UEFI", got)
	}
	if got := FirmwareLabelForArch("amd64", false); got != "BIOS Legacy" {
		t.Errorf("FirmwareLabelForArch(amd64, false) = %q, want BIOS Legacy", got)
	}

	if err := ValidateFirmwareForArch("riscv64", false); err == nil || !strings.Contains(err.Error(), "UEFI/BRS") {
		t.Errorf("expected UEFI/BRS error on non-UEFI riscv64, got %v", err)
	}
	if err := ValidateFirmwareForArch("arm64", false); err == nil {
		t.Errorf("expected UEFI error on non-UEFI arm64, got nil")
	}
	if err := ValidateFirmwareForArch("riscv64", true); err != nil {
		t.Errorf("unexpected error on UEFI riscv64: %v", err)
	}
	if err := ValidateFirmwareForArch("amd64", false); err != nil {
		t.Errorf("unexpected error on Legacy BIOS amd64: %v", err)
	}

	squash := filepath.Join(t.TempDir(), "filesystem.squashfs")
	if err := os.WriteFile(squash, []byte("fake"), 0644); err != nil {
		t.Fatal(err)
	}
	replaceNoESP := &InstallPlan{
		Mode:            "replace",
		TargetPartition: "/dev/vda2",
		UnpackSource:    squash,
		LiveMeta:        LiveMetadata{Mode: sys.ModeClone},
	}
	if err := ValidatePlanForArch(replaceNoESP, "riscv64", false); err == nil {
		t.Errorf("ValidatePlanForArch(replace without ESP on riscv64) must fail even when isUEFI=false")
	}
	replaceWithESP := *replaceNoESP
	replaceWithESP.EspPartition = "/dev/vda1"
	if err := ValidatePlanForArch(&replaceWithESP, "riscv64", true); err != nil {
		t.Errorf("ValidatePlanForArch(replace with ESP on riscv64) failed: %v", err)
	}

	// LoongArch64 (loong64 / loongarch64): Pure UEFI + GPT mandatory
	for _, loongArch := range []string{"loong64", "loongarch64"} {
		if !RequiresUEFIArch(loongArch) {
			t.Errorf("RequiresUEFIArch(%q) = false, want true", loongArch)
		}
		if got := FirmwareLabelForArch(loongArch, false); got != "Non-UEFI" {
			t.Errorf("FirmwareLabelForArch(%q, false) = %q, want Non-UEFI", loongArch, got)
		}
		if got := FirmwareLabelForArch(loongArch, true); got != "UEFI" {
			t.Errorf("FirmwareLabelForArch(%q, true) = %q, want UEFI", loongArch, got)
		}
		if err := ValidateFirmwareForArch(loongArch, false); err == nil {
			t.Errorf("expected UEFI error on non-UEFI %s, got nil", loongArch)
		}
		if err := ValidateFirmwareForArch(loongArch, true); err != nil {
			t.Errorf("unexpected error on UEFI %s: %v", loongArch, err)
		}
		if err := ValidatePlanForArch(replaceNoESP, loongArch, false); err == nil {
			t.Errorf("ValidatePlanForArch(replace without ESP on %s) must fail", loongArch)
		}
		if err := ValidatePlanForArch(&replaceWithESP, loongArch, true); err != nil {
			t.Errorf("ValidatePlanForArch(replace with ESP on %s) failed: %v", loongArch, err)
		}
	}
}

func TestSystemArchLabelAndKrillInstallArchRendering(t *testing.T) {
	emptyRoot := t.TempDir()
	if got := SystemArchLabelFor("amd64", emptyRoot); got != "amd64" {
		t.Fatalf("SystemArchLabelFor(amd64) = %q, want amd64", got)
	}
	if got := SystemArchLabelFor("arm64", emptyRoot); got != "arm64" {
		t.Fatalf("SystemArchLabelFor(arm64) = %q, want arm64", got)
	}
	if got := SystemArchLabelFor("riscv64", emptyRoot); got != "riscv64" {
		t.Fatalf("SystemArchLabelFor(riscv64, emptyRoot) = %q, want riscv64", got)
	}
	if got := SystemArchLabelFor("loong64", emptyRoot); got != "loong64" {
		t.Fatalf("SystemArchLabelFor(loong64, emptyRoot) = %q, want loong64", got)
	}
	if got := SystemArchLabelFor("loongarch64", emptyRoot); got != "loong64" {
		t.Fatalf("SystemArchLabelFor(loongarch64, emptyRoot) = %q, want loong64", got)
	}

	riscvRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(riscvRoot, "proc"), 0755); err != nil {
		t.Fatal(err)
	}
	rva23ISA := "processor : 0\nisa : rv64imafdcv_zicbom_zicboz_zicond_zihintntl_zihintpause_zimop_zfa_zfhmin_zcb_zcmop_zba_zbb_zbs_zvbb_zvfhmin_zvkt_zawrs\n"
	if err := os.WriteFile(filepath.Join(riscvRoot, "proc/cpuinfo"), []byte(rva23ISA), 0644); err != nil {
		t.Fatal(err)
	}
	if got := SystemArchLabelFor("riscv64", riscvRoot); got != "riscv64/RVA23U64" {
		t.Fatalf("SystemArchLabelFor(riscv64, rva23) = %q, want riscv64/RVA23U64", got)
	}

	// Verify Install screen renders architecture deterministically even without host block devices
	m := krillModel{
		defaults:     SystemDefaults{ProductName: "Debian GNU/Linux 13"},
		arch:         "riscv64/RVA23U64",
		state:        stateInstall,
		installStep:  2,
		installTotal: 10,
		installMsg:   "Extracting SquashFS system",
		percent:      0.2,
	}
	rendered := m.View()
	for _, want := range []string{
		"KRILL TUI SYSTEM INSTALLER (riscv64/RVA23U64)",
		"Installing:",
		"Debian GNU/Linux 13",
		"Architecture:",
		"riscv64/RVA23U64",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("expected %q in stateInstall view, got:\n%s", want, rendered)
		}
	}
}

func TestArchUKIToStandardFinalizerAndIdempotency(t *testing.T) {
	origChroot := chrootExec
	origMountedAt := efiMountedDeviceAt
	defer func() {
		chrootExec = origChroot
		efiMountedDeviceAt = origMountedAt
	}()
	efiMountedDeviceAt = func(string) string { return "" }

	root := t.TempDir()
	archUKIPreset := `# mkinitcpio preset file for the 'linux' package

#ALL_config="/etc/mkinitcpio.conf"
ALL_kver="/boot/vmlinuz-linux"

PRESETS=('default')
#PRESETS=('default' 'fallback')

#default_config="/etc/mkinitcpio.conf"
#default_image="/boot/initramfs-linux.img"
default_uki="/boot/EFI/Linux/arch-linux.efi"
default_options="--splash /usr/share/systemd/bootctl/splash-arch.bmp"

#fallback_config="/etc/mkinitcpio.conf"
##fallback_image="/boot/initramfs-linux-fallback.img"
fallback_uki="/boot/EFI/Linux/arch-linux-fallback.efi"
#fallback_options="-S autodetect"
`
	ltsUKIPreset := `ALL_kver="/boot/vmlinuz-linux-lts"
PRESETS=('default' 'fallback')
default_uki="/boot/EFI/Linux/arch-linux-lts.efi"
default_options="-S autodetect --splash=/usr/share/systemd/bootctl/splash-arch.bmp"
fallback_uki="/boot/EFI/Linux/arch-linux-lts-fallback.efi"
`

	files := map[string]struct {
		body string
		mode os.FileMode
	}{
		"etc/os-release":                     {"ID=arch\nPRETTY_NAME=\"Arch Linux\"\n", 0644},
		"etc/fstab":                          {"UUID=e3f94450-2608-4219-b5bb-47a63182dbf2 / ext4 defaults,noatime 0 1\nUUID=3A66-8D76 /boot/efi vfat defaults,umask=0077 0 2\n", 0644},
		"etc/mkinitcpio.conf":                {"MODULES=()\nHOOKS=(base udev autodetect microcode modconf kms keyboard keymap consolefont block filesystems fsck)\n", 0644},
		"etc/mkinitcpio.d/linux.preset":      {archUKIPreset, 0644},
		"etc/mkinitcpio.d/linux-lts.preset":  {ltsUKIPreset, 0644},
		"etc/kernel/cmdline":                 {"root=PARTUUID=e952f198-10e9-4b01-8024-2f3cce48de92 zswap.enabled=0 rw rootfstype=ext4 resume=UUID=dead-swap rd.luks.uuid=dead-luks\n", 0644},
		"etc/default/grub":                   {"GRUB_TIMEOUT=5\nGRUB_DISTRIBUTOR=\"Arch\"\nGRUB_CMDLINE_LINUX_DEFAULT=\"loglevel=3 quiet\"\n", 0644},
		"etc/grub.d/10_linux":                {"#!/bin/sh\n", 0644}, // disabled by archinstall UKI setup
		"etc/grub.d/15_uki":                  {"#!/bin/sh\n", 0755}, // enabled by archinstall UKI setup
		"usr/bin/pacman":                     {"#!/bin/sh\n", 0755},
		"usr/bin/mkinitcpio":                 {"#!/bin/sh\n", 0755},
		"usr/bin/grub-install":               {"#!/bin/sh\n", 0755},
		"usr/bin/grub-mkconfig":              {"#!/bin/sh\n", 0755},
		"usr/lib/modules/7.3.9-arch1-1/pkgbase": {"linux\n", 0644},
		"usr/lib/modules/7.3.9-arch1-1/vmlinuz": {"VMLINUZ", 0644},
		// Stale source-host ESP artifacts under /boot (uppercase EFI and systemd-boot random seeds)
		"boot/EFI/Linux/arch-linux.efi":      {"OLD-UKI", 0600},
		"boot/EFI/BOOT/BOOTX64.EFI":          {"OLD-BOOT", 0600},
		"boot/loader/random-seed":            {"SECRET1", 0600},
		"boot/loader/boot-secret-mixin":      {"SECRET2", 0600},
		// Real mounted ESP directory under /boot/efi (lowercase) - must NEVER be deleted
		"boot/efi/EFI/keep.txt":              {"KEEP-ESP", 0644},
	}

	for rel, spec := range files {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(spec.body), spec.mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(full, spec.mode); err != nil {
			t.Fatal(err)
		}
	}

	chrootExec = func(rDir string, _ io.Writer, name string, args ...string) error {
		switch name {
		case "mkinitcpio":
			return os.WriteFile(filepath.Join(rDir, "boot/initramfs-linux.img"), []byte("INITRAMFS"), 0644)
		case "grub-install":
			arch := currentEFIArchSpec()
			espDir := filepath.Join(rDir, "boot/efi/EFI/arch")
			_ = os.MkdirAll(espDir, 0755)
			return os.WriteFile(filepath.Join(espDir, arch.GrubBin), []byte("GRUB-EFI"), 0644)
		case "grub-mkconfig":
			_ = os.MkdirAll(filepath.Join(rDir, "boot/grub"), 0755)
			return os.WriteFile(filepath.Join(rDir, "boot/grub/grub.cfg"), []byte("menuentry 'Arch Linux' {}\n"), 0644)
		}
		return nil
	}

	if err := CleanLiveArtifacts(root, io.Discard); err != nil {
		t.Fatalf("CleanLiveArtifacts: %v", err)
	}
	if pathExists(filepath.Join(root, "boot/EFI")) {
		t.Fatal("stale /boot/EFI directory was not removed")
	}
	if pathExists(filepath.Join(root, "boot/loader")) {
		t.Fatal("empty /boot/loader after removing random-seed/boot-secret-mixin should have been removed")
	}
	if !pathExists(filepath.Join(root, "boot/efi/EFI/keep.txt")) {
		t.Fatal("/boot/efi mountpoint contents must never be touched by cleanTargetBootUKIArtifacts")
	}

	prof, err := DetectInstalledTarget(root, "/dev/sda", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget: %v", err)
	}
	prof.IsUEFI = true

	if err := regenerateTargetInitramfs(prof, io.Discard); err != nil {
		t.Fatalf("regenerateTargetInitramfs: %v", err)
	}
	if err := installTargetBootloader(prof, io.Discard); err != nil {
		t.Fatalf("installTargetBootloader: %v", err)
	}

	// 1. Check normalized linux.preset and linux-lts.preset
	gotPresetBytes, err := os.ReadFile(filepath.Join(root, "etc/mkinitcpio.d/linux.preset"))
	if err != nil {
		t.Fatal(err)
	}
	gotPreset := string(gotPresetBytes)
	for _, wantLine := range []string{
		"\ndefault_image=\"/boot/initramfs-linux.img\"\n",
		"\n#default_uki=\"/boot/EFI/Linux/arch-linux.efi\"\n",
		"\n#default_options=\"--splash /usr/share/systemd/bootctl/splash-arch.bmp\"\n",
		"\nfallback_image=\"/boot/initramfs-linux-fallback.img\"\n",
		"\n#fallback_uki=\"/boot/EFI/Linux/arch-linux-fallback.efi\"\n",
	} {
		if !strings.Contains(gotPreset, wantLine) {
			t.Fatalf("linux.preset missing expected normalized line %q:\n%s", wantLine, gotPreset)
		}
	}

	gotLtsBytes, err := os.ReadFile(filepath.Join(root, "etc/mkinitcpio.d/linux-lts.preset"))
	if err != nil {
		t.Fatal(err)
	}
	gotLts := string(gotLtsBytes)
	for _, wantLts := range []string{
		`default_options="-S autodetect"`,
		`default_image="/boot/initramfs-linux-lts.img"`,
		`fallback_image="/boot/initramfs-linux-lts-fallback.img"`,
		`#default_uki="/boot/EFI/Linux/arch-linux-lts.efi"`,
	} {
		if !strings.Contains(gotLts, wantLts) {
			t.Fatalf("linux-lts.preset missing %q:\n%s", wantLts, gotLts)
		}
	}

	// 2. Check /etc/kernel/cmdline aligned to new ext4 UUID with stale PARTUUID/resume/LUKS removed
	gotCmdBytes, err := os.ReadFile(filepath.Join(root, "etc/kernel/cmdline"))
	if err != nil {
		t.Fatal(err)
	}
	wantExt4Cmd := "root=UUID=e3f94450-2608-4219-b5bb-47a63182dbf2 zswap.enabled=0 rw rootfstype=ext4\n"
	if string(gotCmdBytes) != wantExt4Cmd {
		t.Fatalf("/etc/kernel/cmdline mismatch on ext4:\ngot:  %q\nwant: %q", string(gotCmdBytes), wantExt4Cmd)
	}

	// 3. Check /etc/grub.d/{10_linux,15_uki} permissions (0755 and 0644)
	st10, err := os.Stat(filepath.Join(root, "etc/grub.d/10_linux"))
	if err != nil || st10.Mode().Perm() != 0755 {
		t.Fatalf("expected /etc/grub.d/10_linux perm 0755, got %v (%v)", st10.Mode().Perm(), err)
	}
	st15, err := os.Stat(filepath.Join(root, "etc/grub.d/15_uki"))
	if err != nil || st15.Mode().Perm() != 0644 {
		t.Fatalf("expected /etc/grub.d/15_uki perm 0644, got %v (%v)", st15.Mode().Perm(), err)
	}

	// 4. Verify strict idempotency on repeated execution
	if err := CleanLiveArtifacts(root, io.Discard); err != nil {
		t.Fatalf("second CleanLiveArtifacts: %v", err)
	}
	if err := regenerateTargetInitramfs(prof, io.Discard); err != nil {
		t.Fatalf("second regenerateTargetInitramfs: %v", err)
	}
	if err := installTargetBootloader(prof, io.Discard); err != nil {
		t.Fatalf("second installTargetBootloader: %v", err)
	}
	gotPreset2, _ := os.ReadFile(filepath.Join(root, "etc/mkinitcpio.d/linux.preset"))
	gotCmd2, _ := os.ReadFile(filepath.Join(root, "etc/kernel/cmdline"))
	if string(gotPreset2) != gotPreset || string(gotCmd2) != wantExt4Cmd {
		t.Fatalf("finalizer normalization is not idempotent:\npreset2:\n%s\ncmd2: %q", string(gotPreset2), string(gotCmd2))
	}

	// 5. Verify Btrfs rootflags=subvol=@ handling and idempotency (and round-trip back to ext4)
	btrfsFstab := "UUID=b77f5000-1111-2222-3333-444455556666 / btrfs subvol=/@,defaults,compress=zstd:1 0 1\n"
	if err := os.WriteFile(filepath.Join(root, "etc/fstab"), []byte(btrfsFstab), 0644); err != nil {
		t.Fatal(err)
	}
	profBtrfs, err := DetectInstalledTarget(root, "/dev/sda", "")
	if err != nil {
		t.Fatal(err)
	}
	alignTargetKernelCmdline(profBtrfs)
	alignTargetKernelCmdline(profBtrfs) // idempotent second pass
	gotBtrfsCmd, _ := os.ReadFile(filepath.Join(root, "etc/kernel/cmdline"))
	wantBtrfsCmd := "root=UUID=b77f5000-1111-2222-3333-444455556666 zswap.enabled=0 rw rootfstype=btrfs rootflags=subvol=@\n"
	if string(gotBtrfsCmd) != wantBtrfsCmd {
		t.Fatalf("/etc/kernel/cmdline mismatch on btrfs:\ngot:  %q\nwant: %q", string(gotBtrfsCmd), wantBtrfsCmd)
	}

	// Round-trip from Btrfs cmdline (with subvol=@) to XFS must strip stale subvol=@ cleanly
	profXFS := *profBtrfs
	profXFS.RootDeviceSpec = "UUID=99990000-aaaa-bbbb-cccc-ddddeeeeffff"
	profXFS.RootFsType = "xfs"
	alignTargetKernelCmdline(&profXFS)
	gotXFSCmd, _ := os.ReadFile(filepath.Join(root, "etc/kernel/cmdline"))
	wantXFSCmd := "root=UUID=99990000-aaaa-bbbb-cccc-ddddeeeeffff zswap.enabled=0 rw rootfstype=xfs\n"
	if string(gotXFSCmd) != wantXFSCmd {
		t.Fatalf("/etc/kernel/cmdline mismatch after Btrfs->XFS transition:\ngot:  %q\nwant: %q", string(gotXFSCmd), wantXFSCmd)
	}
}

func TestUEFINVRAMStaleBootEntryPruningSafety(t *testing.T) {
	origChroot := chrootExec
	origMountedAt := efiMountedDeviceAt
	origResolveUUID := efiResolvePartUUID
	origCollectUUIDs := efiCollectPartUUIDs
	origQuery := efiBootMgrQuery
	origDelete := efiBootMgrDelete
	defer func() {
		chrootExec = origChroot
		efiMountedDeviceAt = origMountedAt
		efiResolvePartUUID = origResolveUUID
		efiCollectPartUUIDs = origCollectUUIDs
		efiBootMgrQuery = origQuery
		efiBootMgrDelete = origDelete
	}()

	const (
		newESPPartUUID      = "96de3d94-6e98-49cb-ad74-e15ef5de8186"
		dualBootESPPartUUID = "aaaa1111-2222-3333-4444-555566667777"
		staleESPPartUUID1   = "08ebbd95-d414-4e29-bc0f-b83260b973b1"
		staleESPPartUUID2   = "deadbeef-1234-5678-9abc-def012345678"
	)

	nvramSample := strings.Join([]string{
		"BootCurrent: 0002",
		"Timeout: 3 seconds",
		"BootOrder: 0004,0005,0006,0007,0008,0003,0002,0000,0001",
		"Boot0000* BootManagerMenuApp\tFvVol(7cb8bdc9-f8eb-4f34-aaea-3ee4af6516a1)/FvFile(eec25bdc-67f2-4d95-b1d5-f81b2039d11d)",
		"Boot0002* UEFI QEMU DVD-ROM QM00003 \tPciRoot(0x0)/Pci(0x1,0x1)/Ata(1,0,0)",
		// Orphaned entry from wiped GPT table (efibootmgr 18 format) -> MUST BE DELETED
		"Boot0004* arch\tHD(1,GPT," + staleESPPartUUID1 + ",0x800,0x100000)/\\EFI\\arch\\grubx64.efi",
		// Valid entry already matching the new /boot/efi PARTUUID -> MUST BE PRESERVED
		"Boot0005* arch\tHD(1,GPT," + newESPPartUUID + ",0x800,0x100000)/\\EFI\\arch\\grubx64.efi",
		// Valid dual-boot entry with same bootloader-id on a second live disk -> MUST BE PRESERVED
		"Boot0006* arch\tHD(1,GPT," + dualBootESPPartUUID + ",0x800,0x100000)/\\EFI\\arch\\grubx64.efi",
		// Different OS / bootloader-id (even if its disk was disconnected) -> MUST BE PRESERVED
		"Boot0007* Windows Boot Manager\tHD(1,GPT,12345678-1234-1234-1234-123456789abc,0x800,0x32000)/\\EFI\\Microsoft\\Boot\\bootmgfw.efi",
		"Boot0008* fedora\tHD(1,GPT,87654321-4321-4321-4321-cba987654321,0x800,0x100000)/File(\\EFI\\fedora\\shimx64.efi)",
		// Second orphaned entry for arch (efibootmgr 17 /File(...) format, hex letter) -> MUST BE DELETED
		"Boot000A  Arch\tHD(1,GPT," + staleESPPartUUID2 + ",0x800,0x100000)/File(\\EFI\\arch\\grubx64.efi)",
	}, "\n")

	root := t.TempDir()
	for _, rel := range []string{"usr/bin/grub-install", "usr/bin/grub-mkconfig"} {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}

	efiMountedDeviceAt = func(mp string) string {
		if mp == filepath.Join(root, "boot/efi") {
			return "/dev/sda1"
		}
		return ""
	}
	efiResolvePartUUID = func(dev string) string {
		if dev == "/dev/sda1" {
			return newESPPartUUID
		}
		return ""
	}
	efiCollectPartUUIDs = func() map[string]bool {
		return map[string]bool{
			newESPPartUUID:      true,
			dualBootESPPartUUID: true,
		}
	}
	efiBootMgrQuery = func(string) (string, error) {
		return nvramSample, nil
	}

	var deletedNums []string
	var events []string
	efiBootMgrDelete = func(_ string, _ io.Writer, bootNum string) error {
		deletedNums = append(deletedNums, bootNum)
		events = append(events, "delete:"+bootNum)
		return nil
	}
	chrootExec = func(rDir string, _ io.Writer, name string, _ ...string) error {
		events = append(events, "chroot:"+name)
		if name == "grub-install" {
			arch := currentEFIArchSpec()
			espDir := filepath.Join(rDir, "boot/efi/EFI/arch")
			_ = os.MkdirAll(espDir, 0755)
			_ = os.WriteFile(filepath.Join(espDir, arch.GrubBin), []byte("GRUB-EFI"), 0644)
		}
		return nil
	}

	prof := &TargetProfile{
		TargetRoot:     root,
		TargetDisk:     "/dev/sda",
		DistroID:       "arch",
		PkgManagerName: "pacman",
		IsUEFI:         true,
		RootFsType:     "ext4",
	}

	if err := installUEFIBootloader(prof, io.Discard); err != nil {
		t.Fatalf("installUEFIBootloader: %v", err)
	}

	wantDeleted := []string{"0004", "000A"}
	if !slices.Equal(deletedNums, wantDeleted) {
		t.Fatalf("stale UEFI entries deleted = %v, want %v (valid/dual-boot entries must never be touched)", deletedNums, wantDeleted)
	}
	// Deletions must happen BEFORE grub-install runs
	if len(events) < 3 || events[0] != "delete:0004" || events[1] != "delete:000A" || events[2] != "chroot:grub-install" {
		t.Fatalf("unexpected execution order (NVRAM prune must precede grub-install): %v", events)
	}
}

func TestBlock1HardeningAndKrillBootloaderFixes(t *testing.T) {
	writeTree := func(tb *testing.T, base string, files map[string]string) {
		tb.Helper()
		for rel, body := range files {
			full := filepath.Join(base, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
				tb.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0755); err != nil {
				tb.Fatal(err)
			}
		}
	}

	// 1. ResolveTargetRoot must reject symlinks pointing to "/" or critical host directories
	tmpDir := t.TempDir()
	evilRootLink := filepath.Join(tmpDir, "calamares-root-evil")
	if err := os.Symlink("/", evilRootLink); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveTargetRoot(evilRootLink); err == nil {
		t.Fatalf("ResolveTargetRoot(%q -> /) should have failed", evilRootLink)
	}
	evilEtcLink := filepath.Join(tmpDir, "calamares-root-etc")
	if err := os.Symlink("/etc", evilEtcLink); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveTargetRoot(evilEtcLink); err == nil {
		t.Fatalf("ResolveTargetRoot(%q -> /etc) should have failed", evilEtcLink)
	}

	validTarget := filepath.Join(tmpDir, "real-target")
	if err := os.MkdirAll(validTarget, 0755); err != nil {
		t.Fatal(err)
	}
	validLink := filepath.Join(tmpDir, "link-target")
	if err := os.Symlink(validTarget, validLink); err != nil {
		t.Fatal(err)
	}
	if got, err := ResolveTargetRoot(validLink); err != nil || got != validTarget {
		t.Fatalf("ResolveTargetRoot(validLink) = (%q, %v), want (%q, nil)", got, err, validTarget)
	}

	// 2. setupTargetVirtualMounts must bind /dev and apply makeRSlave BEFORE mounting devpts
	mntRoot := t.TempDir()
	var ops []string
	err := setupTargetVirtualMounts(
		mntRoot,
		func(args ...string) error {
			ops = append(ops, "mount:"+strings.Join(args, " "))
			return nil
		},
		func(dir string) error {
			ops = append(ops, "rslave:"+dir)
			return nil
		},
		func(_, dir string) error {
			ops = append(ops, "ro:"+dir)
			return nil
		},
		nil,
	)
	if err != nil {
		t.Fatalf("setupTargetVirtualMounts failed: %v", err)
	}
	devBindIdx, devRSlaveIdx, devPtsIdx := -1, -1, -1
	for i, op := range ops {
		switch {
		case strings.Contains(op, "--rbind /dev "+filepath.Join(mntRoot, "dev")):
			devBindIdx = i
		case op == "rslave:"+filepath.Join(mntRoot, "dev"):
			devRSlaveIdx = i
		case strings.HasPrefix(op, "mount:-t devpts ") && strings.HasSuffix(op, filepath.Join(mntRoot, "dev/pts")):
			devPtsIdx = i
		}
	}
	if devBindIdx < 0 || devRSlaveIdx < 0 || devPtsIdx < 0 || !(devBindIdx < devRSlaveIdx && devRSlaveIdx < devPtsIdx) {
		t.Fatalf("expected --rbind /dev < rslave:/dev < mount devpts, got ops:\n%s", strings.Join(ops, "\n"))
	}

	// 3. ValidatePlanForArch pre-wipe checks (--fstype, --swap, replace disjointness, POSIX username)
	fakeSqfs := filepath.Join(tmpDir, "filesystem.squashfs")
	if err := os.WriteFile(fakeSqfs, []byte("sqfs"), 0644); err != nil {
		t.Fatal(err)
	}
	baseValidPlan := func() *InstallPlan {
		return &InstallPlan{
			Mode:         "erase",
			Device:       "/dev/vda",
			TableType:    "gpt",
			FsType:       "ext4",
			Swap:         "none",
			UnpackSource: fakeSqfs,
			LiveMeta:     LiveMetadata{Mode: sys.ModeStandard},
			Login:        "artisan",
			Fullname:     "Artisan User",
			UserPass:     "$uperSecret1!",
		}
	}
	if err := ValidatePlanForArch(baseValidPlan(), "amd64", true); err != nil {
		t.Fatalf("valid plan rejected: %v", err)
	}

	badFs := baseValidPlan()
	badFs.FsType = "btrf"
	if err := ValidatePlanForArch(badFs, "amd64", true); err == nil {
		t.Fatal("expected invalid --fstype 'btrf' to fail pre-wipe validation")
	}

	biosF2fs := baseValidPlan()
	biosF2fs.FsType = "f2fs"
	if err := ValidatePlanForArch(biosF2fs, "amd64", false); err == nil {
		t.Fatal("expected f2fs on Legacy BIOS to fail validation")
	}

	badSwap := baseValidPlan()
	badSwap.Swap = "hibern"
	if err := ValidatePlanForArch(badSwap, "amd64", true); err == nil {
		t.Fatal("expected invalid --swap 'hibern' to fail pre-wipe validation")
	}

	dupReplace := baseValidPlan()
	dupReplace.Mode = "replace"
	dupReplace.TargetPartition = "/dev/vda2"
	dupReplace.EspPartition = "/dev/vda1"
	dupReplace.HomePartition = "/dev/vda2"
	if err := ValidatePlanForArch(dupReplace, "amd64", true); err == nil {
		t.Fatal("expected overlapping root and home partitions in replace mode to fail")
	}

	badReplaceSwap := baseValidPlan()
	badReplaceSwap.Mode = "replace"
	badReplaceSwap.TargetPartition = "/dev/vda2"
	badReplaceSwap.EspPartition = "/dev/vda1"
	badReplaceSwap.Swap = "small"
	if err := ValidatePlanForArch(badReplaceSwap, "amd64", true); err == nil {
		t.Fatal("expected partition swap 'small' in replace mode to fail")
	}

	badUser := baseValidPlan()
	badUser.Login = "../evil"
	if err := ValidatePlanForArch(badUser, "amd64", true); err == nil {
		t.Fatal("expected non-POSIX username '../evil' to fail")
	}

	badPassNL := baseValidPlan()
	badPassNL.UserPass = "pass\nroot:pwned"
	if err := ValidatePlanForArch(badPassNL, "amd64", true); err == nil {
		t.Fatal("expected newline in UserPass to fail")
	}

	// 4. checkDeviceNotInUse: /proc/mounts, /proc/swaps, and /sys/class/block/*/holders
	fakeProc := t.TempDir()
	mountsFile := filepath.Join(fakeProc, "mounts")
	swapsFile := filepath.Join(fakeProc, "swaps")
	sysBlock := filepath.Join(fakeProc, "sysblock")

	_ = os.WriteFile(mountsFile, []byte("/dev/sdaa1 /mnt/other ext4 rw 0 0\n"), 0644)
	_ = os.WriteFile(swapsFile, []byte("Filename\tType\tSize\tUsed\tPriority\n/dev/vdb2\tpartition\t2097148\t0\t-2\n"), 0644)
	if err := os.MkdirAll(filepath.Join(sysBlock, "vdc2", "holders", "dm-0"), 0755); err != nil {
		t.Fatal(err)
	}

	// /dev/sda must NOT false-positive on /dev/sdaa1
	if err := checkDeviceNotInUse("/dev/sda", mountsFile, swapsFile, sysBlock); err != nil {
		t.Fatalf("/dev/sda falsely reported busy against /dev/sdaa1: %v", err)
	}
	// /dev/vdb has active swap on /dev/vdb2
	if err := checkDeviceNotInUse("/dev/vdb", mountsFile, swapsFile, sysBlock); err == nil {
		t.Fatal("expected /dev/vdb with active swap /dev/vdb2 to fail")
	}
	// /dev/vdc has active dm-0 holder on partition vdc2
	if err := checkDeviceNotInUse("/dev/vdc", mountsFile, swapsFile, sysBlock); err == nil {
		t.Fatal("expected /dev/vdc with active holder dm-0 on vdc2 to fail")
	}

	// 5. Fedora (dnf) UEFI bootloader preserves forwarding stub and updates its UUID without grub2-mkconfig overwrite
	origChroot := chrootExec
	defer func() { chrootExec = origChroot }()

	dnfRoot := t.TempDir()
	newRootUUID := "11112222-3333-4444-5555-666677778888"
	oldStub := "search --no-floppy --fs-uuid --set=dev aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee\nset prefix=($dev)/boot/grub2\nexport $prefix\nconfigfile $prefix/grub.cfg\n"
	writeTree(t, dnfRoot, map[string]string{
		"etc/os-release":                 "ID=fedora\n",
		"etc/fstab":                      "UUID=" + newRootUUID + " / btrfs subvol=@,defaults 0 0\n",
		"usr/bin/dnf":                    "#!/bin/sh\n",
		"usr/sbin/grub2-install":         "#!/bin/sh\n",
		"usr/sbin/grub2-mkconfig":        "#!/bin/sh\n",
		"boot/efi/EFI/fedora/shimx64.efi": "SHIM",
		"boot/efi/EFI/fedora/grubx64.efi": "GRUB",
		"boot/efi/EFI/fedora/grub.cfg":   oldStub,
	})
	var dnfCalls []string
	chrootExec = func(_ string, _ io.Writer, name string, args ...string) error {
		dnfCalls = append(dnfCalls, name+" "+strings.Join(args, " "))
		return nil
	}
	dnfProf := &TargetProfile{
		TargetRoot:     dnfRoot,
		TargetDisk:     "/dev/vda",
		DistroID:       "fedora",
		PkgManagerName: "dnf",
		IsUEFI:         true,
		RootDeviceSpec: "UUID=" + newRootUUID,
		RootFsType:     "btrfs",
	}
	if err := installUEFIBootloader(dnfProf, io.Discard); err != nil {
		t.Fatalf("installUEFIBootloader(fedora): %v", err)
	}
	for _, c := range dnfCalls {
		if strings.Contains(c, "/boot/efi/EFI/fedora/grub.cfg") {
			t.Fatalf("grub2-mkconfig must NOT overwrite Fedora ESP stub: calls=%v", dnfCalls)
		}
	}
	updatedStub, err := os.ReadFile(filepath.Join(dnfRoot, "boot/efi/EFI/fedora/grub.cfg"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updatedStub), newRootUUID) ||
		!strings.Contains(string(updatedStub), "set prefix=($dev)/@/boot/grub2") ||
		!strings.Contains(string(updatedStub), "configfile $prefix/grub.cfg") {
		t.Fatalf("Fedora ESP stub was not aligned to new Btrfs UUID/prefix:\n%s", string(updatedStub))
	}

	// 6. installSystemdBootUEFI: --no-variables fallback, dual microcode, /etc/kernel/cmdline, newest kernel default, existing loader.conf update
	sdRoot := t.TempDir()
	sdUUID := "99998888-7777-6666-5555-444433332222"
	writeTree(t, sdRoot, map[string]string{
		"etc/kernel/cmdline":             "root=PARTUUID=stale quiet loglevel=3 nvidia_drm.modeset=1\n",
		"boot/amd-ucode.img":             "AMD-UCODE",
		"boot/intel-ucode.img":           "INTEL-UCODE",
		"boot/vmlinuz-6.12.4-arch1-1":    "KERNEL-6.12.4",
		"boot/initramfs-6.12.4-arch1-1.img": "INITRD-6.12.4",
		"boot/vmlinuz-6.12.11-arch1-1":   "KERNEL-6.12.11",
		"boot/initramfs-6.12.11-arch1-1.img": "INITRD-6.12.11",
		"boot/efi/loader/loader.conf":    "# preexisting bootctl config\ndefault stale.conf\ntimeout 3\n",
	})
	var bootctlCalls []string
	chrootExec = func(_ string, _ io.Writer, name string, args ...string) error {
		call := name + " " + strings.Join(args, " ")
		bootctlCalls = append(bootctlCalls, call)
		if name == "bootctl" && !slices.Contains(args, "--no-variables") {
			return fmt.Errorf("mock NVRAM read-only")
		}
		return nil
	}
	sdProf := &TargetProfile{
		TargetRoot:     sdRoot,
		DistroID:       "arch",
		PrettyName:     "Arch Linux",
		PkgManagerName: "pacman",
		IsUEFI:         true,
		RootDeviceSpec: "UUID=" + sdUUID,
		RootFsType:     "btrfs",
	}
	if err := installSystemdBootUEFI(sdProf, io.Discard); err != nil {
		t.Fatalf("installSystemdBootUEFI: %v", err)
	}
	if len(bootctlCalls) != 2 || !strings.Contains(bootctlCalls[1], "--no-variables") {
		t.Fatalf("expected bootctl --no-variables fallback, got calls: %v", bootctlCalls)
	}
	entry11, err := os.ReadFile(filepath.Join(sdRoot, "boot/efi/loader/entries/arch-6.12.11-arch1-1.conf"))
	if err != nil {
		t.Fatal(err)
	}
	entryText := string(entry11)
	if !strings.Contains(entryText, "initrd  /amd-ucode.img\ninitrd  /intel-ucode.img\ninitrd  /initramfs-6.12.11-arch1-1.img\n") {
		t.Fatalf("systemd-boot entry missing both microcode images:\n%s", entryText)
	}
	if !strings.Contains(entryText, "options root=UUID="+sdUUID+" quiet loglevel=3 nvidia_drm.modeset=1 rw rootflags=subvol=@\n") {
		t.Fatalf("systemd-boot entry did not propagate aligned /etc/kernel/cmdline options:\n%s", entryText)
	}
	loaderRaw, err := os.ReadFile(filepath.Join(sdRoot, "boot/efi/loader/loader.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(loaderRaw), "default arch-6.12.11-arch1-1.conf\n") {
		t.Fatalf("loader.conf was not updated to newest kernel default:\n%s", string(loaderRaw))
	}

	// 7. UTC timezone handling (both Etc/UTC and flat zoneinfo/UTC, never probing zoneinfo/UTC/UTC)
	tzRootEtc := t.TempDir()
	writeTree(t, tzRootEtc, map[string]string{"usr/share/zoneinfo/Etc/UTC": "TZif2..."})
	if err := configureTargetTimezone(tzRootEtc, "UTC", "UTC"); err != nil {
		t.Fatalf("configureTargetTimezone(Etc/UTC layout): %v", err)
	}
	if link, err := os.Readlink(filepath.Join(tzRootEtc, "etc/localtime")); err != nil || link != "/usr/share/zoneinfo/Etc/UTC" {
		t.Fatalf("localtime symlink = %q (%v), want /usr/share/zoneinfo/Etc/UTC", link, err)
	}

	tzRootFlat := t.TempDir()
	writeTree(t, tzRootFlat, map[string]string{"usr/share/zoneinfo/UTC": "TZif2..."})
	if err := configureTargetTimezone(tzRootFlat, "UTC", "UTC"); err != nil {
		t.Fatalf("configureTargetTimezone(flat UTC layout): %v", err)
	}
	if link, err := os.Readlink(filepath.Join(tzRootFlat, "etc/localtime")); err != nil || link != "/usr/share/zoneinfo/UTC" {
		t.Fatalf("localtime symlink = %q (%v), want /usr/share/zoneinfo/UTC", link, err)
	}
	if reg, zn := parseTimezoneSpec("UTC"); reg != "UTC" || zn != "UTC" {
		t.Fatalf("parseTimezoneSpec(UTC) = (%q, %q), want (UTC, UTC)", reg, zn)
	}
	if reg, zn := parseTimezoneSpec("Etc/UTC"); reg != "UTC" || zn != "UTC" {
		t.Fatalf("parseTimezoneSpec(Etc/UTC) = (%q, %q), want (UTC, UTC)", reg, zn)
	}
}

func TestKrillAndFinalizerDeterministicWiredNetworking(t *testing.T) {
	origChroot := chrootExec
	defer func() { chrootExec = origChroot }()

	var sysctlCalls []string
	chrootExec = func(_ string, _ io.Writer, name string, args ...string) error {
		if name == "systemctl" {
			sysctlCalls = append(sysctlCalls, strings.Join(args, " "))
		}
		return nil
	}

	writeFiles := func(t *testing.T, root string, files map[string]string) {
		t.Helper()
		for rel, content := range files {
			full := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0755); err != nil {
				t.Fatal(err)
			}
		}
	}

	// 1. Minimal systemd target without NetworkManager (e.g. Debian naked) in DHCP mode:
	//    stepNetwork + configureTargetSSHAndNetwork sanitize /etc/network/interfaces,
	//    create /etc/systemd/network/20-wired.network, and enable systemd-networkd.
	nakedTarget := t.TempDir()
	writeFiles(t, nakedTarget, map[string]string{
		"bin/systemctl":                              "#!/bin/sh\n",
		"lib/systemd/systemd":                        "#!/bin/sh\n",
		"lib/systemd/system/systemd-networkd.service": "[Unit]\n",
		"etc/network/interfaces":                     "source /etc/network/interfaces.d/*\nauto lo\niface lo inet loopback\nallow-hotplug enp0s6\niface enp0s6 inet dhcp\n",
		"etc/resolv.conf":                            "nameserver 1.1.1.1\n",
	})

	dhcpPlan := &InstallPlan{
		TargetRoot: nakedTarget,
		NetType:    "dhcp",
		LiveMeta:   LiveMetadata{Mode: sys.ModeStandard},
	}
	if err := stepNetwork(&engineCtx{plan: dhcpPlan}); err != nil {
		t.Fatalf("stepNetwork(dhcp naked): %v", err)
	}
	sysctlCalls = nil
	configureTargetSSHAndNetwork(nakedTarget, false, io.Discard)

	ifacesRaw, _ := os.ReadFile(filepath.Join(nakedTarget, "etc/network/interfaces"))
	if strings.Contains(string(ifacesRaw), "enp0s6") || !strings.Contains(string(ifacesRaw), "iface lo inet loopback") {
		t.Errorf("hardcoded enp0s6 remained in /etc/network/interfaces:\n%s", string(ifacesRaw))
	}
	wiredNet, err := os.ReadFile(filepath.Join(nakedTarget, "etc/systemd/network/20-wired.network"))
	if err != nil || !strings.Contains(string(wiredNet), "Name=en* eth*") || !strings.Contains(string(wiredNet), "DHCP=yes") {
		t.Errorf("20-wired.network missing or invalid (err=%v):\n%s", err, string(wiredNet))
	}
	if !slices.Contains(sysctlCalls, "enable systemd-networkd.service") {
		t.Errorf("expected systemctl enable systemd-networkd.service, got: %v", sysctlCalls)
	}
	resolvRaw, _ := os.ReadFile(filepath.Join(nakedTarget, "etc/resolv.conf"))
	if string(resolvRaw) != "nameserver 1.1.1.1\n" {
		t.Errorf("resolv.conf was corrupted: %q", string(resolvRaw))
	}

	// 2. Ubuntu Netplan target via Calamares finalizer (`configureTargetSSHAndNetwork` alone without stepNetwork):
	//    replaces hardcoded interface + MAC in /etc/netplan/*.yaml with generic en* / eth* DHCP match.
	ubTarget := t.TempDir()
	writeFiles(t, ubTarget, map[string]string{
		"usr/bin/systemctl":                              "#!/bin/sh\n",
		"usr/lib/systemd/systemd":                        "#!/bin/sh\n",
		"usr/lib/systemd/system/systemd-networkd.service": "[Unit]\n",
		"usr/lib/systemd/system/systemd-resolved.service": "[Unit]\n",
		"etc/netplan/00-installer-config.yaml":           "network:\n  version: 2\n  ethernets:\n    ens18:\n      dhcp4: true\n      macaddress: 52:54:00:aa:bb:cc\n",
	})
	sysctlCalls = nil
	configureTargetSSHAndNetwork(ubTarget, false, io.Discard)

	npRaw, err := os.ReadFile(filepath.Join(ubTarget, "etc/netplan/00-installer-config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(npRaw), "ens18") || strings.Contains(string(npRaw), "macaddress") ||
		!strings.Contains(string(npRaw), `"en*"`) || !strings.Contains(string(npRaw), `"eth*"`) {
		t.Errorf("netplan YAML was not sanitized properly during finalizer:\n%s", string(npRaw))
	}
	if !slices.Contains(sysctlCalls, "enable systemd-networkd.service") || !slices.Contains(sysctlCalls, "enable systemd-resolved.service") {
		t.Errorf("expected networkd and resolved enabled on Ubuntu Server target, got: %v", sysctlCalls)
	}

	// 3. Static IP in Krill on systemd-networkd AND ifupdown targets:
	//    stepNetwork sanitizes old build-host interface, writes static config, and PreserveStaticNetwork=true keeps it.
	staticIfupTarget := t.TempDir()
	writeFiles(t, staticIfupTarget, map[string]string{
		"etc/inittab":            "id:2:initdefault:\n",
		"etc/network/interfaces": "auto lo\niface lo inet loopback\nallow-hotplug enp0s6\niface enp0s6 inet dhcp\n",
	})
	staticPlan := &InstallPlan{
		TargetRoot: staticIfupTarget,
		NetType:    "static",
		NetIface:   "enp0s8",
		NetAddress: "192.168.50.10",
		NetNetmask: "255.255.255.0",
		NetGateway: "192.168.50.1",
		NetDNS:     "1.1.1.1, 8.8.8.8",
		LiveMeta:   LiveMetadata{Mode: sys.ModeStandard},
	}
	if err := stepNetwork(&engineCtx{plan: staticPlan}); err != nil {
		t.Fatalf("stepNetwork(static ifupdown): %v", err)
	}
	configureTargetSSHAndNetwork(staticIfupTarget, true, io.Discard)

	staticIfaces, _ := os.ReadFile(filepath.Join(staticIfupTarget, "etc/network/interfaces"))
	if strings.Contains(string(staticIfaces), "enp0s6") {
		t.Errorf("stale build-host enp0s6 was not removed before writing static config:\n%s", string(staticIfaces))
	}
	if !strings.Contains(string(staticIfaces), "iface enp0s8 inet static") ||
		!strings.Contains(string(staticIfaces), "address 192.168.50.10/24") {
		t.Errorf("requested static configuration for enp0s8 was lost during finalizer:\n%s", string(staticIfaces))
	}

	// 4. ValidateNetworkPlan rejects "auto" or empty interface when NetType == "static"
	if err := ValidateNetworkPlan(&InstallPlan{NetType: "static", NetIface: "auto", NetAddress: "192.168.1.10"}); err == nil {
		t.Errorf("ValidateNetworkPlan should reject placeholder 'auto' interface for static IP")
	}
}

func TestKrillDefaultHostnameEmptyPreservesTargetHostname(t *testing.T) {
	origDetectStorage := detectStorageFn
	defer func() { detectStorageFn = origDetectStorage }()
	detectStorageFn = func() ([]DiskInfo, []PartitionInfo, error) {
		return []DiskInfo{
			{Path: "/dev/vda", Name: "vda", Model: "QEMU HARDDISK", Size: "32.0G", SizeBytes: 32 * 1024 * 1024 * 1024},
		}, nil, nil
	}

	squash := filepath.Join(t.TempDir(), "filesystem.squashfs")
	if err := os.WriteFile(squash, []byte("fake-squashfs"), 0644); err != nil {
		t.Fatal(err)
	}

	m, err := newKrillModel(KrillOptions{
		SquashPath: squash,
	})
	if err != nil {
		t.Fatalf("newKrillModel: %v", err)
	}
	if got := m.userInputs[userFieldHostname].Value(); got != "" {
		t.Fatalf("expected default TUI hostname input to be empty, got %q", got)
	}

	plan, _, err := BuildUnattendedPlan(KrillOptions{
		SquashPath: squash,
		Device:     "/dev/vda",
		DryRun:     true,
	})
	if err != nil {
		t.Fatalf("BuildUnattendedPlan: %v", err)
	}
	if plan.Hostname != "" {
		t.Fatalf("expected default unattended plan Hostname to be empty, got %q", plan.Hostname)
	}

	target := t.TempDir()
	if err := os.MkdirAll(filepath.Join(target, "etc"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "etc/hostname"), []byte("naked\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := writeTargetHostname(target, plan.Hostname); err != nil {
		t.Fatalf("writeTargetHostname(empty): %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(target, "etc/hostname"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "naked\n" {
		t.Fatalf("expected unpacked /etc/hostname to remain 'naked\\n', got %q", string(raw))
	}
}

func TestCleanLiveArtifactsCasperAndIsodevice(t *testing.T) {
	target := t.TempDir()
	writeFile := func(rel, content string, perm os.FileMode) {
		t.Helper()
		full := filepath.Join(target, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), perm); err != nil {
			t.Fatal(err)
		}
	}

	writeFile("etc/sudoers.d/casper", "ubuntu ALL=(ALL) NOPASSWD: ALL\n", 0440)
	writeFile("var/lib/polkit-1/localauthority/10-vendor.d/10-live-cd.pkla", "[Live CD]\n", 0644)
	writeFile("etc/initramfs-tools/hooks/zz-eggs-casper", "#!/bin/sh\n", 0755)
	writeFile("usr/lib/systemd/system/casper-md5check.service", "[Unit]\nDescription=md5check\n", 0644)
	wantsDir := filepath.Join(target, "etc/systemd/system/multi-user.target.wants")
	if err := os.MkdirAll(wantsDir, 0755); err != nil {
		t.Fatal(err)
	}
	wantsLink := filepath.Join(wantsDir, "casper-md5check.service")
	if err := os.Symlink("/usr/lib/systemd/system/casper-md5check.service", wantsLink); err != nil {
		t.Fatal(err)
	}

	// Simulate casper-bottom/43disable_updateinitramfs diversion on /usr/sbin/update-initramfs
	writeFile("usr/sbin/update-initramfs", "#!/bin/sh\necho disabled\n", 0755)
	writeFile("usr/sbin/update-initramfs.distrib", "#!/bin/sh\necho real-update-initramfs\n", 0755)

	if err := CleanLiveArtifacts(target, io.Discard); err != nil {
		t.Fatalf("CleanLiveArtifacts: %v", err)
	}

	for _, removed := range []string{
		"etc/sudoers.d/casper",
		"var/lib/polkit-1/localauthority/10-vendor.d/10-live-cd.pkla",
		"etc/initramfs-tools/hooks/zz-eggs-casper",
		"etc/systemd/system/multi-user.target.wants/casper-md5check.service",
		"usr/sbin/update-initramfs.distrib",
	} {
		if _, err := os.Lstat(filepath.Join(target, removed)); !os.IsNotExist(err) {
			t.Errorf("expected %s to be removed by CleanLiveArtifacts", removed)
		}
	}

	restoredUpdate, err := os.ReadFile(filepath.Join(target, "usr/sbin/update-initramfs"))
	if err != nil || !strings.Contains(string(restoredUpdate), "real-update-initramfs") {
		t.Errorf("expected update-initramfs to be restored from .distrib, got %q (err=%v)", string(restoredUpdate), err)
	}

	if !IsLiveMountPoint("/isodevice") || !IsLiveMountPoint("/isodevice/isos") {
		t.Errorf("expected /isodevice to be recognized as a live mountpoint")
	}
}

func TestCleanLiveArtifactsAndUpdateInitramfsConfDebianLiveBoot(t *testing.T) {
	target := t.TempDir()
	writeFile := func(rel, content string, perm os.FileMode) {
		t.Helper()
		full := filepath.Join(target, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), perm); err != nil {
			t.Fatal(err)
		}
	}

	writeFile("etc/sudoers.d/live", "user ALL=(ALL) NOPASSWD: ALL\n", 0440)
	writeFile("etc/live/config.conf.d/zz-eggs-live.conf", "LIVE_HOSTNAME=\"colibri\"\n", 0644)
	writeFile("etc/initramfs-tools/hooks/zz-eggs-liveboot", "#!/bin/sh\n", 0755)
	writeFile("etc/initramfs-tools/conf.d/zz-eggs-live", "MODULES=most\n", 0644)

	if err := CleanLiveArtifacts(target, io.Discard); err != nil {
		t.Fatalf("CleanLiveArtifacts: %v", err)
	}

	for _, removed := range []string{
		"etc/sudoers.d/live",
		"etc/live/config.conf.d/zz-eggs-live.conf",
		"etc/live/config.conf.d",
		"etc/initramfs-tools/hooks/zz-eggs-liveboot",
		"etc/initramfs-tools/conf.d/zz-eggs-live",
	} {
		if _, err := os.Lstat(filepath.Join(target, removed)); !os.IsNotExist(err) {
			t.Errorf("expected %s to be removed by CleanLiveArtifacts", removed)
		}
	}

	// Verify regenerateDebianInitramfsTools rewrites update_initramfs=no -> yes so update-initramfs -u never no-ops
	writeFile("etc/initramfs-tools/update-initramfs.conf", "# comment\nupdate_initramfs=no\nbackup_initramfs=no\n", 0644)
	writeFile("usr/sbin/update-initramfs.orig.initramfs-tools", "#!/bin/sh\n", 0755)
	writeFile("boot/initrd.img-6.12.115+deb13.1-amd64", "initrd", 0644)

	origChrootExec := chrootExec
	defer func() { chrootExec = origChrootExec }()
	var invokedBin string
	var invokedArgs []string
	chrootExec = func(rDir string, out io.Writer, name string, args ...string) error {
		invokedBin = name
		invokedArgs = append([]string(nil), args...)
		return nil
	}

	prof := &TargetProfile{
		TargetRoot:     target,
		PkgManagerName: "apt",
	}
	if err := regenerateDebianInitramfsTools(prof, []string{"6.12.115+deb13.1-amd64"}, io.Discard); err != nil {
		t.Fatalf("regenerateDebianInitramfsTools: %v", err)
	}
	if invokedBin != "/usr/sbin/update-initramfs.orig.initramfs-tools" {
		t.Errorf("expected diverted update-initramfs.orig.initramfs-tools, got %q (%v)", invokedBin, invokedArgs)
	}
	updatedConf, err := os.ReadFile(filepath.Join(target, "etc/initramfs-tools/update-initramfs.conf"))
	if err != nil || !strings.Contains(string(updatedConf), "update_initramfs=yes") {
		t.Errorf("expected update_initramfs=yes in update-initramfs.conf, got %q (%v)", string(updatedConf), err)
	}
}
