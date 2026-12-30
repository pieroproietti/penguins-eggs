package ovary

import (
	"bytes"
	"errors"
	"fmt"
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
			mustHave: []string{"squashfs-tools", "xorriso", "dosfstools", "mtools", "git", "rsync", "live-boot", "live-boot-initramfs-tools", "grub-efi-amd64-bin", "grub2-common"},
			mustNot:  []string{"casper"},
		},
		{
			name: "virgin-ubuntu",
			files: map[string]string{
				"etc/os-release":  "ID=ubuntu\nID_LIKE=debian\n",
				"usr/bin/apt-get": "#!/bin/sh\n",
			},
			wantMgr:  "apt",
			mustHave: []string{"squashfs-tools", "xorriso", "git", "rsync", "casper"},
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
			mustHave: []string{"squashfs-tools", "libisoburn", "git", "rsync", "archiso", "mkinitcpio-archiso", "mkinitcpio-nfs-utils", "grub"},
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
			mustHave: []string{"libisoburn", "git", "rsync", "manjaro-tools-iso"},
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
			mustHave: []string{"squashfs-tools", "xorriso", "git", "rsync", "dracut-live", "grub2-efi-x64", "grub2-tools-extra"},
		},
		{
			name: "virgin-openkylin-amd64-with-host-esp-requires-liveboot-busybox-and-grub-efi",
			files: map[string]string{
				"etc/os-release":                "ID=openkylin\n",
				"usr/bin/apt-get":               "#!/bin/sh\n",
				"bin/busybox":                   "#!/bin/sh\n", // preinstalled busybox-static without initramfs-tools hook
				"usr/bin/busybox":               "#!/bin/sh\n",
				"boot/efi/EFI/BOOT/BOOTX64.EFI": "host-shim-or-core",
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
			mustNot: []string{"casper"},
		},
		{
			name: "openkylin-with-casper-installed-accepts-casper-without-forcing-liveboot",
			files: map[string]string{
				"etc/os-release":  "ID=openkylin\nVERSION_CODENAME=huanghe\n",
				"usr/bin/apt-get": "#!/bin/sh\n",
				"bin/busybox":     "#!/bin/sh\n", // preinstalled busybox-static without initramfs-tools hook
				"usr/bin/busybox": "#!/bin/sh\n",
				"usr/share/initramfs-tools/scripts/casper":          "# casper only\n",
				"boot/efi/EFI/BOOT/BOOTX64.EFI":                     "host-shim-or-core",
				"usr/lib/grub/x86_64-efi-signed/grubx64.efi.signed": "signed-vendor-only",
			},
			wantMgr: "apt",
			mustHave: []string{
				"busybox-initramfs",
				"grub-efi-amd64-bin",
				"grub-common",
			},
			mustNot: []string{
				"live-boot",
				"live-boot-initramfs-tools",
				"casper",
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
				"usr/bin/git":                            "#!/bin/sh\n",
				"usr/bin/rsync":                          "#!/bin/sh\n",
				"usr/lib/initramfs-tools/bin/busybox":    "#!/bin/sh\n",
				"usr/share/initramfs-tools/scripts/live": "# live-boot\n",
				"usr/sbin/grub-install":                  "#!/bin/sh\n",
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
			mustHave: []string{"squashfs", "xorriso", "git", "rsync", "dracut", "grub2-x86_64-efi"},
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
				"squashfs-tools", "xorriso", "dosfstools", "mtools", "git", "rsync",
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
				t.Fatalf("CheckPrerequisites failed: %v", err)
			}
			if plan.PkgManager.Name() != tc.wantMgr {
				t.Errorf("PkgManager = %q, expected %q", plan.PkgManager.Name(), tc.wantMgr)
			}
			for _, pkg := range tc.mustHave {
				if !slices.Contains(plan.MissingPackages, pkg) {
					t.Errorf("expected package %q missing from %v", pkg, plan.MissingPackages)
				}
			}
			for _, pkg := range tc.mustNot {
				if slices.Contains(plan.MissingPackages, pkg) {
					t.Errorf("unwanted package %q present in %v", pkg, plan.MissingPackages)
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
		"usr/bin/git":                            "#!/bin/sh\n",
		"usr/bin/rsync":                          "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/live": "# live\n",
		"usr/sbin/grub-install":                  "#!/bin/sh\n",
		"usr/lib/grub/x86_64-efi/monolithic/grubx64.efi": "efi",
		"usr/lib/ISOLINUX/isolinux.bin":                  "bios",
		"usr/lib/ISOLINUX/isohdpfx.bin":                  "mbr",
		"usr/lib/syslinux/modules/bios/ldlinux.c32":      "c32",
	})

	plan, err := CheckPrerequisites(root, "amd64")
	if err != nil {
		t.Fatalf("CheckPrerequisites failed: %v", err)
	}
	if len(plan.MissingPackages) != 0 {
		t.Errorf("expected no missing packages, found: %v", plan.MissingPackages)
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
		"usr/bin/git":                        "#!/bin/sh\n",
		"usr/bin/rsync":                      "#!/bin/sh\n",
		"usr/bin/grub-mkstandalone":          "#!/bin/sh\n",
		"usr/lib/grub/x86_64-efi/modinfo.sh": "# grub\n",
		"usr/lib/initcpio/hooks/archiso":     "# archiso\n",
		"usr/lib/syslinux/bios/isolinux.bin": "bios",
		"usr/lib/syslinux/bios/isohdpfx.bin": "mbr",
		"usr/lib/syslinux/bios/ldlinux.c32":  "c32",
	})

	plan, err := CheckPrerequisites(root, "amd64")
	if err != nil {
		t.Fatalf("CheckPrerequisites Arch failed: %v", err)
	}
	if len(plan.MissingPackages) != 0 {
		t.Errorf("expected no missing packages on complete Arch setup, found: %v", plan.MissingPackages)
	}
}

func TestCheckPrerequisitesSatisfiedOpenSUSE(t *testing.T) {
	root := t.TempDir()
	writeFakeFiles(t, root, map[string]string{
		"etc/os-release":     "ID=opensuse-slowroll\nID_LIKE=\"opensuse suse\"\n",
		"usr/bin/zypper":     "#!/bin/sh\n",
		"usr/bin/mksquashfs": "#!/bin/sh\n",
		"usr/bin/xorriso":    "#!/bin/sh\n",
		"usr/sbin/mkfs.vfat": "#!/bin/sh\n",
		"usr/bin/mmd":        "#!/bin/sh\n",
		"usr/bin/mcopy":      "#!/bin/sh\n",
		"usr/bin/git":        "#!/bin/sh\n",
		"usr/bin/rsync":      "#!/bin/sh\n",
		"usr/bin/dracut":     "#!/bin/sh\n",
		"usr/lib/dracut/modules.d/90dmsquash-live/module-setup.sh": "#!/bin/sh\n",
		"usr/bin/grub2-mkstandalone":                               "#!/bin/sh\n",
		"usr/share/grub2/x86_64-efi/modinfo.sh":                    "# grub2\n",
		"usr/share/syslinux/isolinux.bin":                          "bios",
		"usr/share/syslinux/isohdpfx.bin":                          "mbr",
		"usr/share/syslinux/vesamenu.c32":                          "c32",
	})

	plan, err := CheckPrerequisites(root, "amd64")
	if err != nil {
		t.Fatalf("CheckPrerequisites openSUSE failed: %v", err)
	}
	if plan.PkgManager.Name() != "zypper" {
		t.Errorf("PkgManager = %q, expected %q", plan.PkgManager.Name(), "zypper")
	}
	if len(plan.MissingPackages) != 0 {
		t.Errorf("expected no missing packages on complete openSUSE setup, found: %v", plan.MissingPackages)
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
		"usr/bin/git":                            "#!/bin/sh\n",
		"usr/bin/rsync":                          "#!/bin/sh\n",
		"usr/sbin/mkfs.ext4":                     "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/live": "# live\n",
		"usr/lib/grub/x86_64-efi/monolithic/grubx64.efi": "efi",
		"usr/lib/ISOLINUX/isolinux.bin":                  "bios",
		"usr/lib/ISOLINUX/isohdpfx.bin":                  "mbr",
		"usr/lib/syslinux/modules/bios/ldlinux.c32":      "c32",
	})

	plan, err := CheckCryptedPrerequisites(root, "amd64")
	if err != nil {
		t.Fatalf("CheckCryptedPrerequisites failed: %v", err)
	}
	if !slices.Contains(plan.MissingPackages, "cryptsetup") || !slices.Contains(plan.MissingPackages, "cryptsetup-initramfs") {
		t.Errorf("expected cryptsetup and cryptsetup-initramfs to be missing, found: %v", plan.MissingPackages)
	}
}

func TestSquashfsCompressionArgs(t *testing.T) {
	zstd := SquashfsCompressionArgs("", 0, "amd64")
	if !reflect.DeepEqual(zstd, []string{"-comp", "zstd", "-Xcompression-level", "3"}) {
		t.Errorf("unexpected default zstd args: %v", zstd)
	}

	xzX86 := SquashfsCompressionArgs("xz", 0, "amd64")
	if !reflect.DeepEqual(xzX86, []string{"-comp", "xz", "-Xbcj", "x86", "-Xdict-size", "1M"}) {
		t.Errorf("unexpected xz amd64 args: %v", xzX86)
	}

	xzArm := SquashfsCompressionArgs("xz", 0, "arm64")
	if !reflect.DeepEqual(xzArm, []string{"-comp", "xz", "-Xdict-size", "1M"}) {
		t.Errorf("xz arm64 must not use x86 BCJ filter: %v", xzArm)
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
		t.Fatalf("BuildXorrisoArgs hybrid failed: %v", err)
	}
	joinedHybrid := strings.Join(hybrid, " ")
	for _, token := range []string{"-V DEBIAN_TRIXIE_COLIBRI_EXTRA_LONG", "-eltorito-boot isolinux/isolinux.bin", "-isohybrid-mbr /usr/lib/ISOLINUX/isohdpfx.bin", "-eltorito-alt-boot -e boot/grub/efi.img", "-isohybrid-gpt-basdat"} {
		if !strings.Contains(joinedHybrid, token) {
			t.Errorf("hybrid args missing %q: %s", token, joinedHybrid)
		}
	}

	uefiOnly, err := BuildXorrisoArgs(opts, false, true)
	if err != nil {
		t.Fatalf("BuildXorrisoArgs pure-UEFI failed: %v", err)
	}
	joinedUEFI := strings.Join(uefiOnly, " ")
	if strings.Contains(joinedUEFI, "-eltorito-alt-boot") || strings.Contains(joinedUEFI, "isolinux") {
		t.Errorf("pure-UEFI must not include isolinux or alt-boot: %s", joinedUEFI)
	}
	if !strings.Contains(joinedUEFI, "-e boot/grub/efi.img -no-emul-boot -isohybrid-gpt-basdat") {
		t.Errorf("incomplete pure-UEFI args: %s", joinedUEFI)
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
		t.Fatalf("SanitizeLiveSystem failed: %v", err)
	}
	if err := ConfigureStandardLiveUser(root, LiveUserOptions{Username: "live", Password: "evolution"}); err != nil {
		t.Fatalf("ConfigureStandardLiveUser failed: %v", err)
	}

	passwdRaw, _ := os.ReadFile(filepath.Join(etc, "passwd"))
	if strings.Contains(string(passwdRaw), "artisan:") {
		t.Errorf("host user artisan was not removed from passwd:\n%s", string(passwdRaw))
	}
	if !strings.Contains(string(passwdRaw), "live:x:1000:1000:") || !strings.Contains(string(passwdRaw), "nobody:x:65534:") {
		t.Errorf("passwd missing live user or removed nobody:\n%s", string(passwdRaw))
	}

	shadowRaw, _ := os.ReadFile(filepath.Join(etc, "shadow"))
	if strings.Contains(string(shadowRaw), "artisan:") || strings.Contains(string(shadowRaw), "oldsecretrootpasswordhash") {
		t.Errorf("shadow still contains host secrets:\n%s", string(shadowRaw))
	}

	groupRaw, _ := os.ReadFile(filepath.Join(etc, "group"))
	if !strings.Contains(string(groupRaw), "sudo:x:27:live") {
		t.Errorf("live user not added to sudo group:\n%s", string(groupRaw))
	}

	if !sys.RegularFileExists(filepath.Join(root, "home/live/.bashrc")) {
		t.Errorf("/etc/skel/.bashrc not copied into /home/live")
	}
	if !sys.RegularFileExists(filepath.Join(etc, "sudoers.d/99-live")) {
		t.Errorf("missing sudoers.d/99-live file")
	}
	if !sys.RegularFileExists(filepath.Join(etc, "systemd/system/getty@tty1.service.d/autologin.conf")) {
		t.Errorf("missing systemd TTY1 autologin drop-in")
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
		t.Fatalf("writeBootMenus failed: %v", err)
	}

	markerPath := filepath.Join(isoDir, ".disk", "id", isoUUID)
	st, err := os.Stat(markerPath)
	if err != nil || st.IsDir() || st.Size() != 0 {
		t.Fatalf("marker /.disk/id/%s missing or non-empty: stat=%+v err=%v", isoUUID, st, err)
	}
	if !sys.RegularFileExists(filepath.Join(isoDir, ".disk", "info")) {
		t.Fatalf("missing /.disk/info file in %s", isoDir)
	}

	wantSearch := "search --no-floppy --file --set=root /.disk/id/" + isoUUID
	grubCfg, _ := os.ReadFile(filepath.Join(isoDir, "boot/grub/grub.cfg"))
	if !strings.Contains(string(grubCfg), "linux /live/vmlinuz boot=live") ||
		!strings.Contains(string(grubCfg), wantSearch) ||
		strings.Contains(string(grubCfg), "--label") {
		t.Errorf("invalid grub.cfg or still tied to label:\n%s", string(grubCfg))
	}
	for _, wantEntry := range []string{
		`menuentry "chick of Debian GNU/Linux 13 (trixie) (Live)"`,
		`menuentry "chick of Debian GNU/Linux 13 (trixie) (RAM mode)"`,
	} {
		if !strings.Contains(string(grubCfg), wantEntry) {
			t.Errorf("UEFI grub.cfg missing %s:\n%s", wantEntry, string(grubCfg))
		}
	}

	isolinuxTextCfg, _ := os.ReadFile(filepath.Join(isoDir, "isolinux/isolinux.cfg"))
	for _, wantBIOS := range []string{
		"SAY chick of Debian GNU/Linux 13 (trixie)",
		"MENU LABEL chick of Debian GNU/Linux 13 (trixie) (Live)",
		"MENU LABEL chick of Debian GNU/Linux 13 (trixie) (RAM mode)",
	} {
		if !strings.Contains(string(isolinuxTextCfg), wantBIOS) {
			t.Errorf("BIOS isolinux.cfg (text fallback) missing %q:\n%s", wantBIOS, string(isolinuxTextCfg))
		}
	}

	// Verify BIOS vesamenu.c32 mode also uses the "chick of " prefix on MENU TITLE and MENU LABELs,
	// and FormatBootPrompt does not duplicate an existing "chick of " prefix.
	if err := os.WriteFile(filepath.Join(isoDir, "isolinux/vesamenu.c32"), []byte("c32"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := writeBootMenus(BootMenuParams{
		IsoDir:        isoDir,
		IsoUUID:       isoUUID,
		LiveDir:       "live",
		InitramfsName: "initrd.img",
		KernelArgs:    "boot=live components",
		EnableRamMode: true,
	}, "Chick of Arch Linux"); err != nil {
		t.Fatalf("writeBootMenus (vesamenu + pre-prefixed) failed: %v", err)
	}
	isolinuxVesaCfg, _ := os.ReadFile(filepath.Join(isoDir, "isolinux/isolinux.cfg"))
	for _, wantVesa := range []string{
		"UI vesamenu.c32",
		"MENU TITLE chick of Arch Linux",
		"MENU LABEL chick of Arch Linux (Live)",
		"MENU LABEL chick of Arch Linux (RAM mode)",
	} {
		if !strings.Contains(string(isolinuxVesaCfg), wantVesa) {
			t.Errorf("BIOS isolinux.cfg (vesamenu) missing %q:\n%s", wantVesa, string(isolinuxVesaCfg))
		}
	}
	if strings.Contains(strings.ToLower(string(isolinuxVesaCfg)), "chick of chick of") {
		t.Errorf("duplicated 'chick of ' prefix in isolinux.cfg:\n%s", string(isolinuxVesaCfg))
	}

	if got := FormatBootPrompt(""); got != "chick of Linux Live" {
		t.Errorf("FormatBootPrompt(\"\") = %q, want \"chick of Linux Live\"", got)
	}

	trampoline, _ := os.ReadFile(filepath.Join(isoDir, "EFI/BOOT/grub.cfg"))
	if !strings.Contains(string(trampoline), wantSearch) ||
		!strings.Contains(string(trampoline), "configfile ($root)/boot/grub/grub.cfg") ||
		strings.Contains(string(trampoline), "prefix=") ||
		strings.Contains(string(trampoline), "--label") {
		t.Errorf("invalid EFI trampoline (must not touch memdisk $prefix or search by label):\n%s", string(trampoline))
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
		t.Fatalf("generated UUIDs invalid or non-unique: u1=%q u2=%q", u1, u2)
	}
	if u1[14] != '4' {
		t.Errorf("GenerateIsoUUID must generate a v4 UUID, got %q", u1)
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
				t.Fatalf("FormatVolID len=%d out of range [1..%d]: %q", len(got), MaxVolIDLen, got)
			}
			if got != tc.want {
				t.Errorf("FormatVolID = %q, expected %q", got, tc.want)
			}
			for _, r := range got {
				if !((r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_') {
					t.Errorf("non-ISO9660 character %q in VolID %q", r, got)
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
			t.Errorf("excludes.list missing %q", entry)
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
			t.Errorf("FormatCryptsetupArgs default missing %q: %s", expected, args)
		}
	}

	pbkdf2Cfg := LuksCryptoConfig{Pbkdf: "pbkdf2", IterTime: 5000}
	pbkdf2Args := strings.Join(pbkdf2Cfg.FormatCryptsetupArgs(), " ")
	if !strings.Contains(pbkdf2Args, "--pbkdf pbkdf2 --iter-time 5000") || strings.Contains(pbkdf2Args, "--pbkdf-memory") {
		t.Errorf("invalid FormatCryptsetupArgs pbkdf2: %s", pbkdf2Args)
	}

	const sqfs = int64(800 * 1024 * 1024)
	sz := ComputeLuksContainerSize(sqfs)
	if sz <= sqfs || sz%(4*1024*1024) != 0 {
		t.Errorf("ComputeLuksContainerSize(%d) = %d (not 4 MiB-aligned or insufficient)", sqfs, sz)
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
			t.Errorf("excludes.list must exclude %q", mustExclude)
		}
	}
	if strings.Contains(content, "parent-id") {
		t.Errorf("excludes.list MUST NOT exclude parent-id (required for SquashFS lineage):\n%s", content)
	}
}

func TestCanonicalISONamingAndSearchPattern(t *testing.T) {
	stamp := time.Date(2026, 12, 11, 8, 53, 0, 0, time.UTC)

	// 1. Debian with VERSION_CODENAME (standard, clone, crypted)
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
		t.Fatalf("search pattern = %q, expected %q", debPattern, "egg-of-debian-trixie-colibri*-amd64-*.iso")
	}

	mustMatch := []string{
		"egg-of-debian-trixie-colibri-amd64-2026-12-11_0853.iso",
		"egg-of-debian-trixie-colibri-clone-amd64-2026-12-11_0853.iso",
		"egg-of-debian-trixie-colibri-crypted-amd64-2026-12-11_0853.iso",
	}
	for _, name := range mustMatch {
		if ok, err := filepath.Match(debPattern, name); err != nil || !ok {
			t.Errorf("pattern %q should have matched %q", debPattern, name)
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
			t.Errorf("pattern %q MUST NOT match %q (risk of unintended deletion with --clean)", debPattern, name)
		}
	}

	// 2. Fedora without VERSION_CODENAME -> falls back to VERSION_ID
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

	// 3. Rolling distro without VERSION_CODENAME or VERSION_ID (e.g., pure Arch)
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

	// 4. Explicit custom prefix (custom.yaml iso_prefix or --prefix)
	if got := FormatISOName(debID, "my-custom", sys.ModeStandard, stamp); got != "my-custom-2026-12-11_0853.iso" {
		t.Errorf("custom prefix ISO name = %q", got)
	}
	if gotPat := FormatISOSearchPattern(debID, "my-custom"); gotPat != "my-custom-*.iso" {
		t.Errorf("custom search pattern = %q", gotPat)
	}

	// 5. UEFI architectures arm64, riscv64, and loong64 use standard .iso naming
	for _, arch := range []string{"arm64", "riscv64", "loong64"} {
		archID := debID
		archID.Hostname = "naked"
		archID.Arch = arch
		wantISO := fmt.Sprintf("egg-of-debian-trixie-naked-%s-2026-12-11_0853.iso", arch)
		if got := FormatISOName(archID, "", sys.ModeStandard, stamp); got != wantISO {
			t.Errorf("%s ISO name = %q, expected %q", arch, got, wantISO)
		}
		wantPat := fmt.Sprintf("egg-of-debian-trixie-naked*-%s-*.iso", arch)
		if gotPat := FormatISOSearchPattern(archID, ""); gotPat != wantPat {
			t.Errorf("%s search pattern = %q, expected %q", arch, gotPat, wantPat)
		}
	}
}

func TestCheckPrerequisitesRISCV64UEFI(t *testing.T) {
	// 1. Debian riscv64: requires grub-efi-riscv64-bin, grub-common, grub2-common, and NO BIOS isolinux/syslinux
	debRoot := t.TempDir()
	writeFakeFiles(t, debRoot, map[string]string{
		"etc/os-release":  "ID=debian\nVERSION_CODENAME=trixie\n",
		"usr/bin/apt-get": "#!/bin/sh\n",
	})
	debPlan, err := CheckPrerequisites(debRoot, "riscv64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(debian riscv64): %v", err)
	}
	for _, want := range []string{"grub-efi-riscv64-bin", "grub-common", "grub2-common"} {
		if !slices.Contains(debPlan.MissingPackages, want) {
			t.Errorf("debian riscv64 missing expected package %q in %v", want, debPlan.MissingPackages)
		}
	}
	for _, unwanted := range []string{"isolinux", "syslinux-common", "grub-efi-amd64-bin"} {
		if slices.Contains(debPlan.MissingPackages, unwanted) {
			t.Errorf("debian riscv64 must not require %q in %v", unwanted, debPlan.MissingPackages)
		}
	}

	// 2. Debian riscv64 with grub-efi-riscv64-bin + grub-common installed but missing grub2-common (/usr/sbin/grub-install)
	debPartial := t.TempDir()
	writeFakeFiles(t, debPartial, map[string]string{
		"etc/os-release":                         "ID=debian\nVERSION_CODENAME=trixie\n",
		"usr/bin/apt-get":                        "#!/bin/sh\n",
		"usr/bin/mksquashfs":                     "#!/bin/sh\n",
		"usr/bin/xorriso":                        "#!/bin/sh\n",
		"usr/sbin/mkfs.vfat":                     "#!/bin/sh\n",
		"usr/bin/mmd":                            "#!/bin/sh\n",
		"usr/bin/mcopy":                          "#!/bin/sh\n",
		"usr/bin/git":                            "#!/bin/sh\n",
		"usr/bin/rsync":                          "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/live": "# live\n",
		"usr/bin/grub-mkstandalone":              "#!/bin/sh\n",
		"usr/lib/grub/riscv64-efi/modinfo.sh":    "# grub riscv64\n",
	})
	partialPlan, err := CheckPrerequisites(debPartial, "riscv64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(debian partial riscv64): %v", err)
	}
	if !slices.Equal(partialPlan.MissingPackages, []string{"grub2-common"}) {
		t.Errorf("expected [grub2-common] when grub-install is absent, got %v", partialPlan.MissingPackages)
	}

	// 3. Fedora & openSUSE riscv64 UEFI package mapping
	fedRoot := t.TempDir()
	writeFakeFiles(t, fedRoot, map[string]string{
		"etc/os-release": "ID=fedora\n",
		"usr/bin/dnf":    "#!/bin/sh\n",
		"usr/bin/dracut": "#!/bin/sh\n",
	})
	fedPlan, err := CheckPrerequisites(fedRoot, "riscv64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(fedora riscv64): %v", err)
	}
	for _, want := range []string{"grub2-efi-riscv64", "grub2-efi-riscv64-modules", "grub2-tools-extra"} {
		if !slices.Contains(fedPlan.MissingPackages, want) {
			t.Errorf("fedora riscv64 missing %q in %v", want, fedPlan.MissingPackages)
		}
	}

	suseRoot := t.TempDir()
	writeFakeFiles(t, suseRoot, map[string]string{
		"etc/os-release": "ID=opensuse-tumbleweed\n",
		"usr/bin/zypper": "#!/bin/sh\n",
		"usr/bin/dracut": "#!/bin/sh\n",
	})
	susePlan, err := CheckPrerequisites(suseRoot, "riscv64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(opensuse riscv64): %v", err)
	}
	if !slices.Contains(susePlan.MissingPackages, "grub2-riscv64-efi") {
		t.Errorf("opensuse riscv64 missing grub2-riscv64-efi in %v", susePlan.MissingPackages)
	}

	// 4. Monolithic UEFI binary (/usr/lib/grub/riscv64-efi/monolithic/grubriscv64.efi) satisfies UEFI staging check
	monolithRoot := t.TempDir()
	writeFakeFiles(t, monolithRoot, map[string]string{
		"etc/os-release":                         "ID=debian\n",
		"usr/bin/apt-get":                        "#!/bin/sh\n",
		"usr/bin/mksquashfs":                     "#!/bin/sh\n",
		"usr/bin/xorriso":                        "#!/bin/sh\n",
		"usr/sbin/mkfs.vfat":                     "#!/bin/sh\n",
		"usr/bin/mmd":                            "#!/bin/sh\n",
		"usr/bin/mcopy":                          "#!/bin/sh\n",
		"usr/bin/git":                            "#!/bin/sh\n",
		"usr/bin/rsync":                          "#!/bin/sh\n",
		"usr/sbin/grub-install":                  "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/live": "# live\n",
		"usr/lib/grub/riscv64-efi/monolithic/grubriscv64.efi": "EFI",
	})
	monolithPlan, err := CheckPrerequisites(monolithRoot, "riscv64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(debian monolith riscv64): %v", err)
	}
	if len(monolithPlan.MissingPackages) != 0 {
		t.Errorf("expected no missing packages with riscv64 EFI monolith, got %v", monolithPlan.MissingPackages)
	}
}

func TestCheckPrerequisitesLoong64UEFI(t *testing.T) {
	// 1. Debian loong64: requires grub-efi-loong64-bin, grub-common, grub2-common, and NO BIOS isolinux/syslinux
	debRoot := t.TempDir()
	writeFakeFiles(t, debRoot, map[string]string{
		"etc/os-release":  "ID=debian\nVERSION_CODENAME=trixie\n",
		"usr/bin/apt-get": "#!/bin/sh\n",
	})
	for _, archArg := range []string{"loong64", "loongarch64"} {
		debPlan, err := CheckPrerequisites(debRoot, archArg)
		if err != nil {
			t.Fatalf("CheckPrerequisites(debian %s): %v", archArg, err)
		}
		for _, want := range []string{"grub-efi-loong64-bin", "grub-common", "grub2-common"} {
			if !slices.Contains(debPlan.MissingPackages, want) {
				t.Errorf("debian %s missing expected package %q in %v", archArg, want, debPlan.MissingPackages)
			}
		}
		for _, unwanted := range []string{"isolinux", "syslinux-common", "grub-efi-amd64-bin"} {
			if slices.Contains(debPlan.MissingPackages, unwanted) {
				t.Errorf("debian %s must not require %q in %v", archArg, unwanted, debPlan.MissingPackages)
			}
		}
	}

	// 2. Legacy dpkg loongarch64 architecture (e.g. openKylin / Loongnix with dpkg arch = loongarch64)
	legacyAptRoot := t.TempDir()
	writeFakeFiles(t, legacyAptRoot, map[string]string{
		"etc/os-release":    "ID=openkylin\n",
		"usr/bin/apt-get":   "#!/bin/sh\n",
		"var/lib/dpkg/arch": "loongarch64\n",
	})
	legacyPlan, err := CheckPrerequisites(legacyAptRoot, "loong64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(openkylin loongarch64 dpkg): %v", err)
	}
	if !slices.Contains(legacyPlan.MissingPackages, "grub-efi-loongarch64-bin") {
		t.Errorf("expected grub-efi-loongarch64-bin for dpkg loongarch64, got %v", legacyPlan.MissingPackages)
	}

	// 3. Fedora & openSUSE loong64 UEFI package mapping
	fedRoot := t.TempDir()
	writeFakeFiles(t, fedRoot, map[string]string{
		"etc/os-release": "ID=fedora\n",
		"usr/bin/dnf":    "#!/bin/sh\n",
		"usr/bin/dracut": "#!/bin/sh\n",
	})
	fedPlan, err := CheckPrerequisites(fedRoot, "loong64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(fedora loong64): %v", err)
	}
	for _, want := range []string{"grub2-efi-loongarch64", "grub2-efi-loongarch64-modules", "grub2-tools-extra"} {
		if !slices.Contains(fedPlan.MissingPackages, want) {
			t.Errorf("fedora loong64 missing %q in %v", want, fedPlan.MissingPackages)
		}
	}

	suseRoot := t.TempDir()
	writeFakeFiles(t, suseRoot, map[string]string{
		"etc/os-release": "ID=opensuse-tumbleweed\n",
		"usr/bin/zypper": "#!/bin/sh\n",
		"usr/bin/dracut": "#!/bin/sh\n",
	})
	susePlan, err := CheckPrerequisites(suseRoot, "loong64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(opensuse loong64): %v", err)
	}
	if !slices.Contains(susePlan.MissingPackages, "grub2-loongarch64-efi") {
		t.Errorf("opensuse loong64 missing grub2-loongarch64-efi in %v", susePlan.MissingPackages)
	}

	// 4. Monolithic UEFI binary (/usr/lib/grub/loongarch64-efi/monolithic/grubloongarch64.efi) satisfies UEFI staging check
	monolithRoot := t.TempDir()
	writeFakeFiles(t, monolithRoot, map[string]string{
		"etc/os-release":                         "ID=debian\n",
		"usr/bin/apt-get":                        "#!/bin/sh\n",
		"usr/bin/mksquashfs":                     "#!/bin/sh\n",
		"usr/bin/xorriso":                        "#!/bin/sh\n",
		"usr/sbin/mkfs.vfat":                     "#!/bin/sh\n",
		"usr/bin/mmd":                            "#!/bin/sh\n",
		"usr/bin/mcopy":                          "#!/bin/sh\n",
		"usr/bin/git":                            "#!/bin/sh\n",
		"usr/bin/rsync":                          "#!/bin/sh\n",
		"usr/sbin/grub-install":                  "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/live": "# live\n",
		"usr/lib/grub/loongarch64-efi/monolithic/grubloongarch64.efi": "EFI",
	})
	monolithPlan, err := CheckPrerequisites(monolithRoot, "loong64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(debian monolith loong64): %v", err)
	}
	if len(monolithPlan.MissingPackages) != 0 {
		t.Errorf("expected no missing packages with loongarch64 EFI monolith, got %v", monolithPlan.MissingPackages)
	}
}

func TestConfigureStandardLiveUserAlpineBusyboxAutologin(t *testing.T) {
	root := t.TempDir()
	writeFakeFiles(t, root, map[string]string{
		"bin/ash":      "#!/bin/sh\n",
		"bin/sh":       "#!/bin/sh\n",
		"usr/bin/doas": "#!/bin/sh\n",
		"etc/passwd":   "root:x:0:0:root:/root:/bin/ash\nartisan:x:1000:1000:Artisan:/home/artisan:/bin/ash\n",
		"etc/shadow":   "root:*:19000:0:99999:7:::\nartisan:$6$rounds=5000$saltsalt$hash:19000:0:99999:7:::\n",
		"etc/group":    "root:x:0:root\nwheel:x:10:root,artisan\nartisan:x:1000:\n",
		"etc/inittab":  "::sysinit:/sbin/openrc sysinit\ntty1::respawn:/sbin/getty 38400 tty1\ntty2::respawn:/sbin/getty 38400 tty2\n",
	})

	if err := ConfigureStandardLiveUser(root, LiveUserOptions{Username: "live", Password: "evolution"}); err != nil {
		t.Fatalf("ConfigureStandardLiveUser(alpine): %v", err)
	}

	passwdRaw, _ := os.ReadFile(filepath.Join(root, "etc/passwd"))
	if !strings.Contains(string(passwdRaw), "live:x:1000:1000:Live User:/home/live:/bin/ash") {
		t.Errorf("Alpine passwd missing live user with /bin/ash shell:\n%s", string(passwdRaw))
	}

	inittabRaw, _ := os.ReadFile(filepath.Join(root, "etc/inittab"))
	if !strings.Contains(string(inittabRaw), "tty1::respawn:/sbin/getty -n -l /usr/local/sbin/eggs-autologin 38400 tty1") {
		t.Errorf("Alpine BusyBox inittab not updated for autologin:\n%s", string(inittabRaw))
	}

	wrapperRaw, err := os.ReadFile(filepath.Join(root, "usr/local/sbin/eggs-autologin"))
	if err != nil || !strings.Contains(string(wrapperRaw), "exec /bin/login -f live") {
		t.Errorf("wrapper /usr/local/sbin/eggs-autologin missing or incomplete: %q (%v)", string(wrapperRaw), err)
	}

	doasRaw, err := os.ReadFile(filepath.Join(root, "etc/doas.d/99-live.conf"))
	if err != nil || !strings.Contains(string(doasRaw), "permit nopass live") {
		t.Errorf("etc/doas.d/99-live.conf missing or incomplete: %q (%v)", string(doasRaw), err)
	}
}

func TestCheckPrerequisitesAlpineRejectsBusyboxApplets(t *testing.T) {
	root := t.TempDir()
	writeFakeFiles(t, root, map[string]string{
		"etc/os-release":                     "ID=alpine\nVERSION_ID=3.21.0\n",
		"sbin/apk":                           "#!/bin/sh\n",
		"bin/busybox":                        "#!/bin/sh\n",
		"usr/bin/mksquashfs":                 "#!/bin/sh\n",
		"usr/bin/xorriso":                    "#!/bin/sh\n",
		"usr/bin/mmd":                        "#!/bin/sh\n",
		"usr/bin/mcopy":                      "#!/bin/sh\n",
		"sbin/mkinitfs":                      "#!/bin/sh\n",
		"usr/share/mkinitfs/initramfs-init":  "#!/bin/sh\n",
		"usr/sbin/grub-install":              "#!/bin/sh\n",
		"usr/sbin/grub-mkconfig":             "#!/bin/sh\n",
		"usr/lib/grub/x86_64-efi/modinfo.sh": "#!/bin/sh\n",
		"usr/lib/grub/i386-pc/boot.img":      "BOOT",
		"usr/share/syslinux/isolinux.bin":    "ISOLINUX",
		"usr/share/syslinux/isohdpfx.bin":    "MBR",
		"usr/sbin/useradd":                   "#!/bin/sh\n",
		"usr/bin/sudo":                       "#!/bin/sh\n",
		"usr/sbin/efibootmgr":                "#!/bin/sh\n",
	})
	// Simulate symlinked BusyBox applets (lacking -J / -s / FAT12)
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
			t.Errorf("package %q should have been reported missing when only a BusyBox symlink exists; got: %v", want, plan.MissingPackages)
		}
	}
}

func TestWriteSquashfsExcludeFileOmitsStaleSELinuxRelabelMarkers(t *testing.T) {
	workDir := filepath.Join(t.TempDir(), "eggs")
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
	lines := strings.Split(string(raw), "\n")
	for _, want := range []string{"etc/selinux/.relabelled", "etc/selinux/.autorelabel", ".autorelabel"} {
		if !slices.Contains(lines, want) {
			t.Errorf("excludes.list missing %q", want)
		}
	}
}

func TestConfigureStandardLiveUserScrubsGroupsAndValidatesInput(t *testing.T) {
	root := t.TempDir()
	writeFakeFiles(t, root, map[string]string{
		"bin/bash": "!/bin/sh\n",
		"etc/passwd": strings.Join([]string{
			"root:x:0:0:root:/root:/bin/bash",
			"artisan:x:1000:1000:Artisan:/home/artisan:/bin/bash",
			"alice:x:1001:1001:Alice:/home/alice:/bin/bash",
		}, "\n") + "\n",
		"etc/shadow": strings.Join([]string{
			"root:*:19000:0:99999:7:::",
			"artisan:$6$saltsalt$hash:19000:0:99999:7:::",
			"alice:$6$saltsalt$hash2:19000:0:99999:7:::",
		}, "\n") + "\n",
		"etc/group": strings.Join([]string{
			"root:x:0:root",
			"wheel:x:10:root,artisan,alice",
			"docker:x:995:artisan",
			"artisan:x:1000:",
			"alice:x:1001:",
		}, "\n") + "\n",
		"etc/gshadow": strings.Join([]string{
			"root:*::root",
			"wheel:!::root,artisan,alice",
			"docker:!:artisan:artisan,alice",
			"artisan:!::",
			"alice:!::",
		}, "\n") + "\n",
	})

	// 1. Invalid usernames must fail before touching account files
	for _, bad := range []string{"../root", "root", "nobody", "BadUser", "a:b", "-live"} {
		if err := ConfigureStandardLiveUser(root, LiveUserOptions{Username: bad, Password: "secret"}); err == nil {
			t.Fatalf("ConfigureStandardLiveUser(%q) should have failed", bad)
		}
	}

	// 2. Valid username + $-prefixed plaintext password must scrub removed users from group/gshadow and hash password
	if err := ConfigureStandardLiveUser(root, LiveUserOptions{Username: "live", Password: "$uperSecret!"}); err != nil {
		t.Fatalf("ConfigureStandardLiveUser: %v", err)
	}

	groupRaw, err := os.ReadFile(filepath.Join(root, "etc/group"))
	if err != nil {
		t.Fatal(err)
	}
	groupText := string(groupRaw)
	if strings.Contains(groupText, "artisan") || strings.Contains(groupText, "alice") {
		t.Fatalf("removed host users leaked into /etc/group:\n%s", groupText)
	}
	if !strings.Contains(groupText, "wheel:x:10:root,live\n") || !strings.Contains(groupText, "docker:x:995:\n") {
		t.Fatalf("unexpected /etc/group member lists:\n%s", groupText)
	}

	gshadowRaw, err := os.ReadFile(filepath.Join(root, "etc/gshadow"))
	if err != nil {
		t.Fatal(err)
	}
	gshadowText := string(gshadowRaw)
	if strings.Contains(gshadowText, "artisan") || strings.Contains(gshadowText, "alice") {
		t.Fatalf("removed host users leaked into /etc/gshadow:\n%s", gshadowText)
	}

	shadowRaw, err := os.ReadFile(filepath.Join(root, "etc/shadow"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(shadowRaw), "$uperSecret!") || !strings.Contains(string(shadowRaw), "live:$6$") {
		t.Fatalf("$-prefixed password was not SHA-512 hashed in /etc/shadow:\n%s", string(shadowRaw))
	}
}

func TestRamModeKernelArgsAndExternalTargetDirExcludes(t *testing.T) {
	// 1. Verify writeBootMenus uses driver-specific RamKernelArg (rd.live.ram=1, copytoram, toram)
	cases := []struct {
		name       string
		ramArg     string
		wantInMenu string
	}{
		{"dracut", "rd.live.ram=1", "rd.live.ram=1"},
		{"archiso", "copytoram", "copytoram"},
		{"default-live-boot", "", "toram"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isoDir := t.TempDir()
			err := writeBootMenus(BootMenuParams{
				IsoDir:        isoDir,
				VolumeLabel:   "TEST_LIVE",
				LiveDir:       "live",
				InitramfsName: "initrd.img",
				KernelArgs:    "quiet",
				RamKernelArg:  tc.ramArg,
				EnableRamMode: true,
			}, "Test Linux")
			if err != nil {
				t.Fatalf("writeBootMenus(%s): %v", tc.name, err)
			}
			for _, rel := range []string{"boot/grub/grub.cfg", "isolinux/isolinux.cfg"} {
				raw, rErr := os.ReadFile(filepath.Join(isoDir, rel))
				if rErr != nil {
					t.Fatal(rErr)
				}
				if !strings.Contains(string(raw), "udev.log_priority=3 "+tc.wantInMenu+"\n") {
					t.Errorf("%s (%s) missing %q:\n%s", rel, tc.name, tc.wantInMenu, string(raw))
				}
			}
		})
	}

	// 2. Verify WriteSquashfsExcludeFile excludes external --target-dir / --output inside /home
	workDir := filepath.Join(t.TempDir(), "eggs")
	if err := os.MkdirAll(workDir, 0755); err != nil {
		t.Fatal(err)
	}
	exPath, err := WriteSquashfsExcludeFile(
		workDir,
		sys.ModeClone,
		"/home/artisan/my-isos",
		"/home/artisan/my-isos/isodir",
		"/home/artisan/custom-output.iso",
	)
	if err != nil {
		t.Fatalf("WriteSquashfsExcludeFile(external target-dir): %v", err)
	}
	raw, err := os.ReadFile(exPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	for _, want := range []string{
		"home/artisan/my-isos",
		"home/artisan/my-isos/*",
		"home/artisan/my-isos/isodir",
		"home/artisan/my-isos/isodir/*",
		"home/artisan/custom-output.iso",
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("excludes.list missing external /home build path %q", want)
		}
	}

	// If --target-dir points directly to /home/artisan, only home/artisan/isodir and the .iso file
	// must be excluded — NEVER home/artisan/* (which would wipe user data in --clone mode).
	exDirectHome, err := WriteSquashfsExcludeFile(
		workDir,
		sys.ModeClone,
		"/home/artisan",
		"/home/artisan/isodir",
		"/home/artisan/egg-of-debian.iso",
	)
	if err != nil {
		t.Fatal(err)
	}
	rawDirect, _ := os.ReadFile(exDirectHome)
	directLines := strings.Split(string(rawDirect), "\n")
	if slices.Contains(directLines, "home/artisan/*") || slices.Contains(directLines, "home/artisan") {
		t.Fatalf("excludes.list must NOT exclude entire home/artisan in --clone mode:\n%s", string(rawDirect))
	}
	if !slices.Contains(directLines, "home/artisan/isodir") || !slices.Contains(directLines, "home/artisan/egg-of-debian.iso") {
		t.Fatalf("excludes.list missing home/artisan/isodir or output .iso:\n%s", string(rawDirect))
	}
}

func TestSanitizeLiveSystemNormalizesWiredNetworkingAcrossDistros(t *testing.T) {
	// 1. Minimal systemd without NetworkManager (e.g. Debian naked): strips /etc/network/interfaces wired stanza
	//    and provisions /etc/systemd/network/20-wired.network + systemd-networkd enablement.
	debNaked := t.TempDir()
	writeFakeFiles(t, debNaked, map[string]string{
		"lib/systemd/systemd":                         "#!/bin/sh\n",
		"lib/systemd/systemd-networkd":                "#!/bin/sh\n",
		"lib/systemd/system/systemd-networkd.service": "[Unit]\n",
		"etc/network/interfaces":                      "source /etc/network/interfaces.d/*\n\nauto lo\niface lo inet loopback\n\nallow-hotplug enp0s6\niface enp0s6 inet dhcp\n",
	})
	if err := SanitizeLiveSystem(debNaked, "naked-live"); err != nil {
		t.Fatalf("SanitizeLiveSystem(debian naked): %v", err)
	}
	ifacesRaw, _ := os.ReadFile(filepath.Join(debNaked, "etc/network/interfaces"))
	if strings.Contains(string(ifacesRaw), "enp0s6") || !strings.Contains(string(ifacesRaw), "iface lo inet loopback") {
		t.Errorf("unexpected /etc/network/interfaces after SanitizeLiveSystem:\n%s", string(ifacesRaw))
	}
	if !sys.RegularFileExists(filepath.Join(debNaked, "etc/systemd/network/20-wired.network")) {
		t.Errorf("expected 20-wired.network to be created for systemd-networkd live system")
	}

	// 2. Desktop / server with NetworkManager + sysconfig ifcfg + .nmconnection:
	//    strips build-host interface/MAC pins without creating 20-wired.network.
	nmRoot := t.TempDir()
	writeFakeFiles(t, nmRoot, map[string]string{
		"usr/sbin/NetworkManager":                                               "#!/bin/sh\n",
		"usr/lib/systemd/system/NetworkManager.service":                         "[Unit]\n",
		"usr/lib/systemd/system/systemd-networkd.service":                       "[Unit]\n",
		"etc/NetworkManager/system-connections/Wired connection 1.nmconnection": "[connection]\nid=Wired connection 1\ntype=ethernet\ninterface-name=ens18\n\n[ethernet]\nmac-address=52:54:00:11:22:33\n\n[ipv4]\nmethod=auto\n",
		"etc/sysconfig/network/ifcfg-lo":                                        "STARTMODE='nfsroot'\n",
		"etc/sysconfig/network/ifcfg-ens18":                                     "BOOTPROTO='dhcp'\n",
	})
	if err := SanitizeLiveSystem(nmRoot, "desktop-live"); err != nil {
		t.Fatalf("SanitizeLiveSystem(NetworkManager): %v", err)
	}
	if sys.RegularFileExists(filepath.Join(nmRoot, "etc/systemd/network/20-wired.network")) {
		t.Errorf("20-wired.network must not be created when NetworkManager is present")
	}
	nmConnRaw, _ := os.ReadFile(filepath.Join(nmRoot, "etc/NetworkManager/system-connections/Wired connection 1.nmconnection"))
	if strings.Contains(string(nmConnRaw), "ens18") || strings.Contains(string(nmConnRaw), "mac-address") {
		t.Errorf("NetworkManager profile still contains host pins:\n%s", string(nmConnRaw))
	}
	if _, err := os.Stat(filepath.Join(nmRoot, "etc/sysconfig/network/ifcfg-ens18")); !os.IsNotExist(err) {
		t.Errorf("ifcfg-ens18 should have been removed")
	}
	if !sys.RegularFileExists(filepath.Join(nmRoot, "etc/sysconfig/network/ifcfg-lo")) {
		t.Errorf("ifcfg-lo must be preserved")
	}

	// 3. Verify excludes.list excludes NM profiles in ModeStandard (preventing Wi-Fi secret leaks)
	//    while preserving sanitized profiles in ModeClone.
	workDir := filepath.Join(t.TempDir(), "eggs")
	if err := os.MkdirAll(workDir, 0755); err != nil {
		t.Fatal(err)
	}
	exStd, err := WriteSquashfsExcludeFile(workDir, sys.ModeStandard)
	if err != nil {
		t.Fatal(err)
	}
	rawStd, _ := os.ReadFile(exStd)
	if !strings.Contains(string(rawStd), "etc/NetworkManager/system-connections/*") {
		t.Errorf("ModeStandard excludes.list must exclude etc/NetworkManager/system-connections/*")
	}
	exClone, err := WriteSquashfsExcludeFile(workDir, sys.ModeClone)
	if err != nil {
		t.Fatal(err)
	}
	rawClone, _ := os.ReadFile(exClone)
	if strings.Contains(string(rawClone), "etc/NetworkManager/system-connections/*") {
		t.Errorf("ModeClone excludes.list should preserve sanitized NetworkManager connections")
	}
}

func TestCheckPrerequisitesOpenKylinArm64CasperFallback(t *testing.T) {
	// 1. Virgin openKylin huanghe arm64 without APT lists yet -> defaults to casper + busybox-initramfs
	virginArm64 := t.TempDir()
	writeFakeFiles(t, virginArm64, map[string]string{
		"etc/os-release":  "ID=openkylin\nVERSION_ID=\"3.0\"\nVERSION_CODENAME=huanghe\n",
		"usr/bin/apt-get": "#!/bin/sh\n",
		"bin/busybox":     "#!/bin/sh\n",
	})
	planVirgin, err := CheckPrerequisites(virginArm64, "arm64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(virgin openKylin arm64): %v", err)
	}
	for _, want := range []string{"casper", "busybox-initramfs", "grub-efi-arm64-bin", "grub-common", "grub2-common"} {
		if !slices.Contains(planVirgin.MissingPackages, want) {
			t.Errorf("virgin openKylin arm64 missing %q in %v", want, planVirgin.MissingPackages)
		}
	}
	for _, unwanted := range []string{"live-boot", "live-boot-initramfs-tools", "isolinux", "syslinux-common"} {
		if slices.Contains(planVirgin.MissingPackages, unwanted) {
			t.Errorf("virgin openKylin arm64 must not request %q in %v", unwanted, planVirgin.MissingPackages)
		}
	}

	// 2. Virgin openKylin with APT lists offering only casper (no live-boot) -> selects casper even on non-arm64
	aptCasperOnly := t.TempDir()
	writeFakeFiles(t, aptCasperOnly, map[string]string{
		"etc/os-release":  "ID=openkylin\nVERSION_CODENAME=huanghe\n",
		"usr/bin/apt-get": "#!/bin/sh\n",
		"var/lib/apt/lists/mirrors.aliyun.com_openkylin_dists_huanghe_main_binary-riscv64_Packages": "Package: casper\nVersion: 1.490\n\nPackage: busybox-initramfs\nVersion: 1:1.36.1\n",
	})
	planAptCasper, err := CheckPrerequisites(aptCasperOnly, "riscv64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(openKylin APT casper-only): %v", err)
	}
	if !slices.Contains(planAptCasper.MissingPackages, "casper") {
		t.Errorf("expected casper when APT lists lack live-boot, got %v", planAptCasper.MissingPackages)
	}
	if slices.Contains(planAptCasper.MissingPackages, "live-boot") || slices.Contains(planAptCasper.MissingPackages, "live-boot-initramfs-tools") {
		t.Errorf("must not request live-boot when absent from APT lists: %v", planAptCasper.MissingPackages)
	}

	// 3. openKylin huanghe arm64 once casper + busybox-initramfs + tools are installed -> 0 missing packages
	satisfiedArm64 := t.TempDir()
	writeFakeFiles(t, satisfiedArm64, map[string]string{
		"etc/os-release":                                 "ID=openkylin\nVERSION_ID=\"3.0\"\nVERSION_CODENAME=huanghe\n",
		"usr/bin/apt-get":                                "#!/bin/sh\n",
		"usr/bin/mksquashfs":                             "#!/bin/sh\n",
		"usr/bin/xorriso":                                "#!/bin/sh\n",
		"usr/sbin/mkfs.vfat":                             "#!/bin/sh\n",
		"usr/bin/mmd":                                    "#!/bin/sh\n",
		"usr/bin/mcopy":                                  "#!/bin/sh\n",
		"usr/bin/git":                                    "#!/bin/sh\n",
		"usr/bin/rsync":                                  "#!/bin/sh\n",
		"usr/lib/initramfs-tools/bin/busybox":            "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/casper":       "# casper\n",
		"usr/sbin/grub-install":                          "#!/bin/sh\n",
		"usr/lib/grub/arm64-efi/monolithic/grubaa64.efi": "efi",
	})
	planSatisfied, err := CheckPrerequisites(satisfiedArm64, "arm64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(satisfied openKylin arm64 casper): %v", err)
	}
	if len(planSatisfied.MissingPackages) != 0 {
		t.Errorf("expected 0 missing packages on openKylin arm64 with casper, got %v", planSatisfied.MissingPackages)
	}

	// 4. Unit test for parseAptCachePolicyCandidates
	policyOut := "live-boot:\n  Installed: (none)\n  Candidate: (none)\n  Version table:\ncasper:\n  Installed: (none)\n  Candidate: 1.490kylin1\n  Version table:\n     1.490kylin1 500\n"
	cands := parseAptCachePolicyCandidates(policyOut)
	if cands["live-boot"] {
		t.Errorf("live-boot with Candidate: (none) must not be marked available")
	}
	if !cands["casper"] {
		t.Errorf("casper with Candidate: 1.490kylin1 must be marked available")
	}
}

func TestCasperUUIDMarkersAndBusyboxPrereq(t *testing.T) {
	// 1. WriteIsoDiskMarkers creates /.disk/casper-uuid-generic matching IsoUUID
	isoDir := t.TempDir()
	isoUUID := "12345678-1234-4123-8123-123456789abc"
	if err := WriteIsoDiskMarkers(isoDir, isoUUID, "Ubuntu 26.04.1 LTS"); err != nil {
		t.Fatalf("WriteIsoDiskMarkers: %v", err)
	}
	rawUUID, err := os.ReadFile(filepath.Join(isoDir, ".disk", "casper-uuid-generic"))
	if err != nil {
		t.Fatalf("expected .disk/casper-uuid-generic: %v", err)
	}
	if strings.TrimSpace(string(rawUUID)) != isoUUID {
		t.Errorf("casper-uuid-generic = %q, want %q", strings.TrimSpace(string(rawUUID)), isoUUID)
	}

	// 2. appendCasperUUIDArg inserts uuid= right after boot=casper and stays idempotent
	got := appendCasperUUIDArg("boot=casper noprompt fsck.mode=skip quiet splash", isoUUID)
	want := "boot=casper uuid=" + isoUUID + " noprompt fsck.mode=skip quiet splash"
	if got != want {
		t.Errorf("appendCasperUUIDArg = %q, want %q", got, want)
	}
	if dup := appendCasperUUIDArg(got, isoUUID); dup != want {
		t.Errorf("appendCasperUUIDArg duplicated uuid=: %q", dup)
	}
	if ignored := appendCasperUUIDArg("boot=casper ignore_uuid quiet", isoUUID); ignored != "boot=casper ignore_uuid quiet" {
		t.Errorf("appendCasperUUIDArg should respect ignore_uuid, got %q", ignored)
	}

	// 3. Non-openKylin Ubuntu host with casper + busybox-static (missing busybox-initramfs hook) must require busybox-initramfs
	ubuntuRoot := t.TempDir()
	writeFakeFiles(t, ubuntuRoot, map[string]string{
		"etc/os-release":                             "ID=ubuntu\nID_LIKE=debian\n",
		"usr/bin/apt-get":                            "#!/bin/sh\n",
		"usr/bin/mksquashfs":                         "#!/bin/sh\n",
		"usr/bin/xorriso":                            "#!/bin/sh\n",
		"usr/sbin/mkfs.vfat":                         "#!/bin/sh\n",
		"usr/bin/mmd":                                "#!/bin/sh\n",
		"usr/bin/mcopy":                              "#!/bin/sh\n",
		"usr/bin/git":                                "#!/bin/sh\n",
		"usr/bin/rsync":                              "#!/bin/sh\n",
		"bin/busybox":                                "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/casper":   "# casper\n",
		"usr/sbin/grub-install":                      "#!/bin/sh\n",
		"usr/lib/grub/x86_64-efi/monolithic/grubx64.efi": "efi",
		"usr/lib/ISOLINUX/isolinux.bin":              "bios",
		"usr/lib/ISOLINUX/isohdpfx.bin":              "mbr",
		"usr/lib/syslinux/modules/bios/ldlinux.c32":  "c32",
	})
	plan, err := CheckPrerequisites(ubuntuRoot, "amd64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(ubuntu casper without busybox-initramfs): %v", err)
	}
	if !slices.Contains(plan.MissingPackages, "busybox-initramfs") {
		t.Errorf("expected busybox-initramfs on Ubuntu casper without initramfs busybox hook, got %v", plan.MissingPackages)
	}
}

func TestDebianLiveBootMarkersLiveConfigBellAndPrerequisites(t *testing.T) {
	// 1. WriteIsoDiskMarkers creates /.disk/live-uuid-generic matching IsoUUID
	isoDir := t.TempDir()
	isoUUID := "87654321-4321-4321-8321-cba987654321"
	if err := WriteIsoDiskMarkers(isoDir, isoUUID, "Debian GNU/Linux 13 (trixie)"); err != nil {
		t.Fatalf("WriteIsoDiskMarkers: %v", err)
	}
	rawLiveUUID, err := os.ReadFile(filepath.Join(isoDir, ".disk", "live-uuid-generic"))
	if err != nil {
		t.Fatalf("expected .disk/live-uuid-generic: %v", err)
	}
	if strings.TrimSpace(string(rawLiveUUID)) != isoUUID {
		t.Errorf("live-uuid-generic = %q, want %q", strings.TrimSpace(string(rawLiveUUID)), isoUUID)
	}

	// 2. SanitizeLiveSystem without live-config installed leaves /etc/live/config.conf.d absent
	plainRoot := t.TempDir()
	writeFakeFiles(t, plainRoot, map[string]string{
		"etc/hostname": "colibri\n",
	})
	if err := SanitizeLiveSystem(plainRoot, ""); err != nil {
		t.Fatalf("SanitizeLiveSystem(plain): %v", err)
	}
	if _, err := os.Stat(filepath.Join(plainRoot, "etc/live/config.conf.d/zz-eggs-live.conf")); !os.IsNotExist(err) {
		t.Errorf("expected no zz-eggs-live.conf when live-config is absent")
	}

	// 3. With live-config installed: clone mode (SanitizeLiveSystem only) vs standard mode (ConfigureStandardLiveUser)
	lcRoot := t.TempDir()
	writeFakeFiles(t, lcRoot, map[string]string{
		"etc/hostname":         "colibri\n",
		"etc/passwd":           "root:x:0:0:root:/root:/bin/bash\nartisan:x:1000:1000:Artisan:/home/artisan:/bin/bash\n",
		"etc/shadow":           "root:*:19000:0:99999:7:::\nartisan:$6$hash:19000:0:99999:7:::\n",
		"etc/group":            "root:x:0:\nsudo:x:27:artisan\nartisan:x:1000:\n",
		"usr/bin/live-config":  "#!/bin/sh\n",
		"usr/bin/bash":         "#!/bin/sh\n",
	})
	if err := SanitizeLiveSystem(lcRoot, ""); err != nil {
		t.Fatalf("SanitizeLiveSystem(with live-config): %v", err)
	}
	cloneConfBytes, err := os.ReadFile(filepath.Join(lcRoot, "etc/live/config.conf.d/zz-eggs-live.conf"))
	if err != nil {
		t.Fatalf("expected zz-eggs-live.conf in clone mode: %v", err)
	}
	cloneConf := string(cloneConfBytes)
	if !strings.Contains(cloneConf, `LIVE_HOSTNAME="colibri"`) ||
		strings.Contains(cloneConf, "LIVE_USERNAME=") ||
		!strings.Contains(cloneConf, "polkit") {
		t.Errorf("unexpected clone-mode zz-eggs-live.conf:\n%s", cloneConf)
	}

	if err := ConfigureStandardLiveUser(lcRoot, LiveUserOptions{Username: "live", Password: "evolution"}); err != nil {
		t.Fatalf("ConfigureStandardLiveUser(with live-config): %v", err)
	}
	stdConfBytes, err := os.ReadFile(filepath.Join(lcRoot, "etc/live/config.conf.d/zz-eggs-live.conf"))
	if err != nil {
		t.Fatalf("expected zz-eggs-live.conf in standard mode: %v", err)
	}
	stdConf := string(stdConfBytes)
	for _, want := range []string{`LIVE_HOSTNAME="colibri"`, `LIVE_USERNAME="live"`, "user-setup", "hostname", "locales"} {
		if !strings.Contains(stdConf, want) {
			t.Errorf("standard-mode zz-eggs-live.conf missing %s:\n%s", want, stdConf)
		}
	}

	// 4. BuildBellEncryptedInitramfs writes zz-eggs-live (MODULES=most, BUSYBOX=y), optical/USB modules,
	//    NONETWORKING="true", stashes cryptroot, and restores everything cleanly even on error
	bellRoot := t.TempDir()
	origCrypttab := "# original host crypttab\nsda2_crypt UUID=abcd none luks\n"
	writeFakeFiles(t, bellRoot, map[string]string{
		"etc/crypttab":                               origCrypttab,
		"usr/share/initramfs-tools/hooks/cryptroot":  "#!/bin/sh\n",
	})
	origBellExec := execBellMkinitramfs
	defer func() { execBellMkinitramfs = origBellExec }()

	var seenBellDropin, seenBellHook, seenBellPremount, seenBellModules string
	execBellMkinitramfs = func(lRoot, relTmp, kVer string) error {
		bDrop, _ := os.ReadFile(filepath.Join(lRoot, "etc/initramfs-tools/conf.d/zz-eggs-live"))
		bHook, _ := os.ReadFile(filepath.Join(lRoot, "etc/initramfs-tools/hooks/eggs-bell-luks"))
		bPre, _ := os.ReadFile(filepath.Join(lRoot, "etc/initramfs-tools/scripts/live-premount/boot-encrypted-root.sh"))
		bMods, _ := os.ReadFile(filepath.Join(lRoot, "etc/initramfs-tools/modules"))
		seenBellDropin = string(bDrop)
		seenBellHook = string(bHook)
		seenBellPremount = string(bPre)
		seenBellModules = string(bMods)
		if _, stErr := os.Stat(filepath.Join(lRoot, "usr/share/initramfs-tools/hooks/cryptroot")); !os.IsNotExist(stErr) {
			return fmt.Errorf("expected cryptroot hook to be temporarily stashed during BELL mkinitramfs")
		}
		outTmp := filepath.Join(lRoot, relTmp)
		if mkErr := os.MkdirAll(filepath.Dir(outTmp), 0755); mkErr != nil {
			return mkErr
		}
		return os.WriteFile(outTmp, []byte("FAKE-BELL-INITRD"), 0644)
	}

	bellOut := filepath.Join(t.TempDir(), "initrd.img")
	if err := BuildBellEncryptedInitramfs(bellRoot, "6.12.115+deb13.1-amd64", bellOut); err != nil {
		t.Fatalf("BuildBellEncryptedInitramfs: %v", err)
	}
	for _, want := range []string{"MODULES=most", "BUSYBOX=y", "RESUME=none"} {
		if !strings.Contains(seenBellDropin, want) {
			t.Errorf("BELL zz-eggs-live missing %s:\n%s", want, seenBellDropin)
		}
	}
	for _, mod := range []string{"sr_mod", "cdrom", "squashfs", "isofs", "vfat", "ext4", "dm_crypt"} {
		if !strings.Contains(seenBellModules, mod) {
			t.Errorf("BELL modules missing %s:\n%s", mod, seenBellModules)
		}
	}
	if !strings.Contains(seenBellHook, `NONETWORKING="true"`) || !strings.Contains(seenBellPremount, "modprobe isofs") {
		t.Errorf("BELL hook/premount missing live-boot overrides or isofs modprobe")
	}
	for _, cleaned := range []string{
		"etc/initramfs-tools/conf.d/zz-eggs-live",
		"etc/initramfs-tools/hooks/eggs-bell-luks",
		"etc/initramfs-tools/scripts/live-premount/boot-encrypted-root.sh",
		"boot/eggs-initrd-luks.img",
	} {
		if _, err := os.Stat(filepath.Join(bellRoot, cleaned)); !os.IsNotExist(err) {
			t.Errorf("expected temporary BELL artifact %s removed", cleaned)
		}
	}
	if _, err := os.Stat(filepath.Join(bellRoot, "usr/share/initramfs-tools/hooks/cryptroot")); err != nil {
		t.Errorf("expected cryptroot hook restored after BELL build: %v", err)
	}
	restoredCrypttab, _ := os.ReadFile(filepath.Join(bellRoot, "etc/crypttab"))
	if string(restoredCrypttab) != origCrypttab {
		t.Errorf("expected /etc/crypttab restored, got %q", string(restoredCrypttab))
	}

	// 5. Debian CheckPrerequisites detects missing busybox hook ("busybox") and partial live-boot installs
	partialDeb := t.TempDir()
	writeFakeFiles(t, partialDeb, map[string]string{
		"etc/os-release":                         "ID=debian\n",
		"usr/bin/apt-get":                        "#!/bin/sh\n",
		"usr/bin/mksquashfs":                     "#!/bin/sh\n",
		"usr/bin/xorriso":                        "#!/bin/sh\n",
		"usr/sbin/mkfs.vfat":                     "#!/bin/sh\n",
		"usr/bin/mmd":                            "#!/bin/sh\n",
		"usr/bin/mcopy":                          "#!/bin/sh\n",
		"usr/bin/git":                            "#!/bin/sh\n",
		"usr/bin/rsync":                          "#!/bin/sh\n",
		"usr/sbin/mkinitramfs":                   "#!/bin/sh\n",
		"usr/share/initramfs-tools/hooks/live":   "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/live": "# live\n",
		"usr/sbin/grub-install":                  "#!/bin/sh\n",
		"usr/lib/grub/x86_64-efi/monolithic/grubx64.efi": "efi",
		"usr/lib/ISOLINUX/isolinux.bin":                  "bios",
		"usr/lib/ISOLINUX/isohdpfx.bin":                  "mbr",
		"usr/lib/syslinux/modules/bios/ldlinux.c32":      "c32",
	})
	debPlan, err := CheckPrerequisites(partialDeb, "amd64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(partial Debian live-boot): %v", err)
	}
	for _, wantPkg := range []string{"live-boot", "busybox"} {
		if !slices.Contains(debPlan.MissingPackages, wantPkg) {
			t.Errorf("expected %q in Debian partial live-boot prerequisites, got %v", wantPkg, debPlan.MissingPackages)
		}
	}
	if slices.Contains(debPlan.MissingPackages, "busybox-initramfs") {
		t.Errorf("Debian must request 'busybox', not Ubuntu-only 'busybox-initramfs': %v", debPlan.MissingPackages)
	}
}

type fakePkgManager struct {
	name       string
	calls      [][]string
	installErr func(pkgs []string) error
}

func (f *fakePkgManager) Name() string                      { return f.name }
func (f *fakePkgManager) Detect(rootDir string) bool        { return true }
func (f *fakePkgManager) CleanCache(rootDir string) error   { return nil }
func (f *fakePkgManager) IsInstalled(root, pkg string) bool { return false }
func (f *fakePkgManager) Remove(root string, pkgs ...string) error {
	return nil
}
func (f *fakePkgManager) Install(root string, pkgs ...string) error {
	cp := append([]string(nil), pkgs...)
	f.calls = append(f.calls, cp)
	if f.installErr != nil {
		return f.installErr(cp)
	}
	return nil
}

func TestOptionalSshpassPrerequisitesNonBlocking(t *testing.T) {
	// 1. CheckPrerequisites separates sshpass from MissingPackages into OptionalPackages.
	ubuntuRoot := t.TempDir()
	writeFakeFiles(t, ubuntuRoot, map[string]string{
		"etc/os-release":     "ID=ubuntu\nID_LIKE=debian\n",
		"usr/bin/apt-get":    "#!/bin/sh\n",
		"usr/bin/mksquashfs": "#!/bin/sh\n",
		"usr/bin/xorriso":    "#!/bin/sh\n",
		"usr/sbin/mkfs.vfat": "#!/bin/sh\n",
		"usr/bin/git":        "#!/bin/sh\n",
		"usr/bin/rsync":      "#!/bin/sh\n",
		"usr/lib/ISOLINUX/isolinux.bin":             "bios",
		"usr/lib/ISOLINUX/isohdpfx.bin":             "mbr",
		"usr/lib/syslinux/modules/bios/ldlinux.c32": "c32",
	})

	plan, err := CheckPrerequisites(ubuntuRoot, "amd64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(ubuntu without sshpass): %v", err)
	}
	if slices.Contains(plan.MissingPackages, "sshpass") {
		t.Fatalf("sshpass must NEVER be in required MissingPackages: %v", plan.MissingPackages)
	}
	if !slices.Equal(plan.OptionalPackages, []string{"sshpass"}) {
		t.Fatalf("expected OptionalPackages=[sshpass], got %v", plan.OptionalPackages)
	}
	for _, reqPkg := range []string{"mtools", "casper", "grub-efi-amd64-bin", "grub-common", "grub2-common"} {
		if !slices.Contains(plan.MissingPackages, reqPkg) {
			t.Errorf("expected required package %q in MissingPackages, got %v", reqPkg, plan.MissingPackages)
		}
	}

	// Once sshpass binary is present on disk, OptionalPackages becomes empty.
	writeFakeFiles(t, ubuntuRoot, map[string]string{
		"usr/bin/sshpass": "#!/bin/sh\n",
	})
	planWithSshpass, err := CheckPrerequisites(ubuntuRoot, "amd64")
	if err != nil {
		t.Fatalf("CheckPrerequisites(ubuntu with sshpass): %v", err)
	}
	if len(planWithSshpass.OptionalPackages) != 0 {
		t.Fatalf("expected no OptionalPackages when sshpass is installed, got %v", planWithSshpass.OptionalPackages)
	}

	// 2. Mandatory packages succeed + optional sshpass fails (e.g. apt exit status 100) ->
	// separate transactions, [WARN] emitted, returns nil (exit 0).
	mgrFailOpt := &fakePkgManager{
		name: "apt",
		installErr: func(pkgs []string) error {
			if slices.Contains(pkgs, "sshpass") {
				return errors.New("exit status 100: E: Unable to locate package sshpass")
			}
			return nil
		},
	}
	requiredPkgs := []string{"mtools", "casper", "grub-efi-amd64-bin", "grub-common", "grub2-common"}
	testPlan := &PrerequisitesPlan{
		PkgManager:       mgrFailOpt,
		MissingPackages:  requiredPkgs,
		OptionalPackages: []string{"sshpass"},
	}
	var out bytes.Buffer
	if err := runEnsurePlan(testPlan, true, true, false, func() int { return 0 }, strings.NewReader(""), &out); err != nil {
		t.Fatalf("expected nil error when only optional sshpass fails, got: %v", err)
	}
	if len(mgrFailOpt.calls) != 2 {
		t.Fatalf("expected 2 separate Install calls (required then optional), got %d: %v", len(mgrFailOpt.calls), mgrFailOpt.calls)
	}
	if !slices.Equal(mgrFailOpt.calls[0], requiredPkgs) {
		t.Fatalf("first Install call = %v, want required packages %v (without sshpass)", mgrFailOpt.calls[0], requiredPkgs)
	}
	if !slices.Equal(mgrFailOpt.calls[1], []string{"sshpass"}) {
		t.Fatalf("second Install call = %v, want [sshpass]", mgrFailOpt.calls[1])
	}
	for _, wantStr := range []string{
		"==> Automatically installing prerequisites (apt):",
		"[OK] Required prerequisites installed (apt).",
		"==> Installing optional package (apt): sshpass",
		"[WARN] Optional package 'sshpass' could not be installed. Continuing anyway.",
	} {
		if !strings.Contains(out.String(), wantStr) {
			t.Errorf("expected output to contain %q, got:\n%s", wantStr, out.String())
		}
	}

	// 3. Mandatory packages succeed + optional sshpass succeeds -> [OK] emitted, returns nil.
	mgrAllOK := &fakePkgManager{name: "apt"}
	out.Reset()
	err = runEnsurePlan(&PrerequisitesPlan{
		PkgManager:       mgrAllOK,
		MissingPackages:  requiredPkgs,
		OptionalPackages: []string{"sshpass"},
	}, true, true, false, func() int { return 0 }, strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("expected nil error when both required and optional succeed, got: %v", err)
	}
	if len(mgrAllOK.calls) != 2 {
		t.Fatalf("expected 2 Install calls, got %v", mgrAllOK.calls)
	}
	if !strings.Contains(out.String(), "[OK] Optional package 'sshpass' installed.") {
		t.Errorf("expected [OK] for sshpass installation, got:\n%s", out.String())
	}
	if strings.Contains(out.String(), "[WARN]") {
		t.Errorf("unexpected [WARN] when sshpass succeeded:\n%s", out.String())
	}

	// 4. Mandatory package failure still fails and does NOT proceed to optional packages.
	mgrFailReq := &fakePkgManager{
		name: "apt",
		installErr: func(pkgs []string) error {
			return errors.New("exit status 100")
		},
	}
	out.Reset()
	if err := runEnsurePlan(&PrerequisitesPlan{
		PkgManager:       mgrFailReq,
		MissingPackages:  requiredPkgs,
		OptionalPackages: []string{"sshpass"},
	}, true, true, false, func() int { return 0 }, strings.NewReader(""), &out); err == nil {
		t.Fatal("expected error when mandatory prerequisites fail to install")
	}
	if len(mgrFailReq.calls) != 1 {
		t.Fatalf("expected no optional install call after mandatory failure, got calls: %v", mgrFailReq.calls)
	}

	// 5. All mandatory packages already installed, ONLY optional sshpass missing:
	// must return nil (exit 0) across -y failure, non-root, non-interactive EOF, user decline, and --dry-run.
	onlyOptFailMgr := &fakePkgManager{
		name: "apt",
		installErr: func(pkgs []string) error {
			return errors.New("exit status 100")
		},
	}
	onlyOptPlan := &PrerequisitesPlan{
		PkgManager:       onlyOptFailMgr,
		MissingPackages:  nil,
		OptionalPackages: []string{"sshpass"},
	}

	// 5a. root + -y + apt fails -> [WARN], nil
	out.Reset()
	if err := runEnsurePlan(onlyOptPlan, true, true, false, func() int { return 0 }, strings.NewReader(""), &out); err != nil {
		t.Fatalf("expected nil when only optional sshpass fails with -y, got: %v", err)
	}
	if !strings.Contains(out.String(), "[WARN] Optional package 'sshpass' could not be installed. Continuing anyway.") {
		t.Errorf("expected [WARN] on optional-only failure, got:\n%s", out.String())
	}

	// 5b. non-root -> [WARN], nil (does not error)
	out.Reset()
	if err := runEnsurePlan(onlyOptPlan, true, false, false, func() int { return 1000 }, strings.NewReader(""), &out); err != nil {
		t.Fatalf("expected nil when non-root and only optional sshpass is missing, got: %v", err)
	}
	if !strings.Contains(out.String(), "[WARN]") {
		t.Errorf("expected [WARN] when non-root and optional sshpass missing, got:\n%s", out.String())
	}

	// 5c. root + interactive EOF or decline ("n\n") -> [WARN], nil
	for _, input := range []string{"", "n\n"} {
		out.Reset()
		if err := runEnsurePlan(onlyOptPlan, true, false, false, func() int { return 0 }, strings.NewReader(input), &out); err != nil {
			t.Fatalf("expected nil on input %q when only optional sshpass is missing, got: %v", input, err)
		}
		if !strings.Contains(out.String(), "[WARN]") {
			t.Errorf("expected [WARN] on input %q, got:\n%s", input, out.String())
		}
	}

	// 5d. --dry-run -> lists optional package without calling Install
	dryMgr := &fakePkgManager{name: "apt"}
	out.Reset()
	if err := runEnsurePlan(&PrerequisitesPlan{
		PkgManager:       dryMgr,
		MissingPackages:  nil,
		OptionalPackages: []string{"sshpass"},
	}, true, false, true, func() int { return 1000 }, strings.NewReader(""), &out); err != nil {
		t.Fatalf("expected nil in dry-run, got: %v", err)
	}
	if len(dryMgr.calls) != 0 {
		t.Fatalf("expected 0 Install calls in dry-run, got %v", dryMgr.calls)
	}
	if !strings.Contains(out.String(), "[dry-run] Optional packages missing (apt): sshpass") {
		t.Errorf("expected dry-run optional packages line, got:\n%s", out.String())
	}
}
