package krill

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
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
		{"auto con Calamares e Display sceglie Calamares", EngineAuto, false, true, true, EngineCalamares, false},
		{"auto senza Display ripiega su Krill", EngineAuto, false, true, false, EngineKrill, false},
		{"auto senza Calamares ripiega su Krill", EngineAuto, false, false, true, EngineKrill, false},
		{"auto con unattended forza Krill", EngineAuto, true, true, true, EngineKrill, false},
		{"krill esplicito funziona sempre", EngineKrill, false, true, true, EngineKrill, false},
		{"calamares esplicito senza display fallisce", EngineCalamares, false, true, false, "", true},
		{"calamares esplicito con unattended fallisce", EngineCalamares, true, true, true, "", true},
		{"motore invalido fallisce", InstallerEngine("foo"), false, true, true, "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SelectEngine(tc.req, tc.unattend, tc.hasCal, tc.hasDisp)
			if tc.expectErr {
				if err == nil {
					t.Fatalf("atteso errore, ottenuto %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("errore inatteso: %v", err)
			}
			if got != tc.want {
				t.Fatalf("atteso %q, ottenuto %q", tc.want, got)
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
		t.Fatalf("metadati standard inattesi: %+v", got)
	}

	if err := WriteLiveMetadata(tmp, LiveMetadata{Mode: sys.ModeClone, LiveUser: "ignored"}); err != nil {
		t.Fatalf("WriteLiveMetadata clone: %v", err)
	}
	gotClone := ReadLiveMetadata(tmp, "")
	if gotClone.Mode != sys.ModeClone || gotClone.LiveUser != "" {
		t.Fatalf("metadati clone inattesi: %+v", gotClone)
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
		t.Fatalf("atteso solo /dev/vda tra i dischi installabili, ottenuti: %+v", disks)
	}

	roots := CandidateRootPartitions(parts)
	if len(roots) != 1 || roots[0].Path != "/dev/vda3" {
		t.Fatalf("attesa solo /dev/vda3 come partizione root candidata (NTFS/EFI/live escluse), ottenute: %+v", roots)
	}

	efis := CandidateEFIPartitions(parts)
	if len(efis) != 1 || efis[0].Path != "/dev/vda1" {
		t.Fatalf("attesa /dev/vda1 come partizione ESP, ottenute: %+v", efis)
	}
}

func TestSetupCalamaresConfigStandardAndClone(t *testing.T) {
	fakeRoot := t.TempDir()
	// Simula root Debian live con systemd attivo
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

	// 1. Modalità Standard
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
		t.Fatalf("settings.conf standard dovrebbe includere users e removeuser:\n%s", string(settingsStd))
	}
	if !strings.Contains(string(settingsStd), "shellprocess@eggs-finalizer") {
		t.Fatalf("settings.conf dovrebbe usare shellprocess@eggs-finalizer:\n%s", string(settingsStd))
	}
	if strings.Contains(string(settingsStd), "krill-chroot-runner") {
		t.Fatalf("settings.conf non deve più contenere riferimenti a krill-chroot-runner:\n%s", string(settingsStd))
	}

	finalizerMod, err := os.ReadFile(filepath.Join(cfgStandard, "modules/shellprocess_eggs-finalizer.conf"))
	if err != nil {
		t.Fatalf("shellprocess_eggs-finalizer.conf mancante: %v", err)
	}
	if !strings.Contains(string(finalizerMod), "/usr/bin/eggs sysinstall --finalize --target-root @@ROOT@@") {
		t.Fatalf("comando finalizer inatteso in shellprocess_eggs-finalizer.conf:\n%s", string(finalizerMod))
	}
	if strings.Contains(string(finalizerMod), "--anonymous") {
		t.Fatalf("shellprocess_eggs-finalizer.conf non deve includere --anonymous di default:\n%s", string(finalizerMod))
	}

	// Verifica propagazione --anonymous a Calamares finalizer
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
		t.Fatalf("Calamares con Anonymous=true deve passare --anonymous al finalizer:\n%s", string(finalizerAnon))
	}
	if _, err := os.Stat(filepath.Join(cfgStandard, "krill-chroot-runner.sh")); !os.IsNotExist(err) {
		t.Fatalf("krill-chroot-runner.sh non dovrebbe più essere generato")
	}

	machineID, err := os.ReadFile(filepath.Join(cfgStandard, "modules/machineid.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(machineID), "systemd: true") {
		t.Fatalf("machineid.conf con systemd presente dovrebbe avere systemd: true:\n%s", string(machineID))
	}

	if _, err := os.Stat(filepath.Join(cfgStandard, "branding/eggs/logo.png")); err != nil {
		t.Fatalf("logo.png fallback non generato: %v", err)
	}

	// 2. Modalità Clone senza systemd (es. Devuan clone)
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
		t.Fatalf("settings.conf clone NON deve contenere users né removeuser:\n%s", string(settingsClone))
	}

	machineIDNoSysd, err := os.ReadFile(filepath.Join(cfgClone, "modules/machineid.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(machineIDNoSysd), "systemd: false") {
		t.Fatalf("machineid.conf senza systemd dovrebbe avere systemd: false:\n%s", string(machineIDNoSysd))
	}
}

func TestDetectFirstFinalizerAndCleanLiveArtifacts(t *testing.T) {
	if _, err := ResolveTargetRoot("/"); err == nil {
		t.Fatal("ResolveTargetRoot('/') deve rifiutare la root dell'host")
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

	// Simula Garuda (pacman + dracut) con fstab Btrfs e swap UUID
	_ = os.WriteFile(filepath.Join(target, "etc/os-release"), []byte("ID=garuda\nPRETTY_NAME=\"Garuda Linux\"\n"), 0644)
	_ = os.WriteFile(filepath.Join(target, "usr/bin/pacman"), []byte(""), 0755)
	_ = os.WriteFile(filepath.Join(target, "usr/bin/dracut"), []byte(""), 0755)
	fstab := "UUID=1111-2222 / btrfs subvol=/@,defaults 0 1\nUUID=aaaa-bbbb none swap sw 0 0\n"
	_ = os.WriteFile(filepath.Join(target, "etc/fstab"), []byte(fstab), 0644)

	// Verifica fallback placeholder "@@ROOT@@" -> variabile $ROOT
	t.Setenv("ROOT", target)
	resolved, err := ResolveTargetRoot("@@ROOT@@")
	if err != nil || resolved != target {
		t.Fatalf("ResolveTargetRoot(@@ROOT@@) = %q, err=%v (atteso %q)", resolved, err, target)
	}

	prof, err := DetectInstalledTarget("@@ROOT@@", "/dev/nvme0n1p2", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget: %v", err)
	}
	if prof.PkgManagerName != "pacman" || prof.InitramfsDriverName != "dracut" {
		t.Fatalf("profilo Detect-first inatteso: pkg=%s init=%s", prof.PkgManagerName, prof.InitramfsDriverName)
	}
	if prof.TargetDisk != "/dev/nvme0n1" {
		t.Fatalf("TargetDisk atteso /dev/nvme0n1, ottenuto %q", prof.TargetDisk)
	}
	if prof.RootFsType != "btrfs" || prof.SwapUUID != "aaaa-bbbb" {
		t.Fatalf("fstab parsato in modo errato: fs=%s swap=%s", prof.RootFsType, prof.SwapUUID)
	}

	// Popola artefatti live (incluso parent-id da preservare) e verifica CleanLiveArtifacts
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
			t.Fatalf("artefatto live %s non rimosso", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(target, "etc/penguins-eggs.d/parent-id")); err != nil {
		t.Fatalf("etc/penguins-eggs.d/parent-id non deve essere rimosso da CleanLiveArtifacts: %v", err)
	}

	inittabRaw, _ := os.ReadFile(filepath.Join(target, "etc/inittab"))
	if strings.Contains(string(inittabRaw), "--autologin") {
		t.Fatalf("--autologin non rimosso da /etc/inittab: %q", string(inittabRaw))
	}

	// Verifica ripristino diversione openKylin su /usr/sbin/grub-install e mirror /EFI/<vendor>/grub.cfg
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
		t.Fatalf("grub-install originale non ripristinato: %q (%v)", string(restoredGrub), err)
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
		t.Fatalf("mirror /EFI/kylin/grub.cfg mancante o errato: %q (%v)", string(mirrored), err)
	}
}

func TestSELinuxKamikazeLifecycleAndFallback(t *testing.T) {
	// 1. Sistema con SELinux attivo + selinux-autorelabel.service + GRUB (es. Fedora, RHEL, openSUSE o Debian con SELinux)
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
		t.Fatalf("SELinux target profile errato: %+v", prof.SELinux)
	}
	if !canArmSELinuxKamikaze(prof) {
		t.Fatalf("canArmSELinuxKamikaze atteso true per profilo %+v", prof)
	}

	// Fase 1: BLS disabilitato, enforcing=0 iniettato, timeout ridotto a 1s
	grubPath := filepath.Join(root, "etc/default/grub")
	enableGrubOSProber(grubPath, true)
	origTimeout := injectKamikazeGrubDefaults(grubPath)
	if origTimeout != "7" {
		t.Fatalf("origTimeout = %q, atteso \"7\"", origTimeout)
	}

	grubPhase1, err := os.ReadFile(grubPath)
	if err != nil {
		t.Fatal(err)
	}
	p1 := string(grubPhase1)
	if !strings.Contains(p1, `GRUB_CMDLINE_LINUX="enforcing=0 rhgb quiet"`) {
		t.Fatalf("GRUB_CMDLINE_LINUX Fase 1 inatteso:\n%s", p1)
	}
	if !strings.Contains(p1, "GRUB_TIMEOUT=1") || !strings.Contains(p1, "GRUB_ENABLE_BLSCFG=false") {
		t.Fatalf("parametri GRUB Fase 1 non conformi:\n%s", p1)
	}

	// Verifica anche che un host con selinux=0 esplicito in /etc/default/grub venga rispettato come disabled
	explicitDis := updateGrubCmdlineTokens(`GRUB_CMDLINE_LINUX="rhgb quiet selinux=0"`, "GRUB_CMDLINE_LINUX", []string{"enforcing=0"}, []string{"selinux=0"})
	if explicitDis != `GRUB_CMDLINE_LINUX="enforcing=0 rhgb quiet"` {
		t.Fatalf("updateGrubCmdlineTokens inatteso: %s", explicitDis)
	}

	// Fase 2: generazione script + servizio systemd Kamikaze
	if err := installKamikazeSELinuxService(prof, origTimeout, io.Discard); err != nil {
		t.Fatalf("installKamikazeSELinuxService: %v", err)
	}

	scriptBytes, err := os.ReadFile(filepath.Join(root, kamikazeScriptRel))
	if err != nil {
		t.Fatalf("script Kamikaze mancante: %v", err)
	}
	if !strings.Contains(string(scriptBytes), `EFI_ID="fedora"`) || !strings.Contains(string(scriptBytes), "GRUB_TIMEOUT=7") {
		t.Fatalf("script Kamikaze privo di EFI_ID o timeout originale:\n%s", string(scriptBytes))
	}

	unitBytes, err := os.ReadFile(filepath.Join(root, kamikazeServiceRel))
	if err != nil {
		t.Fatalf("unit Kamikaze mancante: %v", err)
	}
	if !strings.Contains(string(unitBytes), "ConditionPathExists=!/.autorelabel") {
		t.Fatalf("unit Kamikaze priva di ConditionPathExists=!/.autorelabel:\n%s", string(unitBytes))
	}
	if linkDest, err := os.Readlink(filepath.Join(root, kamikazeWantRel)); err != nil || linkDest != "/"+kamikazeServiceRel {
		t.Fatalf("symlink multi-user.target.wants non valido: dest=%q err=%v", linkDest, err)
	}

	// Esegue realmente lo script generato con binari mockati in un sandbox locale per verificare sed e rigenerazione GRUB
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
		t.Fatalf("esecuzione script Kamikaze fallita: %v (%s)", err, string(out))
	}

	grubPhase2, err := os.ReadFile(grubPath)
	if err != nil {
		t.Fatal(err)
	}
	p2 := string(grubPhase2)
	if strings.Contains(p2, "enforcing=0") || !strings.Contains(p2, `GRUB_CMDLINE_LINUX="rhgb quiet"`) || !strings.Contains(p2, "GRUB_TIMEOUT=7") {
		t.Fatalf("GRUB dopo Fase 2 non ripristinato correttamente:\n%s", p2)
	}
	callsRaw, _ := os.ReadFile(mkconfigLog)
	if !strings.Contains(string(callsRaw), "boot/grub2/grub.cfg") || !strings.Contains(string(callsRaw), "boot/efi/EFI/fedora/grub.cfg") {
		t.Fatalf("grub2-mkconfig non invocato sui percorsi attesi:\n%s", string(callsRaw))
	}
	if _, err := os.Lstat(filepath.Join(root, kamikazeWantRel)); !os.IsNotExist(err) {
		t.Fatalf("symlink multi-user.target.wants non rimosso dopo Fase 2")
	}

	// 2. Fallback sicuro su target con SELinux attivo ma privo di selinux-autorelabel.service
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
		t.Fatalf("atteso fallback senza autorelabel, ottenuto: %+v", profFallback.SELinux)
	}

	disableTargetSELinuxFallback(noRelabelRoot)
	cfgAfter, err := os.ReadFile(filepath.Join(noRelabelRoot, "etc/selinux/config"))
	if err != nil || !strings.Contains(string(cfgAfter), "SELINUX=disabled") {
		t.Fatalf("fallback /etc/selinux/config non scritto correttamente: %q (%v)", string(cfgAfter), err)
	}
	grubAfter, _ := os.ReadFile(filepath.Join(noRelabelRoot, "etc/default/grub"))
	if !strings.Contains(string(grubAfter), "selinux=0") || strings.Contains(string(grubAfter), "selinux=1") || strings.Contains(string(grubAfter), "security=selinux") {
		t.Fatalf("fallback /etc/default/grub non ripulito: %q", string(grubAfter))
	}
}

func TestGarudaDracutInCalamaresAndKrillFinalizer(t *testing.T) {
	// Simula un sistema Garuda (pacman + dracut) in cui sono presenti anche mkinitcpio e gli hook archiso
	// (scenario reale con garuda-tools/archiso), due kernel reali (linux-zen + linux-lts), una directory
	// DKMS orfana senza kernel, drop-in LUKS stantio dell'host e UUID stantii in /etc/default/grub.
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
		// Directory orfana DKMS (nessun vmlinuz/pkgbase/modules.dep) -> deve essere ignorata
		"usr/lib/modules/6.10.1-zen1-1-zen/updates/dkms/dummy.ko": "dkms",
		// Kernel 1: linux-lts
		"usr/lib/modules/6.6.65-1-lts/pkgbase": "linux-lts\n",
		"usr/lib/modules/6.6.65-1-lts/vmlinuz": "VMLINUZ-LTS",
		// Kernel 2: linux-zen (default Garuda)
		"usr/lib/modules/6.12.7-zen1-1-zen/pkgbase": "linux-zen\n",
		"usr/lib/modules/6.12.7-zen1-1-zen/vmlinuz": "VMLINUZ-ZEN",
		// Immagini initramfs stantie dell'host sorgente da rimuovere prima della rigenerazione
		"boot/initramfs-oldhost.img":            "STALE",
		"boot/initramfs-linux-zen-fallback.img": "STALE-FALLBACK",
		// SquashFS live montato da dracut dmsquash-live
		"run/initramfs/live/LiveOS/squashfs.img": "FAKE-SQUASHFS",
		// Drop-in Calamares LUKS dell'host originale (privo di /crypto_keyfile.bin sul nuovo target)
		"etc/dracut.conf.d/calamares-luks.conf": "install_items+=\" /crypto_keyfile.bin \"\n",
		// /etc/fstab Btrfs del nuovo target (senza swap) e /etc/default/grub con UUID stantii dell'host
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

	// 1. Verifica configurazione Calamares generata su Garuda:
	//    - shellprocess_eggs-finalizer.conf deve forzare `--initramfs dracut`
	//    - fstab.conf non deve usare `keyscript=/bin/cat` (specifico di Debian initramfs-tools)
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
		t.Fatalf("Calamares su Garuda deve invocare il finalizer con --initramfs dracut:\n%s", string(calFinalizer))
	}

	calFstab, err := os.ReadFile(filepath.Join(calCfgDir, "modules/fstab.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(calFstab), "keyscript=") || !strings.Contains(string(calFstab), "crypttabOptions: luks") {
		t.Fatalf("fstab.conf su dracut non deve contenere keyscript=/bin/cat:\n%s", string(calFstab))
	}

	// 2. Verifica rilevamento target e pulizia drop-in stantio in Krill / Finalizer
	prof, err := DetectInstalledTarget(target, "/dev/nvme0n1p2", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget(garuda): %v", err)
	}
	if prof.PkgManagerName != "pacman" || prof.InitramfsDriverName != "dracut" {
		t.Fatalf("DetectInstalledTarget su Garuda con mkinitcpio/archiso deve rilevare pacman+dracut, ottenuto %s+%s",
			prof.PkgManagerName, prof.InitramfsDriverName)
	}

	if err := CleanLiveArtifacts(target, io.Discard); err != nil {
		t.Fatalf("CleanLiveArtifacts: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "etc/dracut.conf.d/calamares-luks.conf")); !os.IsNotExist(err) {
		t.Fatal("calamares-luks.conf stantio doveva essere rimosso da CleanLiveArtifacts")
	}

	// Anche dopo CleanLiveArtifacts (che ha rimosso live.conf), DetectInstalledTarget deve continuare a rilevare dracut
	profAfterClean, err := DetectInstalledTarget(target, "/dev/nvme0n1p2", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget post-clean: %v", err)
	}
	if profAfterClean.InitramfsDriverName != "dracut" {
		t.Fatalf("InitramfsDriverName post-clean atteso dracut, ottenuto %q", profAfterClean.InitramfsDriverName)
	}

	// 3. Verifica esecuzione di regenerateTargetInitramfs: deve invocare SEMPRE dracut (mai mkinitcpio)
	//    per entrambi i kernel reali (linux-lts e linux-zen), ignorando la directory DKMS orfana.
	origChrootExec := chrootExec
	defer func() { chrootExec = origChrootExec }()

	var calls []string
	chrootExec = func(tRoot string, _ io.Writer, name string, args ...string) error {
		if name == "mkinitcpio" {
			t.Fatalf("ERRORE: mkinitcpio invocato su Garuda al posto di dracut (%v)", args)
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
		t.Fatalf("attese 2 invocazioni dracut (linux-lts + linux-zen), ottenute %d: %v", len(calls), calls)
	}
	wantZen := "dracut -N --no-hostonly-cmdline -f --omit dmsquash-live --add btrfs --kver 6.12.7-zen1-1-zen /boot/initramfs-linux-zen.img"
	wantLts := "dracut -N --no-hostonly-cmdline -f --omit dmsquash-live --add btrfs --kver 6.6.65-1-lts /boot/initramfs-linux-lts.img"
	if calls[0] != wantZen || calls[1] != wantLts {
		t.Fatalf("invocazioni dracut inattese:\ngot[0]:  %s\nwant[0]: %s\ngot[1]:  %s\nwant[1]: %s",
			calls[0], wantZen, calls[1], wantLts)
	}

	// Verifica copia vmlinuz-<pkgbase> e rimozione initramfs stantii
	for _, mustExist := range []string{
		"boot/vmlinuz-linux-lts",
		"boot/vmlinuz-linux-zen",
		"boot/initramfs-linux-lts.img",
		"boot/initramfs-linux-zen.img",
	} {
		if !pathExists(filepath.Join(target, mustExist)) {
			t.Errorf("file atteso in /boot mancante: %s", mustExist)
		}
	}
	for _, mustGone := range []string{
		"boot/initramfs-oldhost.img",
		"boot/initramfs-linux-zen-fallback.img",
	} {
		if pathExists(filepath.Join(target, mustGone)) {
			t.Errorf("initramfs stantio non rimosso: %s", mustGone)
		}
	}

	// 4. Verifica pulizia UUID stantii (resume= e rd.luks.uuid=) da /etc/default/grub
	grubPath := filepath.Join(target, "etc/default/grub")
	sanitizeTargetGrubCmdline(grubPath, "", false)
	cleanedGrub, _ := os.ReadFile(grubPath)
	if strings.Contains(string(cleanedGrub), "old-swap-1234") || strings.Contains(string(cleanedGrub), "old-luks-5678") {
		t.Fatalf("UUID stantii dell'host non rimossi da /etc/default/grub:\n%s", string(cleanedGrub))
	}
	if !strings.Contains(string(cleanedGrub), `GRUB_CMDLINE_LINUX_DEFAULT="quiet splash loglevel=3"`) {
		t.Fatalf("parametri GRUB validi alterati:\n%s", string(cleanedGrub))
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
		// Su runner CI containerizzati senza block device installabili saltiamo il test TUI
		if strings.Contains(err.Error(), "nessun disco") {
			t.Skipf("nessun disco rilevato nell'ambiente di test: %v", err)
		}
		t.Fatalf("newKrillModel: %v", err)
	}

	// Verifica rendering di tutte le schermate Lipgloss
	for _, st := range []krillPage{
		stateWelcome, stateLocation, stateKeyboard, stateNetwork,
		stateDisk, stateUsers, stateSummary, stateInstall,
	} {
		m.state = st
		out := m.View()
		if !strings.Contains(out, "KRILL TUI SYSTEM INSTALLER") {
			t.Fatalf("titolo mancante nello stato %d:\n%s", st, out)
		}
	}

	// Verifica avanzamento barra e completamento nello step Install
	m.state = stateInstall
	updated, _ := m.Update(krillInstallProgressMsg{Step: 3, Total: 6, Message: "Extracting SquashFS..."})
	m = updated.(krillModel)
	if m.percent != 0.5 || !strings.Contains(m.View(), "Extracting SquashFS...") {
		t.Fatalf("aggiornamento progresso TUI errato: percent=%v", m.percent)
	}

	updated, _ = m.Update(krillInstallDoneMsg{err: nil})
	m = updated.(krillModel)
	if !m.installDone || m.percent != 1.0 || !strings.Contains(m.View(), "Restart system now") {
		t.Fatalf("schermata finale Install inattesa:\n%s", m.View())
	}
}

func TestRuntimeLiveMediumDetectionInKrillAndCalamares(t *testing.T) {
	// Sistema non-live con directory vuote (/mnt, /cdrom, /run/live/medium) -> IsLiveAt == false
	nonLive := t.TempDir()
	for _, d := range []string{"mnt", "cdrom", "run/live/medium"} {
		if err := os.MkdirAll(filepath.Join(nonLive, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if IsLiveAt(nonLive) {
		t.Fatal("IsLiveAt deve essere false quando i mountpoint non contengono /.disk/info né SquashFS")
	}

	// Verifica rilevamento medium e SquashFS per dracut (/run/initramfs/live/live/filesystem.squashfs) e archiso (/run/archiso/bootmnt/live/x86_64/airootfs.sfs)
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
		t.Fatal("IsLiveAt(dracutRoot) atteso true")
	}
	gotSq, err := FindSquashfsPathAt(dracutRoot)
	if err != nil || gotSq != dracutSq {
		t.Fatalf("FindSquashfsPathAt(dracutRoot) = (%q, %v), atteso %q", gotSq, err, dracutSq)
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
		t.Fatal("IsLiveAt(archRoot) atteso true")
	}
	gotArchSq, err := FindSquashfsPathAt(archRoot)
	if err != nil || gotArchSq != archSq {
		t.Fatalf("FindSquashfsPathAt(archRoot) = (%q, %v), atteso %q", gotArchSq, err, archSq)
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

	// Simula Ubuntu 26.x con sia update-initramfs (initramfs-tools) sia dracut installati,
	// anche nel caso in cui la sessione live avesse registrato initramfs=dracut o /run/initramfs/live.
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

	// 1. Calamares non deve forzare --initramfs dracut quando update-initramfs è presente su Ubuntu/Debian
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
		t.Fatalf("Calamares su Ubuntu con update-initramfs non deve forzare --initramfs dracut:\n%s", string(calFinRaw))
	}
	calFstabRaw, err := os.ReadFile(filepath.Join(calCfg, "modules/fstab.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calFstabRaw), "keyscript=/bin/cat") {
		t.Fatalf("fstab.conf su Ubuntu con initramfs-tools deve mantenere keyscript=/bin/cat:\n%s", string(calFstabRaw))
	}

	// 2. DetectInstalledTarget (anche con explicitInitramfs="dracut") deve preferire initramfs-tools a dracut
	prof, err := detectInstalledTarget(target, "/dev/vda2", "", "dracut")
	if err != nil {
		t.Fatalf("detectInstalledTarget(ubuntu hybrid): %v", err)
	}
	if prof.InitramfsDriverName == "dracut" {
		t.Fatalf("detectInstalledTarget su Ubuntu con update-initramfs non deve scegliere dracut, ottenuto %q", prof.InitramfsDriverName)
	}

	// 3. regenerateTargetInitramfs deve eseguire depmod -a <kver> e poi update-initramfs (mai dracut)
	origChrootExec := chrootExec
	defer func() { chrootExec = origChrootExec }()

	var calls []string
	chrootExec = func(_ string, _ io.Writer, name string, args ...string) error {
		if name == "dracut" {
			t.Fatalf("ERRORE: dracut invocato su Ubuntu provvista di update-initramfs (%v)", args)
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
		t.Fatalf("chiamate chroot inattese:\ngot:  %v\nwant: %v", calls, wantCalls)
	}

	// Se /boot/initrd.img-<kver> non esiste ancora nel target, deve invocare update-initramfs -c -k <kver>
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
		t.Fatalf("chiamate chroot (create) inattese:\ngot:  %v\nwant: %v", calls, wantCreateCalls)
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

	// 1. Ubuntu/Debian priva di initramfs-tools (solo dracut) con boot GRUB e /boot/efi montato (senza BLS):
	//    deve eseguire depmod -a <kver> e dracut -f --no-uefi --omit dmsquash-live /boot/initrd.img-<kver> <kver>.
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
		t.Fatalf("Ubuntu senza initramfs-tools deve usare dracut, ottenuto %q", profUbuntuDracut.InitramfsDriverName)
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
		t.Fatalf("chiamate dracut Ubuntu GRUB inattese:\ngot:  %v\nwant: %v", calls, wantUbuntuCalls)
	}

	// 2. Fedora (dnf + dracut + GRUB, anche con /boot/loader/entries ma SENZA /boot/efi/loader/entries):
	//    deve generare /boot/initramfs-<kver>.img con --no-uefi, senza cercare /boot/efi/<machine-id>/<kver>.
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
		t.Fatalf("chiamate dracut Fedora GRUB inattese:\ngot:  %v\nwant: %v", calls, wantFedoraCalls)
	}

	// 3. openSUSE con naming /boot/initrd-<kver> preesistente in /boot -> deve rispettare il naming di /boot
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
		t.Fatalf("chiamate dracut openSUSE inattese:\ngot:  %v\nwant: %v", calls, wantSuseCalls)
	}

	// 4. Sistema dracut con layout BLS su ESP (/boot/efi/loader/entries):
	//    deve creare preventivamente /boot/efi/<machine-id>/<kver> prima dell'esecuzione di dracut.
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
				t.Fatalf("la directory BLS %s doveva esistere PRIMA dell'invocazione di dracut: %v", expectedBLSDir, statErr)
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
		t.Fatalf("chiamate dracut BLS inattese:\ngot:  %v\nwant: %v", calls, wantBLSCalls)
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
		if strings.Contains(err.Error(), "nessun disco") {
			t.Skipf("nessun disco rilevato nell'ambiente di test: %v", err)
		}
		t.Fatalf("newKrillModel: %v", err)
	}

	if m.autologin {
		t.Fatal("newKrillModel deve rispettare opts.Autologin=false")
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

	// 1. Flusso rapido "INVIO sino alla fine": 6 INVIO portano direttamente da Welcome a Summary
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
			t.Fatalf("dopo INVIO #%d stato = %d, atteso %d (errMsg=%q)", i+1, m.state, wantState, m.errMsg)
		}
	}

	// Da Summary, INVIO su "No" riporta a Welcome preservando i campi per eventuale revisione
	sendType(tea.KeyEnter)
	if m.state != stateWelcome {
		t.Fatalf("INVIO su No in Summary doveva tornare a Welcome, ottenuto %d", m.state)
	}

	// 2. Modifica completa dei campi: Keyboard (Model + Layout + Variant), Network statico, Users
	m.state = stateKeyboard
	m.kbdFocus = 0 // Model -> passa a pc104
	m.kbdModelIdx = 0
	sendType(tea.KeyRight)
	if m.kbdModelList[m.kbdModelIdx] == "pc105" && len(m.kbdModelList) > 1 {
		t.Fatal("Model tastiera non modificato con freccia destra")
	}
	sendType(tea.KeyDown) // Layout
	if m.kbdFocus != 1 {
		t.Fatalf("kbdFocus atteso 1 (Layout), ottenuto %d", m.kbdFocus)
	}
	sendType(tea.KeyDown) // Variant
	if m.kbdFocus != 2 {
		t.Fatalf("kbdFocus atteso 2 (Variant), ottenuto %d", m.kbdFocus)
	}
	m.kbdVariantIdx = indexOfStr(m.kbdVariantList, "default")
	sendType(tea.KeyRight) // nodeadkeys
	if m.kbdVariantList[m.kbdVariantIdx] != "nodeadkeys" {
		t.Fatalf("Variant attesa nodeadkeys, ottenuta %q", m.kbdVariantList[m.kbdVariantIdx])
	}
	sendType(tea.KeyEnter) // -> Network

	// Network: passa a static con IP vuoto -> INVIO deve bloccare con errore e focalizzare IP address
	if m.state != stateNetwork {
		t.Fatalf("atteso stateNetwork, ottenuto %d", m.state)
	}
	m.ifaceList = []string{"eth0", "enp0s8"}
	m.ifaceIdx = 0
	sendType(tea.KeyRight) // dhcp -> static
	if !m.netStatic {
		t.Fatal("netStatic doveva diventare true")
	}
	sendType(tea.KeyDown) // Interface
	sendType(tea.KeyRight)
	if m.ifaceList[m.ifaceIdx] != "enp0s8" {
		t.Fatalf("interfaccia attesa enp0s8, ottenuta %q", m.ifaceList[m.ifaceIdx])
	}

	m.netInputs[0].SetValue("")
	sendType(tea.KeyEnter)
	if m.state != stateNetwork || m.errMsg == "" || m.netFocus != 2 {
		t.Fatalf("rete statica senza IP doveva restare su stateNetwork con focus=2 ed errore, ottenuto state=%d focus=%d err=%q",
			m.state, m.netFocus, m.errMsg)
	}

	// Compila IP e netmask CIDR valida (/24), poi INVIO avanza subito a Disk
	sendRunes("192.168.50.10")
	sendType(tea.KeyTab) // Netmask
	m.netInputs[1].SetValue("/24")
	m.netInputs[2].SetValue("192.168.50.1")
	m.netInputs[3].SetValue("1.1.1.1")
	sendType(tea.KeyEnter)
	if m.state != stateDisk {
		t.Fatalf("rete statica valida doveva avanzare a stateDisk con 1 INVIO, ottenuto state=%d err=%q", m.state, m.errMsg)
	}

	// Disk -> Users: verifica cornice visiva "[ " / " ]", modifica username e toggle autologin
	sendType(tea.KeyEnter)
	if m.state != stateUsers {
		t.Fatalf("atteso stateUsers, ottenuto %d", m.state)
	}
	usersView := m.View()
	if !strings.Contains(usersView, "[ ") || !strings.Contains(usersView, " ]") {
		t.Fatalf("i campi testo in Users devono mostrare chiaramente i delimitatori [ ... ]:\n%s", usersView)
	}

	sendType(tea.KeyTab) // Login
	m.userInputs[userFieldLogin].SetValue("")
	sendRunes("piero")
	m.userFocus = userFieldAutologin
	sendKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}}) // toggle autologin -> true
	if !m.autologin {
		t.Fatal("Space su autologin doveva attivare il flag")
	}

	plan, err := m.buildPlan()
	if err != nil {
		t.Fatalf("buildPlan dopo modifiche interattive: %v", err)
	}
	if plan.KbdVariant != "nodeadkeys" || plan.NetType != "static" || plan.NetIface != "enp0s8" ||
		plan.NetAddress != "192.168.50.10" || plan.Login != "piero" || !plan.Autologin {
		t.Fatalf("piano generato non riflette le modifiche TUI: %+v", plan)
	}

	// 3. Verifica scrittura XKBMODEL, XKBLAYOUT e XKBVARIANT in stepKeyboard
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
		t.Fatalf("/etc/default/keyboard inatteso:\n%s", string(kbdDef))
	}
	x11Conf, err := os.ReadFile(filepath.Join(tRoot, "etc/X11/xorg.conf.d/00-keyboard.conf"))
	if err != nil || !strings.Contains(string(x11Conf), `Option "XkbVariant" "nodeadkeys"`) {
		t.Fatalf("00-keyboard.conf privo di XkbVariant:\n%s", string(x11Conf))
	}

	// 4. Verifica ValidateNetworkPlan su input invalidi
	badPlans := []*InstallPlan{
		{NetType: "static", NetIface: "eth0", NetAddress: "999.1.1.1"},
		{NetType: "static", NetIface: "eth0", NetAddress: "192.168.1.2", NetNetmask: "255.0.255.0"},
		{NetType: "static", NetIface: "eth0", NetAddress: "192.168.1.2", NetGateway: "not-an-ip"},
		{NetType: "static", NetIface: "eth0", NetAddress: "192.168.1.2", NetDNS: "bad-dns"},
	}
	for _, bp := range badPlans {
		if err := ValidateNetworkPlan(bp); err == nil {
			t.Fatalf("ValidateNetworkPlan doveva rifiutare %+v", bp)
		}
	}

	// 5. Verifica riavvio automatico abilitato di default a fine installazione
	if !m.restartEnabled || !m.restartChecked {
		t.Fatalf("restartEnabled/restartChecked devono essere true di default, ottenuto enabled=%v checked=%v",
			m.restartEnabled, m.restartChecked)
	}
	m.state = stateInstall
	updatedDone, _ := m.Update(krillInstallDoneMsg{err: nil})
	m = updatedDone.(krillModel)

	// INVIO con checkbox [x] attiva deve impostare restartNow=true
	mEnter := m
	resEnter, _ := mEnter.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !resEnter.(krillModel).restartNow {
		t.Fatal("INVIO a fine installazione con restartChecked=true di default deve attivare restartNow")
	}

	// Esc deve uscire senza riavviare anche se restartChecked=true
	mEsc := m
	resEsc, _ := mEsc.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if resEsc.(krillModel).restartNow {
		t.Fatal("Esc a fine installazione non deve forzare restartNow")
	}

	// Space disattiva la spunta, e successivo INVIO non riavvia
	sendKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	if m.restartChecked {
		t.Fatal("Space doveva disattivare restartChecked")
	}
	sendType(tea.KeyEnter)
	if m.restartNow {
		t.Fatal("INVIO con restartChecked=false non deve attivare restartNow")
	}

	// Con NoPoweroff=true devono essere entrambi disabilitati
	mNoPower, err := newKrillModel(KrillOptions{
		SquashPath: squash,
		NoPoweroff: true,
	})
	if err != nil {
		t.Fatalf("newKrillModel NoPoweroff: %v", err)
	}
	if mNoPower.restartEnabled || mNoPower.restartChecked {
		t.Fatalf("con NoPoweroff=true restartEnabled/restartChecked devono essere false, ottenuto %v/%v",
			mNoPower.restartEnabled, mNoPower.restartChecked)
	}
}

func TestSysinstallCensusNoDuplicateOrCancelledCalamaresDispatch(t *testing.T) {
	tmp := t.TempDir()

	// Isola configurazione e salvataggio locale census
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

	// 1. Calamares avviato e chiuso/annullato dall'utente (exit 0 senza eseguire --finalize):
	// NON deve inviare alcun evento sysinstall spurio col machine-id della live.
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
		t.Fatalf("RunCalamares chiusa senza --finalize non deve inviare census, ricevuti %d eventi", countAfterCancel)
	}

	// 2. DispatchSysinstallCensus senza targetRoot valida ("") non deve mai ripiegare sul machine-id live
	DispatchSysinstallCensus("", squash, "26.12.12-1613", false)
	mu.Lock()
	countEmptyRoot := len(received)
	mu.Unlock()
	if countEmptyRoot != 0 {
		t.Fatalf("DispatchSysinstallCensus(\"\") senza target montato non deve inviare census, ricevuti %d eventi", countEmptyRoot)
	}

	// 3. DispatchSysinstallCensus su target installato invia esattamente 1 evento col machine-id del target,
	// ed è idempotente se invocato due volte sullo stesso target.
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
		t.Fatalf("atteso esattamente 1 evento sysinstall, ricevuti %d: %+v", len(received), received)
	}
	wantUUID := census.DeriveUUIDFromMachineID(targetMID)
	if received[0].UUID != wantUUID {
		t.Fatalf("UUID evento = %q, atteso UUID derivato dal target %q", received[0].UUID, wantUUID)
	}
	if received[0].ParentID != parentUUID {
		t.Fatalf("ParentID = %q, atteso %q", received[0].ParentID, parentUUID)
	}
	if received[0].Action != "sysinstall" {
		t.Fatalf("Action = %q, atteso sysinstall", received[0].Action)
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
		"etc/os-release":                     "ID=alpine\nVERSION_ID=3.21.0\nPRETTY_NAME=\"Alpine Linux v3.21\"\n",
		"etc/fstab":                          "UUID=1111-2222 / btrfs subvol=/@,defaults,compress=zstd:1 0 1\nUUID=3333-4444 /boot/efi vfat defaults 0 2\n",
		"etc/inittab":                        "tty1::respawn:/sbin/getty -n -l /usr/local/sbin/eggs-autologin 38400 tty1\ntty2::respawn:/sbin/getty 38400 tty2\n",
		"etc/doas.d/99-live.conf":            "permit nopass live\n",
		"usr/local/sbin/eggs-autologin":      "#!/bin/sh\nexec /bin/login -f live\n",
		"etc/mkinitfs/mkinitfs.conf":         "features=\"ata base ide scsi usb virtio ext4 oalive\"\n",
		"etc/default/grub":                   "GRUB_TIMEOUT=2\nGRUB_CMDLINE_LINUX_DEFAULT=\"modules=sd-mod,usb-storage,ext4 quiet rootfstype=ext4\"\n",
		"sbin/apk":                           "#!/bin/sh\n",
		"sbin/mkinitfs":                      "#!/bin/sh\n",
		"sbin/rc-update":                     "#!/bin/sh\n",
		"sbin/depmod":                        "#!/bin/sh\n",
		"usr/sbin/grub-install":              "#!/bin/sh\n",
		"usr/sbin/grub-mkconfig":             "#!/bin/sh\n",
		"etc/init.d/btrfs-scan":              "#!/sbin/openrc-run\n",
		"lib/modules/" + kver + "/modules.order": "",
		"boot/vmlinuz-lts":                   "ALPINE-LTS-KERNEL",
	})

	prof, err := DetectInstalledTarget(alpRoot, "/dev/vda", "")
	if err != nil {
		t.Fatalf("DetectInstalledTarget(alpine): %v", err)
	}
	if prof.PkgManagerName != "apk" || prof.InitramfsDriverName != "alpine" || prof.RootFsType != "btrfs" {
		t.Fatalf("TargetProfile Alpine inatteso: %+v", prof)
	}

	if err := CleanLiveArtifacts(alpRoot, io.Discard); err != nil {
		t.Fatalf("CleanLiveArtifacts(alpine): %v", err)
	}
	inittabAfter, _ := os.ReadFile(filepath.Join(alpRoot, "etc/inittab"))
	if strings.Contains(string(inittabAfter), "eggs-autologin") || !strings.Contains(string(inittabAfter), "tty1::respawn:/sbin/getty 38400 tty1") {
		t.Fatalf("inittab Alpine non ripulito da eggs-autologin:\n%s", string(inittabAfter))
	}
	for _, removed := range []string{"etc/doas.d/99-live.conf", "usr/local/sbin/eggs-autologin"} {
		if pathExists(filepath.Join(alpRoot, removed)) {
			t.Errorf("artefatto live %s non rimosso", removed)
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
		t.Fatalf("mkinitfs.conf non aggiornato correttamente per Btrfs: %s", string(mkConfAfter))
	}

	wantInitCalls := []string{
		"depmod -a " + kver,
		"rc-update add btrfs-scan boot",
		"mkinitfs -o /boot/initramfs-lts " + kver,
	}
	if strings.Join(calls, "\n") != strings.Join(wantInitCalls, "\n") {
		t.Fatalf("chiamate initramfs Alpine inattese:\ngot:  %v\nwant: %v", calls, wantInitCalls)
	}

	// Verifica installazione bootloader UEFI Alpine + Btrfs (--no-nvram, --modules=btrfs zstd, bind-mount / e /etc/default/grub)
	prof.IsUEFI = true
	calls = nil
	if err := installTargetBootloader(prof, io.Discard); err != nil {
		t.Fatalf("installTargetBootloader(alpine uefi btrfs): %v", err)
	}

	grubDefAfter, _ := os.ReadFile(filepath.Join(alpRoot, "etc/default/grub"))
	for _, want := range []string{"rootfstype=btrfs", "modules=sd-mod,usb-storage,btrfs"} {
		if !strings.Contains(string(grubDefAfter), want) {
			t.Errorf("/etc/default/grub Alpine non allineato a Btrfs (manca %q):\n%s", want, string(grubDefAfter))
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
			t.Errorf("chiamata attesa %q assente in:\n%s", wantCall, joinedBootCalls)
		}
	}

	if gotUUID := parseBusyboxBlkidTag(`/dev/vda2: LABEL="root" UUID="deadbeef-1234" TYPE="btrfs"`, "UUID"); gotUUID != "deadbeef-1234" {
		t.Errorf("parseBusyboxBlkidTag UUID = %q, atteso deadbeef-1234", gotUUID)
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

	// 1. Verifica fallback Go puro su /sys/block (scenari BusyBox Alpine senza util-linux lsblk -J)
	sysRoot := t.TempDir()
	sysBlock := filepath.Join(sysRoot, "sys/block")
	procMounts := filepath.Join(sysRoot, "proc/mounts")
	writeTree(t, sysRoot, map[string]string{
		"sys/block/loop0/size":              "387072\n",
		"sys/block/loop0/ro":                "1\n",
		"sys/block/ram0/size":               "8192\n",
		"sys/block/ram0/ro":                 "0\n",
		"sys/block/sr0/size":                "501760\n",
		"sys/block/sr0/ro":                  "1\n",
		"sys/block/sda/size":                "33554432\n", // 16 GiB (512-byte sectors)
		"sys/block/sda/ro":                  "0\n",
		"sys/block/sda/device/model":        "QEMU HARDDISK   \n",
		"sys/block/sda/sda1/partition":      "1\n",
		"sys/block/sda/sda1/size":           "1048576\n", // 512 MiB
		"sys/block/sda/sda1/ro":             "0\n",
		"sys/block/sda/sda2/partition":      "2\n",
		"sys/block/sda/sda2/size":           "32501760\n", // ~15.5 GiB
		"sys/block/sda/sda2/ro":             "0\n",
		"sys/block/sdb/size":                "16777216\n", // 8 GiB live USB
		"sys/block/sdb/ro":                  "0\n",
		"sys/block/sdb/sdb1/partition":      "1\n",
		"sys/block/sdb/sdb1/size":           "16775168\n",
		"sys/block/sdb/sdb1/ro":             "0\n",
		"proc/mounts": "/dev/sr0 /lib/live/mount/medium iso9660 ro 0 0\n" +
			"/dev/sdb1 /run/live/medium vfat ro 0 0\n" +
			"/dev/loop0 /lib/live/mount/rootfs/filesystem.squashfs squashfs ro 0 0\n",
	})

	disks, parts, err := DetectStorageFromSysfs(sysBlock, procMounts)
	if err != nil {
		t.Fatalf("DetectStorageFromSysfs: %v", err)
	}
	if len(disks) != 1 || disks[0].Path != "/dev/sda" || disks[0].Model != "QEMU HARDDISK" {
		t.Fatalf("atteso solo /dev/sda (QEMU HARDDISK) tra i dischi installabili via sysfs, ottenuti: %+v", disks)
	}
	roots := CandidateRootPartitions(parts)
	if len(roots) != 1 || roots[0].Path != "/dev/sda2" {
		t.Fatalf("attesa /dev/sda2 come partizione root candidata via sysfs, ottenute: %+v", roots)
	}

	// 2. Verifica che CleanLiveArtifacts su Alpine abiliti %wheel in /etc/sudoers.d/10-installer
	// e :wheel in /etc/doas.d/wheel.conf quando i file di pacchetto hanno %wheel commentato
	alpTarget := t.TempDir()
	writeTree(t, alpTarget, map[string]string{
		"etc/group":              "root:x:0:root\nwheel:x:10:root,artisan\nartisan:x:1000:\n",
		"etc/sudoers":            "root ALL=(ALL:ALL) ALL\n# %wheel ALL=(ALL:ALL) ALL\n@includedir /etc/sudoers.d\n",
		"etc/sudoers.d/wheel":    "# %wheel ALL=(ALL:ALL) ALL\n# %wheel ALL=(ALL:ALL) NOPASSWD: ALL\n",
		"etc/sudoers.d/99-live":  "live ALL=(ALL) NOPASSWD:ALL\n%wheel ALL=(ALL) NOPASSWD:ALL\n",
		"etc/doas.d/99-live.conf": "permit nopass live\npermit nopass :wheel\n",
		"usr/bin/sudo":           "#!/bin/sh\n",
		"usr/bin/doas":           "#!/bin/sh\n",
	})
	_ = os.Chmod(filepath.Join(alpTarget, "usr/bin/sudo"), 0755)
	_ = os.Chmod(filepath.Join(alpTarget, "usr/bin/doas"), 0755)

	if err := CleanLiveArtifacts(alpTarget, io.Discard); err != nil {
		t.Fatalf("CleanLiveArtifacts(alpTarget): %v", err)
	}

	sudoDropin, err := os.ReadFile(filepath.Join(alpTarget, "etc/sudoers.d/10-installer"))
	if err != nil || !strings.Contains(string(sudoDropin), "%wheel ALL=(ALL:ALL) ALL") {
		t.Fatalf("etc/sudoers.d/10-installer mancante o privo di %%wheel: %q (%v)", string(sudoDropin), err)
	}
	doasDropin, err := os.ReadFile(filepath.Join(alpTarget, "etc/doas.d/wheel.conf"))
	if err != nil || !strings.Contains(string(doasDropin), "permit persist :wheel") {
		t.Fatalf("etc/doas.d/wheel.conf mancante o privo di :wheel: %q (%v)", string(doasDropin), err)
	}
}

func TestStepKeyboardAlpineNeverInvokesSetupKeymap(t *testing.T) {
	targetRoot := t.TempDir()

	for rel, content := range map[string]string{
		// Se setup-keymap venisse invocato (o peggio tentasse chroot), questo file non basta a fermarlo,
		// ma non montando /proc e /dev c.chroot fallirebbe o tenterebbe mount privilegiati: verifichiamo
		// che stepKeyboard completi istantaneamente in Go puro senza mai eseguire setup-keymap.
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
		t.Fatalf("etc/localtime = %q (%v), atteso /etc/zoneinfo/Europe/Rome", linkDest, lErr)
	}

	if err := stepKeyboard(ctx); err != nil {
		t.Fatalf("stepKeyboard(alpine): %v", err)
	}

	copiedBmap, err := os.ReadFile(filepath.Join(targetRoot, "etc/keymap/it-winkeys.bmap.gz"))
	if err != nil || string(copiedBmap) != "BMAP_IT_WINKEYS" {
		t.Fatalf("mappa /etc/keymap/it-winkeys.bmap.gz non copiata correttamente: %q (%v)", string(copiedBmap), err)
	}

	loadkmapConf, err := os.ReadFile(filepath.Join(targetRoot, "etc/conf.d/loadkmap"))
	if err != nil || !strings.Contains(string(loadkmapConf), "KEYMAP=/etc/keymap/it-winkeys.bmap.gz") {
		t.Fatalf("etc/conf.d/loadkmap non aggiornato: %q (%v)", string(loadkmapConf), err)
	}

	if bootLink, lErr := os.Readlink(filepath.Join(targetRoot, "etc/runlevels/boot/loadkmap")); lErr != nil || bootLink != "/etc/init.d/loadkmap" {
		t.Fatalf("symlink /etc/runlevels/boot/loadkmap mancante o errato: %q (%v)", bootLink, lErr)
	}

	if l, v := parseAlpineLoadkmapConfig(string(loadkmapConf)); l != "it" || v != "winkeys" {
		t.Fatalf("parseAlpineLoadkmapConfig = (%q, %q), atteso (it, winkeys)", l, v)
	}
}
