package drivers

import (
	"path/filepath"
	"testing"
)

func TestSimulatedProfiles(t *testing.T) {
	pkgManagers := DefaultPackageManagers()
	initDrivers := DefaultInitramfsDrivers()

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
			wantSquashFS: "airootfs.sfs",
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
			wantSquashFS: "rootfs.sfs",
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
