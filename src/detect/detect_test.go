package detect

import (
	"fmt"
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
			wantKernelSub: []string{"root=live:CDLABEL=FEDORA_44_NAKED", "rd.live.image", "rd.live.dir=live", "rd.live.squashimg=filesystem.squashfs", "rd.live.overlay.overlayfs=1"},
		},
		{
			distro:        "garuda",
			volID:         "GARUDA_DRAGONIZED",
			wantPkg:       "pacman",
			wantInit:      "dracut",
			wantLiveDir:   "live",
			wantSquashFS:  "filesystem.squashfs",
			wantKernelSub: []string{"root=live:CDLABEL=GARUDA_DRAGONIZED", "rd.live.image", "rd.live.dir=live", "rd.live.squashimg=filesystem.squashfs", "rd.live.overlay.overlayfs=1"},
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
			wantKernelSub: []string{"root=live:CDLABEL=OPENSUSE_TUMBLEWEED_HOST", "rd.live.image", "rd.live.dir=live", "rd.live.squashimg=filesystem.squashfs", "rd.live.overlay.overlayfs=1"},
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
				t.Fatalf("DetectProfile(%s) failed: %v", rootDir, err)
			}

			if got := profile.PkgManager.Name(); got != tc.wantPkg {
				t.Errorf("PkgManager = %q, expected %q", got, tc.wantPkg)
			}
			if got := profile.Initramfs.Name(); got != tc.wantInit {
				t.Errorf("Initramfs = %q, expected %q", got, tc.wantInit)
			}

			boot := profile.BootConfig(tc.volID)
			if boot.LiveDir != tc.wantLiveDir {
				t.Errorf("BootParams.LiveDir = %q, expected %q", boot.LiveDir, tc.wantLiveDir)
			}
			if boot.SquashFSName != tc.wantSquashFS {
				t.Errorf("BootParams.SquashFSName = %q, expected %q", boot.SquashFSName, tc.wantSquashFS)
			}
			for _, sub := range tc.wantKernelSub {
				if !strings.Contains(boot.KernelArgs, sub) {
					t.Errorf("BootParams.KernelArgs = %q, missing %q", boot.KernelArgs, sub)
				}
			}
			if strings.Contains(boot.KernelArgs, "EGGS_LIVE") {
				t.Errorf("BootParams.KernelArgs contains static label EGGS_LIVE: %q", boot.KernelArgs)
			}
			if tc.distro == "fedora" {
				if profile.SELinux.ConfiguredMode != SELinuxEnforcing || !profile.SELinux.HasAutorelabel {
					t.Errorf("unexpected Fedora SELinux state: %+v", profile.SELinux)
				}
				if !strings.Contains(boot.KernelArgs, "selinux=0") {
					t.Errorf("Fedora BootParams.KernelArgs must include selinux=0, got %q", boot.KernelArgs)
				}
			} else if strings.Contains(boot.KernelArgs, "selinux=0") {
				t.Errorf("%s without SELinux must not inject selinux=0: %q", tc.distro, boot.KernelArgs)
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

	// Populate mkinitcpio + mkinitcpio-archiso install/runtime hooks (omitting consolefont to test filtering)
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
			t.Fatalf("unexpected binary %q, expected mkinitcpio", name)
		}
		// During mkinitcpio execution, *.conf drop-ins must be stashed
		if _, err := os.Stat(etcDropin); !os.IsNotExist(err) {
			t.Errorf("drop-in %s not stashed during mkinitcpio", etcDropin)
		}
		if _, err := os.Stat(usrDropin); !os.IsNotExist(err) {
			t.Errorf("drop-in %s not stashed during mkinitcpio", usrDropin)
		}

		rawCfg, err := os.ReadFile(filepath.Join(rDir, "etc/mkinitcpio-eggs.conf"))
		if err != nil {
			t.Fatalf("mkinitcpio-eggs.conf missing during build: %v", err)
		}
		capturedCfg = string(rawCfg)

		// Simulate generation at /boot/eggs-initrd.img inside the chroot
		return os.WriteFile(filepath.Join(rDir, "boot/eggs-initrd.img"), []byte("FAKE-ARCHISO-INITRAMFS"), 0644)
	}

	drv := &ArchisoDriver{}
	if err := drv.Build(rootDir, "6.12.7-arch1-1", outInitrd); err != nil {
		t.Fatalf("ArchisoDriver.Build failed: %v", err)
	}

	wantHooks := "HOOKS=(base udev microcode modconf kms archiso archiso_loop_mnt block filesystems keyboard keymap)"
	if !strings.Contains(capturedCfg, wantHooks) {
		t.Errorf("incorrect generated HOOKS:\ngot:\n%s\nwant substring:\n%s", capturedCfg, wantHooks)
	}
	if strings.Contains(capturedCfg, "autodetect") || strings.Contains(capturedCfg, "fsck") {
		t.Errorf("live config must not contain autodetect or fsck:\n%s", capturedCfg)
	}

	// Verify copy to host outside the chroot
	gotImg, err := os.ReadFile(outInitrd)
	if err != nil || string(gotImg) != "FAKE-ARCHISO-INITRAMFS" {
		t.Fatalf("final initramfs image not copied properly: %q (%v)", string(gotImg), err)
	}

	// Verify cleanup of temporary files and full restoration of /etc/mkinitcpio.conf and drop-ins
	if _, err := os.Stat(filepath.Join(rootDir, "etc/mkinitcpio-eggs.conf")); !os.IsNotExist(err) {
		t.Errorf("temporary mkinitcpio-eggs.conf not removed from liveroot")
	}
	if _, err := os.Stat(filepath.Join(rootDir, "boot/eggs-initrd.img")); !os.IsNotExist(err) {
		t.Errorf("temporary boot/eggs-initrd.img not removed from liveroot")
	}
	afterConf, _ := os.ReadFile(filepath.Join(rootDir, "etc/mkinitcpio.conf"))
	if string(afterConf) != origConf {
		t.Errorf("/etc/mkinitcpio.conf modified:\ngot:  %q\nwant: %q", string(afterConf), origConf)
	}
	if _, err := os.Stat(etcDropin); err != nil {
		t.Errorf("drop-in %s not restored: %v", etcDropin, err)
	}
	if _, err := os.Stat(usrDropin); err != nil {
		t.Errorf("drop-in %s not restored: %v", usrDropin, err)
	}

	boot := drv.BootConfig("ARCH_DYNAMIC_HOST")
	if !strings.Contains(boot.KernelArgs, "cow_spacesize=2G") ||
		!strings.Contains(boot.KernelArgs, "archisolabel=ARCH_DYNAMIC_HOST") ||
		!strings.Contains(boot.KernelArgs, "archisobasedir=live") {
		t.Errorf("incomplete archiso KernelArgs: %q", boot.KernelArgs)
	}
}

func TestArchisoBuildFailsClearlyWhenHooksMissing(t *testing.T) {
	rootDir := t.TempDir()
	drv := &ArchisoDriver{}
	err := drv.Build(rootDir, "6.12.7-arch1-1", filepath.Join(t.TempDir(), "initrd.img"))
	if err == nil || !strings.Contains(err.Error(), "mkinitcpio-archiso") {
		t.Fatalf("expected explicit error about missing mkinitcpio-archiso, got: %v", err)
	}
}

func TestDetectSELinuxOrthogonalAcrossDistros(t *testing.T) {
	// 1. Debian/apt system with active SELinux -> selinux=0 injected even on live-boot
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
		t.Fatalf("incorrect Debian SELinux state: %+v", prof.SELinux)
	}
	boot := prof.BootConfig("DEBIAN_SELINUX_HOST")
	if !strings.Contains(boot.KernelArgs, "boot=live") || !strings.Contains(boot.KernelArgs, "selinux=0") {
		t.Fatalf("expected selinux=0 in Debian+SELinux KernelArgs: %q", boot.KernelArgs)
	}

	// 2. /usr/etc/selinux/config layout (e.g., openSUSE Tumbleweed/Slowroll) + permissive mode
	suseRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(suseRoot, "usr/etc/selinux"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(suseRoot, "usr/etc/selinux/config"), []byte("SELINUX=permissive\nSELINUXTYPE=targeted\n"), 0644); err != nil {
		t.Fatal(err)
	}
	stSuse := DetectSELinux(suseRoot)
	if !stSuse.Present || stSuse.ConfiguredMode != SELinuxPermissive || !stSuse.NeedsLiveDisable() || !stSuse.NeedsTargetRelabel() {
		t.Fatalf("incorrect /usr/etc SELinux state: %+v", stSuse)
	}

	// 3. Explicitly disabled SELinux -> neither selinux=0 nor relabel required
	disabledRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(disabledRoot, "etc/selinux"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(disabledRoot, "etc/selinux/config"), []byte("SELINUX=disabled\n"), 0644); err != nil {
		t.Fatal(err)
	}
	stDis := DetectSELinux(disabledRoot)
	if !stDis.Present || stDis.ConfiguredMode != SELinuxDisabled || stDis.NeedsLiveDisable() || stDis.NeedsTargetRelabel() {
		t.Fatalf("incorrect disabled SELinux state: %+v", stDis)
	}

	// 4. openSUSE Tumbleweed/Slowroll target root (`SELINUX=enforcing` via absolute symlink
	//    `/etc/selinux/config -> /usr/etc/selinux/config`, `98selinux-microos` dracut module,
	//    and installed `targeted` policy/file_contexts) inspected offline while host lacks `/sys/fs/selinux`.
	suseEnfRoot := t.TempDir()
	for _, f := range []string{
		"usr/etc/selinux/config",
		"etc/selinux/targeted/contexts/files/file_contexts",
		"etc/selinux/targeted/policy/policy.33",
		"usr/lib/dracut/modules.d/98selinux-microos/selinux-microos-relabel.sh",
	} {
		full := filepath.Join(suseEnfRoot, f)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		body := "placeholder\n"
		if f == "usr/etc/selinux/config" {
			body = "SELINUX=enforcing\nSELINUXTYPE=targeted\n"
		}
		if err := os.WriteFile(full, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	// Create absolute symlink `/etc/selinux/config -> /usr/etc/selinux/config` inside targetRoot
	if err := os.Symlink("/usr/etc/selinux/config", filepath.Join(suseEnfRoot, "etc/selinux/config")); err != nil {
		t.Fatal(err)
	}
	stSuseEnf := DetectSELinux(suseEnfRoot)
	if !stSuseEnf.Present ||
		stSuseEnf.ConfiguredMode != SELinuxEnforcing ||
		stSuseEnf.PolicyType != "targeted" ||
		!stSuseEnf.HasAutorelabel ||
		!stSuseEnf.HasPolicy ||
		stSuseEnf.FileContextsRel != "etc/selinux/targeted/contexts/files/file_contexts" ||
		!stSuseEnf.NeedsTargetRelabel() {
		t.Fatalf("unexpected openSUSE enforcing SELinux target state: %+v", stSuseEnf)
	}

	// 5. GRUB cmdline ordering (`GRUB_CMDLINE_LINUX` followed by `GRUB_CMDLINE_LINUX_DEFAULT`)
	//    + automatic PolicyType inference from `/etc/selinux/targeted/policy/policy.34`.
	grubOrderRoot := t.TempDir()
	for _, dir := range []string{"etc/default", "etc/selinux/targeted/policy"} {
		if err := os.MkdirAll(filepath.Join(grubOrderRoot, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(grubOrderRoot, "etc/default/grub"), []byte(
		"GRUB_CMDLINE_LINUX=\"enforcing=0\"\nGRUB_CMDLINE_LINUX_DEFAULT=\"splash=silent quiet security=selinux selinux=1 enforcing=1\"\n",
	), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(grubOrderRoot, "etc/selinux/targeted/policy/policy.34"), []byte("POLICY"), 0644); err != nil {
		t.Fatal(err)
	}
	stGrubOrder := DetectSELinux(grubOrderRoot)
	if stGrubOrder.ConfiguredMode != SELinuxEnforcing || stGrubOrder.PolicyType != "targeted" || !stGrubOrder.HasPolicy {
		t.Fatalf("expected trailing enforcing=1 + policy.34 to detect enforcing/targeted, got: %+v", stGrubOrder)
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

	// 1. Garuda Linux (pacman + dracut) even when mkinitcpio and archiso are installed (e.g., garuda-tools)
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
		t.Fatal("expected IsDracutSystem(garudaWithArchiso) to be true")
	}
	profGaruda, err := DetectProfile(garudaWithArchiso, DefaultPackageManagers(), DefaultInitramfsDrivers())
	if err != nil {
		t.Fatalf("DetectProfile(garudaWithArchiso): %v", err)
	}
	if profGaruda.PkgManager.Name() != "pacman" || profGaruda.Initramfs.Name() != "dracut" {
		t.Fatalf("Garuda with incidental archiso must use pacman+dracut, got %s+%s",
			profGaruda.PkgManager.Name(), profGaruda.Initramfs.Name())
	}

	// 2. Generic Arch configured with dracut-hook / dracut-rebuild even when archiso is present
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
		t.Fatalf("Arch with 90-dracut-install.hook must use dracut, got %s", profArchDracut.Initramfs.Name())
	}

	// 3. Standard mkinitcpio-based Arch with dracut present only as an incidental dependency -> archiso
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
		t.Fatal("expected IsDracutSystem(stdArch) to be false when mkinitcpio is the primary generator")
	}
	profStdArch, err := DetectProfile(stdArch, DefaultPackageManagers(), DefaultInitramfsDrivers())
	if err != nil {
		t.Fatalf("DetectProfile(stdArch): %v", err)
	}
	if profStdArch.Initramfs.Name() != "archiso" {
		t.Fatalf("standard Arch with mkinitcpio must use archiso, got %s", profStdArch.Initramfs.Name())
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
		t.Fatalf("unexpected Alpine profile: %s + %s", prof.PkgManager.Name(), prof.Initramfs.Name())
	}

	boot := prof.BootConfig("ALPINE_3_21_0_ALPINELIVE")
	if boot.LiveDir != "live" || boot.SquashFSName != "filesystem.squashfs" {
		t.Fatalf("unexpected Alpine BootParams: %+v", boot)
	}
	for _, want := range []string{
		"alpinelivelabel=ALPINE_3_21_0_ALPINELIVE",
		"alpinelivesquashfs=/mnt/live/filesystem.squashfs",
	} {
		if !strings.Contains(boot.KernelArgs, want) {
			t.Errorf("Alpine KernelArgs missing %q: %q", want, boot.KernelArgs)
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

	// 1. Hybrid Ubuntu 26.x with update-initramfs + casper + dracut (and even live.conf with initramfs=dracut):
	//    must prefer initramfs-tools (casper) and never treat the system as primary dracut.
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
		t.Fatal("expected PrefersInitramfsTools(ubuntuHybrid) to be true")
	}
	if IsDracutSystem(ubuntuHybrid) {
		t.Fatal("expected IsDracutSystem(ubuntuHybrid) to be false when update-initramfs is present")
	}
	profUbuntu, err := DetectProfile(ubuntuHybrid, DefaultPackageManagers(), DefaultInitramfsDrivers())
	if err != nil {
		t.Fatalf("DetectProfile(ubuntuHybrid): %v", err)
	}
	if profUbuntu.PkgManager.Name() != "apt" || profUbuntu.Initramfs.Name() != "casper" {
		t.Fatalf("hybrid Ubuntu with update-initramfs+dracut must use apt+casper, got %s+%s",
			profUbuntu.PkgManager.Name(), profUbuntu.Initramfs.Name())
	}

	// 2. Virgin Ubuntu 26.x / Debian with update-initramfs + dracut without casper/live-boot installed yet:
	//    DracutDriver.Detect must return false so it does not override initramfs-tools.
	ubuntuVirginHybrid := t.TempDir()
	writeTree(t, ubuntuVirginHybrid, map[string]string{
		"etc/os-release":            "ID=ubuntu\nID_LIKE=debian\n",
		"usr/bin/apt-get":           "#!/bin/sh\n",
		"usr/sbin/update-initramfs": "#!/bin/sh\n",
		"usr/bin/dracut":            "#!/bin/sh\n",
	})
	if (&DracutDriver{}).Detect(ubuntuVirginHybrid) {
		t.Fatal("expected DracutDriver.Detect(ubuntuVirginHybrid) to be false when update-initramfs is present")
	}
	if drv, err := DetectInitramfsDriver(ubuntuVirginHybrid, DefaultInitramfsDrivers()); err == nil {
		t.Fatalf("DetectInitramfsDriver on virgin Ubuntu without casper must not select %q", drv.Name())
	}

	// 3. Debian / Devuan with update-initramfs + live-boot + dracut -> live-boot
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
			t.Fatalf("expected IsDracutSystem(hybrid %s) to be false", distroID)
		}
		profDeb, err := DetectProfile(debHybrid, DefaultPackageManagers(), DefaultInitramfsDrivers())
		if err != nil {
			t.Fatalf("DetectProfile(hybrid %s): %v", distroID, err)
		}
		if profDeb.Initramfs.Name() != "live-boot" {
			t.Fatalf("hybrid %s with update-initramfs+dracut must use live-boot, got %s", distroID, profDeb.Initramfs.Name())
		}
	}

	// 4. Ubuntu / Debian without update-initramfs (initramfs-tools absent, dracut only) -> fall back to dracut
	ubuntuPureDracut := t.TempDir()
	writeTree(t, ubuntuPureDracut, map[string]string{
		"etc/os-release":  "ID=ubuntu\nID_LIKE=debian\nVERSION_ID=\"26.04\"\n",
		"usr/bin/apt-get": "#!/bin/sh\n",
		"usr/bin/dracut":  "#!/bin/sh\n",
	})
	if PrefersInitramfsTools(ubuntuPureDracut) {
		t.Fatal("expected PrefersInitramfsTools(ubuntuPureDracut) to be false when initramfs-tools is not installed")
	}
	if !IsDracutSystem(ubuntuPureDracut) {
		t.Fatal("expected IsDracutSystem(ubuntuPureDracut) to be true when initramfs-tools is absent")
	}
	profPureDracut, err := DetectProfile(ubuntuPureDracut, DefaultPackageManagers(), DefaultInitramfsDrivers())
	if err != nil {
		t.Fatalf("DetectProfile(ubuntuPureDracut): %v", err)
	}
	if profPureDracut.PkgManager.Name() != "apt" || profPureDracut.Initramfs.Name() != "dracut" {
		t.Fatalf("Ubuntu without initramfs-tools must fall back to apt+dracut, got %s+%s",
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
			t.Fatalf("unexpected binary %q, expected mkinitramfs", name)
		}
		rawDropin, err := os.ReadFile(filepath.Join(rDir, "etc/initramfs-tools/conf.d/zz-eggs-live"))
		if err != nil {
			t.Fatalf("drop-in zz-eggs-live missing during mkinitramfs: %v", err)
		}
		capturedDropin = string(rawDropin)

		rawMods, err := os.ReadFile(filepath.Join(rDir, "etc/initramfs-tools/modules"))
		if err != nil {
			t.Fatalf("etc/initramfs-tools/modules missing: %v", err)
		}
		capturedModules = string(rawMods)

		return os.WriteFile(filepath.Join(rDir, "boot/eggs-initrd.img"), []byte("FAKE-KYLIN-INITRD"), 0644)
	}

	drv := &OpenKylinDriver{}
	if err := drv.Build(rootDir, "6.6.0-kylin", outInitrd); err != nil {
		t.Fatalf("OpenKylinDriver.Build failed: %v", err)
	}

	for _, want := range []string{"MODULES=most", "BUSYBOX=y", "RESUME=none"} {
		if !strings.Contains(capturedDropin, want) {
			t.Errorf("zz-eggs-live missing %q:\n%s", want, capturedDropin)
		}
	}
	for _, mod := range []string{"virtio_blk", "virtio_scsi", "sr_mod", "cdrom", "loop", "squashfs", "isofs", "overlay"} {
		if !strings.Contains(capturedModules, mod) {
			t.Errorf("initramfs-tools/modules missing %q:\n%s", mod, capturedModules)
		}
	}

	// Temporary zz-eggs-live drop-in must be removed after the build
	if _, err := os.Stat(filepath.Join(rootDir, "etc/initramfs-tools/conf.d/zz-eggs-live")); !os.IsNotExist(err) {
		t.Errorf("zz-eggs-live not removed from liveroot after Build")
	}
}

func TestOpenKylinFallsBackToCasperWhenLiveBootMissing(t *testing.T) {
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

	// 1. openKylin huanghe arm64 with casper installed and live-boot absent -> selects casper
	kylinCasper := t.TempDir()
	writeTree(t, kylinCasper, map[string]string{
		"etc/os-release":                           "ID=openkylin\nVERSION_ID=\"3.0\"\nVERSION_CODENAME=huanghe\n",
		"usr/bin/apt-get":                          "#!/bin/sh\n",
		"usr/bin/kylin-os-installer":               "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/casper": "# casper\n",
	})
	profCasper, err := DetectProfile(kylinCasper, DefaultPackageManagers(), DefaultInitramfsDrivers())
	if err != nil {
		t.Fatalf("DetectProfile(openKylin with casper): %v", err)
	}
	if profCasper.PkgManager.Name() != "apt" || profCasper.Initramfs.Name() != "casper" {
		t.Fatalf("openKylin with casper and no live-boot must select apt+casper, got %s+%s",
			profCasper.PkgManager.Name(), profCasper.Initramfs.Name())
	}
	bootCasper := profCasper.BootConfig("OPENKYLIN_HUANGHE")
	if bootCasper.LiveDir != "casper" || !strings.Contains(bootCasper.KernelArgs, "boot=casper") {
		t.Errorf("unexpected BootConfig for openKylin+casper: %+v", bootCasper)
	}

	// 2. openKylin with both live-boot and casper installed -> prefers openkylin (live-boot)
	kylinBoth := t.TempDir()
	writeTree(t, kylinBoth, map[string]string{
		"etc/os-release":                           "ID=openkylin\nVERSION_CODENAME=huanghe\n",
		"usr/bin/apt-get":                          "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/live":   "# live-boot\n",
		"usr/share/initramfs-tools/scripts/casper": "# casper\n",
	})
	profBoth, err := DetectProfile(kylinBoth, DefaultPackageManagers(), DefaultInitramfsDrivers())
	if err != nil {
		t.Fatalf("DetectProfile(openKylin with live-boot+casper): %v", err)
	}
	if profBoth.Initramfs.Name() != "openkylin" {
		t.Fatalf("openKylin with live-boot present must select openkylin, got %s", profBoth.Initramfs.Name())
	}

	// 3. Virgin openKylin with neither live-boot nor casper installed -> no initramfs driver yet
	kylinVirgin := t.TempDir()
	writeTree(t, kylinVirgin, map[string]string{
		"etc/os-release":  "ID=openkylin\nVERSION_CODENAME=huanghe\n",
		"usr/bin/apt-get": "#!/bin/sh\n",
	})
	if drv, err := DetectInitramfsDriver(kylinVirgin, DefaultInitramfsDrivers()); err == nil {
		t.Fatalf("virgin openKylin without live-boot or casper must not report driver %q", drv.Name())
	}
}

func TestAlpineDriverBuildOASidecarAndCleanup(t *testing.T) {
	rootDir := t.TempDir()
	outInitrd := filepath.Join(t.TempDir(), "isodir", "live", "initrd.img")

	origInit := "#!/bin/sh\necho 'Alpine upstream init'\nrecovery_shell() {\n    echo 'dropping to emergency shell'\n    /bin/sh\n}\n"
	origMkinitfsConf := "features=\"ata base ide scsi usb virtio ext4\"\n"

	files := map[string]string{
		"sbin/mkinitfs":                            "#!/bin/sh\n",
		"usr/share/mkinitfs/initramfs-init":        origInit,
		"etc/mkinitfs/mkinitfs.conf":               origMkinitfsConf,
		"etc/mkinitfs/features.d/base.files":       "/bin/busybox\n",
		"etc/mkinitfs/features.d/virtio.modules":   "kernel/drivers/virtio\n",
		"etc/mkinitfs/features.d/squashfs.modules": "kernel/fs/squashfs\n",
		"etc/mkinitfs/features.d/ext4.modules":     "kernel/fs/ext4\n",
		"etc/mkinitfs/features.d/btrfs.modules":    "kernel/fs/btrfs\n",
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
			t.Fatalf("unexpected binary %q, expected mkinitfs", name)
		}
		capturedArgs = append([]string{}, args...)

		rawCustomInit, err := os.ReadFile(filepath.Join(rDir, "tmp/initramfs-penguins-eggs-init"))
		if err != nil {
			t.Fatalf("custom OA-SIDECAR init missing during mkinitfs: %v", err)
		}
		capturedInit = string(rawCustomInit)

		rawLiveConf, err := os.ReadFile(filepath.Join(rDir, "etc/mkinitfs/eggs-live.conf"))
		if err != nil {
			t.Fatalf("eggs-live.conf missing during mkinitfs: %v", err)
		}
		capturedLiveConf = string(rawLiveConf)

		rawMods, err := os.ReadFile(filepath.Join(rDir, "etc/mkinitfs/features.d/oalive.modules"))
		if err != nil {
			t.Fatalf("oalive.modules missing during mkinitfs: %v", err)
		}
		capturedOAMods = string(rawMods)

		return os.WriteFile(filepath.Join(rDir, "boot/eggs-initrd.img"), []byte("FAKE-ALPINE-INITRD"), 0644)
	}

	drv := &AlpineDriver{}
	if err := drv.Build(rootDir, "6.12.13-0-lts", outInitrd); err != nil {
		t.Fatalf("AlpineDriver.Build failed: %v", err)
	}

	wantArgs := "-i /tmp/initramfs-penguins-eggs-init -c /etc/mkinitfs/eggs-live.conf -o /boot/eggs-initrd.img 6.12.13-0-lts"
	if strings.Join(capturedArgs, " ") != wantArgs {
		t.Fatalf("mkinitfs args = %q, expected %q", strings.Join(capturedArgs, " "), wantArgs)
	}

	for _, want := range []string{"[OA-SIDECAR]", "virtio_pci", "modalias", "alpinelivelabel=*", "/sysroot/lib/live/mount", "switch_root -c /dev/console /sysroot /sbin/init"} {
		if !strings.Contains(capturedInit, want) {
			t.Errorf("custom OA-SIDECAR init missing %q:\n%s", want, capturedInit)
		}
	}
	for _, feat := range []string{"base", "virtio", "ext4", "btrfs", "squashfs", "oalive"} {
		if !strings.Contains(capturedLiveConf, feat) {
			t.Errorf("eggs-live.conf missing feature %q: %s", feat, capturedLiveConf)
		}
	}
	for _, mod := range []string{"kernel/fs/isofs", "kernel/fs/squashfs", "kernel/fs/overlayfs", "kernel/fs/loop"} {
		if !strings.Contains(capturedOAMods, mod) {
			t.Errorf("oalive.modules missing %q: %s", mod, capturedOAMods)
		}
	}

	// Verify isolation: original initramfs-init and mkinitfs.conf intact and all temporary files removed
	afterInit, _ := os.ReadFile(filepath.Join(rootDir, "usr/share/mkinitfs/initramfs-init"))
	if string(afterInit) != origInit {
		t.Errorf("original initramfs-init modified on disk!")
	}
	afterConf, _ := os.ReadFile(filepath.Join(rootDir, "etc/mkinitfs/mkinitfs.conf"))
	if string(afterConf) != origMkinitfsConf {
		t.Errorf("original mkinitfs.conf modified on disk!")
	}
	for _, tmpRel := range []string{
		"tmp/initramfs-penguins-eggs-init",
		"etc/mkinitfs/eggs-live.conf",
		"etc/mkinitfs/features.d/oalive.modules",
		"boot/eggs-initrd.img",
	} {
		if _, err := os.Stat(filepath.Join(rootDir, tmpRel)); !os.IsNotExist(err) {
			t.Errorf("temporary file %s not removed after AlpineDriver.Build", tmpRel)
		}
	}
}

func TestCasperDriverBootConfigAndBuildOverrides(t *testing.T) {
	drv := &CasperDriver{}
	boot := drv.BootConfig("UBUNTU_RESOLUTE_COLIBRI")
	if boot.LiveDir != "casper" || boot.SquashFSName != "filesystem.squashfs" || boot.InitramfsName != "initrd.img" {
		t.Fatalf("unexpected CasperDriver.BootConfig: %+v", boot)
	}
	if boot.RamKernelArg != "toram" {
		t.Errorf("expected CasperDriver RamKernelArg=toram, got %q", boot.RamKernelArg)
	}
	for _, wantTok := range []string{"boot=casper", "noprompt", "fsck.mode=skip"} {
		if !strings.Contains(boot.KernelArgs, wantTok) {
			t.Errorf("CasperDriver KernelArgs %q missing %q", boot.KernelArgs, wantTok)
		}
	}

	writeTree := func(t *testing.T, root string, files map[string]string) {
		t.Helper()
		for rel, body := range files {
			full := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}

	origCasperConf := "# Ubuntu casper configuration\nexport USERNAME=\"ubuntu\"\nexport USERFULLNAME=\"Live session user\"\nexport HOST=\"ubuntu\"\nexport BUILD_SYSTEM=\"Ubuntu\"\n# export FLAVOUR=\"Ubuntu\"\n"

	// 1. Standard mode: aligns FLAVOUR, HOST, USERNAME; removes 13swap/15autologin/25adduser; restores on success
	t.Run("standard-mode-and-restore", func(t *testing.T) {
		rootDir := t.TempDir()
		outInitrd := filepath.Join(t.TempDir(), "initrd.img")
		writeTree(t, rootDir, map[string]string{
			"etc/casper.conf":                        origCasperConf,
			"etc/hostname":                           "colibri\n",
			"etc/penguins-eggs.d/live.conf":          "mode=standard\nlive_user=artisan-live\ninitramfs=casper\n",
			"usr/sbin/mkinitramfs":                   "#!/bin/sh\n",
			"usr/share/initramfs-tools/scripts/casper": "# casper\n",
		})

		origExec := execInitramfsCmd
		defer func() { execInitramfsCmd = origExec }()

		var seenHook string
		execInitramfsCmd = func(rDir string, name string, args ...string) error {
			// Host /etc/casper.conf inside liveroot must never be mutated on disk
			curConf, err := os.ReadFile(filepath.Join(rDir, "etc/casper.conf"))
			if err != nil {
				return err
			}
			if string(curConf) != origCasperConf {
				return fmt.Errorf("/etc/casper.conf was mutated during build")
			}
			rawHook, err := os.ReadFile(filepath.Join(rDir, "etc/initramfs-tools/hooks/zz-eggs-casper"))
			if err != nil {
				return err
			}
			seenHook = string(rawHook)
			return os.WriteFile(filepath.Join(rDir, "boot/eggs-initrd.img"), []byte("FAKE-CASPER-INITRD"), 0644)
		}

		if err := drv.Build(rootDir, "7.0.0-56-generic", outInitrd); err != nil {
			t.Fatalf("CasperDriver.Build(standard): %v", err)
		}

		for _, want := range []string{`export FLAVOUR="penguins-eggs"`, `export HOST="colibri"`, `export USERNAME="artisan-live"`, `export BUILD_SYSTEM="Ubuntu"`} {
			if !strings.Contains(seenHook, want) {
				t.Errorf("standard zz-eggs-casper hook missing %s:\n%s", want, seenHook)
			}
		}
		for _, wantRm := range []string{"13swap", "15autologin", "25adduser", "conf/uuid.conf"} {
			if !strings.Contains(seenHook, wantRm) {
				t.Errorf("standard zz-eggs-casper hook missing %s:\n%s", wantRm, seenHook)
			}
		}
		for _, keepInStd := range []string{"44pk_allow_ubuntu", "52gnome_initial_setup", "59disable_mozc_autosetup"} {
			if strings.Contains(seenHook, keepInStd) {
				t.Errorf("standard zz-eggs-casper hook should keep %s:\n%s", keepInStd, seenHook)
			}
		}

		// Verify cleanup kept /etc/casper.conf verbatim and deleted temporary hook
		afterConf, err := os.ReadFile(filepath.Join(rootDir, "etc/casper.conf"))
		if err != nil || string(afterConf) != origCasperConf {
			t.Fatalf("expected /etc/casper.conf untouched, got:\n%s", string(afterConf))
		}
		if _, err := os.Stat(filepath.Join(rootDir, "etc/initramfs-tools/hooks/zz-eggs-casper")); !os.IsNotExist(err) {
			t.Errorf("expected temporary zz-eggs-casper hook to be removed after Build")
		}
	})

	// 2. Clone mode + mkinitramfs error: strips user-mutating scripts too and STILL cleans up on error
	t.Run("clone-mode-and-error-cleanup", func(t *testing.T) {
		rootDir := t.TempDir()
		outInitrd := filepath.Join(t.TempDir(), "initrd.img")
		writeTree(t, rootDir, map[string]string{
			"etc/casper.conf":                        origCasperConf,
			"etc/hostname":                           "colibri\n",
			"etc/penguins-eggs.d/live.conf":          "mode=clone\ninitramfs=casper\n",
			"usr/sbin/mkinitramfs":                   "#!/bin/sh\n",
			"usr/share/initramfs-tools/scripts/casper": "# casper\n",
		})

		origExec := execInitramfsCmd
		defer func() { execInitramfsCmd = origExec }()

		var seenHook string
		execInitramfsCmd = func(rDir string, name string, args ...string) error {
			rawHook, _ := os.ReadFile(filepath.Join(rDir, "etc/initramfs-tools/hooks/zz-eggs-casper"))
			seenHook = string(rawHook)
			return fmt.Errorf("simulated mkinitramfs failure")
		}

		if err := drv.Build(rootDir, "7.0.0-56-generic", outInitrd); err == nil {
			t.Fatalf("expected CasperDriver.Build to return simulated error")
		}

		if !strings.Contains(seenHook, `export FLAVOUR="penguins-eggs"`) || !strings.Contains(seenHook, `export HOST="colibri"`) {
			t.Errorf("clone zz-eggs-casper hook missing FLAVOUR/HOST:\n%s", seenHook)
		}
		if strings.Contains(seenHook, `export USERNAME="live"`) {
			t.Errorf("clone zz-eggs-casper hook must not inject USERNAME=\"live\":\n%s", seenHook)
		}
		for _, wantRm := range []string{"13swap", "15autologin", "25adduser", "44pk_allow_ubuntu", "52gnome_initial_setup", "59disable_mozc_autosetup"} {
			if !strings.Contains(seenHook, wantRm) {
				t.Errorf("clone zz-eggs-casper hook missing %s:\n%s", wantRm, seenHook)
			}
		}

		// Even on error, defer cleanup MUST keep original /etc/casper.conf untouched and remove temporary hook + drop-in
		afterConf, err := os.ReadFile(filepath.Join(rootDir, "etc/casper.conf"))
		if err != nil || string(afterConf) != origCasperConf {
			t.Fatalf("expected /etc/casper.conf untouched on error, got:\n%s", string(afterConf))
		}
		for _, tmpRel := range []string{
			"etc/initramfs-tools/hooks/zz-eggs-casper",
			"etc/initramfs-tools/conf.d/zz-eggs-live",
		} {
			if _, err := os.Stat(filepath.Join(rootDir, tmpRel)); !os.IsNotExist(err) {
				t.Errorf("expected %s removed on error", tmpRel)
			}
		}
	})

	// 3. Missing /etc/casper.conf initially -> hook still synthesizes valid DESTDIR/etc/casper.conf and leaves rootDir clean
	t.Run("missing-casper-conf-synthesized-in-hook", func(t *testing.T) {
		rootDir := t.TempDir()
		writeTree(t, rootDir, map[string]string{
			"etc/hostname": "naked\n",
		})
		cleanup, err := prepareCasperInitramfsOverrides(rootDir)
		if err != nil {
			t.Fatalf("prepareCasperInitramfsOverrides: %v", err)
		}
		rawHook, err := os.ReadFile(filepath.Join(rootDir, "etc/initramfs-tools/hooks/zz-eggs-casper"))
		if err != nil {
			t.Fatalf("expected temporary hook to exist: %v", err)
		}
		for _, want := range []string{`export FLAVOUR="penguins-eggs"`, `export HOST="naked"`, `export USERNAME="live"`} {
			if !strings.Contains(string(rawHook), want) {
				t.Errorf("synthesized hook missing %s:\n%s", want, string(rawHook))
			}
		}
		cleanup()
		if _, err := os.Stat(filepath.Join(rootDir, "etc/casper.conf")); !os.IsNotExist(err) {
			t.Errorf("expected /etc/casper.conf not to be created on disk")
		}
		if _, err := os.Stat(filepath.Join(rootDir, "etc/initramfs-tools/hooks/zz-eggs-casper")); !os.IsNotExist(err) {
			t.Errorf("expected temporary hook to be removed on cleanup")
		}
	})
}

func TestLiveBootDriverBootConfigAndBuildOverrides(t *testing.T) {
	drv := &LiveBootDriver{}
	boot := drv.BootConfig("DEBIAN_TRIXIE_COLIBRI")
	if boot.LiveDir != "live" || boot.SquashFSName != "filesystem.squashfs" || boot.InitramfsName != "initrd.img" {
		t.Fatalf("unexpected LiveBootDriver.BootConfig: %+v", boot)
	}
	if boot.RamKernelArg != "toram" {
		t.Errorf("expected LiveBootDriver RamKernelArg=toram, got %q", boot.RamKernelArg)
	}
	for _, wantTok := range []string{"boot=live", "components", "noeject", "nonetworking", "fsck.mode=skip"} {
		if !strings.Contains(boot.KernelArgs, wantTok) {
			t.Errorf("LiveBootDriver KernelArgs %q missing %q", boot.KernelArgs, wantTok)
		}
	}
	if strings.Contains(boot.KernelArgs, "cow_spacesize=") {
		t.Errorf("LiveBootDriver KernelArgs must not include archiso cow_spacesize=: %q", boot.KernelArgs)
	}

	kylinBoot := (&OpenKylinDriver{}).BootConfig("OPENKYLIN_HOST")
	if kylinBoot.RamKernelArg != "toram" || !strings.Contains(kylinBoot.KernelArgs, "noeject") || !strings.Contains(kylinBoot.KernelArgs, "nonetworking") {
		t.Errorf("unexpected OpenKylinDriver.BootConfig: %+v", kylinBoot)
	}

	origLiveBootConf := "# Host live-boot config\nLIVE_SWAP=\"true\"\n"

	t.Run("build-and-cleanup", func(t *testing.T) {
		rootDir := t.TempDir()
		outInitrd := filepath.Join(t.TempDir(), "initrd.img")
		for rel, body := range map[string]string{
			"etc/live/boot.conf":                       origLiveBootConf,
			"usr/sbin/mkinitramfs":                     "#!/bin/sh\n",
			"usr/bin/live-boot":                        "#!/bin/sh\n",
			"usr/share/initramfs-tools/scripts/live":   "# live\n",
			"etc/initramfs-tools/initramfs.conf":       "MODULES=dep\nBUSYBOX=auto\n",
		} {
			full := filepath.Join(rootDir, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
		}

		if !drv.Detect(rootDir) {
			t.Fatalf("expected LiveBootDriver.Detect to return true on Debian 13 usrmerge layout")
		}

		origExec := execInitramfsCmd
		defer func() { execInitramfsCmd = origExec }()

		var seenHook, seenDropin string
		execInitramfsCmd = func(rDir string, name string, args ...string) error {
			curConf, err := os.ReadFile(filepath.Join(rDir, "etc/live/boot.conf"))
			if err != nil {
				return err
			}
			if string(curConf) != origLiveBootConf {
				return fmt.Errorf("/etc/live/boot.conf was mutated during build")
			}
			rawHook, err := os.ReadFile(filepath.Join(rDir, "etc/initramfs-tools/hooks/zz-eggs-liveboot"))
			if err != nil {
				return err
			}
			seenHook = string(rawHook)
			rawDropin, err := os.ReadFile(filepath.Join(rDir, "etc/initramfs-tools/conf.d/zz-eggs-live"))
			if err != nil {
				return err
			}
			seenDropin = string(rawDropin)
			return os.WriteFile(filepath.Join(rDir, "boot/eggs-initrd.img"), []byte("FAKE-LIVEBOOT-INITRD"), 0644)
		}

		if err := drv.Build(rootDir, "6.12.115+deb13.1-amd64", outInitrd); err != nil {
			t.Fatalf("LiveBootDriver.Build: %v", err)
		}

		for _, want := range []string{"MODULES=most", "BUSYBOX=y", "RESUME=none"} {
			if !strings.Contains(seenDropin, want) {
				t.Errorf("zz-eggs-live drop-in missing %s:\n%s", want, seenDropin)
			}
		}
		for _, want := range []string{
			`NONETWORKING="true"`,
			`LIVE_SWAP="false"`,
			`export NONETWORKING LIVE_SWAP`,
			`zz-eggs-liveboot.conf`,
			`conf/uuid.conf`,
			`cryptroot/crypttab`,
		} {
			if !strings.Contains(seenHook, want) {
				t.Errorf("zz-eggs-liveboot hook missing %s:\n%s", want, seenHook)
			}
		}

		afterConf, err := os.ReadFile(filepath.Join(rootDir, "etc/live/boot.conf"))
		if err != nil || string(afterConf) != origLiveBootConf {
			t.Fatalf("expected /etc/live/boot.conf untouched, got %q", string(afterConf))
		}
		for _, tmpRel := range []string{
			"etc/initramfs-tools/hooks/zz-eggs-liveboot",
			"etc/initramfs-tools/conf.d/zz-eggs-live",
			"boot/eggs-initrd.img",
		} {
			if _, err := os.Stat(filepath.Join(rootDir, tmpRel)); !os.IsNotExist(err) {
				t.Errorf("expected temporary %s to be removed after Build", tmpRel)
			}
		}
	})

	t.Run("error-cleanup", func(t *testing.T) {
		rootDir := t.TempDir()
		for rel, body := range map[string]string{
			"usr/sbin/mkinitramfs":                   "#!/bin/sh\n",
			"usr/share/initramfs-tools/scripts/live": "# live\n",
		} {
			full := filepath.Join(rootDir, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0755); err != nil {
				t.Fatal(err)
			}
		}

		origExec := execInitramfsCmd
		defer func() { execInitramfsCmd = origExec }()
		execInitramfsCmd = func(rDir string, name string, args ...string) error {
			return fmt.Errorf("simulated mkinitramfs failure")
		}

		if err := drv.Build(rootDir, "6.12.115+deb13.1-amd64", filepath.Join(t.TempDir(), "initrd.img")); err == nil {
			t.Fatalf("expected simulated error from LiveBootDriver.Build")
		}
		for _, tmpRel := range []string{
			"etc/initramfs-tools/hooks/zz-eggs-liveboot",
			"etc/initramfs-tools/conf.d/zz-eggs-live",
		} {
			if _, err := os.Stat(filepath.Join(rootDir, tmpRel)); !os.IsNotExist(err) {
				t.Errorf("expected temporary %s removed even on error", tmpRel)
			}
		}
	})
}
