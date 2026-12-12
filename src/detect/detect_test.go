package detect

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"penguins-eggs/src/sys"
)

func TestSimulatedProfiles(t *testing.T) {
	pkgManagers := DefaultPackageManagers()
	initDrivers := DefaultInitramfsDrivers()
	archSub := sys.LinuxUnameArch(runtime.GOARCH)

	cases := []struct {
		distro        string
		volID         string
		wantPkg       string
		wantInit      string
		wantLiveDir   string
		wantSquashFS  string
		wantKernelSub []string
	}{
		{
			distro:        "alpine",
			volID:         "ALPINE_3_21_0_NAKED",
			wantPkg:       "apk",
			wantInit:      "alpine",
			wantLiveDir:   "live",
			wantSquashFS:  "filesystem.squashfs",
			wantKernelSub: []string{"modules=loop,squashfs,sd-mod,usb-storage", "alpinelivelabel=ALPINE_3_21_0_NAKED", "alpinelivesquashfs=/mnt/live/filesystem.squashfs"},
		},
		{
			distro:        "arch",
			volID:         "ARCH_NAKED",
			wantPkg:       "pacman",
			wantInit:      "archiso",
			wantLiveDir:   "live",
			wantSquashFS:  archSub + "/airootfs.sfs",
			wantKernelSub: []string{"archisolabel=ARCH_NAKED", "archisobasedir=live"},
		},
		{
			distro:        "debian",
			volID:         "DEBIAN_TRIXIE_COLIBRI",
			wantPkg:       "apt",
			wantInit:      "live-boot",
			wantLiveDir:   "live",
			wantSquashFS:  "filesystem.squashfs",
			wantKernelSub: []string{"boot=live components"},
		},
		{
			distro:        "devuan",
			volID:         "DEVUAN_EXCALIBUR_COLIBRI",
			wantPkg:       "apt",
			wantInit:      "live-boot",
			wantLiveDir:   "live",
			wantSquashFS:  "filesystem.squashfs",
			wantKernelSub: []string{"boot=live components"},
		},
		{
			distro:        "fedora",
			volID:         "FEDORA_44_NAKED",
			wantPkg:       "dnf",
			wantInit:      "dracut",
			wantLiveDir:   "live",
			wantSquashFS:  "filesystem.squashfs",
			wantKernelSub: []string{"root=live:CDLABEL=FEDORA_44_NAKED", "rd.live.image", "rd.live.dir=/live", "rd.live.squashimg=filesystem.squashfs"},
		},
		{
			distro:        "garuda",
			volID:         "GARUDA_DRAGONIZED",
			wantPkg:       "pacman",
			wantInit:      "dracut",
			wantLiveDir:   "live",
			wantSquashFS:  "filesystem.squashfs",
			wantKernelSub: []string{"root=live:CDLABEL=GARUDA_DRAGONIZED", "rd.live.image", "rd.live.dir=/live", "rd.live.squashimg=filesystem.squashfs"},
		},
		{
			distro:        "manjaro",
			volID:         "MANJARO_COLIBRI",
			wantPkg:       "pacman",
			wantInit:      "miso",
			wantLiveDir:   "live",
			wantSquashFS:  archSub + "/livefs.sfs",
			wantKernelSub: []string{"misolabel=MANJARO_COLIBRI", "misobasedir=live"},
		},
		{
			distro:        "openkylin",
			volID:         "OPENKYLIN_HOST",
			wantPkg:       "apt",
			wantInit:      "openkylin",
			wantLiveDir:   "live",
			wantSquashFS:  "filesystem.squashfs",
			wantKernelSub: []string{"boot=live components"},
		},
		{
			distro:        "opensuse",
			volID:         "OPENSUSE_TUMBLEWEED_HOST",
			wantPkg:       "zypper",
			wantInit:      "dracut",
			wantLiveDir:   "live",
			wantSquashFS:  "filesystem.squashfs",
			wantKernelSub: []string{"root=live:CDLABEL=OPENSUSE_TUMBLEWEED_HOST", "rd.live.image", "rd.live.dir=/live", "rd.live.squashimg=filesystem.squashfs"},
		},
		{
			distro:        "ubuntu",
			volID:         "UBUNTU_NOBLE_COLIBRI",
			wantPkg:       "apt",
			wantInit:      "casper",
			wantLiveDir:   "casper",
			wantSquashFS:  "filesystem.squashfs",
			wantKernelSub: []string{"boot=casper"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.distro, func(t *testing.T) {
			rootDir := filepath.Join("..", "..", "testdata", "roots", tc.distro)
			profile, err := DetectProfile(rootDir, pkgManagers, initDrivers)
			if err != nil {
				t.Fatalf("DetectProfile(%s) fallito: %v", rootDir, err)
			}

			if got := profile.PkgManager.Name(); got != tc.wantPkg {
				t.Errorf("PkgManager = %q, atteso %q", got, tc.wantPkg)
			}
			if got := profile.Initramfs.Name(); got != tc.wantInit {
				t.Errorf("Initramfs = %q, atteso %q", got, tc.wantInit)
			}

			boot := profile.BootConfig(tc.volID)
			if boot.LiveDir != tc.wantLiveDir {
				t.Errorf("BootParams.LiveDir = %q, atteso %q", boot.LiveDir, tc.wantLiveDir)
			}
			if boot.SquashFSName != tc.wantSquashFS {
				t.Errorf("BootParams.SquashFSName = %q, atteso %q", boot.SquashFSName, tc.wantSquashFS)
			}
			for _, sub := range tc.wantKernelSub {
				if !strings.Contains(boot.KernelArgs, sub) {
					t.Errorf("BootParams.KernelArgs = %q, manca %q", boot.KernelArgs, sub)
				}
			}
			if strings.Contains(boot.KernelArgs, "EGGS_LIVE") {
				t.Errorf("BootParams.KernelArgs contiene label statica EGGS_LIVE: %q", boot.KernelArgs)
			}
			if tc.distro == "fedora" {
				if profile.SELinux.ConfiguredMode != SELinuxEnforcing || !profile.SELinux.HasAutorelabel {
					t.Errorf("Fedora SELinux inatteso: %+v", profile.SELinux)
				}
				if !strings.Contains(boot.KernelArgs, "selinux=0") {
					t.Errorf("Fedora BootParams.KernelArgs deve includere selinux=0, ottenuto %q", boot.KernelArgs)
				}
			} else if strings.Contains(boot.KernelArgs, "selinux=0") {
				t.Errorf("%s senza SELinux non deve iniettare selinux=0: %q", tc.distro, boot.KernelArgs)
			}
		})
	}
}

func TestArchisoBuildInjectsLiveHooksAndRestoresDropins(t *testing.T) {
	rootDir := t.TempDir()
	outDir := t.TempDir()
	outInitrd := filepath.Join(outDir, "isodir", "arch", "initramfs-linux.img")

	origConf := "MODULES=()\nHOOKS=(base udev autodetect modconf kms keyboard keymap block filesystems fsck)\n"
	if err := os.MkdirAll(filepath.Join(rootDir, "etc/mkinitcpio.conf.d"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rootDir, "usr/lib/mkinitcpio.conf.d"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, "etc/mkinitcpio.conf"), []byte(origConf), 0644); err != nil {
		t.Fatal(err)
	}
	etcDropin := filepath.Join(rootDir, "etc/mkinitcpio.conf.d/custom.conf")
	usrDropin := filepath.Join(rootDir, "usr/lib/mkinitcpio.conf.d/systemd.conf")
	if err := os.WriteFile(etcDropin, []byte("HOOKS=(base systemd autodetect)\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usrDropin, []byte("HOOKS=(base systemd)\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Popola gli hook install/runtime di mkinitcpio + mkinitcpio-archiso (omettendo consolefont per testare il filtro)
	for _, h := range []string{"archiso", "archiso_loop_mnt"} {
		p := filepath.Join(rootDir, "usr/lib/initcpio/hooks", h)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("# hook\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, h := range []string{"base", "udev", "microcode", "modconf", "kms", "archiso", "archiso_loop_mnt", "block", "filesystems", "keyboard", "keymap"} {
		p := filepath.Join(rootDir, "usr/lib/initcpio/install", h)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("# install\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	origExec := execInitramfsCmd
	defer func() { execInitramfsCmd = origExec }()

	var capturedCfg string
	execInitramfsCmd = func(rDir string, name string, args ...string) error {
		if name != "mkinitcpio" {
			t.Fatalf("binario inatteso %q, atteso mkinitcpio", name)
		}
		// Durante l'esecuzione di mkinitcpio i drop-in *.conf devono essere oscurati
		if _, err := os.Stat(etcDropin); !os.IsNotExist(err) {
			t.Errorf("drop-in %s non oscurato durante mkinitcpio", etcDropin)
		}
		if _, err := os.Stat(usrDropin); !os.IsNotExist(err) {
			t.Errorf("drop-in %s non oscurato durante mkinitcpio", usrDropin)
		}

		rawCfg, err := os.ReadFile(filepath.Join(rDir, "etc/mkinitcpio-eggs.conf"))
		if err != nil {
			t.Fatalf("mkinitcpio-eggs.conf mancante durante build: %v", err)
		}
		capturedCfg = string(rawCfg)

		// Simula la generazione in /boot/eggs-initrd.img dentro il chroot
		return os.WriteFile(filepath.Join(rDir, "boot/eggs-initrd.img"), []byte("FAKE-ARCHISO-INITRAMFS"), 0644)
	}

	drv := &ArchisoDriver{}
	if err := drv.Build(rootDir, "6.12.7-arch1-1", outInitrd); err != nil {
		t.Fatalf("ArchisoDriver.Build fallita: %v", err)
	}

	wantHooks := "HOOKS=(base udev microcode modconf kms archiso archiso_loop_mnt block filesystems keyboard keymap)"
	if !strings.Contains(capturedCfg, wantHooks) {
		t.Errorf("HOOKS generati non corretti:\ngot:\n%s\nwant substring:\n%s", capturedCfg, wantHooks)
	}
	if strings.Contains(capturedCfg, "autodetect") || strings.Contains(capturedCfg, "fsck") {
		t.Errorf("la config live non deve contenere autodetect o fsck:\n%s", capturedCfg)
	}

	// Verifica copia verso l'host fuori dal chroot
	gotImg, err := os.ReadFile(outInitrd)
	if err != nil || string(gotImg) != "FAKE-ARCHISO-INITRAMFS" {
		t.Fatalf("immagine initramfs finale non copiata correttamente: %q (%v)", string(gotImg), err)
	}

	// Verifica pulizia file temporanei e ripristino integrale di /etc/mkinitcpio.conf e dei drop-in
	if _, err := os.Stat(filepath.Join(rootDir, "etc/mkinitcpio-eggs.conf")); !os.IsNotExist(err) {
		t.Errorf("mkinitcpio-eggs.conf temporaneo non rimosso da liveroot")
	}
	if _, err := os.Stat(filepath.Join(rootDir, "boot/eggs-initrd.img")); !os.IsNotExist(err) {
		t.Errorf("boot/eggs-initrd.img temporaneo non rimosso da liveroot")
	}
	afterConf, _ := os.ReadFile(filepath.Join(rootDir, "etc/mkinitcpio.conf"))
	if string(afterConf) != origConf {
		t.Errorf("/etc/mkinitcpio.conf alterato:\ngot:  %q\nwant: %q", string(afterConf), origConf)
	}
	if _, err := os.Stat(etcDropin); err != nil {
		t.Errorf("drop-in %s non ripristinato: %v", etcDropin, err)
	}
	if _, err := os.Stat(usrDropin); err != nil {
		t.Errorf("drop-in %s non ripristinato: %v", usrDropin, err)
	}

	boot := drv.BootConfig("ARCH_DYNAMIC_HOST")
	if !strings.Contains(boot.KernelArgs, "cow_spacesize=2G") ||
		!strings.Contains(boot.KernelArgs, "archisolabel=ARCH_DYNAMIC_HOST") ||
		!strings.Contains(boot.KernelArgs, "archisobasedir=live") {
		t.Errorf("KernelArgs archiso incompleti: %q", boot.KernelArgs)
	}
}

func TestArchisoBuildFailsClearlyWhenHooksMissing(t *testing.T) {
	rootDir := t.TempDir()
	drv := &ArchisoDriver{}
	err := drv.Build(rootDir, "6.12.7-arch1-1", filepath.Join(t.TempDir(), "initrd.img"))
	if err == nil || !strings.Contains(err.Error(), "mkinitcpio-archiso") {
		t.Fatalf("atteso errore esplicito su mkinitcpio-archiso mancante, ottenuto: %v", err)
	}
}

func TestDetectSELinuxOrthogonalAcrossDistros(t *testing.T) {
	// 1. Sistema Debian/apt con SELinux attivo -> selinux=0 iniettato anche su live-boot
	debRoot := t.TempDir()
	for _, f := range []string{
		"usr/bin/apt-get",
		"usr/bin/dpkg",
		"usr/share/initramfs-tools/scripts/live",
		"usr/lib/systemd/system/selinux-autorelabel.service",
	} {
		p := filepath.Join(debRoot, f)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(""), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(debRoot, "etc/selinux"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(debRoot, "etc/selinux/config"), []byte("SELINUX=enforcing\nSELINUXTYPE=default\n"), 0644); err != nil {
		t.Fatal(err)
	}

	prof, err := DetectProfile(debRoot, DefaultPackageManagers(), DefaultInitramfsDrivers())
	if err != nil {
		t.Fatalf("DetectProfile(debian+selinux): %v", err)
	}
	if !prof.SELinux.NeedsLiveDisable() || !prof.SELinux.NeedsTargetRelabel() || !prof.SELinux.HasAutorelabel {
		t.Fatalf("stato SELinux Debian errato: %+v", prof.SELinux)
	}
	boot := prof.BootConfig("DEBIAN_SELINUX_HOST")
	if !strings.Contains(boot.KernelArgs, "boot=live") || !strings.Contains(boot.KernelArgs, "selinux=0") {
		t.Fatalf("KernelArgs Debian+SELinux atteso selinux=0: %q", boot.KernelArgs)
	}

	// 2. Layout /usr/etc/selinux/config (es. openSUSE Tumbleweed/Slowroll) + modalità permissive
	suseRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(suseRoot, "usr/etc/selinux"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(suseRoot, "usr/etc/selinux/config"), []byte("SELINUX=permissive\nSELINUXTYPE=targeted\n"), 0644); err != nil {
		t.Fatal(err)
	}
	stSuse := DetectSELinux(suseRoot)
	if !stSuse.Present || stSuse.ConfiguredMode != SELinuxPermissive || !stSuse.NeedsLiveDisable() || !stSuse.NeedsTargetRelabel() {
		t.Fatalf("stato SELinux /usr/etc errato: %+v", stSuse)
	}

	// 3. SELinux esplicitamente disabilitato -> nessun selinux=0 né relabel richiesto
	disabledRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(disabledRoot, "etc/selinux"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(disabledRoot, "etc/selinux/config"), []byte("SELINUX=disabled\n"), 0644); err != nil {
		t.Fatal(err)
	}
	stDis := DetectSELinux(disabledRoot)
	if !stDis.Present || stDis.ConfiguredMode != SELinuxDisabled || stDis.NeedsLiveDisable() || stDis.NeedsTargetRelabel() {
		t.Fatalf("stato SELinux disabled errato: %+v", stDis)
	}
}

func TestDracutPriorityOnGarudaAndDracutArchWithCoexistingMkinitcpio(t *testing.T) {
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

	// 1. Garuda Linux (pacman + dracut) anche con mkinitcpio e archiso installati (es. garuda-tools)
	garudaWithArchiso := t.TempDir()
	writeTree(t, garudaWithArchiso, map[string]string{
		"etc/os-release":                           "ID=garuda\nID_LIKE=arch\n",
		"usr/bin/pacman":                           "#!/bin/sh\n",
		"usr/bin/dracut":                           "#!/bin/sh\n",
		"usr/bin/mkinitcpio":                       "#!/bin/sh\n",
		"usr/lib/initcpio/hooks/archiso":           "# archiso hook\n",
		"usr/lib/initcpio/hooks/miso":              "# miso hook\n",
		"usr/share/libalpm/hooks/90-dracut.hook":   "[Trigger]\n",
		"usr/lib/dracut/modules.d/90dmsquash-live": "# dmsquash\n",
	})
	if !IsDracutSystem(garudaWithArchiso) {
		t.Fatal("IsDracutSystem(garudaWithArchiso) atteso true")
	}
	profGaruda, err := DetectProfile(garudaWithArchiso, DefaultPackageManagers(), DefaultInitramfsDrivers())
	if err != nil {
		t.Fatalf("DetectProfile(garudaWithArchiso): %v", err)
	}
	if profGaruda.PkgManager.Name() != "pacman" || profGaruda.Initramfs.Name() != "dracut" {
		t.Fatalf("Garuda con archiso collaterale deve usare pacman+dracut, ottenuto %s+%s",
			profGaruda.PkgManager.Name(), profGaruda.Initramfs.Name())
	}

	// 2. Arch generica configurata con dracut-hook / dracut-rebuild anche con archiso presente
	archWithDracutHook := t.TempDir()
	writeTree(t, archWithDracutHook, map[string]string{
		"etc/os-release":                                 "ID=arch\n",
		"usr/bin/pacman":                                 "#!/bin/sh\n",
		"usr/bin/dracut":                                 "#!/bin/sh\n",
		"usr/bin/mkinitcpio":                             "#!/bin/sh\n",
		"usr/lib/initcpio/hooks/archiso":                 "# archiso hook\n",
		"usr/share/libalpm/hooks/90-dracut-install.hook": "[Trigger]\n",
	})
	profArchDracut, err := DetectProfile(archWithDracutHook, DefaultPackageManagers(), DefaultInitramfsDrivers())
	if err != nil {
		t.Fatalf("DetectProfile(archWithDracutHook): %v", err)
	}
	if profArchDracut.Initramfs.Name() != "dracut" {
		t.Fatalf("Arch con 90-dracut-install.hook deve usare dracut, ottenuto %s", profArchDracut.Initramfs.Name())
	}

	// 3. Arch standard basata su mkinitcpio con dracut solo come dipendenza collaterale -> archiso
	stdArch := t.TempDir()
	writeTree(t, stdArch, map[string]string{
		"etc/os-release":                 "ID=arch\n",
		"usr/bin/pacman":                 "#!/bin/sh\n",
		"usr/bin/mkinitcpio":             "#!/bin/sh\n",
		"usr/bin/dracut":                 "#!/bin/sh\n",
		"usr/lib/initcpio/hooks/archiso": "# archiso hook\n",
		"etc/mkinitcpio.conf":            "HOOKS=(base udev autodetect)\n",
	})
	if IsDracutSystem(stdArch) {
		t.Fatal("IsDracutSystem(stdArch) atteso false quando mkinitcpio è il generatore primario")
	}
	profStdArch, err := DetectProfile(stdArch, DefaultPackageManagers(), DefaultInitramfsDrivers())
	if err != nil {
		t.Fatalf("DetectProfile(stdArch): %v", err)
	}
	if profStdArch.Initramfs.Name() != "archiso" {
		t.Fatalf("Arch standard con mkinitcpio deve usare archiso, ottenuto %s", profStdArch.Initramfs.Name())
	}
}

func TestAlpineProfileAndDynamicKernelArgs(t *testing.T) {
	alpineRoot := t.TempDir()
	for _, f := range []string{"etc/os-release", "sbin/apk", "sbin/mkinitfs"} {
		full := filepath.Join(alpineRoot, f)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		content := "#!/bin/sh\n"
		if f == "etc/os-release" {
			content = "ID=alpine\nVERSION_ID=3.21.0\n"
		}
		if err := os.WriteFile(full, []byte(content), 0755); err != nil {
			t.Fatal(err)
		}
	}

	prof, err := DetectProfile(alpineRoot, DefaultPackageManagers(), DefaultInitramfsDrivers())
	if err != nil {
		t.Fatalf("DetectProfile(alpine): %v", err)
	}
	if prof.PkgManager.Name() != "apk" || prof.Initramfs.Name() != "alpine" {
		t.Fatalf("profilo Alpine inatteso: %s + %s", prof.PkgManager.Name(), prof.Initramfs.Name())
	}

	boot := prof.BootConfig("ALPINE_3_21_0_ALPINELIVE")
	if boot.LiveDir != "live" || boot.SquashFSName != "filesystem.squashfs" {
		t.Fatalf("BootParams Alpine inattesi: %+v", boot)
	}
	for _, want := range []string{
		"alpinelivelabel=ALPINE_3_21_0_ALPINELIVE",
		"alpinelivesquashfs=/mnt/live/filesystem.squashfs",
	} {
		if !strings.Contains(boot.KernelArgs, want) {
			t.Errorf("KernelArgs Alpine privi di %q: %q", want, boot.KernelArgs)
		}
	}
}

func TestInitramfsToolsPriorityOverDracutOnDebianUbuntuDevuan(t *testing.T) {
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

	// 1. Ubuntu 26.x ibrida con update-initramfs + casper + dracut (e anche live.conf con initramfs=dracut):
	//    deve preferire initramfs-tools (casper) e mai considerare il sistema come dracut primario.
	ubuntuHybrid := t.TempDir()
	writeTree(t, ubuntuHybrid, map[string]string{
		"etc/os-release":                           "ID=ubuntu\nID_LIKE=debian\nVERSION_ID=\"26.04\"\n",
		"usr/bin/apt-get":                          "#!/bin/sh\n",
		"usr/sbin/update-initramfs":                "#!/bin/sh\n",
		"usr/bin/dracut":                           "#!/bin/sh\n",
		"usr/lib/dracut/modules.d/90dmsquash-live": "# dmsquash\n",
		"usr/share/initramfs-tools/scripts/casper": "# casper\n",
		"etc/penguins-eggs.d/live.conf":            "mode=standard\ninitramfs=dracut\n",
	})
	if !PrefersInitramfsTools(ubuntuHybrid) {
		t.Fatal("PrefersInitramfsTools(ubuntuHybrid) atteso true")
	}
	if IsDracutSystem(ubuntuHybrid) {
		t.Fatal("IsDracutSystem(ubuntuHybrid) atteso false quando update-initramfs è presente")
	}
	profUbuntu, err := DetectProfile(ubuntuHybrid, DefaultPackageManagers(), DefaultInitramfsDrivers())
	if err != nil {
		t.Fatalf("DetectProfile(ubuntuHybrid): %v", err)
	}
	if profUbuntu.PkgManager.Name() != "apt" || profUbuntu.Initramfs.Name() != "casper" {
		t.Fatalf("Ubuntu ibrida con update-initramfs+dracut deve usare apt+casper, ottenuto %s+%s",
			profUbuntu.PkgManager.Name(), profUbuntu.Initramfs.Name())
	}

	// 2. Ubuntu 26.x / Debian vergine con update-initramfs + dracut ma senza casper/live-boot ancora installati:
	//    DracutDriver.Detect deve restituire false per non scavalcare initramfs-tools.
	ubuntuVirginHybrid := t.TempDir()
	writeTree(t, ubuntuVirginHybrid, map[string]string{
		"etc/os-release":            "ID=ubuntu\nID_LIKE=debian\n",
		"usr/bin/apt-get":           "#!/bin/sh\n",
		"usr/sbin/update-initramfs": "#!/bin/sh\n",
		"usr/bin/dracut":            "#!/bin/sh\n",
	})
	if (&DracutDriver{}).Detect(ubuntuVirginHybrid) {
		t.Fatal("DracutDriver.Detect(ubuntuVirginHybrid) atteso false quando update-initramfs è presente")
	}
	if drv, err := DetectInitramfsDriver(ubuntuVirginHybrid, DefaultInitramfsDrivers()); err == nil {
		t.Fatalf("DetectInitramfsDriver su Ubuntu vergine senza casper non deve scegliere %q", drv.Name())
	}

	// 3. Debian / Devuan con update-initramfs + live-boot + dracut -> live-boot
	for _, distroID := range []string{"debian", "devuan"} {
		debHybrid := t.TempDir()
		writeTree(t, debHybrid, map[string]string{
			"etc/os-release":                         "ID=" + distroID + "\nID_LIKE=debian\n",
			"usr/bin/apt-get":                        "#!/bin/sh\n",
			"usr/sbin/update-initramfs":              "#!/bin/sh\n",
			"usr/bin/dracut":                         "#!/bin/sh\n",
			"usr/share/initramfs-tools/scripts/live": "# live-boot\n",
		})
		if IsDracutSystem(debHybrid) {
			t.Fatalf("IsDracutSystem(%s ibrida) atteso false", distroID)
		}
		profDeb, err := DetectProfile(debHybrid, DefaultPackageManagers(), DefaultInitramfsDrivers())
		if err != nil {
			t.Fatalf("DetectProfile(%s ibrida): %v", distroID, err)
		}
		if profDeb.Initramfs.Name() != "live-boot" {
			t.Fatalf("%s ibrida con update-initramfs+dracut deve usare live-boot, ottenuto %s", distroID, profDeb.Initramfs.Name())
		}
	}

	// 4. Ubuntu / Debian priva di update-initramfs (initramfs-tools assente, solo dracut) -> fallback su dracut
	ubuntuPureDracut := t.TempDir()
	writeTree(t, ubuntuPureDracut, map[string]string{
		"etc/os-release":  "ID=ubuntu\nID_LIKE=debian\nVERSION_ID=\"26.04\"\n",
		"usr/bin/apt-get": "#!/bin/sh\n",
		"usr/bin/dracut":  "#!/bin/sh\n",
	})
	if PrefersInitramfsTools(ubuntuPureDracut) {
		t.Fatal("PrefersInitramfsTools(ubuntuPureDracut) atteso false quando initramfs-tools non è installato")
	}
	if !IsDracutSystem(ubuntuPureDracut) {
		t.Fatal("IsDracutSystem(ubuntuPureDracut) atteso true in assenza di initramfs-tools")
	}
	profPureDracut, err := DetectProfile(ubuntuPureDracut, DefaultPackageManagers(), DefaultInitramfsDrivers())
	if err != nil {
		t.Fatalf("DetectProfile(ubuntuPureDracut): %v", err)
	}
	if profPureDracut.PkgManager.Name() != "apt" || profPureDracut.Initramfs.Name() != "dracut" {
		t.Fatalf("Ubuntu priva di initramfs-tools deve ripiegare su apt+dracut, ottenuto %s+%s",
			profPureDracut.PkgManager.Name(), profPureDracut.Initramfs.Name())
	}
}

func TestOpenKylinBuildEnforcesBusyboxAndMostModulesDropin(t *testing.T) {
	rootDir := t.TempDir()
	outInitrd := filepath.Join(t.TempDir(), "isodir", "live", "initrd.img")

	mkinitramfsBin := filepath.Join(rootDir, "usr/sbin/mkinitramfs")
	if err := os.MkdirAll(filepath.Dir(mkinitramfsBin), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mkinitramfsBin, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}

	origExec := execInitramfsCmd
	defer func() { execInitramfsCmd = origExec }()

	var capturedDropin, capturedModules string
	execInitramfsCmd = func(rDir string, name string, args ...string) error {
		if name != "mkinitramfs" {
			t.Fatalf("binario inatteso %q, atteso mkinitramfs", name)
		}
		rawDropin, err := os.ReadFile(filepath.Join(rDir, "etc/initramfs-tools/conf.d/zz-eggs-live"))
		if err != nil {
			t.Fatalf("drop-in zz-eggs-live mancante durante mkinitramfs: %v", err)
		}
		capturedDropin = string(rawDropin)

		rawMods, err := os.ReadFile(filepath.Join(rDir, "etc/initramfs-tools/modules"))
		if err != nil {
			t.Fatalf("etc/initramfs-tools/modules mancante: %v", err)
		}
		capturedModules = string(rawMods)

		return os.WriteFile(filepath.Join(rDir, "boot/eggs-initrd.img"), []byte("FAKE-KYLIN-INITRD"), 0644)
	}

	drv := &OpenKylinDriver{}
	if err := drv.Build(rootDir, "6.6.0-kylin", outInitrd); err != nil {
		t.Fatalf("OpenKylinDriver.Build fallita: %v", err)
	}

	for _, want := range []string{"MODULES=most", "BUSYBOX=y", "RESUME=none"} {
		if !strings.Contains(capturedDropin, want) {
			t.Errorf("zz-eggs-live privo di %q:\n%s", want, capturedDropin)
		}
	}
	for _, mod := range []string{"virtio_blk", "virtio_scsi", "sr_mod", "cdrom", "loop", "squashfs", "isofs", "overlay"} {
		if !strings.Contains(capturedModules, mod) {
			t.Errorf("initramfs-tools/modules privo di %q:\n%s", mod, capturedModules)
		}
	}

	// Il drop-in temporaneo zz-eggs-live deve essere rimosso dopo la build
	if _, err := os.Stat(filepath.Join(rootDir, "etc/initramfs-tools/conf.d/zz-eggs-live")); !os.IsNotExist(err) {
		t.Errorf("zz-eggs-live non rimosso da liveroot dopo Build")
	}
}

func TestAlpineDriverBuildOASidecarAndCleanup(t *testing.T) {
	rootDir := t.TempDir()
	outInitrd := filepath.Join(t.TempDir(), "isodir", "live", "initrd.img")

	origInit := "#!/bin/sh\necho 'Alpine upstream init'\nrecovery_shell() {\n    echo 'dropping to emergency shell'\n    /bin/sh\n}\n"
	origMkinitfsConf := "features=\"ata base ide scsi usb virtio ext4\"\n"

	files := map[string]string{
		"sbin/mkinitfs":                           "#!/bin/sh\n",
		"usr/share/mkinitfs/initramfs-init":       origInit,
		"etc/mkinitfs/mkinitfs.conf":              origMkinitfsConf,
		"etc/mkinitfs/features.d/base.files":      "/bin/busybox\n",
		"etc/mkinitfs/features.d/virtio.modules":  "kernel/drivers/virtio\n",
		"etc/mkinitfs/features.d/squashfs.modules": "kernel/fs/squashfs\n",
		"etc/mkinitfs/features.d/ext4.modules":    "kernel/fs/ext4\n",
		"etc/mkinitfs/features.d/btrfs.modules":   "kernel/fs/btrfs\n",
	}
	for rel, content := range files {
		full := filepath.Join(rootDir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0755); err != nil {
			t.Fatal(err)
		}
	}

	origExec := execInitramfsCmd
	defer func() { execInitramfsCmd = origExec }()

	var capturedInit, capturedLiveConf, capturedOAMods string
	var capturedArgs []string
	execInitramfsCmd = func(rDir string, name string, args ...string) error {
		if name != "mkinitfs" {
			t.Fatalf("binario inatteso %q, atteso mkinitfs", name)
		}
		capturedArgs = append([]string{}, args...)

		rawCustomInit, err := os.ReadFile(filepath.Join(rDir, "tmp/initramfs-penguins-eggs-init"))
		if err != nil {
			t.Fatalf("custom init OA-SIDECAR mancante durante mkinitfs: %v", err)
		}
		capturedInit = string(rawCustomInit)

		rawLiveConf, err := os.ReadFile(filepath.Join(rDir, "etc/mkinitfs/eggs-live.conf"))
		if err != nil {
			t.Fatalf("eggs-live.conf mancante durante mkinitfs: %v", err)
		}
		capturedLiveConf = string(rawLiveConf)

		rawMods, err := os.ReadFile(filepath.Join(rDir, "etc/mkinitfs/features.d/oalive.modules"))
		if err != nil {
			t.Fatalf("oalive.modules mancante durante mkinitfs: %v", err)
		}
		capturedOAMods = string(rawMods)

		return os.WriteFile(filepath.Join(rDir, "boot/eggs-initrd.img"), []byte("FAKE-ALPINE-INITRD"), 0644)
	}

	drv := &AlpineDriver{}
	if err := drv.Build(rootDir, "6.12.13-0-lts", outInitrd); err != nil {
		t.Fatalf("AlpineDriver.Build fallita: %v", err)
	}

	wantArgs := "-i /tmp/initramfs-penguins-eggs-init -c /etc/mkinitfs/eggs-live.conf -o /boot/eggs-initrd.img 6.12.13-0-lts"
	if strings.Join(capturedArgs, " ") != wantArgs {
		t.Fatalf("argomenti mkinitfs = %q, atteso %q", strings.Join(capturedArgs, " "), wantArgs)
	}

	for _, want := range []string{"[OA-SIDECAR]", "virtio_pci", "modalias", "alpinelivelabel=*", "/sysroot/lib/live/mount", "switch_root -c /dev/console /sysroot /sbin/init"} {
		if !strings.Contains(capturedInit, want) {
			t.Errorf("custom init OA-SIDECAR privo di %q:\n%s", want, capturedInit)
		}
	}
	for _, feat := range []string{"base", "virtio", "ext4", "btrfs", "squashfs", "oalive"} {
		if !strings.Contains(capturedLiveConf, feat) {
			t.Errorf("eggs-live.conf privo della feature %q: %s", feat, capturedLiveConf)
		}
	}
	for _, mod := range []string{"kernel/fs/isofs", "kernel/fs/squashfs", "kernel/fs/overlayfs", "kernel/fs/loop"} {
		if !strings.Contains(capturedOAMods, mod) {
			t.Errorf("oalive.modules privo di %q: %s", mod, capturedOAMods)
		}
	}

	// Verifica isolamento: initramfs-init e mkinitfs.conf originali intatti e tutti i temporanei rimossi
	afterInit, _ := os.ReadFile(filepath.Join(rootDir, "usr/share/mkinitfs/initramfs-init"))
	if string(afterInit) != origInit {
		t.Errorf("initramfs-init originale modificato su disco!")
	}
	afterConf, _ := os.ReadFile(filepath.Join(rootDir, "etc/mkinitfs/mkinitfs.conf"))
	if string(afterConf) != origMkinitfsConf {
		t.Errorf("mkinitfs.conf originale modificato su disco!")
	}
	for _, tmpRel := range []string{
		"tmp/initramfs-penguins-eggs-init",
		"etc/mkinitfs/eggs-live.conf",
		"etc/mkinitfs/features.d/oalive.modules",
		"boot/eggs-initrd.img",
	} {
		if _, err := os.Stat(filepath.Join(rootDir, tmpRel)); !os.IsNotExist(err) {
			t.Errorf("file temporaneo %s non rimosso dopo AlpineDriver.Build", tmpRel)
		}
	}
}
