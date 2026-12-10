package sysinstall

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"penguins-eggs/src/system"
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

	if err := WriteLiveMetadata(tmp, LiveMetadata{Mode: system.ModeStandard, LiveUser: "live"}); err != nil {
		t.Fatalf("WriteLiveMetadata standard: %v", err)
	}
	got := ReadLiveMetadata(tmp, "")
	if got.Mode != system.ModeStandard || got.LiveUser != "live" {
		t.Fatalf("metadati standard inattesi: %+v", got)
	}

	if err := WriteLiveMetadata(tmp, LiveMetadata{Mode: system.ModeClone, LiveUser: "ignored"}); err != nil {
		t.Fatalf("WriteLiveMetadata clone: %v", err)
	}
	gotClone := ReadLiveMetadata(tmp, "")
	if gotClone.Mode != system.ModeClone || gotClone.LiveUser != "" {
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
	if err := WriteLiveMetadata(fakeRoot, LiveMetadata{Mode: system.ModeStandard, LiveUser: "live"}); err != nil {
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
	if err := WriteLiveMetadata(fakeRoot, LiveMetadata{Mode: system.ModeClone}); err != nil {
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

	// Popola artefatti live e verifica CleanLiveArtifacts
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
