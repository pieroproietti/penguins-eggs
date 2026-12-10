package remaster

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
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
				"etc/os-release":                          "ID=arch\n",
				"usr/bin/pacman":                          "#!/bin/sh\n",
				"usr/bin/mkinitcpio":                      "#!/bin/sh\n",
				"usr/bin/dracut":                          "#!/bin/sh\n",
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
				"etc/os-release":                                  "ID=openkylin\n",
				"usr/bin/apt-get":                                 "#!/bin/sh\n",
				"usr/share/initramfs-tools/scripts/casper":        "# casper only\n",
				"boot/efi/EFI/BOOT/BOOTX64.EFI":                   "host-shim-or-core",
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
		"etc/os-release":                          "ID=debian\n",
		"usr/bin/apt-get":                         "#!/bin/sh\n",
		"usr/bin/mksquashfs":                      "#!/bin/sh\n",
		"usr/bin/xorriso":                         "#!/bin/sh\n",
		"usr/sbin/mkfs.vfat":                      "#!/bin/sh\n",
		"usr/bin/mmd":                             "#!/bin/sh\n",
		"usr/bin/mcopy":                           "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/live":         "# live\n",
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
		"etc/os-release":                       "ID=arch\n",
		"usr/bin/pacman":                       "#!/bin/sh\n",
		"usr/bin/mkinitcpio":                   "#!/bin/sh\n",
		"usr/bin/mksquashfs":                   "#!/bin/sh\n",
		"usr/bin/xorriso":                      "#!/bin/sh\n",
		"usr/bin/mkfs.vfat":                    "#!/bin/sh\n",
		"usr/bin/mmd":                          "#!/bin/sh\n",
		"usr/bin/mcopy":                        "#!/bin/sh\n",
		"usr/bin/grub-mkstandalone":            "#!/bin/sh\n",
		"usr/lib/grub/x86_64-efi/modinfo.sh":   "# grub\n",
		"usr/lib/initcpio/hooks/archiso":       "# archiso\n",
		"usr/lib/syslinux/bios/isolinux.bin":   "bios",
		"usr/lib/syslinux/bios/isohdpfx.bin":   "mbr",
		"usr/lib/syslinux/bios/ldlinux.c32":    "c32",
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
		"etc/os-release":                                  "ID=debian\n",
		"usr/bin/dpkg":                                    "#!/bin/sh\n",
		"usr/bin/apt-get":                                 "#!/bin/sh\n",
		"usr/bin/mksquashfs":                              "#!/bin/sh\n",
		"usr/bin/xorriso":                                 "#!/bin/sh\n",
		"usr/bin/mkfs.vfat":                               "#!/bin/sh\n",
		"usr/bin/mmd":                                     "#!/bin/sh\n",
		"usr/bin/mcopy":                                   "#!/bin/sh\n",
		"usr/sbin/mkfs.ext4":                              "#!/bin/sh\n",
		"usr/share/initramfs-tools/scripts/live":          "# live\n",
		"usr/lib/grub/x86_64-efi/monolithic/grubx64.efi":  "efi",
		"usr/lib/ISOLINUX/isolinux.bin":                   "bios",
		"usr/lib/ISOLINUX/isohdpfx.bin":                   "mbr",
		"usr/lib/syslinux/modules/bios/ldlinux.c32":       "c32",
	})

	plan, err := CheckCryptedPrerequisites(root, "amd64")
	if err != nil {
		t.Fatalf("CheckCryptedPrerequisites fallita: %v", err)
	}
	if !slices.Contains(plan.MissingPackages, "cryptsetup") || !slices.Contains(plan.MissingPackages, "cryptsetup-initramfs") {
		t.Errorf("attesi cryptsetup e cryptsetup-initramfs mancanti, trovati: %v", plan.MissingPackages)
	}
}
