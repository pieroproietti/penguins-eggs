package drivers

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSimulatedProfiles(t *testing.T) {
	pkgManagers := DefaultPackageManagers()
	initDrivers := DefaultInitramfsDrivers()
	archSub := linuxUnameArch(runtime.GOARCH)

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

			boot := profile.Initramfs.BootConfig("EGGS_LIVE")
			if boot.LiveDir != tc.wantLiveDir {
				t.Errorf("BootParams.LiveDir = %q, atteso %q", boot.LiveDir, tc.wantLiveDir)
			}
			if boot.SquashFSName != tc.wantSquashFS {
				t.Errorf("BootParams.SquashFSName = %q, atteso %q", boot.SquashFSName, tc.wantSquashFS)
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
