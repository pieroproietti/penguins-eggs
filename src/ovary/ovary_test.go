package ovary

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"penguins-eggs/src/sys"
)

func writeFakeFiles(t *testing.T, root string, files map[string]string) {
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

func TestCheckPrerequisitesVirginDistros(t *testing.T) {
	cases := []struct {
		name     string
		files    map[string]string
		wantMgr  string
		mustHave []string
		mustNot  []string
	}{
		{
			name: "virgin-debian",
			files: map[string]string{
				"etc/os-release":  "ID=debian\n",
				"usr/bin/apt-get": "#!/bin/sh\n",
			},
			wantMgr:  "apt",
			mustHave: []string{"squashfs-tools", "xorriso", "dosfstools", "mtools", "live-boot", "live-boot-initramfs-tools", "grub-efi-amd64-bin"},
			mustNot:  []string{"casper"},
		},
		{
			name: "virgin-ubuntu",
			files: map[string]string{
				"etc/os-release":  "ID=ubuntu\nID_LIKE=debian\n",
				"usr/bin/apt-get": "#!/bin/sh\n",
			},
			wantMgr:  "apt",
			mustHave: []string{"squashfs-tools", "xorriso", "casper"},
			mustNot:  []string{"live-boot"},
		},
		{
			name: "ubuntu-with-update-initramfs-and-incidental-dracut",
			files: map[string]string{
				"etc/os-release":                           "ID=ubuntu\nID_LIKE=debian\n",
				"usr/bin/apt-get":                          "#!/bin/sh\n",
				"usr/sbin/update-initramfs":                "#!/bin/sh\n",
				"usr/bin/dracut":                           "#!/bin/sh\n",
				"usr/lib/dracut/modules.d/90dmsquash-live": "# dracut live\n",
			},
			wantMgr:  "apt",
			mustHave: []string{"casper"},
			mustNot:  []string{"dracut", "live-boot"},
		},
		{
			name: "virgin-arch",
			files: map[string]string{
				"etc/os-release": "ID=arch\n",
				"usr/bin/pacman": "#!/bin/sh\n",
			},
			wantMgr:  "pacman",
			mustHave: []string{"squashfs-tools", "libisoburn", "archiso", "mkinitcpio-archiso", "mkinitcpio-nfs-utils", "grub"},
		},
		{
			name: "arch-with-mkinitcpio-and-incidental-dracut",
			files: map[string]string{
				"etc/os-release":                           "ID=arch\n",
				"usr/bin/pacman":                           "#!/bin/sh\n",
				"usr/bin/mkinitcpio":                       "#!/bin/sh\n",
				"usr/bin/dracut":                           "#!/bin/sh\n",
				"usr/lib/dracut/modules.d/90dmsquash-live": "# dracut live\n",
			},
			wantMgr:  "pacman",
			mustHave: []string{"archiso", "mkinitcpio-archiso", "mkinitcpio-nfs-utils"},
		},
		{
			name: "virgin-manjaro",
			files: map[string]string{
				"etc/os-release": "ID=manjaro\nID_LIKE=arch\n",
				"usr/bin/pacman": "#!/bin/sh\n",
			},
			wantMgr:  "pacman",
			mustHave: []string{"libisoburn", "manjaro-tools-iso"},
			mustNot:  []string{"archiso"},
		},
		{
			name: "virgin-fedora-with-base-dracut-only",
			files: map[string]string{
				"etc/os-release": "ID=fedora\n",
				"usr/bin/dnf":    "#!/bin/sh\n",
				"usr/bin/dracut": "#!/bin/sh\n",
			},
			wantMgr:  "dnf",
			mustHave: []string{"squashfs-tools", "xorriso", "dracut-live", "grub2-efi-x64", "grub2-tools-extra"},
		},
		{
			name: "openkylin-with-host-esp-and-casper-still-requires-liveboot-busybox-and-grub-efi",
			files: map[string]string{
				"etc/os-release":  "ID=openkylin\n",
				"usr/bin/apt-get": "#!/bin/sh\n",
				"bin/busybox":     "#!/bin/sh\n", // busybox-static preinstallato senza hook initramfs-tools
				"usr/bin/busybox": "#!/bin/sh\n",
				"usr/share/initramfs-tools/scripts/casper":          "# casper only\n",
				"boot/efi/EFI/BOOT/BOOTX64.EFI":                     "host-shim-or-core",
				"usr/lib/grub/x86_64-efi-signed/grubx64.efi.signed": "signed-vendor-only",
			},
			wantMgr: "apt",
			mustHave: []string{
				"live-boot",
				"live-boot-initramfs-tools",
				"busybox-initramfs",
				"grub-efi-amd64-bin",
				"grub-common",
			},
		},
		{
			name: "openkylin-with-liveboot-and-busybox-static-still-requires-busybox-initramfs",
			files: map[string]string{
				"etc/os-release":                         "ID=openkylin\n",
				"usr/bin/apt-get":                        "#!/bin/sh\n",
				"usr/bin/mksquashfs":                     "#!/bin/sh\n",
				"usr/bin/xorriso":                        "#!/bin/sh\n",
				"usr/sbin/mkfs.vfat":                     "#!/bin/sh\n",
				"usr/bin/mmd":                            "#!/bin/sh\n",
				"usr/bin/mcopy":                          "#!/bin/sh\n",
				"bin/busybox":                            "#!/bin/sh\n",
				"usr/bin/busybox":                        "#!/bin/sh\n",
				"usr/share/initramfs-tools/scripts/live": "# live-boot\n",
				"usr/lib/grub/x86_64-efi/monolithic/grubx64.efi": "efi",
				"usr/lib/ISOLINUX/isolinux.bin":                  "bios",
				"usr/lib/ISOLINUX/isohdpfx.bin":                  "mbr",
				"usr/lib/syslinux/modules/bios/ldlinux.c32":      "c32",
			},
			wantMgr:  "apt",
			mustHave: []string{"busybox-initramfs"},
			mustNot:  []string{"live-boot", "live-boot-initramfs-tools"},
		},
		{
			name: "openkylin-satisfied-once-busybox-initramfs-installed",
			files: map[string]string{
				"etc/os-release":                         "ID=openkylin\n",
				"usr/bin/apt-get":                        "#!/bin/sh\n",
				"usr/bin/mksquashfs":                     "#!/bin/sh\n",
				"usr/bin/xorriso":                        "#!/bin/sh\n",
				"usr/sbin/mkfs.vfat":                     "#!/bin/sh\n",
				"usr/bin/mmd":                            "#!/bin/sh\n",
				"usr/bin/mcopy":                          "#!/bin/sh\n",
				"usr/lib/initramfs-tools/bin/busybox":    "#!/bin/sh\n",
				"usr/share/initramfs-tools/scripts/live": "# live-boot\n",
				"usr/lib/grub/x86_64-efi/monolithic/grubx64.efi": "efi",
				"usr/lib/ISOLINUX/isolinux.bin":                  "bios",
				"usr/lib/ISOLINUX/isohdpfx.bin":                  "mbr",
				"usr/lib/syslinux/modules/bios/ldlinux.c32":      "c32",
			},
			wantMgr: "apt",
			mustNot: []string{"busybox-initramfs", "live-boot", "live-boot-initramfs-tools"},
		},
		{
			name: "virgin-opensuse",
			files: map[string]string{
				"etc/os-release": "ID=opensuse-tumbleweed\n",
				"usr/bin/zypper": "#!/bin/sh\n",
				"usr/bin/dracut": "#!/bin/sh\n",
			},
			wantMgr:  "zypper",
			mustHave: []string{"squashfs", "xorriso", "dracut", "grub2-x86_64-efi"},
			mustNot:  []string{"squashfs-tools"},
		},
		{
			name: "virgin-alpine",
			files: map[string]string{
				"etc/os-release": "ID=alpine\nVERSION_ID=3.21.0\n",
				"sbin/apk":       "#!/bin/sh\n",
				"bin/busybox":    "#!/bin/sh\n",
			},
			wantMgr: "apk",
			mustHave: []string{
				"squashfs-tools", "xorriso", "dosfstools", "mtools",
				"mkinitfs", "grub", "grub-efi", "efibootmgr",
				"syslinux", "grub-bios",
				"lsblk", "sfdisk", "wipefs", "blkid", "e2fsprogs", "shadow", "sudo", "kbd-bkeymaps",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFakeFiles(t, root, tc.files)

			plan, err := CheckPrerequisites(root, "amd64")
			if err != nil {
				t.Fatalf("CheckPrerequisites fallita: %v", err)
			}
			if plan.PkgManager.Name() != tc.wantMgr {
				t.Errorf("PkgManager = %q, atteso %q", plan.PkgManager.Name(), tc.wantMgr)
			}
			for _, pkg := range tc.mustHave {
				if !slices.Contains(plan.MissingPackages, pkg) {
					t.Errorf("pacchetto atteso %q assente in %v", pkg, plan.MissingPackages)
				}
			}
			for _, pkg := range tc.mustNot {
				if slices.Contains(plan.MissingPackages, pkg) {
					t.Errorf("pacchetto non desiderato %q presente in %v", pkg, plan.MissingPackages)
				}
			}
		})
	}
}

func TestCheckPrerequisitesSatisfied(t *testing.T) {
	root := t.TempDir()
	writeFakeFiles(t, root, map[string]string{
		"etc/os-release":                         "ID=debian\n",
		"usr/bin/apt-get":                        "#!/bin/sh\n",
		"usr/bin/mksquashfs":                     "#!/bin/sh\n",
		"usr/bin/xorriso":                        "#!/bin/sh\n",
		"usr/sbin/mkfs.vfat":                     "#!/bin/sh\n",
		"usr/bin/mmd":                            "#!/bin/sh\n",
		"usr/bin/mcopy":                          "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/live": "# live\n",
		"usr/lib/grub/x86_64-efi/monolithic/grubx64.efi": "efi",
		"usr/lib/ISOLINUX/isolinux.bin":                  "bios",
		"usr/lib/ISOLINUX/isohdpfx.bin":                  "mbr",
		"usr/lib/syslinux/modules/bios/ldlinux.c32":      "c32",
	})

	plan, err := CheckPrerequisites(root, "amd64")
	if err != nil {
		t.Fatalf("CheckPrerequisites fallita: %v", err)
	}
	if len(plan.MissingPackages) != 0 {
		t.Errorf("nessun pacchetto doveva mancare, trovati: %v", plan.MissingPackages)
	}
}

func TestCheckPrerequisitesSatisfiedArch(t *testing.T) {
	root := t.TempDir()
	writeFakeFiles(t, root, map[string]string{
		"etc/os-release":                     "ID=arch\n",
		"usr/bin/pacman":                     "#!/bin/sh\n",
		"usr/bin/mkinitcpio":                 "#!/bin/sh\n",
		"usr/bin/mksquashfs":                 "#!/bin/sh\n",
		"usr/bin/xorriso":                    "#!/bin/sh\n",
		"usr/bin/mkfs.vfat":                  "#!/bin/sh\n",
		"usr/bin/mmd":                        "#!/bin/sh\n",
		"usr/bin/mcopy":                      "#!/bin/sh\n",
		"usr/bin/grub-mkstandalone":          "#!/bin/sh\n",
		"usr/lib/grub/x86_64-efi/modinfo.sh": "# grub\n",
		"usr/lib/initcpio/hooks/archiso":     "# archiso\n",
		"usr/lib/syslinux/bios/isolinux.bin": "bios",
		"usr/lib/syslinux/bios/isohdpfx.bin": "mbr",
		"usr/lib/syslinux/bios/ldlinux.c32":  "c32",
	})

	plan, err := CheckPrerequisites(root, "amd64")
	if err != nil {
		t.Fatalf("CheckPrerequisites Arch fallita: %v", err)
	}
	if len(plan.MissingPackages) != 0 {
		t.Errorf("nessun pacchetto doveva mancare su Arch completa, trovati: %v", plan.MissingPackages)
	}
}

func TestCheckCryptedPrerequisitesDebian(t *testing.T) {
	root := t.TempDir()
	writeFakeFiles(t, root, map[string]string{
		"etc/os-release":                         "ID=debian\n",
		"usr/bin/dpkg":                           "#!/bin/sh\n",
		"usr/bin/apt-get":                        "#!/bin/sh\n",
		"usr/bin/mksquashfs":                     "#!/bin/sh\n",
		"usr/bin/xorriso":                        "#!/bin/sh\n",
		"usr/bin/mkfs.vfat":                      "#!/bin/sh\n",
		"usr/bin/mmd":                            "#!/bin/sh\n",
		"usr/bin/mcopy":                          "#!/bin/sh\n",
		"usr/sbin/mkfs.ext4":                     "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/live": "# live\n",
		"usr/lib/grub/x86_64-efi/monolithic/grubx64.efi": "efi",
		"usr/lib/ISOLINUX/isolinux.bin":                  "bios",
		"usr/lib/ISOLINUX/isohdpfx.bin":                  "mbr",
		"usr/lib/syslinux/modules/bios/ldlinux.c32":      "c32",
	})

	plan, err := CheckCryptedPrerequisites(root, "amd64")
	if err != nil {
		t.Fatalf("CheckCryptedPrerequisites fallita: %v", err)
	}
	if !slices.Contains(plan.MissingPackages, "cryptsetup") || !slices.Contains(plan.MissingPackages, "cryptsetup-initramfs") {
		t.Errorf("attesi cryptsetup e cryptsetup-initramfs mancanti, trovati: %v", plan.MissingPackages)
	}
}

func TestSquashfsCompressionArgs(t *testing.T) {
	zstd := SquashfsCompressionArgs("", 0, "amd64")
	if !reflect.DeepEqual(zstd, []string{"-comp", "zstd", "-Xcompression-level", "3"}) {
		t.Errorf("default zstd inatteso: %v", zstd)
	}

	xzX86 := SquashfsCompressionArgs("xz", 0, "amd64")
	if !reflect.DeepEqual(xzX86, []string{"-comp", "xz", "-Xbcj", "x86", "-Xdict-size", "1M"}) {
		t.Errorf("xz amd64 inatteso: %v", xzX86)
	}

	xzArm := SquashfsCompressionArgs("xz", 0, "arm64")
	if !reflect.DeepEqual(xzArm, []string{"-comp", "xz", "-Xdict-size", "1M"}) {
		t.Errorf("xz arm64 non deve usare filtro x86: %v", xzArm)
	}
}

func TestBuildXorrisoArgs(t *testing.T) {
	opts := XorrisoOptions{
		SourceDir:   "/home/eggs/isodir",
		OutputFile:  "/home/eggs/eggs.iso",
		VolumeLabel: "debian-trixie-colibri-extra-long-hostname-exceeding-32",
		IsolinuxBin: "isolinux/isolinux.bin",
		IsolinuxCat: "isolinux/boot.cat",
		Isohdpfx:    "/usr/lib/ISOLINUX/isohdpfx.bin",
		EfiImg:      "boot/grub/efi.img",
	}

	hybrid, err := BuildXorrisoArgs(opts, true, true)
	if err != nil {
		t.Fatalf("BuildXorrisoArgs hybrid fallita: %v", err)
	}
	joinedHybrid := strings.Join(hybrid, " ")
	for _, token := range []string{"-V DEBIAN_TRIXIE_COLIBRI_EXTRA_LONG", "-eltorito-boot isolinux/isolinux.bin", "-isohybrid-mbr /usr/lib/ISOLINUX/isohdpfx.bin", "-eltorito-alt-boot -e boot/grub/efi.img", "-isohybrid-gpt-basdat"} {
		if !strings.Contains(joinedHybrid, token) {
			t.Errorf("argomenti hybrid privi di %q: %s", token, joinedHybrid)
		}
	}

	uefiOnly, err := BuildXorrisoArgs(opts, false, true)
	if err != nil {
		t.Fatalf("BuildXorrisoArgs pure-UEFI fallita: %v", err)
	}
	joinedUEFI := strings.Join(uefiOnly, " ")
	if strings.Contains(joinedUEFI, "-eltorito-alt-boot") || strings.Contains(joinedUEFI, "isolinux") {
		t.Errorf("pure-UEFI non deve includere isolinux o alt-boot: %s", joinedUEFI)
	}
	if !strings.Contains(joinedUEFI, "-e boot/grub/efi.img -no-emul-boot -isohybrid-gpt-basdat") {
		t.Errorf("argomenti pure-UEFI incompleti: %s", joinedUEFI)
	}
}

func TestSanitizeAndConfigureLiveUser(t *testing.T) {
	root := t.TempDir()
	etc := filepath.Join(root, "etc")
	if err := os.MkdirAll(filepath.Join(etc, "skel"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "usr/bin"), 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root, "usr/bin/bash"), []byte("#!/bin/sh\n"), 0755)
	_ = os.WriteFile(filepath.Join(etc, "skel/.bashrc"), []byte("# skel\n"), 0644)

	_ = os.WriteFile(filepath.Join(etc, "passwd"), []byte(strings.Join([]string{
		"root:x:0:0:root:/root:/bin/bash",
		"daemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin",
		"artisan:x:1000:1000:Artisan:/home/artisan:/bin/bash",
		"nobody:x:65534:65534:nobody:/nonexistent:/usr/sbin/nologin",
	}, "\n")+"\n"), 0644)

	_ = os.WriteFile(filepath.Join(etc, "shadow"), []byte(strings.Join([]string{
		"root:$6$hostsalt$oldsecretrootpasswordhash:19700:0:99999:7:::",
		"daemon:*:19700:0:99999:7:::",
		"artisan:$6$hostsalt$artisansecrethash:19700:0:99999:7:::",
		"nobody:*:19700:0:99999:7:::",
	}, "\n")+"\n"), 0640)

	_ = os.WriteFile(filepath.Join(etc, "group"), []byte(strings.Join([]string{
		"root:x:0:",
		"sudo:x:27:",
		"video:x:44:",
		"artisan:x:1000:",
		"nogroup:x:65534:",
	}, "\n")+"\n"), 0644)

	if err := SanitizeLiveSystem(root, "debian-live"); err != nil {
		t.Fatalf("SanitizeLiveSystem fallita: %v", err)
	}
	if err := ConfigureStandardLiveUser(root, LiveUserOptions{Username: "live", Password: "evolution"}); err != nil {
		t.Fatalf("ConfigureStandardLiveUser fallita: %v", err)
	}

	passwdRaw, _ := os.ReadFile(filepath.Join(etc, "passwd"))
	if strings.Contains(string(passwdRaw), "artisan:") {
		t.Errorf("utente host artisan non rimosso da passwd:\n%s", string(passwdRaw))
	}
	if !strings.Contains(string(passwdRaw), "live:x:1000:1000:") || !strings.Contains(string(passwdRaw), "nobody:x:65534:") {
		t.Errorf("passwd non contiene live o ha rimosso nobody:\n%s", string(passwdRaw))
	}

	shadowRaw, _ := os.ReadFile(filepath.Join(etc, "shadow"))
	if strings.Contains(string(shadowRaw), "artisan:") || strings.Contains(string(shadowRaw), "oldsecretrootpasswordhash") {
		t.Errorf("shadow contiene ancora segreti dell'host:\n%s", string(shadowRaw))
	}

	groupRaw, _ := os.ReadFile(filepath.Join(etc, "group"))
	if !strings.Contains(string(groupRaw), "sudo:x:27:live") {
		t.Errorf("utente live non aggiunto al gruppo sudo:\n%s", string(groupRaw))
	}

	if !sys.RegularFileExists(filepath.Join(root, "home/live/.bashrc")) {
		t.Errorf("file /etc/skel/.bashrc non copiato in /home/live")
	}
	if !sys.RegularFileExists(filepath.Join(etc, "sudoers.d/99-live")) {
		t.Errorf("file sudoers.d/99-live mancante")
	}
	if !sys.RegularFileExists(filepath.Join(etc, "systemd/system/getty@tty1.service.d/autologin.conf")) {
		t.Errorf("drop-in systemd autologin TTY1 mancante")
	}
}

func TestWriteBootMenus(t *testing.T) {
	isoDir := t.TempDir()
	for _, d := range []string{"boot/grub", "isolinux", "EFI/BOOT"} {
		if err := os.MkdirAll(filepath.Join(isoDir, d), 0755); err != nil {
			t.Fatal(err)
		}
	}

	isoUUID, err := GenerateIsoUUID()
	if err != nil {
		t.Fatalf("GenerateIsoUUID: %v", err)
	}

	err = writeBootMenus(BootMenuParams{
		IsoDir:        isoDir,
		VolumeLabel:   "DEBIAN_TRIXIE_COLIBRI",
		IsoUUID:       isoUUID,
		LiveDir:       "live",
		InitramfsName: "initrd.img",
		KernelArgs:    "boot=live components cow_spacesize=2G quiet splash",
		EnableRamMode: true,
	}, "Debian GNU/Linux 13 (trixie)")
	if err != nil {
		t.Fatalf("writeBootMenus fallita: %v", err)
	}

	markerPath := filepath.Join(isoDir, ".disk", "id", isoUUID)
	st, err := os.Stat(markerPath)
	if err != nil || st.IsDir() || st.Size() != 0 {
		t.Fatalf("marcatore /.disk/id/%s mancante o non vuoto: stat=%+v err=%v", isoUUID, st, err)
	}
	if !sys.RegularFileExists(filepath.Join(isoDir, ".disk", "info")) {
		t.Fatalf("file /.disk/info mancante in %s", isoDir)
	}

	wantSearch := "search --no-floppy --file --set=root /.disk/id/" + isoUUID
	grubCfg, _ := os.ReadFile(filepath.Join(isoDir, "boot/grub/grub.cfg"))
	if !strings.Contains(string(grubCfg), "linux /live/vmlinuz boot=live") ||
		!strings.Contains(string(grubCfg), wantSearch) ||
		strings.Contains(string(grubCfg), "--label") {
		t.Errorf("grub.cfg errato o ancora legato a label:\n%s", string(grubCfg))
	}
	trampoline, _ := os.ReadFile(filepath.Join(isoDir, "EFI/BOOT/grub.cfg"))
	if !strings.Contains(string(trampoline), wantSearch) ||
		!strings.Contains(string(trampoline), "configfile ($root)/boot/grub/grub.cfg") ||
		strings.Contains(string(trampoline), "prefix=") ||
		strings.Contains(string(trampoline), "--label") {
		t.Errorf("trampolino EFI errato (non deve toccare $prefix di memdisk né cercare per label):\n%s", string(trampoline))
	}
}

func TestDynamicVolIDAndIsoUUIDGeneration(t *testing.T) {
	u1, err := GenerateIsoUUID()
	if err != nil {
		t.Fatalf("GenerateIsoUUID #1: %v", err)
	}
	u2, err := GenerateIsoUUID()
	if err != nil {
		t.Fatalf("GenerateIsoUUID #2: %v", err)
	}
	if !IsValidIsoUUID(u1) || !IsValidIsoUUID(u2) || u1 == u2 {
		t.Fatalf("UUID generati non validi o non univoci: u1=%q u2=%q", u1, u2)
	}
	if u1[14] != '4' {
		t.Errorf("GenerateIsoUUID deve generare un UUID v4, ottenuto %q", u1)
	}

	cases := []struct {
		name   string
		id     HostIdentity
		prefix string
		want   string
	}{
		{
			name: "debian trixie colibri fits in 32 chars",
			id:   HostIdentity{Distro: "debian", Codename: "trixie", Hostname: "colibri"},
			want: "DEBIAN_TRIXIE_COLIBRI",
		},
		{
			name: "rolling arch without codename",
			id:   HostIdentity{Distro: "arch", Hostname: "naked"},
			want: "ARCH_NAKED",
		},
		{
			name: "long distro and hostname sanitized and truncated to <= 32 chars",
			id:   HostIdentity{Distro: "opensuse-tumbleweed", Codename: "20261210", Hostname: "workstation-production-node-01"},
			want: "OPENSUSE_TUMBLEWEED_WORKSTATION",
		},
		{
			name:   "custom prefix sanitized and truncated to <= 32 chars",
			id:     HostIdentity{Distro: "ubuntu", Hostname: "host"},
			prefix: "My Custom Remix! 2026 Edition With Extra Very Long Title",
			want:   "MY_CUSTOM_REMIX_2026_EDITION_WIT",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatVolID(tc.id, tc.prefix)
			if len(got) == 0 || len(got) > MaxVolIDLen {
				t.Fatalf("FormatVolID len=%d fuori range [1..%d]: %q", len(got), MaxVolIDLen, got)
			}
			if got != tc.want {
				t.Errorf("FormatVolID = %q, atteso %q", got, tc.want)
			}
			for _, r := range got {
				if !((r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_') {
					t.Errorf("carattere non ISO9660 %q in VolID %q", r, got)
				}
			}
		})
	}
}

func TestOpenKylinExcludes(t *testing.T) {
	work := filepath.Join(t.TempDir(), "eggs")
	if err := os.MkdirAll(work, 0755); err != nil {
		t.Fatal(err)
	}
	exclFile, err := WriteSquashfsExcludeFile(work, sys.ModeStandard)
	if err != nil {
		t.Fatalf("WriteSquashfsExcludeFile: %v", err)
	}
	raw, _ := os.ReadFile(exclFile)
	for _, entry := range []string{"etc/grub.d/42_openkylin_multiboot", "etc/openkylin-installer", "etc/rc*.d/*cryptdisks*"} {
		if !strings.Contains(string(raw), entry) {
			t.Errorf("excludes.list privo di %q", entry)
		}
	}
}

func TestLuksCryptoConfigAndContainerSize(t *testing.T) {
	def := DefaultLuksCryptoConfig()
	args := strings.Join(def.FormatCryptsetupArgs(), " ")
	for _, expected := range []string{
		"--type luks2",
		"--cipher aes-xts-plain64",
		"--key-size 512",
		"--hash sha256",
		"--sector-size 512",
		"--pbkdf argon2id",
		"--pbkdf-memory 524288",
		"--pbkdf-parallel 4",
	} {
		if !strings.Contains(args, expected) {
			t.Errorf("FormatCryptsetupArgs default manca di %q: %s", expected, args)
		}
	}

	pbkdf2Cfg := LuksCryptoConfig{Pbkdf: "pbkdf2", IterTime: 5000}
	pbkdf2Args := strings.Join(pbkdf2Cfg.FormatCryptsetupArgs(), " ")
	if !strings.Contains(pbkdf2Args, "--pbkdf pbkdf2 --iter-time 5000") || strings.Contains(pbkdf2Args, "--pbkdf-memory") {
		t.Errorf("FormatCryptsetupArgs pbkdf2 errato: %s", pbkdf2Args)
	}

	const sqfs = int64(800 * 1024 * 1024)
	sz := ComputeLuksContainerSize(sqfs)
	if sz <= sqfs || sz%(4*1024*1024) != 0 {
		t.Errorf("ComputeLuksContainerSize(%d) = %d (non allineato a 4 MiB o insufficiente)", sqfs, sz)
	}
}

func TestSquashfsExcludesHostCensusButPreservesParentID(t *testing.T) {
	workDir := filepath.Join(t.TempDir(), "eggs-work")
	if err := os.MkdirAll(workDir, 0755); err != nil {
		t.Fatal(err)
	}
	exPath, err := WriteSquashfsExcludeFile(workDir, sys.ModeStandard)
	if err != nil {
		t.Fatalf("WriteSquashfsExcludeFile: %v", err)
	}
	raw, err := os.ReadFile(exPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	for _, mustExclude := range []string{
		"etc/penguins-eggs.d/.census_id",
		"etc/penguins-eggs.d/census.json",
	} {
		if !strings.Contains(content, mustExclude) {
			t.Errorf("excludes.list deve escludere %q", mustExclude)
		}
	}
	if strings.Contains(content, "parent-id") {
		t.Errorf("excludes.list NON deve escludere parent-id (necessario per lineage nello SquashFS):\n%s", content)
	}
}

func TestCanonicalISONamingAndSearchPattern(t *testing.T) {
	stamp := time.Date(2026, 12, 11, 8, 53, 0, 0, time.UTC)

	// 1. Debian con VERSION_CODENAME (standard, clone, crypted)
	debRoot := t.TempDir()
	writeFakeFiles(t, debRoot, map[string]string{
		"etc/os-release": "ID=debian\nVERSION_ID=\"13\"\nVERSION_CODENAME=trixie\n",
		"etc/hostname":   "colibri\n",
	})
	debID := DetectHostIdentity(debRoot)
	debID.Arch = "amd64"

	if got := FormatISOName(debID, "", sys.ModeStandard, stamp); got != "egg-of-debian-trixie-colibri-amd64-2026-12-11_0853.iso" {
		t.Errorf("standard ISO name = %q", got)
	}
	if got := FormatISOName(debID, "", sys.ModeClone, stamp); got != "egg-of-debian-trixie-colibri-clone-amd64-2026-12-11_0853.iso" {
		t.Errorf("clone ISO name = %q", got)
	}
	if got := FormatISOName(debID, "", sys.ModeCrypted, stamp); got != "egg-of-debian-trixie-colibri-crypted-amd64-2026-12-11_0853.iso" {
		t.Errorf("crypted ISO name = %q", got)
	}

	debPattern := FormatISOSearchPattern(debID, "")
	if debPattern != "egg-of-debian-trixie-colibri*-amd64-*.iso" {
		t.Fatalf("search pattern = %q, atteso %q", debPattern, "egg-of-debian-trixie-colibri*-amd64-*.iso")
	}

	mustMatch := []string{
		"egg-of-debian-trixie-colibri-amd64-2026-12-11_0853.iso",
		"egg-of-debian-trixie-colibri-clone-amd64-2026-12-11_0853.iso",
		"egg-of-debian-trixie-colibri-crypted-amd64-2026-12-11_0853.iso",
	}
	for _, name := range mustMatch {
		if ok, err := filepath.Match(debPattern, name); err != nil || !ok {
			t.Errorf("pattern %q doveva intercettare %q", debPattern, name)
		}
	}

	mustNotMatch := []string{
		"egg-of-debian-trixie-naked-amd64-2026-12-11_0853.iso",
		"egg-of-debian-bookworm-colibri-amd64-2026-12-11_0853.iso",
		"egg-of-ubuntu-noble-colibri-amd64-2026-12-11_0853.iso",
		"egg-of-debian-trixie-colibri-arm64-2026-12-11_0853.iso",
	}
	for _, name := range mustNotMatch {
		if ok, _ := filepath.Match(debPattern, name); ok {
			t.Errorf("pattern %q NON doveva intercettare %q (rischio cancellazione errata con --clean)", debPattern, name)
		}
	}

	// 2. Fedora senza VERSION_CODENAME -> fallback su VERSION_ID
	fedRoot := t.TempDir()
	writeFakeFiles(t, fedRoot, map[string]string{
		"etc/os-release": "ID=fedora\nVERSION_ID=44\n",
		"etc/hostname":   "naked\n",
	})
	fedID := DetectHostIdentity(fedRoot)
	fedID.Arch = "amd64"
	if got := FormatISOName(fedID, "", sys.ModeStandard, stamp); got != "egg-of-fedora-44-naked-amd64-2026-12-11_0853.iso" {
		t.Errorf("fedora ISO name = %q", got)
	}

	// 3. Rolling senza VERSION_CODENAME né VERSION_ID (es. Arch pura)
	archRoot := t.TempDir()
	writeFakeFiles(t, archRoot, map[string]string{
		"etc/os-release": "ID=arch\n",
		"etc/hostname":   "naked\n",
	})
	archID := DetectHostIdentity(archRoot)
	archID.Arch = "amd64"
	if got := FormatISOName(archID, "", sys.ModeStandard, stamp); got != "egg-of-arch-naked-amd64-2026-12-11_0853.iso" {
		t.Errorf("arch ISO name = %q", got)
	}
	if gotPat := FormatISOSearchPattern(archID, ""); gotPat != "egg-of-arch-naked*-amd64-*.iso" {
		t.Errorf("arch search pattern = %q", gotPat)
	}

	// 4. Custom prefix esplicito (custom.yaml iso_prefix o --prefix)
	if got := FormatISOName(debID, "my-custom", sys.ModeStandard, stamp); got != "my-custom-2026-12-11_0853.iso" {
		t.Errorf("custom prefix ISO name = %q", got)
	}
	if gotPat := FormatISOSearchPattern(debID, "my-custom"); gotPat != "my-custom-*.iso" {
		t.Errorf("custom search pattern = %q", gotPat)
	}
}

func TestConfigureStandardLiveUserAlpineBusyboxAutologin(t *testing.T) {
	root := t.TempDir()
	writeFakeFiles(t, root, map[string]string{
		"bin/ash":     "#!/bin/sh\n",
		"bin/sh":      "#!/bin/sh\n",
		"usr/bin/doas": "#!/bin/sh\n",
		"etc/passwd":  "root:x:0:0:root:/root:/bin/ash\nartisan:x:1000:1000:Artisan:/home/artisan:/bin/ash\n",
		"etc/shadow":  "root:*:19000:0:99999:7:::\nartisan:$6$rounds=5000$saltsalt$hash:19000:0:99999:7:::\n",
		"etc/group":   "root:x:0:root\nwheel:x:10:root,artisan\nartisan:x:1000:\n",
		"etc/inittab": "::sysinit:/sbin/openrc sysinit\ntty1::respawn:/sbin/getty 38400 tty1\ntty2::respawn:/sbin/getty 38400 tty2\n",
	})

	if err := ConfigureStandardLiveUser(root, LiveUserOptions{Username: "live", Password: "evolution"}); err != nil {
		t.Fatalf("ConfigureStandardLiveUser(alpine): %v", err)
	}

	passwdRaw, _ := os.ReadFile(filepath.Join(root, "etc/passwd"))
	if !strings.Contains(string(passwdRaw), "live:x:1000:1000:Live User:/home/live:/bin/ash") {
		t.Errorf("passwd Alpine privo di utente live con shell /bin/ash:\n%s", string(passwdRaw))
	}

	inittabRaw, _ := os.ReadFile(filepath.Join(root, "etc/inittab"))
	if !strings.Contains(string(inittabRaw), "tty1::respawn:/sbin/getty -n -l /usr/local/sbin/eggs-autologin 38400 tty1") {
		t.Errorf("inittab BusyBox Alpine non aggiornato per autologin:\n%s", string(inittabRaw))
	}

	wrapperRaw, err := os.ReadFile(filepath.Join(root, "usr/local/sbin/eggs-autologin"))
	if err != nil || !strings.Contains(string(wrapperRaw), "exec /bin/login -f live") {
		t.Errorf("wrapper /usr/local/sbin/eggs-autologin mancante o incompleto: %q (%v)", string(wrapperRaw), err)
	}

	doasRaw, err := os.ReadFile(filepath.Join(root, "etc/doas.d/99-live.conf"))
	if err != nil || !strings.Contains(string(doasRaw), "permit nopass live") {
		t.Errorf("etc/doas.d/99-live.conf mancante o incompleto: %q (%v)", string(doasRaw), err)
	}
}

func TestCheckPrerequisitesAlpineRejectsBusyboxApplets(t *testing.T) {
	root := t.TempDir()
	writeFakeFiles(t, root, map[string]string{
		"etc/os-release":                    "ID=alpine\nVERSION_ID=3.21.0\n",
		"sbin/apk":                          "#!/bin/sh\n",
		"bin/busybox":                       "#!/bin/sh\n",
		"usr/bin/mksquashfs":                "#!/bin/sh\n",
		"usr/bin/xorriso":                   "#!/bin/sh\n",
		"usr/bin/mmd":                       "#!/bin/sh\n",
		"usr/bin/mcopy":                     "#!/bin/sh\n",
		"sbin/mkinitfs":                     "#!/bin/sh\n",
		"usr/share/mkinitfs/initramfs-init": "#!/bin/sh\n",
		"usr/sbin/grub-install":             "#!/bin/sh\n",
		"usr/sbin/grub-mkconfig":            "#!/bin/sh\n",
		"usr/lib/grub/x86_64-efi/modinfo.sh": "#!/bin/sh\n",
		"usr/lib/grub/i386-pc/boot.img":     "BOOT",
		"usr/share/syslinux/isolinux.bin":   "ISOLINUX",
		"usr/share/syslinux/isohdpfx.bin":   "MBR",
		"usr/sbin/useradd":                  "#!/bin/sh\n",
		"usr/bin/sudo":                      "#!/bin/sh\n",
		"usr/sbin/efibootmgr":               "#!/bin/sh\n",
	})
	// Simula applet BusyBox symlinkati (privi di -J / -s / FAT12)
	for _, linkRel := range []string{"bin/lsblk", "sbin/blkid", "sbin/mkfs.vfat", "sbin/wipefs"} {
		full := filepath.Join(root, linkRel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/bin/busybox", full); err != nil {
			t.Fatal(err)
		}
	}

	plan, err := CheckPrerequisites(root, "amd64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(alpine busybox symlinks): %v", err)
	}
	for _, want := range []string{"lsblk", "blkid", "dosfstools", "wipefs"} {
		found := false
		for _, got := range plan.MissingPackages {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("pacchetto %q doveva risultare mancante in presenza del solo symlink BusyBox; ottenuti: %v", want, plan.MissingPackages)
		}
	}
}
