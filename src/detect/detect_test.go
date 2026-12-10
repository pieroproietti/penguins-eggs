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
		distro       string
		wantPkg      string
		wantInit     string
		wantLiveDir  string
		wantSquashFS string
	}{
		{
			distro:       "arch",
			wantPkg:      "pacman",
			wantInit:     "archiso",
			wantLiveDir:  "arch",
			wantSquashFS: archSub + "/airootfs.sfs",
		},
		{
			distro:       "debian",
			wantPkg:      "apt",
			wantInit:     "live-boot",
			wantLiveDir:  "live",
			wantSquashFS: "filesystem.squashfs",
		},
		{
			distro:       "devuan",
			wantPkg:      "apt",
			wantInit:     "live-boot",
			wantLiveDir:  "live",
			wantSquashFS: "filesystem.squashfs",
		},
		{
			distro:       "fedora",
			wantPkg:      "dnf",
			wantInit:     "dracut",
			wantLiveDir:  "LiveOS",
			wantSquashFS: "squashfs.img",
		},
		{
			distro:       "garuda",
			wantPkg:      "pacman",
			wantInit:     "dracut",
			wantLiveDir:  "LiveOS",
			wantSquashFS: "squashfs.img",
		},
		{
			distro:       "manjaro",
			wantPkg:      "pacman",
			wantInit:     "miso",
			wantLiveDir:  "manjaro",
			wantSquashFS: archSub + "/livefs.sfs",
		},
		{
			distro:       "openkylin",
			wantPkg:      "apt",
			wantInit:     "openkylin",
			wantLiveDir:  "live",
			wantSquashFS: "filesystem.squashfs",
		},
		{
			distro:       "opensuse",
			wantPkg:      "zypper",
			wantInit:     "dracut",
			wantLiveDir:  "LiveOS",
			wantSquashFS: "squashfs.img",
		},
		{
			distro:       "ubuntu",
			wantPkg:      "apt",
			wantInit:     "casper",
			wantLiveDir:  "casper",
			wantSquashFS: "filesystem.squashfs",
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

			boot := profile.BootConfig("EGGS_LIVE")
			if boot.LiveDir != tc.wantLiveDir {
				t.Errorf("BootParams.LiveDir = %q, atteso %q", boot.LiveDir, tc.wantLiveDir)
			}
			if boot.SquashFSName != tc.wantSquashFS {
				t.Errorf("BootParams.SquashFSName = %q, atteso %q", boot.SquashFSName, tc.wantSquashFS)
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

	boot := drv.BootConfig("EGGS_LIVE")
	if !strings.Contains(boot.KernelArgs, "cow_spacesize=2G") || !strings.Contains(boot.KernelArgs, "archisolabel=EGGS_LIVE") {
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
	boot := prof.BootConfig("EGGS_LIVE")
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
		"etc/os-release":                     "ID=arch\n",
		"usr/bin/pacman":                     "#!/bin/sh\n",
		"usr/bin/mkinitcpio":                 "#!/bin/sh\n",
		"usr/bin/dracut":                     "#!/bin/sh\n",
		"usr/lib/initcpio/hooks/archiso":     "# archiso hook\n",
		"etc/mkinitcpio.conf":                "HOOKS=(base udev autodetect)\n",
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
